package audit

// The audit log is a hash chain. Every entry carries a gapless number (seq), the hash of the
// entry before it, and an HMAC-SHA-256 over all of its columns including those two. The HMAC key
// is stored wrapped by the master key, so someone who can write to the database but does not
// hold MASTER_KEK cannot make or alter an entry that verifies. One audit_chain row records the
// newest entry and seals the entries that were written before the chain existed.

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/crypto"
)

const (
	domainRow     = "dsm-audit-row-v1"
	domainPre     = "dsm-audit-pre-v1"
	domainGenesis = "dsm-audit-genesis-v1"
	domainHead    = "dsm-audit-head-v1"
	// keyPrefix is wrapped together with the key, so that nothing else the master key has
	// wrapped (a vault data key, say) can be passed off as the chain's key.
	keyPrefix = "dsm-audit-chain-v1:"
	keySize   = 32
)

// hashedColumns are the audit_logs columns an entry's HMAC covers, in order: every column except
// hash itself. A migration that adds a column to audit_logs must add it here, and then needs a
// new row domain so that older entries still verify.
var hashedColumns = []string{
	"id", "timestamp", "user_id", "organization_id", "vault_id", "environment_id", "action",
	"resource_type", "resource_id", "target_name", "ip_address", "user_agent", "metadata",
	"service_token_id", "seq", "prev_hash",
}

// chainColumns selects hashedColumns, then hash, as text that does not depend on session
// settings. Values are read back from Postgres rather than taken from the caller, so its
// rounding of timestamps and normalising of addresses and JSON cannot break verification.
const chainColumns = `id::text, extract(epoch FROM timestamp)::text, user_id::text, organization_id::text,
	vault_id::text, environment_id::text, action::text, resource_type::text, resource_id::text, target_name,
	ip_address::text, user_agent, metadata::text, service_token_id::text, seq::text, encode(prev_hash, 'hex'),
	hash`

const (
	fieldID       = 0
	fieldSeq      = 14
	fieldPrevHash = 15
)

// chainRow is an entry as read with chainColumns. A nil field is NULL.
type chainRow struct {
	fields []*string
	hash   []byte
}

// targets returns the scan destinations for chainColumns.
func (r *chainRow) targets() []any {
	r.fields = make([]*string, len(hashedColumns))
	targets := make([]any, 0, len(hashedColumns)+1)
	for i := range r.fields {
		targets = append(targets, &r.fields[i])
	}
	return append(targets, &r.hash)
}

// writeFields encodes fields unambiguously: a marker byte says whether each is NULL, and every
// value is prefixed with its length.
func writeFields(h hash.Hash, fields []*string) {
	for _, field := range fields {
		if field == nil {
			h.Write([]byte{0})
			continue
		}
		var length [5]byte
		length[0] = 1
		binary.BigEndian.PutUint32(length[1:], uint32(len(*field)))
		h.Write(length[:])
		h.Write([]byte(*field))
	}
}

func newMAC(key []byte, domain string) hash.Hash {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(domain))
	h.Write([]byte{0})
	return h
}

func mac(key []byte, domain string, fields ...string) []byte {
	h := newMAC(key, domain)
	pointers := make([]*string, len(fields))
	for i := range fields {
		pointers[i] = &fields[i]
	}
	writeFields(h, pointers)
	return h.Sum(nil)
}

func rowMAC(key []byte, fields []*string) []byte {
	h := newMAC(key, domainRow)
	writeFields(h, fields)
	return h.Sum(nil)
}

func headMAC(key []byte, seq int64, head []byte) []byte {
	return mac(key, domainHead, strconv.FormatInt(seq, 10), hex.EncodeToString(head))
}

func genesisMAC(key []byte, preCount int64, preDigest []byte, createdAt string) []byte {
	return mac(key, domainGenesis, strconv.FormatInt(preCount, 10), hex.EncodeToString(preDigest), createdAt)
}

// chainRecord is the audit_chain row.
type chainRecord struct {
	wrappedKey []byte
	kekVersion int
	// createdAt is extract(epoch) text; createdTime is for people.
	createdAt  string
	preCount   int64
	preDigest  []byte
	genesisMAC []byte
	headSeq    int64
	headHash   []byte
	headMAC    []byte
}

