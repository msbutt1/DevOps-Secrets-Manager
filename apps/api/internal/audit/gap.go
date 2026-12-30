package audit

// During a deploy that overlaps instances, a version from before the chain can still write an
// entry after the chain has begun. It has no number, so verification reports it as inserted for
// good. AcceptGap lets an operator take such entries into the chain. It is never run by the API:
// nothing proves who wrote them, so a person has to vouch for them.

import (
	"context"
	"crypto/hmac"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/crypto"
)

const domainGap = "dsm-audit-gap-v1"

// GapEntry identifies an entry without a number, without the personal details it may hold.
type GapEntry struct {
	ID           uuid.UUID
	Timestamp    time.Time
	Action       string
	ResourceType string
}

// ErrGapChanged means the entries found are not the ones that were confirmed.
var ErrGapChanged = errors.New("the entries are not the ones that were confirmed")

// AcceptGap finds the entries written without a number after the chain began, oldest first. With
// confirm empty it only returns them, with a code that stands for exactly these rows as they are.
// With confirm set to that code it records an audit.gap_accepted entry and chains them after it.
// It returns no entries when there is nothing to accept, and fails, changing nothing, unless all the other unnumbered entries are exactly
// the ones the chain sealed when it began.
func AcceptGap(ctx context.Context, pool *pgxpool.Pool, keyring *crypto.Keyring, confirm string) ([]GapEntry, string, error) {
	entries, code, err := findGap(ctx, pool, keyring)
	if err != nil || len(entries) == 0 || confirm == "" {
		return entries, code, err
	}
	if confirm != code {
		return entries, code, fmt.Errorf("%w; nothing was changed", ErrGapChanged)
	}

	tx, chain, key, err := lockChain(ctx, pool, keyring, nil)
	if err != nil {
		return nil, "", err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `LOCK TABLE audit_logs IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return nil, "", err
	}
	// Reading the whole log again here would hold up every writer. It is enough that these are
	// still all the entries without a number, and unchanged: nothing else is signed, so an edit
	// made elsewhere since findGap is still reported by verification.
	var unnumbered int64
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM audit_logs WHERE seq IS NULL`).Scan(&unnumbered); err != nil {
		return nil, "", err
	}
	rows := make([]*chainRow, len(entries))
	for i, e := range entries {
		rows[i] = &chainRow{}
		err := tx.QueryRow(ctx, `SELECT `+chainColumns+` FROM audit_logs WHERE id = $1 AND seq IS NULL AND prev_hash IS NULL AND hash IS NULL`,
			e.ID).Scan(rows[i].targets()...)
		if errors.Is(err, pgx.ErrNoRows) {
			return entries, code, fmt.Errorf("%w; nothing was changed", ErrGapChanged)
		}
		if err != nil {
			return nil, "", err
		}
	}
	gapDigest := digestGap(key, rows)
	if unnumbered != chain.preCount+int64(len(entries)) || gapCode(gapDigest, len(entries)) != code {
		return entries, code, fmt.Errorf("%w; nothing was changed", ErrGapChanged)
	}

	metadata, err := json.Marshal(map[string]interface{}{"count": len(entries), "digest": gapDigest})
	if err != nil {
		return nil, "", err
	}
	seq := chain.headSeq + 1
	_, _, head, err := insertEntry(ctx, tx, key, &AuditEntry{
		ID: uuid.New(), Timestamp: time.Now(), Action: ActionAuditGapAccepted, ResourceType: "audit_log",
	}, metadata, seq, chain.headHash)
	if err != nil {
		return nil, "", err
	}
	if _, err := tx.Exec(ctx, `UPDATE audit_logs SET hash = $2 WHERE seq = $1`, seq, head); err != nil {
		return nil, "", err
	}
	for _, e := range entries {
		seq++
		var row chainRow
		if err := tx.QueryRow(ctx, `UPDATE audit_logs SET seq = $2, prev_hash = $3 WHERE id = $1 RETURNING `+chainColumns,
			e.ID, seq, head).Scan(row.targets()...); err != nil {
			return nil, "", err
		}
		head = rowMAC(key, row.fields)
		if _, err := tx.Exec(ctx, `UPDATE audit_logs SET hash = $2 WHERE id = $1`, e.ID, head); err != nil {
			return nil, "", err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE audit_chain SET head_seq = $1, head_hash = $2, head_mac = $3`,
		seq, head, headMAC(key, seq, head)); err != nil {
		return nil, "", err
	}
	return entries, code, tx.Commit(ctx)
}

func digestGap(key []byte, rows []*chainRow) string {
	h := newMAC(key, domainGap)
	for _, row := range rows {
		writeFields(h, row.fields)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func gapCode(digest string, count int) string {
	return fmt.Sprintf("%d-%s", count, digest[:16])
}

// findGap returns the entries without a number that appeared after the chain began, oldest first,
// and the code that confirms them. It works on a snapshot, so it does not hold up the API however
// long the log is. Accepting signs the log's current state, so it fails unless everything else
// verifies.
func findGap(ctx context.Context, pool *pgxpool.Pool, keyring *crypto.Keyring) ([]GapEntry, string, error) {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, "", err
	}
	defer tx.Rollback(ctx)
	chain, err := readChain(ctx, tx, selectChain)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", errors.New("there is no audit chain; run: keys verify-audit")
	}
	if err != nil {
		return nil, "", err
	}
	key, err := chain.key(keyring)
	if err != nil {
		return nil, "", err
	}
	if !hmac.Equal(chain.genesisMAC, genesisMAC(key, chain.preCount, chain.preDigest, chain.createdAt)) {
		return nil, "", errors.New("the record of how the chain began has been altered; nothing was changed")
	}
	report := &Report{}
	if err := verifyEntries(ctx, tx, key, chain, nil, report); err != nil {
		return nil, "", err
	}
	if len(report.Breaks) > 0 {
		return nil, "", fmt.Errorf("the log is also broken at number %d (%s), which an overlapping deploy does not cause; run: keys verify-audit; nothing was changed",
			report.Breaks[0].Seq, report.Breaks[0].Kind)
	}

	var unnumbered, stray int64
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*) FILTER (WHERE hash IS NULL AND prev_hash IS NULL),
		       COUNT(*) FILTER (WHERE hash IS NOT NULL OR prev_hash IS NOT NULL)
		FROM audit_logs WHERE seq IS NULL`).Scan(&unnumbered, &stray); err != nil {
		return nil, "", err
	}
	if stray > 0 {
		return nil, "", fmt.Errorf("%d entries carry a hash but no number, which an overlapping deploy does not cause; nothing was changed", stray)
	}
	found, err := tx.Query(ctx, `
		SELECT id, timestamp, action, resource_type FROM audit_logs WHERE seq IS NULL
		ORDER BY audit_logs.timestamp DESC, audit_logs.id DESC LIMIT $1`, max(unnumbered-chain.preCount, 0))
	if err != nil {
		return nil, "", err
	}
	entries, err := pgx.CollectRows(found, pgx.RowToStructByPos[GapEntry])
	if err != nil {
		return nil, "", err
	}
	slices.Reverse(entries)

	// The proof: without these entries, what is left must be what was sealed
	candidates := make(map[string]*chainRow, len(entries))
	for _, e := range entries {
		candidates[e.ID.String()] = nil
	}
	count, _, digest, err := preChain(ctx, tx, key, candidates)
	if err != nil {
		return nil, "", err
	}
	if count != chain.preCount || !hmac.Equal(digest, chain.preDigest) {
		return nil, "", errors.New("the older entries without a number are not the ones the chain sealed, so this is more than an overlapping deploy; nothing was changed")
	}
	if len(entries) == 0 {
		return nil, "", nil
	}
	rows := make([]*chainRow, len(entries))
	for i, e := range entries {
		rows[i] = candidates[e.ID.String()]
	}
	return entries, gapCode(digestGap(key, rows), len(entries)), nil
}

// AcceptedGap is an audit.gap_accepted entry: an operator vouched for Count entries after it.
type AcceptedGap struct {
	Seq       int64
	Timestamp time.Time
	Count     int
}

// AcceptedGaps lists the gaps that have been accepted, so that verification can show them.
func AcceptedGaps(ctx context.Context, pool *pgxpool.Pool) ([]AcceptedGap, error) {
	rows, err := pool.Query(ctx, `
		SELECT seq, timestamp, (metadata->>'count')::int FROM audit_logs
		WHERE action = $1 AND seq IS NOT NULL ORDER BY seq`, ActionAuditGapAccepted)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[AcceptedGap])
}
