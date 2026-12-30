package audit_test

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/apitest"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/audit"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/crypto"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/keys"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/testutil"
)

var keyring = crypto.SingleKeyring(apitest.TestKEK)

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func newUser(t *testing.T, pool *pgxpool.Pool) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO users (email, password_hash, name) VALUES ($1, 'x', 'Auditor') RETURNING id`,
		uuid.NewString()+"@example.test").Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func appendEntry(repo audit.Repository, user uuid.UUID) error {
	return repo.Append(context.Background(), &audit.AuditEntry{
		ID: uuid.New(), Timestamp: time.Now(), UserID: user, Action: audit.ActionLoginSuccess, ResourceType: "user",
	})
}

func appendN(t *testing.T, repo audit.Repository, user uuid.UUID, n int) {
	t.Helper()
	for range n {
		if err := appendEntry(repo, user); err != nil {
			t.Fatal(err)
		}
	}
}

func verify(t *testing.T, pool *pgxpool.Pool, ring *crypto.Keyring, expect *audit.Head) *audit.Report {
	t.Helper()
	report, err := audit.Verify(context.Background(), pool, ring, expect)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func wantOK(t *testing.T, report *audit.Report, entries int64) {
	t.Helper()
	if len(report.Breaks) != 0 || report.Entries != entries {
		t.Fatalf("want %d verified entries, got %d with breaks %+v", entries, report.Entries, report.Breaks)
	}
}

func wantBreak(t *testing.T, report *audit.Report, seq int64, kind audit.BreakKind) {
	t.Helper()
	if len(report.Breaks) == 0 || report.Breaks[0].Seq != seq || report.Breaks[0].Kind != kind {
		t.Fatalf("want %s at %d, got %+v", kind, seq, report.Breaks)
	}
}

// snapshot copies the log and its chain, and returns a function that puts them back.
func snapshot(t *testing.T, pool *pgxpool.Pool) func() {
	t.Helper()
	exec(t, pool, `CREATE TABLE logs_copy AS TABLE audit_logs`)
	exec(t, pool, `CREATE TABLE chain_copy AS TABLE audit_chain`)
	return func() {
		exec(t, pool, `DELETE FROM audit_logs; DELETE FROM audit_chain`)
		exec(t, pool, `INSERT INTO audit_logs SELECT * FROM logs_copy`)
		exec(t, pool, `INSERT INTO audit_chain SELECT * FROM chain_copy`)
	}
}

func TestEveryColumnIsHashed(t *testing.T) {
	pool := testutil.NewDatabase(t)
	rows, err := pool.Query(context.Background(),
		`SELECT column_name::text FROM information_schema.columns WHERE table_name = 'audit_logs' AND table_schema = 'public'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var columns []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		columns = append(columns, name)
	}
	want := append(slices.Clone(audit.HashedColumns), "hash")
	slices.Sort(columns)
	slices.Sort(want)
	if !slices.Equal(columns, want) {
		t.Fatalf("audit_logs has columns %v but the chain covers %v", columns, want)
	}
}

