package audit

import (
	"context"
	"crypto/hmac"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/crypto"
)

// BreakKind says what happened to the log where it stops verifying.
type BreakKind string

// The kinds of break.
const (
	BreakChanged   BreakKind = "changed"
	BreakMissing   BreakKind = "missing"
	BreakInserted  BreakKind = "inserted"
	BreakTruncated BreakKind = "truncated"
)

// Break is a place where the log does not verify. Seq 0 means the entries written before the
// chain, or the chain's own records.
type Break struct {
	Seq    int64
	Kind   BreakKind
	Detail string
}

// Head names the newest entry. An operator who notes it outside the database can later show
// that the log still contains it.
type Head struct {
	Seq  int64
	Hash []byte
}

// String formats a head as SEQ:HASH, the form ParseHead reads.
func (h Head) String() string {
	return strconv.FormatInt(h.Seq, 10) + ":" + hex.EncodeToString(h.Hash)
}

// ParseHead reads SEQ:HASH.
func ParseHead(s string) (Head, error) {
	rawSeq, rawHash, _ := strings.Cut(strings.TrimSpace(s), ":")
	seq, err := strconv.ParseInt(rawSeq, 10, 64)
	sum, hashErr := hex.DecodeString(rawHash)
	if err != nil || hashErr != nil || seq < 0 || len(sum) != 32 {
		return Head{}, errors.New("a head looks like 42:<64 hex characters>")
	}
	return Head{Seq: seq, Hash: sum}, nil
}

// Report is the result of Verify.
type Report struct {
	// Sealed counts the entries from before the chain, and Entries those verified in it.
	Sealed  int64
	Entries int64
	// Started is when the chain began. A date later than the deployment's means it was restarted.
	Started time.Time
	// Head is the newest entry; only meaningful when Breaks is empty.
	Head Head
	// Breaks holds the first break among the entries from before the chain and the first one in
	// the chain, so that one does not hide the other.
	Breaks []Break
}

func (r *Report) broken(seq int64, kind BreakKind, detail string) {
	r.Breaks = append(r.Breaks, Break{Seq: seq, Kind: kind, Detail: detail})
}

// Verify checks the whole log against its chain from one snapshot, reading it in batches, so the
// API can keep running. expect, when not nil, is a head noted earlier that the log must contain.
// An error means verification could not be done; a log that fails it is reported in Breaks.
func Verify(ctx context.Context, pool *pgxpool.Pool, keyring *crypto.Keyring, expect *Head) (*Report, error) {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	report := &Report{}
	chain, err := readChain(ctx, tx, selectChain)
	if errors.Is(err, pgx.ErrNoRows) {
		report.broken(0, BreakMissing, "there is no chain record (the API creates it when it starts)")
		return report, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read audit chain: %w", err)
	}
	key, err := chain.key(keyring)
	if err != nil {
		return nil, err
	}
	if !hmac.Equal(chain.genesisMAC, genesisMAC(key, chain.preCount, chain.preDigest, chain.createdAt)) {
		report.broken(0, BreakChanged, "the record of how the chain began has been altered")
		return report, nil
	}
	if seconds, ok := new(big.Float).SetString(chain.createdAt); ok {
		unix, _ := seconds.Int64()
		report.Started = time.Unix(unix, 0).UTC()
	}

	count, stray, digest, err := preChain(ctx, tx, key, nil)
	if err != nil {
		return nil, fmt.Errorf("read entries from before the chain: %w", err)
	}
	report.Sealed = chain.preCount

	if err := verifyEntries(ctx, tx, key, chain, expect, report); err != nil {
		return nil, fmt.Errorf("read audit entries: %w", err)
	}

	// Reported ahead of the chain's break: these have no number of their own
	var pre []Break
	switch {
	case count < chain.preCount:
		pre = []Break{{Kind: BreakMissing, Detail: fmt.Sprintf("%d of the %d entries from before the chain are gone", chain.preCount-count, chain.preCount)}}
	case count > chain.preCount:
		pre = []Break{{Kind: BreakInserted, Detail: fmt.Sprintf("%d entries without a number appeared after the chain began", count-chain.preCount)}}
	case !hmac.Equal(digest, chain.preDigest):
		pre = []Break{{Kind: BreakChanged, Detail: "an entry from before the chain has been altered"}}
	case stray > 0:
		pre = []Break{{Kind: BreakInserted, Detail: fmt.Sprintf("%d entries carry a hash but no number", stray)}}
	}
	report.Breaks = append(pre, report.Breaks...)
	return report, nil
}

