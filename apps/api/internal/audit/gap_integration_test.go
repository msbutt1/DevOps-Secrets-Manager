package audit_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/audit"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/testutil"
)

// oldInsert writes an entry as a version from before the chain does.
func oldInsert(t *testing.T, pool *pgxpool.Pool, user uuid.UUID) {
	t.Helper()
	exec(t, pool, `INSERT INTO audit_logs (user_id, action, resource_type, ip_address, metadata)
		VALUES ($1, 'secret.revealed', 'secret', '10.1.2.3', '{"version": 1}')`, user)
}

// chained returns a database with three entries from before the chain and two in it.
func chained(t *testing.T) (*pgxpool.Pool, audit.Repository, uuid.UUID) {
	t.Helper()
	pool := testutil.NewDatabase(t)
	user := newUser(t, pool)
	for range 3 {
		oldInsert(t, pool, user)
	}
	repo := audit.NewPostgresRepository(pool, keyring)
	appendN(t, repo, user, 2)
	return pool, repo, user
}

func list(pool *pgxpool.Pool) ([]audit.GapEntry, string, error) {
	return audit.AcceptGap(context.Background(), pool, keyring, "")
}

// accept lists the entries and confirms the ones it was shown.
func accept(pool *pgxpool.Pool) ([]audit.GapEntry, error) {
	_, code, err := list(pool)
	if err != nil || code == "" {
		return nil, err
	}
	entries, _, err := audit.AcceptGap(context.Background(), pool, keyring, code)
	return entries, err
}