func TestTamperingIsDetected(t *testing.T) {
	api := apitest.New(t)
	pool := api.Pool
	user := api.CreateUser("Chain Keeper")
	other := api.CreateUser("Somebody Else")

	var vault, env, token struct {
		ID string `json:"id"`
	}
	api.MustDo(http.StatusCreated, "POST", "/vaults", user.Token, map[string]any{"name": "payments"}).Decode(t, &vault)
	api.MustDo(http.StatusCreated, "POST", "/vaults/"+vault.ID+"/envs", user.Token, map[string]any{"name": "production"}).Decode(t, &env)
	api.MustDo(http.StatusCreated, "POST", "/envs/"+env.ID+"/tokens", user.Token, map[string]any{"name": "ci"}).Decode(t, &token)

	// An entry with every column set, values Postgres rewrites included
	repo := audit.NewPostgresRepository(pool, keyring)
	ip, agent, name := "2001:DB8:0000::0001", "curl/8 é", "API_KEY"
	vaultID, envID, tokenID, resource := uuid.MustParse(vault.ID), uuid.MustParse(env.ID), uuid.MustParse(token.ID), uuid.New()
	full := &audit.AuditEntry{
		ID: uuid.New(), Timestamp: time.Date(2026, 3, 4, 5, 6, 7, 123456789, time.FixedZone("x", 3600)),
		UserID: user.ID, ServiceTokenID: &tokenID, VaultID: &vaultID, EnvironmentID: &envID,
		Action: audit.ActionSecretRevealed, ResourceType: "secret", ResourceID: &resource, TargetName: &name,
		IPAddress: &ip, UserAgent: &agent,
		Metadata: map[string]interface{}{"zz": 1.50, "a": []any{nil, true}, "longer key": "<&>"},
	}
	if err := repo.Append(context.Background(), full); err != nil {
		t.Fatal(err)
	}
	var seq int64
	if err := pool.QueryRow(context.Background(), `SELECT seq FROM audit_logs WHERE id = $1`, full.ID).Scan(&seq); err != nil {
		t.Fatal(err)
	}
	appendN(t, repo, user.ID, 3)
	last := seq + 3

	defer audit.SetVerifyBatchSize(2)()
	clean := verify(t, pool, keyring, nil)
	wantOK(t, clean, last)
	noted := clean.Head
	wantOK(t, verify(t, pool, keyring, &noted), last)
	restore := snapshot(t, pool)

	edit := func(set string) string {
		return `UPDATE audit_logs SET ` + set + ` WHERE id = '` + full.ID.String() + `'`
	}
	cases := []struct {
		name string
		sql  []string
		seq  int64
		kind audit.BreakKind
	}{
		{"id", []string{edit(`id = gen_random_uuid()`)}, seq, audit.BreakChanged},
		{"timestamp", []string{edit(`timestamp = timestamp + interval '1 microsecond'`)}, seq, audit.BreakChanged},
		{"user_id", []string{edit(`user_id = '` + other.ID.String() + `'`)}, seq, audit.BreakChanged},
		{"organization_id", []string{edit(`organization_id = '` + other.OrgID.String() + `'`)}, seq, audit.BreakChanged},
		{"vault_id", []string{edit(`vault_id = NULL`)}, seq, audit.BreakChanged},
		{"environment_id", []string{edit(`environment_id = NULL`)}, seq, audit.BreakChanged},
		{"action", []string{edit(`action = 'secret.created'`)}, seq, audit.BreakChanged},
		{"resource_type", []string{edit(`resource_type = 'vault'`)}, seq, audit.BreakChanged},
		{"resource_id", []string{edit(`resource_id = gen_random_uuid()`)}, seq, audit.BreakChanged},
		{"target_name", []string{edit(`target_name = ''`)}, seq, audit.BreakChanged},
		{"ip_address", []string{edit(`ip_address = set_masklen(ip_address, 64)`)}, seq, audit.BreakChanged},
		{"user_agent", []string{edit(`user_agent = NULL`)}, seq, audit.BreakChanged},
		{"metadata", []string{edit(`metadata = metadata || '{"zz": 2}'`)}, seq, audit.BreakChanged},
		{"service_token_id", []string{edit(`service_token_id = NULL`)}, seq, audit.BreakChanged},
		{"prev_hash", []string{edit(`prev_hash = sha256('x')`)}, seq, audit.BreakChanged},
		{"hash", []string{edit(`hash = sha256('x')`)}, seq, audit.BreakChanged},
		{"seq", []string{edit(`seq = 1000`)}, seq, audit.BreakMissing},
		{"seq removed", []string{edit(`seq = NULL`)}, 0, audit.BreakInserted},
		{"delete a middle entry", []string{`DELETE FROM audit_logs WHERE seq = 2`}, 2, audit.BreakMissing},
		{"delete the newest entries", []string{`DELETE FROM audit_logs WHERE seq > ` + strconv.FormatInt(last-2, 10)}, last - 1, audit.BreakTruncated},
		{"delete everything", []string{`DELETE FROM audit_logs`}, 1, audit.BreakTruncated},
		{"reorder", []string{
			`UPDATE audit_logs SET seq = -1 WHERE seq = 2`,
			`UPDATE audit_logs SET seq = 2 WHERE seq = 3`,
			`UPDATE audit_logs SET seq = 3 WHERE seq = -1`,
		}, 2, audit.BreakChanged},
		{"insert among the others", []string{
			`UPDATE audit_logs SET seq = seq + 1000 WHERE seq >= 3`,
			`UPDATE audit_logs SET seq = seq - 999 WHERE seq >= 1000`,
			`CREATE TEMP TABLE forged AS SELECT * FROM audit_logs WHERE seq = 2`,
			`UPDATE forged SET id = gen_random_uuid(), seq = 3`,
			`INSERT INTO audit_logs SELECT * FROM forged`,
			`DROP TABLE forged`,
		}, 3, audit.BreakChanged},
		{"head record", []string{`UPDATE audit_chain SET head_mac = sha256('x')`}, last, audit.BreakChanged},
		{"chain start", []string{`UPDATE audit_chain SET pre_count = 5`}, 0, audit.BreakChanged},
		{"chain record removed", []string{`DELETE FROM audit_chain`}, 0, audit.BreakMissing},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Sent as one batch, so temporary tables are seen by the statements after them
			exec(t, pool, strings.Join(c.sql, "; "))
			defer restore()
			wantBreak(t, verify(t, pool, keyring, nil), c.seq, c.kind)
		})
	}
	wantOK(t, verify(t, pool, keyring, &noted), last)

	for name, number := range map[string]any{"insert at the end": last + 1, "insert without a number": nil} {
		t.Run(name, func(t *testing.T) {
			exec(t, pool, `CREATE TABLE forged AS SELECT * FROM audit_logs WHERE seq = 2`)
			exec(t, pool, `UPDATE forged SET id = gen_random_uuid(), seq = $1, hash = CASE WHEN $1::bigint IS NULL THEN NULL ELSE sha256('x') END,
				prev_hash = CASE WHEN $1::bigint IS NULL THEN NULL ELSE prev_hash END`, number)
			exec(t, pool, `INSERT INTO audit_logs SELECT * FROM forged`)
			exec(t, pool, `DROP TABLE forged`)
			defer restore()
			want := int64(0)
			if number != nil {
				want = last + 1
			}
			wantBreak(t, verify(t, pool, keyring, nil), want, audit.BreakInserted)
		})
	}

	// Verification needs the master key: another one cannot even read the chain
	wrong, _ := crypto.GenerateDEK()
	if _, err := audit.Verify(context.Background(), pool, crypto.SingleKeyring(wrong), nil); err == nil {
		t.Fatal("verified with the wrong master key")
	}

	// An altered head is not extended, which would sign over what was done
	for _, set := range []string{`head_seq = head_seq - 1`, `head_hash = sha256('x')`, `head_mac = sha256('x')`} {
		exec(t, pool, `UPDATE audit_chain SET `+set)
		if err := appendEntry(repo, user.ID); err == nil {
			t.Fatalf("appended on top of an altered head: %s", set)
		}
		restore()
	}

	// Without the chain record the existing entries are not sealed afresh
	exec(t, pool, `DELETE FROM audit_chain`)
	if err := appendEntry(repo, user.ID); err == nil {
		t.Fatal("started a second chain over chained entries")
	}
	if err := audit.EnsureChain(context.Background(), pool, keyring); err == nil {
		t.Fatal("starting the server sealed chained entries afresh")
	}
	restore()

	// A head record saved earlier, put back with the newer entries removed, is only caught by a
	// head noted outside the database
	exec(t, pool, `CREATE TABLE old_head AS TABLE audit_chain`)
	appendN(t, repo, user.ID, 2)
	later := verify(t, pool, keyring, nil).Head
	exec(t, pool, `DELETE FROM audit_logs WHERE seq > $1`, last)
	exec(t, pool, `DELETE FROM audit_chain; INSERT INTO audit_chain SELECT * FROM old_head`)
	wantOK(t, verify(t, pool, keyring, nil), last)
	wantBreak(t, verify(t, pool, keyring, &later), last+1, audit.BreakTruncated)

	// The same goes for wiping the chain and letting the API seal the log again
	exec(t, pool, `DELETE FROM audit_logs WHERE seq = 2; UPDATE audit_logs SET seq = NULL, prev_hash = NULL, hash = NULL; DELETE FROM audit_chain`)
	if err := audit.EnsureChain(context.Background(), pool, keyring); err != nil {
		t.Fatal(err)
	}
	wantOK(t, verify(t, pool, keyring, nil), 0)
	wantBreak(t, verify(t, pool, keyring, &noted), 1, audit.BreakTruncated)
}