// verifyEntries walks the chain in order, adding the first break it finds to the report.
func verifyEntries(ctx context.Context, tx pgx.Tx, key []byte, chain *chainRecord, expect *Head, report *Report) error {
	headOK := chain.headValid(key)
	next := int64(1)
	previous := chain.genesisMAC
	var expected []byte // the hash found at expect.Seq
	if expect != nil && expect.Seq == 0 {
		expected = chain.genesisMAC
	}
	before := len(report.Breaks)

	err := eachRow(ctx, tx,
		`SELECT `+chainColumns+` FROM audit_logs WHERE seq IS NOT NULL AND (seq, id) > ($1, $2) ORDER BY audit_logs.seq, audit_logs.id LIMIT $3`,
		[]any{int64(math.MinInt64), "00000000-0000-0000-0000-000000000000"},
		func(row *chainRow) ([]any, bool) {
			seq, err := strconv.ParseInt(*row.fields[fieldSeq], 10, 64)
			if err != nil {
				report.broken(next, BreakChanged, "an entry has an unreadable number")
				return nil, false
			}
			beyond := headOK && seq > chain.headSeq
			sum := rowMAC(key, row.fields)
			switch {
			case seq < next:
				report.broken(seq, BreakInserted, "entry "+*row.fields[fieldID]+" reuses a number or comes before the first")
			case seq > next && headOK && next > chain.headSeq:
				report.broken(seq, BreakInserted, "entry "+*row.fields[fieldID]+" is numbered past the newest one")
			case seq > next:
				report.broken(next, BreakMissing, fmt.Sprintf("the next entry found is number %d", seq))
			case !hmac.Equal(sum, row.hash) && (beyond || row.hash == nil):
				report.broken(seq, BreakInserted, "entry "+*row.fields[fieldID]+" was not written by the API")
			case !hmac.Equal(sum, row.hash):
				report.broken(seq, BreakChanged, "entry "+*row.fields[fieldID]+" does not match its hash")
			case row.fields[fieldPrevHash] == nil || *row.fields[fieldPrevHash] != hex.EncodeToString(previous):
				report.broken(seq, BreakChanged, "entry "+*row.fields[fieldID]+" does not follow the one before it")
			case beyond:
				report.broken(seq, BreakChanged, "the head record is older than the log")
			default:
				if expect != nil && seq == expect.Seq {
					expected = sum
				}
				previous, next = sum, next+1
				report.Entries++
				return []any{seq, *row.fields[fieldID]}, true
			}
			return nil, false
		})
	if err != nil {
		return err
	}
	last := next - 1
	report.Head = Head{Seq: last, Hash: previous}
	if len(report.Breaks) > before {
		return nil
	}

	switch {
	case !headOK:
		report.broken(last, BreakChanged, "the head record has been altered")
	case last < chain.headSeq:
		report.broken(next, BreakTruncated, fmt.Sprintf("entries up to number %d were written, the log ends at %d", chain.headSeq, last))
	case !hmac.Equal(chain.headHash, previous):
		report.broken(last, BreakChanged, "the newest entry is not the one the head record names")
	case expect != nil && expect.Seq > last:
		report.broken(next, BreakTruncated, fmt.Sprintf("the noted head is number %d, the log ends at %d: this is an older copy", expect.Seq, last))
	case expect != nil && !hmac.Equal(expect.Hash, expected):
		report.broken(expect.Seq, BreakChanged, "this is not the entry that was noted as head: the history was rewritten")
	}
	return nil
}
