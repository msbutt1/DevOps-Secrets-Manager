package audit

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/crypto"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/policy"
)

type postgresRepository struct {
	pool    *pgxpool.Pool
	keyring *crypto.Keyring
}

// NewPostgresRepository creates a new PostgreSQL-backed audit repository
func NewPostgresRepository(pool *pgxpool.Pool, keyring *crypto.Keyring) Repository {
	return &postgresRepository{
		pool:    pool,
		keyring: keyring,
	}
}

// appendTimeout bounds one append, including the wait for the entries ahead of it.
const appendTimeout = 10 * time.Second

// Append inserts a new audit log entry at the end of the hash chain (append-only). When the
// entry names a vault but no organization, the vault's organization is recorded.
//
// Appends are serialised on the chain record. A caller that gives up does not cancel one: what
// it describes has already happened, and waiting for the chain must not lose the entry.
func (r *postgresRepository) Append(ctx context.Context, entry *AuditEntry) error {
	metadataJSON, err := marshalMetadata(entry)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), appendTimeout)
	defer cancel()
	if err := r.appendAlone(ctx, entry, metadataJSON); err != nil {
		return fmt.Errorf("failed to append audit log: %w", err)
	}
	return nil
}

// AppendTx inserts entries as the last step of tx, for a change that must not happen without them.
// The chain stays locked until tx ends, so commit straight away. The caller locks every vault the
// entries name, with the other rows it changes, before this: see appendAlone. It never creates the
// chain.
func (r *postgresRepository) AppendTx(ctx context.Context, tx pgx.Tx, entries ...*AuditEntry) error {
	metadata := make([][]byte, len(entries))
	var vaults []uuid.UUID
	for i, entry := range entries {
		data, err := marshalMetadata(entry)
		if err != nil {
			return err
		}
		metadata[i] = data
		if entry.VaultID != nil {
			vaults = append(vaults, *entry.VaultID)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, appendTimeout)
	defer cancel()
	// A no-op for a caller that holds its vaults already; otherwise the wait happens here, not
	// while the chain is held.
	if err := lockVaults(ctx, tx, vaults); err != nil {
		return fmt.Errorf("failed to append audit log: %w", err)
	}
	chain, key, err := readLockedChain(ctx, tx, r.keyring)
	if errors.Is(err, pgx.ErrNoRows) {
		err = errors.New("there is no audit chain yet (the API creates it when it starts)")
	}
	if err == nil {
		err = appendTo(ctx, tx, chain, key, entries, metadata)
	}
	if err != nil {
		return fmt.Errorf("failed to append audit log: %w", err)
	}
	return nil
}

// Begin starts a transaction on the log's database, for a change and its entries.
func (r *postgresRepository) Begin(ctx context.Context) (pgx.Tx, error) {
	return r.pool.BeginTx(ctx, readCommitted)
}

// lockVaults takes the key share lock an entry naming a vault needs, in ascending ID order.
func lockVaults(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `SELECT 1 FROM vaults WHERE id = ANY($1) ORDER BY id FOR KEY SHARE`, ids)
	return err
}

func marshalMetadata(entry *AuditEntry) ([]byte, error) {
	if entry.Metadata == nil {
		return nil, nil
	}
	data, err := json.Marshal(entry.Metadata)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal metadata: %w", err)
	}
	return data, nil
}