func TestEntriesFromBeforeTheChain(t *testing.T) {
	pool := testutil.NewDatabase(t)
	user := newUser(t, pool)
	insert := `INSERT INTO audit_logs (user_id, action, resource_type, ip_address, metadata)
		VALUES ($1, 'login.success', 'user', '10.1.2.3', '{"b": 1, "a": 2}')`
	for range 5 {
		exec(t, pool, insert, user)
	}
	defer audit.SetVerifyBatchSize(2)()

	if err := audit.EnsureChain(context.Background(), pool, keyring); err != nil {
		t.Fatal(err)
	}
	appendN(t, audit.NewPostgresRepository(pool, keyring), user, 2)
	report := verify(t, pool, keyring, nil)
	wantOK(t, report, 2)
	if report.Sealed != 5 {
		t.Fatalf("sealed %d entries, want 5", report.Sealed)
	}
	restore := snapshot(t, pool)

	one := `(SELECT id FROM audit_logs WHERE seq IS NULL ORDER BY id LIMIT 1)`
	for name, c := range map[string]struct {
		sql  string
		kind audit.BreakKind
	}{
		"edit":   {`UPDATE audit_logs SET action = 'login.failure' WHERE id = ` + one, audit.BreakChanged},
		"delete": {`DELETE FROM audit_logs WHERE id = ` + one, audit.BreakMissing},
		"add":    {`INSERT INTO audit_logs (user_id, action, resource_type) SELECT user_id, action, resource_type FROM audit_logs WHERE id = ` + one, audit.BreakInserted},
	} {
		t.Run(name, func(t *testing.T) {
			exec(t, pool, c.sql)
			defer restore()
			wantBreak(t, verify(t, pool, keyring, nil), 0, c.kind)
		})
	}

	// A break before the chain does not hide one inside it
	exec(t, pool, insert, user)
	exec(t, pool, `DELETE FROM audit_logs WHERE seq = 1`)
	report = verify(t, pool, keyring, nil)
	if len(report.Breaks) != 2 || report.Breaks[1].Seq != 1 || report.Breaks[1].Kind != audit.BreakMissing {
		t.Fatalf("breaks: %+v", report.Breaks)
	}
}