// state summarises everything accepting could change.
func state(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	var s string
	if err := pool.QueryRow(context.Background(), `
		SELECT (SELECT string_agg(concat_ws(',', id, seq, encode(prev_hash, 'hex'), encode(hash, 'hex'), action), ';' ORDER BY id) FROM audit_logs)
		    || (SELECT head_seq || encode(head_mac, 'hex') FROM audit_chain)`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAcceptAuditGap(t *testing.T) {
	pool, repo, user := chained(t)
	defer audit.SetVerifyBatchSize(2)()
	if entries, _, err := list(pool); err != nil || len(entries) != 0 {
		t.Fatalf("clean log: %v %v", entries, err)
	}
	noted := verify(t, pool, keyring, nil).Head

	oldInsert(t, pool, user)
	oldInsert(t, pool, user)
	wantBreak(t, verify(t, pool, keyring, nil), 0, audit.BreakInserted)
	if sealed := verify(t, pool, keyring, nil).Sealed; sealed != 3 {
		t.Fatalf("an unaccepted gap must not change what was sealed: %d", sealed)
	}
	before := state(t, pool)

	entries, code, err := list(pool)
	if err != nil || len(entries) != 2 || entries[0].Action != audit.ActionSecretRevealed || entries[1].Timestamp.Before(entries[0].Timestamp) {
		t.Fatalf("dry run: %+v %v", entries, err)
	}
	for _, wrong := range []string{"2", "2-0000000000000000", "3" + code[1:]} {
		if _, _, err := audit.AcceptGap(context.Background(), pool, keyring, wrong); !errors.Is(err, audit.ErrGapChanged) {
			t.Fatalf("confirming %s: %v", wrong, err)
		}
	}
	if state(t, pool) != before {
		t.Fatal("a dry run or a wrong code changed something")
	}

	// The same number of entries, but not the ones that were listed
	exec(t, pool, `UPDATE audit_logs SET user_agent = 'swapped' WHERE id = $1`, entries[0].ID)
	if _, _, err := audit.AcceptGap(context.Background(), pool, keyring, code); !errors.Is(err, audit.ErrGapChanged) {
		t.Fatalf("an entry changed after it was listed: %v", err)
	}

	if got, err := accept(pool); err != nil || len(got) != 2 {
		t.Fatalf("accept: %v %v", got, err)
	}
	wantOK(t, verify(t, pool, keyring, &noted), 5)
	gaps, err := audit.AcceptedGaps(context.Background(), pool)
	if err != nil || len(gaps) != 1 || gaps[0].Seq != 3 || gaps[0].Count != 2 {
		t.Fatalf("accepted gaps: %+v %v", gaps, err)
	}
	action := audit.ActionAuditGapAccepted
	listed, _, err := repo.Query(context.Background(), audit.QueryFilters{Action: &action})
	if err != nil || len(listed) != 1 || listed[0].UserEmail != "server operator" || listed[0].Metadata["digest"] == "" {
		t.Fatalf("gap entry: %+v %v", listed, err)
	}

	appendN(t, repo, user, 1)
	wantOK(t, verify(t, pool, keyring, &noted), 6)

	// A second overlap, later, is accepted the same way
	oldInsert(t, pool, user)
	if got, err := accept(pool); err != nil || len(got) != 1 {
		t.Fatal(err)
	}
	wantOK(t, verify(t, pool, keyring, &noted), 8)
}

func TestAcceptAuditGapRefuses(t *testing.T) {
	pool, _, user := chained(t)
	restore := snapshot(t, pool)
	oldest := `(SELECT id FROM audit_logs WHERE seq IS NULL ORDER BY timestamp, id LIMIT 1)`

	for name, tamper := range map[string]func(){
		"an older entry was altered": func() {
			exec(t, pool, `UPDATE audit_logs SET action = 'login.failure' WHERE id = `+oldest)
			oldInsert(t, pool, user)
		},
		"an older entry was replaced": func() {
			exec(t, pool, `DELETE FROM audit_logs WHERE id = `+oldest)
			oldInsert(t, pool, user)
			oldInsert(t, pool, user)
		},
		"a row was backdated": func() {
			exec(t, pool, `INSERT INTO audit_logs (user_id, action, resource_type, timestamp) VALUES ($1, 'login.success', 'user', '2000-01-01')`, user)
		},
		"a row has a hash but no number": func() {
			oldInsert(t, pool, user)
			exec(t, pool, `UPDATE audit_logs SET hash = sha256('x') WHERE id = `+oldest)
		},
		"a chained entry lost its number": func() {
			oldInsert(t, pool, user)
			exec(t, pool, `UPDATE audit_logs SET seq = NULL WHERE seq = 1`)
		},
		"an older entry was deleted": func() {
			exec(t, pool, `DELETE FROM audit_logs WHERE id = `+oldest)
			oldInsert(t, pool, user)
		},
		"a chained entry was altered": func() {
			oldInsert(t, pool, user)
			exec(t, pool, `UPDATE audit_logs SET user_agent = 'x' WHERE seq = 1`)
		},
		"a chained entry was deleted": func() {
			oldInsert(t, pool, user)
			exec(t, pool, `DELETE FROM audit_logs WHERE seq = 2`)
		},
		"the chain record was altered": func() {
			oldInsert(t, pool, user)
			exec(t, pool, `UPDATE audit_chain SET pre_count = 2`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			tamper()
			defer restore()
			before := state(t, pool)
			for _, confirm := range []string{"", "1-0000000000000000"} {
				if _, code, err := audit.AcceptGap(context.Background(), pool, keyring, confirm); err == nil || code != "" || errors.Is(err, audit.ErrGapChanged) {
					t.Fatalf("confirm %q: %q %v", confirm, code, err)
				}
			}
			if state(t, pool) != before {
				t.Fatal("a refusal changed something")
			}
		})
	}

	// One deleted and one inserted leaves the count unchanged
	exec(t, pool, `DELETE FROM audit_logs WHERE id = `+oldest)
	oldInsert(t, pool, user)
	if entries, err := accept(pool); err == nil {
		t.Fatalf("replaced entry: %v %v", entries, err)
	}
	wantBreak(t, verify(t, pool, keyring, nil), 0, audit.BreakChanged)
}

func TestAppendsWhileAcceptingMakeOneChain(t *testing.T) {
	pool, repo, user := chained(t)
	for range 20 {
		oldInsert(t, pool, user)
	}

	const n = 30
	errs := make(chan error, n+1)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- appendEntry(repo, user)
		}()
		if i == n/3 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, err := accept(pool)
				errs <- err
			}()
		}
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	// 2 before, 30 appended, the gap entry and the 20 accepted
	wantOK(t, verify(t, pool, keyring, nil), 2+n+1+20)
}