const selectChain = `SELECT wrapped_key, kek_version, extract(epoch FROM created_at)::text, pre_count, pre_digest,
	genesis_mac, head_seq, head_hash, head_mac FROM audit_chain`

func readChain(ctx context.Context, tx pgx.Tx, query string) (*chainRecord, error) {
	var c chainRecord
	err := tx.QueryRow(ctx, query).Scan(&c.wrappedKey, &c.kekVersion, &c.createdAt, &c.preCount, &c.preDigest,
		&c.genesisMAC, &c.headSeq, &c.headHash, &c.headMAC)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (c *chainRecord) key(keyring *crypto.Keyring) ([]byte, error) {
	plain, err := keyring.UnwrapDEK(c.wrappedKey, c.kekVersion)
	if err != nil {
		return nil, fmt.Errorf("unwrap audit chain key: %w", err)
	}
	if len(plain) != len(keyPrefix)+keySize || !strings.HasPrefix(string(plain), keyPrefix) {
		return nil, errors.New("the stored audit chain key is not an audit chain key")
	}
	return plain[len(keyPrefix):], nil
}

func (c *chainRecord) headValid(key []byte) bool {
	return hmac.Equal(c.headMAC, headMAC(key, c.headSeq, c.headHash))
}

// preChain digests the entries written before the chain: those with no seq, prev_hash or hash.
// stray counts entries that lack a seq but have one of the other two. Entries whose id is a key of
// except are left out of the digest and stored there.
func preChain(ctx context.Context, tx pgx.Tx, key []byte, except map[string]*chainRow) (count, stray int64, digest []byte, err error) {
	h := newMAC(key, domainPre)
	err = eachRow(ctx, tx, `SELECT `+chainColumns+` FROM audit_logs WHERE seq IS NULL AND id > $1 ORDER BY audit_logs.id LIMIT $2`,
		[]any{"00000000-0000-0000-0000-000000000000"},
		func(row *chainRow) ([]any, bool) {
			_, excepted := except[*row.fields[fieldID]]
			switch {
			case row.hash != nil || row.fields[fieldPrevHash] != nil:
				stray++
			case excepted:
				except[*row.fields[fieldID]] = row
			default:
				writeFields(h, row.fields)
				count++
			}
			return []any{*row.fields[fieldID]}, true
		})
	if err != nil {
		return 0, 0, nil, err
	}
	return count, stray, h.Sum(nil), nil
}

// verifyBatchSize is how many entries are read at a time.
var verifyBatchSize = 1000

// eachRow pages through entries by keyset. query takes the cursor as its first parameters and
// the batch size as its last; fn returns the cursor after a row and whether to go on.
func eachRow(ctx context.Context, tx pgx.Tx, query string, cursor []any, fn func(*chainRow) ([]any, bool)) error {
	for {
		rows, err := tx.Query(ctx, query, append(append([]any{}, cursor...), verifyBatchSize)...)
		if err != nil {
			return err
		}
		batch, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (*chainRow, error) {
			row := &chainRow{}
			return row, r.Scan(row.targets()...)
		})
		if err != nil {
			return err
		}
		for _, row := range batch {
			next, more := fn(row)
			if !more {
				return nil
			}
			cursor = next
		}
		if len(batch) < verifyBatchSize {
			return nil
		}
	}
}

// createChain seals the existing entries and starts the chain, unless there is one already. It
// runs in its own transaction and blocks writes to audit_logs until it commits. It takes no lock
// on the chain record: writers hold that one while they wait to write.
func createChain(ctx context.Context, pool *pgxpool.Pool, keyring *crypto.Keyring) error {
	tx, err := pool.BeginTx(ctx, readCommitted)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `LOCK TABLE audit_logs IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return err
	}
	// Another process may have created it while this one waited for the lock
	if _, err := readChain(ctx, tx, selectChain); !errors.Is(err, pgx.ErrNoRows) {
		return err
	}

	var chained bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM audit_logs WHERE seq IS NOT NULL OR hash IS NOT NULL)`).Scan(&chained); err != nil {
		return err
	}
	if chained {
		// Starting over would re-seal whatever has been done to these entries
		return errors.New("the audit chain record is missing but entries are chained; run: keys verify-audit")
	}

	key := make([]byte, keySize)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	wrapped, version, err := keyring.WrapDEK(append([]byte(keyPrefix), key...))
	if err != nil {
		return err
	}
	count, _, digest, err := preChain(ctx, tx, key, nil)
	if err != nil {
		return fmt.Errorf("seal existing audit entries: %w", err)
	}

	var createdAt string
	if err := tx.QueryRow(ctx, `SELECT extract(epoch FROM date_trunc('microseconds', clock_timestamp()))::text`).Scan(&createdAt); err != nil {
		return err
	}
	genesis := genesisMAC(key, count, digest, createdAt)
	_, err = tx.Exec(ctx, `
		INSERT INTO audit_chain (wrapped_key, kek_version, created_at, pre_count, pre_digest, genesis_mac, head_seq, head_hash, head_mac)
		VALUES ($1, $2, to_timestamp($3::numeric), $4, $5, $6, 0, $6, $7)
	`, wrapped, version, createdAt, count, digest, genesis, headMAC(key, 0, genesis))
	if err != nil {
		return fmt.Errorf("start audit chain: %w", err)
	}
	return tx.Commit(ctx)
}