func TestParallelAppendsMakeOneChain(t *testing.T) {
	pool := testutil.NewDatabase(t)
	user := newUser(t, pool)
	repo := audit.NewPostgresRepository(pool, keyring)

	// No chain exists yet, so the writers also race to create it
	const n = 50
	errs := make(chan error, n)
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- appendEntry(repo, user)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	wantOK(t, verify(t, pool, keyring, nil), n)
}

func TestBusyVaultDoesNotStopOtherEntries(t *testing.T) {
	ctx := context.Background()
	api := apitest.New(t)
	user := api.CreateUser("Rotator")
	var vault struct {
		ID uuid.UUID `json:"id"`
	}
	api.MustDo(http.StatusCreated, "POST", "/vaults", user.Token, map[string]any{"name": "busy"}).Decode(t, &vault)
	repo := audit.NewPostgresRepository(api.Pool, keyring)

	// What a data key rotation holds while it works
	tx, err := api.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT 1 FROM vaults WHERE id = $1 FOR UPDATE`, vault.ID); err != nil {
		t.Fatal(err)
	}

	blocked := make(chan error, 1)
	go func() {
		blocked <- repo.Append(ctx, &audit.AuditEntry{
			ID: uuid.New(), Timestamp: time.Now(), UserID: user.ID, VaultID: &vault.ID, Action: audit.ActionVaultUpdated, ResourceType: "vault",
		})
	}()
	select {
	case err := <-blocked:
		t.Fatalf("append for a locked vault did not wait: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := appendEntry(repo, user.ID); err != nil {
		t.Fatalf("another entry was held up: %v", err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-blocked; err != nil {
		t.Fatal(err)
	}
}

func TestChainSurvivesMasterKeyRotation(t *testing.T) {
	ctx := context.Background()
	pool := testutil.NewDatabase(t)
	user := newUser(t, pool)
	appendN(t, audit.NewPostgresRepository(pool, keyring), user, 3)
	noted := verify(t, pool, keyring, nil).Head

	newKEK, _ := crypto.GenerateDEK()
	during, err := crypto.NewKeyring(2, newKEK, map[int][]byte{1: apitest.TestKEK})
	if err != nil {
		t.Fatal(err)
	}
	onlyNew, err := crypto.NewKeyring(2, newKEK, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := keys.CheckKeyring(ctx, pool, onlyNew); !errors.Is(err, crypto.ErrUnknownKEKVersion) {
		t.Fatalf("CheckKeyring before rotation: %v", err)
	}
	appendN(t, audit.NewPostgresRepository(pool, during), user, 1)
	if result, err := keys.RotateKEK(ctx, pool, during); err != nil || !result.AuditKey {
		t.Fatalf("RotateKEK: %+v %v", result, err)
	}
	if result, err := keys.RotateKEK(ctx, pool, during); err != nil || result.AuditKey {
		t.Fatalf("second RotateKEK: %+v %v", result, err)
	}
	if err := keys.CheckKeyring(ctx, pool, onlyNew); err != nil {
		t.Fatalf("CheckKeyring after rotation: %v", err)
	}
	if version, ok, err := audit.KeyVersion(ctx, pool); err != nil || !ok || version != 2 {
		t.Fatalf("KeyVersion: %d %v %v", version, ok, err)
	}
	appendN(t, audit.NewPostgresRepository(pool, onlyNew), user, 1)
	wantOK(t, verify(t, pool, onlyNew, &noted), 5)
}

func TestParseHead(t *testing.T) {
	head := audit.Head{Seq: 42, Hash: make([]byte, 32)}
	got, err := audit.ParseHead(head.String())
	if err != nil || got.String() != head.String() {
		t.Fatalf("round trip: %v %v", got, err)
	}
	for _, bad := range []string{"", "42", "x:" + strings.Repeat("0", 64), "-1:" + strings.Repeat("0", 64), "1:abcd"} {
		if _, err := audit.ParseHead(bad); err == nil {
			t.Errorf("ParseHead(%q) accepted", bad)
		}
	}
}

// TestEntriesFromAnotherCopyAreDetected covers entries that are genuine, but were written by a
// restored copy of the same database: each one matches its own hash.
func TestEntriesFromAnotherCopyAreDetected(t *testing.T) {
	pool := testutil.NewDatabase(t)
	repo := audit.NewPostgresRepository(pool, keyring)
	user := newUser(t, pool)
	appendN(t, repo, user, 1)
	restore := snapshot(t, pool)
	appendN(t, repo, user, 2)
	exec(t, pool, `CREATE TABLE other_copy AS TABLE audit_logs`)
	noted := verify(t, pool, keyring, nil).Head
	restore()
	appendN(t, repo, user, 2)
	wantOK(t, verify(t, pool, keyring, nil), 3)
	// Consistent in itself, but not the history whose head was noted
	wantBreak(t, verify(t, pool, keyring, &noted), 3, audit.BreakChanged)

	swap := func(seq int64) {
		exec(t, pool, `DELETE FROM audit_logs WHERE seq = $1`, seq)
		exec(t, pool, `INSERT INTO audit_logs SELECT * FROM other_copy WHERE seq = $1`, seq)
	}
	swap(2)
	wantBreak(t, verify(t, pool, keyring, nil), 3, audit.BreakChanged)
	swap(3) // now the whole history is the other copy's, and only the head record disagrees
	wantBreak(t, verify(t, pool, keyring, nil), 3, audit.BreakChanged)
}