func (r *postgresRepository) appendAlone(ctx context.Context, entry *AuditEntry, metadataJSON []byte) error {
	// The insert takes a key share lock on the vault, which a data key rotation holds off. Wait
	// for it before locking the chain, so that one busy vault does not hold up everyone else.
	tx, chain, key, err := lockChain(ctx, r.pool, r.keyring, func(tx pgx.Tx) error {
		if entry.VaultID == nil {
			return nil
		}
		return lockVaults(ctx, tx, []uuid.UUID{*entry.VaultID})
	})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := appendTo(ctx, tx, chain, key, []*AuditEntry{entry}, [][]byte{metadataJSON}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// appendTo adds entries, in order, after the head of the chain, whose lock tx holds, and moves the
// head once. It takes the same number of round trips however many entries there are, as everyone
// else who writes waits meanwhile. Entries are inserted without prev_hash first, because each one's
// is the HMAC of the one before as Postgres returns it; the links and HMACs are then stored together.
func appendTo(ctx context.Context, tx pgx.Tx, chain *chainRecord, key []byte, entries []*AuditEntry, metadata [][]byte) error {
	if len(entries) == 0 {
		return nil
	}
	inserts := &pgx.Batch{}
	for i, entry := range entries {
		inserts.Queue(insertSQL, insertArgs(entry, metadata[i], chain.headSeq+int64(i)+1, nil)...)
	}
	ids := make([]uuid.UUID, len(entries))
	timestamps := make([]time.Time, len(entries))
	rows := make([]chainRow, len(entries))
	results := tx.SendBatch(ctx, inserts)
	for i := range entries {
		if err := results.QueryRow().Scan(append([]any{&ids[i], &timestamps[i]}, rows[i].targets()...)...); err != nil {
			_ = results.Close()
			return err
		}
	}
	if err := results.Close(); err != nil {
		return err
	}

	head := chain.headHash
	prevs := make([][]byte, len(entries))
	sums := make([][]byte, len(entries))
	for i := range rows {
		// As chainColumns reads prev_hash back
		link := hex.EncodeToString(head)
		rows[i].fields[fieldPrevHash] = &link
		prevs[i], head = head, rowMAC(key, rows[i].fields)
		sums[i] = head
	}
	// A row left unlinked, or a head left behind, must not be committed, so both updates are counted
	sealed, err := tx.Exec(ctx, `
		UPDATE audit_logs a SET prev_hash = u.prev_hash, hash = u.hash
		FROM unnest($1::uuid[], $2::bytea[], $3::bytea[]) AS u(id, prev_hash, hash)
		WHERE a.id = u.id`, ids, prevs, sums)
	if err != nil {
		return err
	}
	if sealed.RowsAffected() != int64(len(entries)) {
		return fmt.Errorf("sealed %d of %d audit entries", sealed.RowsAffected(), len(entries))
	}
	seq := chain.headSeq + int64(len(entries))
	moved, err := tx.Exec(ctx, `UPDATE audit_chain SET head_seq = $1, head_hash = $2, head_mac = $3`,
		seq, head, headMAC(key, seq, head))
	if err != nil {
		return err
	}
	if moved.RowsAffected() != 1 {
		return errors.New("the audit chain's head did not move")
	}
	for i, entry := range entries {
		entry.ID, entry.Timestamp = ids[i], timestamps[i]
	}
	return nil
}

const insertSQL = `
	INSERT INTO audit_logs (
		id, timestamp, user_id, organization_id, vault_id, environment_id, action,
		resource_type, resource_id, target_name, ip_address, user_agent, metadata, service_token_id,
		seq, prev_hash
	)
	VALUES ($1, $2, $3, COALESCE($4, (SELECT organization_id FROM vaults WHERE id = $5)), $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
	RETURNING id, timestamp, ` + chainColumns

// insertArgs are the parameters of insertSQL.
func insertArgs(entry *AuditEntry, metadataJSON []byte, seq int64, prev []byte) []any {
	return []any{
		entry.ID,
		entry.Timestamp,
		nullableUser(entry.UserID),
		entry.OrganizationID,
		entry.VaultID,
		entry.EnvironmentID,
		entry.Action,
		entry.ResourceType,
		entry.ResourceID,
		entry.TargetName,
		entry.IPAddress,
		entry.UserAgent,
		metadataJSON,
		entry.ServiceTokenID,
		seq,
		prev,
	}
}

// insertEntry writes an entry at seq, after the one whose hash is prev, and returns its HMAC for
// the caller to store: the entry is hashed as Postgres returns it.
func insertEntry(ctx context.Context, tx pgx.Tx, key []byte, entry *AuditEntry, metadataJSON []byte, seq int64, prev []byte) (uuid.UUID, time.Time, []byte, error) {
	var row chainRow
	var id uuid.UUID
	var timestamp time.Time
	err := tx.QueryRow(ctx, insertSQL, insertArgs(entry, metadataJSON, seq, prev)...).
		Scan(append([]any{&id, &timestamp}, row.targets()...)...)
	if err != nil {
		return uuid.Nil, time.Time{}, nil, err
	}
	return id, timestamp, rowMAC(key, row.fields), nil
}

// Query returns one page of audit logs matching the filters, newest first, and the total
// number of matching rows.
func (r *postgresRepository) Query(ctx context.Context, filters QueryFilters) ([]*AuditEntry, int, error) {
	var conditions []string
	var args []interface{}
	arg := func(v interface{}) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}

	if filters.ViewerID != nil {
		viewer := arg(*filters.ViewerID)
		conditions = append(conditions, `(
			a.user_id = `+viewer+`
			OR a.organization_id IN (
				SELECT organization_id FROM user_organizations
				WHERE user_id = `+viewer+` AND role IN ('owner', 'admin'))
			OR a.vault_id IN (
				SELECT vm.vault_id FROM vault_members vm
				JOIN vaults mv ON mv.id = vm.vault_id
				JOIN user_organizations muo ON muo.organization_id = mv.organization_id AND muo.user_id = vm.user_id
				WHERE vm.user_id = `+viewer+` AND vm.role IN ('owner', 'admin'))
		)`)
		// Nothing of an organization that blocks the viewer, their own actions there included.
		// Older rows name only a vault or an environment; account events name none and stay.
		conditions = append(conditions, `NOT COALESCE(COALESCE(a.organization_id, v.organization_id,
			(SELECT ev.organization_id FROM vaults ev WHERE ev.id = e.vault_id))
			IN (`+policy.BlockedOrganizationsSQL(viewer, arg(policy.Session(ctx)))+`), FALSE)`)
	}
	if filters.UserID != nil {
		conditions = append(conditions, "a.user_id = "+arg(*filters.UserID))
	}
	if filters.UserEmail != nil {
		conditions = append(conditions, "COALESCE(u.email, 'token:' || st.name) ILIKE "+arg("%"+escapeLike(*filters.UserEmail)+"%"))
	}
	if filters.OrgID != nil {
		conditions = append(conditions, "a.organization_id = "+arg(*filters.OrgID))
	}
	if filters.VaultID != nil {
		conditions = append(conditions, "a.vault_id = "+arg(*filters.VaultID))
	}
	if filters.EnvironmentID != nil {
		conditions = append(conditions, "a.environment_id = "+arg(*filters.EnvironmentID))
	}
	if filters.Action != nil {
		conditions = append(conditions, "a.action = "+arg(*filters.Action))
	}
	if len(filters.ExcludeActions) > 0 {
		conditions = append(conditions, "NOT (a.action = ANY("+arg(filters.ExcludeActions)+"))")
	}
	if filters.ResourceType != nil {
		conditions = append(conditions, "a.resource_type = "+arg(*filters.ResourceType))
	}
	if filters.StartTime != nil {
		conditions = append(conditions, "a.timestamp >= "+arg(*filters.StartTime))
	}
	if filters.EndTime != nil {
		conditions = append(conditions, "a.timestamp < "+arg(*filters.EndTime))
	}

	from := `
		FROM audit_logs a
		LEFT JOIN users u ON u.id = a.user_id
		LEFT JOIN service_tokens st ON st.id = a.service_token_id
		LEFT JOIN vaults v ON v.id = a.vault_id
		LEFT JOIN environments e ON e.id = a.environment_id
	`
	where := ""
	if len(conditions) > 0 {
		where = " WHERE " + strings.Join(conditions, " AND ")
	}

	var total int
	if err := r.pool.QueryRow(ctx, "SELECT COUNT(*)"+from+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("failed to count audit logs: %w", err)
	}

	query := `
		SELECT a.id, a.timestamp, a.user_id, a.service_token_id, a.organization_id, a.vault_id, a.environment_id, a.action,
		       a.resource_type, a.resource_id, a.target_name, host(a.ip_address), a.user_agent, a.metadata,
		       COALESCE(u.email, 'token:' || st.name,
		           CASE WHEN a.action = '` + ActionAuditGapAccepted + `' THEN 'server operator' ELSE 'deleted token' END),
		       v.name, e.name` + from + where + " ORDER BY a.timestamp DESC, a.id"
	if filters.Limit > 0 {
		query += " LIMIT " + arg(filters.Limit)
	}
	if filters.Offset > 0 {
		query += " OFFSET " + arg(filters.Offset)
	}

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to query audit logs: %w", err)
	}
	defer rows.Close()

	entries := make([]*AuditEntry, 0)
	for rows.Next() {
		var entry AuditEntry
		var metadataJSON []byte
		var userID *uuid.UUID

		err := rows.Scan(
			&entry.ID,
			&entry.Timestamp,
			&userID,
			&entry.ServiceTokenID,
			&entry.OrganizationID,
			&entry.VaultID,
			&entry.EnvironmentID,
			&entry.Action,
			&entry.ResourceType,
			&entry.ResourceID,
			&entry.TargetName,
			&entry.IPAddress,
			&entry.UserAgent,
			&metadataJSON,
			&entry.UserEmail,
			&entry.VaultName,
			&entry.EnvironmentName,
		)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to scan audit entry: %w", err)
		}

		if userID != nil {
			entry.UserID = *userID
		}

		// Unmarshal metadata if present
		if metadataJSON != nil {
			if err := json.Unmarshal(metadataJSON, &entry.Metadata); err != nil {
				return nil, 0, fmt.Errorf("failed to unmarshal metadata: %w", err)
			}
		}

		entries = append(entries, &entry)
	}

	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("error iterating audit logs: %w", err)
	}

	return entries, total, nil
}

// nullableUser stores events performed by a service token with no user.
func nullableUser(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

// escapeLike escapes LIKE wildcards in user input.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