// lockChain begins a transaction holding the chain record's lock, which serialises writers,
// creating the chain first if there is none. prepare runs before the lock is taken.
func lockChain(ctx context.Context, pool *pgxpool.Pool, keyring *crypto.Keyring, prepare func(pgx.Tx) error) (pgx.Tx, *chainRecord, []byte, error) {
	for attempt := 0; ; attempt++ {
		tx, err := pool.BeginTx(ctx, readCommitted)
		if err != nil {
			return nil, nil, nil, err
		}
		if prepare != nil {
			err = prepare(tx)
		}
		var c *chainRecord
		var key []byte
		if err == nil {
			c, key, err = readLockedChain(ctx, tx, keyring)
		}
		if err == nil {
			return tx, c, key, nil
		}
		_ = tx.Rollback(ctx)
		if !errors.Is(err, pgx.ErrNoRows) || attempt > 0 {
			return nil, nil, nil, err
		}
		if err := createChain(ctx, pool, keyring); err != nil {
			return nil, nil, nil, err
		}
	}
}

// readLockedChain locks the chain record for the rest of tx and returns it with its key. It
// returns pgx.ErrNoRows when there is no chain.
func readLockedChain(ctx context.Context, tx pgx.Tx, keyring *crypto.Keyring) (*chainRecord, []byte, error) {
	c, err := readChain(ctx, tx, selectChain+` FOR UPDATE`)
	if err != nil {
		return nil, nil, err
	}
	key, err := c.key(keyring)
	if err != nil {
		return nil, nil, err
	}
	// Extending an altered head would sign over whatever was done to it
	if !c.headValid(key) {
		return nil, nil, errors.New("the audit chain's head record has been altered; run: keys verify-audit")
	}
	return c, key, nil
}

var readCommitted = pgx.TxOptions{IsoLevel: pgx.ReadCommitted}

// EnsureChain starts the chain if the database has none, sealing the entries already there, and
// reports a chain that cannot be extended. The server calls it at startup; requests never start a
// chain, so without it nothing audited can be done.
func EnsureChain(ctx context.Context, pool *pgxpool.Pool, keyring *crypto.Keyring) error {
	tx, _, _, err := lockChain(ctx, pool, keyring, nil)
	if err != nil {
		return err
	}
	return tx.Rollback(ctx)
}

// KeyVersion returns the master key version that wraps the chain's key; ok is false when there
// is no chain yet.
func KeyVersion(ctx context.Context, pool *pgxpool.Pool) (version int, ok bool, err error) {
	err = pool.QueryRow(ctx, `SELECT kek_version FROM audit_chain`).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	return version, err == nil, err
}

// RewrapKey wraps the chain's key with the current master key, reporting whether it had to.
// The key itself does not change, so no entry is rewritten.
func RewrapKey(ctx context.Context, pool *pgxpool.Pool, keyring *crypto.Keyring) (bool, error) {
	tx, err := pool.BeginTx(ctx, readCommitted)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)

	c, err := readChain(ctx, tx, selectChain+` FOR UPDATE`)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && c.kekVersion == keyring.CurrentVersion()) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	key, err := c.key(keyring)
	if err != nil {
		return false, err
	}
	wrapped, version, err := keyring.WrapDEK(append([]byte(keyPrefix), key...))
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE audit_chain SET wrapped_key = $1, kek_version = $2`, wrapped, version); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}
