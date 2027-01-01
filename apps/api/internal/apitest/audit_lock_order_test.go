package apitest_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/apitest"
)

func lockAtomicRow(t *testing.T, s *apitest.Server, sql string, args ...any) pgx.Tx {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = tx.Rollback(ctx)
	})
	if _, err := tx.Exec(ctx, sql, args...); err != nil {
		t.Fatal(err)
	}
	return tx
}

func asyncAtomicRequest(t *testing.T, s *apitest.Server, req requestCase) <-chan apitest.Response {
	t.Helper()
	result := make(chan apitest.Response, 1)
	go func() { result <- req.send(s) }()
	return result
}

func awaitAtomicResponse(t *testing.T, result <-chan apitest.Response, timeout time.Duration) apitest.Response {
	t.Helper()
	select {
	case r := <-result:
		return r
	case <-time.After(timeout):
		t.Fatal("HTTP request failed to finish within the contention deadline")
		return apitest.Response{}
	}
}

func waitAtomicLocks(t *testing.T, s *apitest.Server, count int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	// Observe waits from outside the application pool so saturation cannot
	// starve the observer too.
	conn, err := pgx.ConnectConfig(ctx, s.Pool.Config().ConnConfig.Copy())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	for {
		var locks int
		err := conn.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
			WHERE datname=current_database() AND wait_event_type='Lock' AND pid<>pg_backend_pid()`).Scan(&locks)
		if err != nil {
			t.Fatalf("waiting for %d blocked PostgreSQL requests: %v", count, err)
		}
		if locks >= count {
			return
		}
		select {
		case <-time.After(10 * time.Millisecond):
		case <-ctx.Done():
			t.Fatalf("only %d requests reached a PostgreSQL lock, want %d", locks, count)
		}
	}
}

func TestAuditLockOrderLockedVaultLeavesChainAndOtherVaultFree(t *testing.T) {
	s := apitest.New(t)
	owner := s.CreateUser("Lock Order Owner")
	held := makeAtomicVault(t, s, owner, "held-vault", "held-value")
	free := makeAtomicVault(t, s, owner, "free-vault", "free-value")
	token := createAtomicToken(t, s, owner.Token, held.env, "held-token")
	before := atomicSnapshot(t, s, secretAtomicTables...)
	seq := auditPosition(t, s)
	tx := lockAtomicRow(t, s, "SELECT 1 FROM vaults WHERE id=$1 FOR UPDATE", held.vault)
	e, p := "/envs/"+held.env, "/secrets/"+held.secret
	requests := []requestCase{
		apiRequest("POST", p+"/reveal", owner.Token, nil),
		apiRequest("PUT", p, owner.Token, map[string]string{"value": "blocked-value"}),
		apiRequest("POST", e+"/import", owner.Token, map[string]any{"secrets": []map[string]string{{"key": "BLOCKED_KEY", "value": "blocked-import"}}}),
		apiRequest("POST", e+"/export", owner.Token, nil),
		apiRequest("GET", "/token/secrets", token.Token, nil),
		apiRequest("POST", e+"/tokens", owner.Token, map[string]string{"name": "blocked-token"}),
	}
	results := make([]<-chan apitest.Response, 0, len(requests))
	start := time.Now()
	for _, req := range requests {
		results = append(results, asyncAtomicRequest(t, s, req))
	}
	waitAtomicLocks(t, s, len(requests))
	chain := lockAtomicRow(t, s, "SELECT 1 FROM audit_chain FOR UPDATE NOWAIT")
	if err := chain.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	other := asyncAtomicRequest(t, s, apiRequest("POST", "/secrets/"+free.secret+"/reveal", owner.Token, nil))
	requireValue(t, awaitAtomicResponse(t, other, 2*time.Second), "free-value")
	for i, result := range results {
		t.Run(requests[i].method+" "+requests[i].path, func(t *testing.T) {
			r := awaitAtomicResponse(t, result, 6*time.Second)
			requireError(t, r, 503, "vault_busy")
			if r.Header.Get("Retry-After") != "1" || len(r.Header.Values("Set-Cookie")) != 0 {
				t.Error("vault_busy response has incorrect retry or cookie headers")
			}
			rejectValueInBody(t, r, "held-value", "blocked-value", token.Token)
		})
	}
	if elapsed := time.Since(start); elapsed < 3500*time.Millisecond || elapsed > 8*time.Second {
		t.Errorf("vault contention finished in %s; expected the 4 s lock timeout", elapsed)
	}
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	after := atomicSnapshot(t, s, secretAtomicTables...)
	for _, table := range secretAtomicTables {
		if after[table] != before[table] {
			t.Errorf("vault timeout modified %s", table)
		}
	}
	requireEvents(t, eventsSince(t, s, seq), "secret.revealed")
	verifyAtomicChain(t, s)
}

func TestAuditLockOrderRotationWaitsOnDomainBeforeChain(t *testing.T) {
	s := apitest.New(t)
	owner := s.CreateUser("Slow Rotation Owner")
	rotating := makeAtomicVault(t, s, owner, "slow-rotation", "rotate-this-value")
	free := makeAtomicVault(t, s, owner, "available-during-rotation", "available-value")
	gate := lockAtomicRow(t, s, "SELECT 1 FROM secrets WHERE id=$1 FOR NO KEY UPDATE", rotating.secret)
	seq := auditPosition(t, s)
	rotation := asyncAtomicRequest(t, s, apiRequest("POST", "/vaults/"+rotating.vault+"/rotate-key", owner.Token, nil))
	waitAtomicLocks(t, s, 1)
	chain := lockAtomicRow(t, s, "SELECT 1 FROM audit_chain FOR UPDATE NOWAIT")
	if err := chain.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	other := asyncAtomicRequest(t, s, apiRequest("POST", "/secrets/"+free.secret+"/reveal", owner.Token, nil))
	requireValue(t, awaitAtomicResponse(t, other, 2*time.Second), "available-value")
	if err := gate.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, awaitAtomicResponse(t, rotation, 5*time.Second), 200)
	requireEvents(t, eventsSince(t, s, seq), "secret.revealed", "vault.key_rotated")
	requireValue(t, s.Do("POST", "/secrets/"+rotating.secret+"/reveal", owner.Token, nil), "rotate-this-value")
	verifyAtomicChain(t, s)
}

func TestAuditLockOrderRotationCopiesAndMembership(t *testing.T) {
	var logs independentLog
	s := apitest.NewWithOptions(t, apitest.Options{LogOutput: &logs})
	owner := s.CreateUser("Concurrent Rotation Owner")
	member := s.CreateUser("Concurrent Rotation Member")
	s.AddToOrg(member, owner.OrgID, "viewer")
	left := makeAtomicVault(t, s, owner, "rotation-vault", "shared-value")
	right := independentCreateNamed(t, s, "/vaults/"+left.vault+"/envs", owner.Token, "rotation-other-env")
	createAtomicSecret(t, s, owner.Token, left.env, "LEFT_KEY", "left-value")
	createAtomicSecret(t, s, owner.Token, right, "RIGHT_KEY", "right-value")
	start := auditPosition(t, s)
	requests := []requestCase{
		apiRequest("POST", "/vaults/"+left.vault+"/rotate-key", owner.Token, nil),
		apiRequest("POST", "/envs/"+left.env+"/copy-from", owner.Token, map[string]any{"source_environment_id": right, "keys": []string{"RIGHT_KEY"}}),
		apiRequest("POST", "/envs/"+right+"/copy-from", owner.Token, map[string]any{"source_environment_id": left.env, "keys": []string{"LEFT_KEY"}}),
		apiRequest("POST", "/vaults/"+left.vault+"/members", owner.Token, map[string]string{"email": member.Email, "role": "viewer"}),
	}
	results := make([]<-chan apitest.Response, 0, len(requests))
	// Queue rotation first behind a vault lock, then arrange for both copy
	// directions and the member change to overlap the pending rotation.
	gate := lockAtomicRow(t, s, "SELECT 1 FROM vaults WHERE id=$1 FOR UPDATE", left.vault)
	for i, req := range requests {
		results = append(results, asyncAtomicRequest(t, s, req))
		waitAtomicLocks(t, s, i+1)
	}
	if err := gate.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	for i, result := range results {
		requireStatus(t, awaitAtomicResponse(t, result, 8*time.Second), []int{200, 200, 200, 201}[i])
	}
	if strings.Contains(logs.String(), "40P01") || strings.Contains(logs.String(), "deadlock detected") {
		t.Error("concurrent audit writers produced a PostgreSQL deadlock")
	}
	counts := map[string]int{}
	for _, event := range eventsSince(t, s, start) {
		counts[event.Action]++
	}
	for action, want := range map[string]int{"vault.key_rotated": 1, "secret.created": 2, "env.exported": 2, "env.imported": 2, "member.added": 1} {
		if counts[action] != want {
			t.Errorf("%s count = %d, want %d", action, counts[action], want)
		}
	}
	for _, env := range []string{left.env, right} {
		values := exportedValues(t, s.Do("POST", "/envs/"+env+"/export", owner.Token, nil))
		if values["LEFT_KEY"] != "left-value" || values["RIGHT_KEY"] != "right-value" {
			t.Errorf("concurrent copies lost a value in environment %s", env)
		}
	}
	s.MustDo(200, "GET", "/vaults/"+left.vault, member.Token, nil)
	verifyAtomicChain(t, s)
}

func TestAuditLockOrderChainWaitAndPoolRecovery(t *testing.T) {
	s := apitest.New(t)
	first := s.CreateUser("Chain Wait First")
	second := s.CreateUser("Chain Wait Second")
	held := lockAtomicRow(t, s, "SELECT 1 FROM audit_chain FOR UPDATE")
	login := apiRequest("POST", "/auth/login", "", map[string]string{"email": first.Email, "password": apitest.TestPassword})
	waiting := asyncAtomicRequest(t, s, login)
	waitAtomicLocks(t, s, 1)
	other := lockAtomicRow(t, s, "SELECT 1 FROM users WHERE id=$1 FOR NO KEY UPDATE NOWAIT", second.ID)
	if err := other.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, s.Do("GET", "/auth/me", second.Token, nil), 200)
	const concurrent = 30
	results := make([]<-chan apitest.Response, 0, concurrent)
	for i := 0; i < concurrent; i++ {
		results = append(results, asyncAtomicRequest(t, s, login))
	}
	waitAtomicLocks(t, s, int(s.Pool.Config().MaxConns)-1)
	if err := held.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, awaitAtomicResponse(t, waiting, 8*time.Second), 200)
	read := asyncAtomicRequest(t, s, apiRequest("GET", "/auth/me", second.Token, nil))
	requireStatus(t, awaitAtomicResponse(t, read, 8*time.Second), 200)
	for _, result := range results {
		requireStatus(t, awaitAtomicResponse(t, result, 8*time.Second), 200)
	}
	verifyAtomicChain(t, s)
}
