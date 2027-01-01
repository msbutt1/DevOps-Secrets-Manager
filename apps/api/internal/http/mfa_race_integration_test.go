package http_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/apitest"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/totp"
)

// whileLocked starts request while another transaction holds the user's row, waits until the
// request is stuck behind it, runs change in that transaction, commits and returns the answer.
func whileLocked(t *testing.T, api *apitest.Server, user uuid.UUID, request func() apitest.Response, change func(tx pgx.Tx)) apitest.Response {
	t.Helper()
	ctx := context.Background()
	tx, err := api.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE`, user); err != nil {
		t.Fatal(err)
	}
	answer := make(chan apitest.Response, 1)
	go func() { answer <- request() }()

	deadline := time.Now().Add(10 * time.Second)
	for waiting := false; !waiting; {
		select {
		case r := <-answer:
			t.Fatalf("answered without waiting for the lock: %d %s", r.Status, r.Body)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the request never waited for the lock")
		}
		if err := api.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	change(tx)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	return <-answer
}

func mustExec(t *testing.T, tx pgx.Tx, sql string, args ...any) {
	t.Helper()
	if _, err := tx.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func liveSessions(t *testing.T, api *apitest.Server, user uuid.UUID) (n int) {
	t.Helper()
	if err := api.Pool.QueryRow(context.Background(),
		`SELECT COUNT(*) FROM refresh_tokens WHERE user_id = $1 AND revoked_at IS NULL`, user).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestTwoFactorTurnedOnDuringALogin(t *testing.T) {
	api := apitest.New(t)
	user := api.CreateUser("Rae Racer")
	setupMFA(t, api, user)
	before := liveSessions(t, api, user.ID)

	resp := whileLocked(t, api, user.ID, func() apitest.Response {
		return api.Do("POST", "/auth/login", "", map[string]string{"email": user.Email, "password": apitest.TestPassword})
	}, func(tx pgx.Tx) {
		mustExec(t, tx, `UPDATE user_mfa SET enabled_at = NOW() WHERE user_id = $1`, user.ID)
	})
	if resp.Status != http.StatusUnauthorized || errorCode(t, resp) != "mfa_required" {
		t.Fatalf("got %d %s", resp.Status, resp.Body)
	}
	if n := liveSessions(t, api, user.ID); n != before {
		t.Fatalf("%d sessions, had %d", n, before)
	}
}

func TestPasswordChangedDuringALogin(t *testing.T) {
	api := apitest.New(t)
	user := api.CreateUser("Lou Login")
	newHash := func(tx pgx.Tx) {
		mustExec(t, tx, `UPDATE users SET password_hash = 'changed' WHERE id = $1`, user.ID)
	}
	resp := whileLocked(t, api, user.ID, func() apitest.Response {
		return api.Do("POST", "/auth/login", "", map[string]string{"email": user.Email, "password": apitest.TestPassword})
	}, newHash)
	if resp.Status != http.StatusUnauthorized || errorCode(t, resp) != "invalid_credentials" {
		t.Fatalf("login with the previous password: %d %s", resp.Status, resp.Body)
	}
}

func TestPasswordChangedDuringTwoFactorSetup(t *testing.T) {
	api := apitest.New(t)
	user := api.CreateUser("Sam Setup")
	resp := whileLocked(t, api, user.ID, func() apitest.Response {
		return api.Do("POST", "/auth/mfa/setup", user.Token, map[string]string{"password": apitest.TestPassword})
	}, func(tx pgx.Tx) {
		mustExec(t, tx, `UPDATE users SET password_hash = 'changed' WHERE id = $1`, user.ID)
	})
	if resp.Status < 400 || resp.Status >= 500 {
		t.Fatalf("setup with the previous password: %d %s", resp.Status, resp.Body)
	}
}

func TestSessionsEndedDuringARefresh(t *testing.T) {
	api := apitest.New(t)
	user := api.CreateUser("Remy Refresh")
	var login struct {
		RefreshToken string `json:"refresh_token"`
	}
	api.MustDo(http.StatusOK, "POST", "/auth/login", "", map[string]string{"email": user.Email, "password": apitest.TestPassword}).Decode(t, &login)

	resp := whileLocked(t, api, user.ID, func() apitest.Response {
		return api.Do("POST", "/auth/refresh", "", map[string]string{"refresh_token": login.RefreshToken})
	}, func(tx pgx.Tx) {
		mustExec(t, tx, `UPDATE refresh_tokens SET revoked_at = NOW() WHERE user_id = $1 AND revoked_at IS NULL`, user.ID)
	})
	if resp.Status != http.StatusUnauthorized {
		t.Fatalf("got %d %s", resp.Status, resp.Body)
	}
	if n := liveSessions(t, api, user.ID); n != 0 {
		t.Fatalf("%d sessions outlived being ended", n)
	}
}

func TestARefreshTokenIsReplacedOnce(t *testing.T) {
	api := apitest.New(t)
	user := api.CreateUser("Tab Tabs")
	var login struct {
		RefreshToken string `json:"refresh_token"`
	}
	api.MustDo(http.StatusOK, "POST", "/auth/login", "", map[string]string{"email": user.Email, "password": apitest.TestPassword}).Decode(t, &login)
	before := liveSessions(t, api, user.ID)

	answers := make(chan int, 8)
	for range cap(answers) {
		go func() {
			answers <- api.Do("POST", "/auth/refresh", "", map[string]string{"refresh_token": login.RefreshToken}).Status
		}()
	}
	won := 0
	for range cap(answers) {
		if <-answers == http.StatusOK {
			won++
		}
	}
	if n := liveSessions(t, api, user.ID); won != 1 || n != before {
		t.Fatalf("%d requests won; %d live tokens, had %d", won, n, before)
	}
}

// TestOldVersionCannotSkipTwoFactor does what a version from before two-factor login does after
// checking the password: it stores a refresh token.
func TestOldVersionCannotSkipTwoFactor(t *testing.T) {
	api := apitest.New(t)
	store := func(user uuid.UUID) error {
		_, err := api.Pool.Exec(context.Background(), `INSERT INTO refresh_tokens (id, user_id, token_hash, token_family, expires_at)
			VALUES (gen_random_uuid(), $1, gen_random_uuid()::text, gen_random_uuid(), NOW() + interval '1 day')`, user)
		return err
	}
	plain, enrolled := api.CreateUser("Una Factor"), enrol(t, api, "Duo Factor")
	if err := store(plain.ID); err != nil {
		t.Fatal(err)
	}
	if err := store(enrolled.ID); err == nil {
		t.Fatal("a session was stored for a two-factor account without its code being checked")
	}
	enrolled.mustLogin(t, http.StatusOK, "", enrolled.code(t))

	// Also while two-factor login is just being turned on
	late := api.CreateUser("Lee Late")
	setupMFA(t, api, late)
	before, refused := liveSessions(t, api, late.ID), make(chan error, 1)
	whileLocked(t, api, late.ID, func() apitest.Response {
		refused <- store(late.ID)
		return apitest.Response{}
	}, func(tx pgx.Tx) {
		mustExec(t, tx, `UPDATE user_mfa SET enabled_at = NOW() WHERE user_id = $1`, late.ID)
	})
	if err := <-refused; err == nil || liveSessions(t, api, late.ID) != before {
		t.Fatalf("a session was stored while two-factor login was being turned on: %v", err)
	}
}

func TestTwoFactorChangesNeedTheirAuditEntry(t *testing.T) {
	api := apitest.New(t)
	enrolled, pending := enrol(t, api, "Audrey Audited"), api.CreateUser("Penny Pending")
	secret := setupMFA(t, api, pending)
	code := enrolled.code(t)
	repair := breakAudit(t, api) // nothing can be appended now

	failedEnable := api.MustDo(http.StatusServiceUnavailable, "POST", "/auth/mfa/enable", pending.Token,
		map[string]string{"code": totp.Code(secret, totp.Step(time.Now()))})
	failedRecovery := api.MustDo(http.StatusServiceUnavailable, "POST", "/auth/mfa/recovery-codes", enrolled.Token,
		map[string]string{"password": apitest.TestPassword, "code": code})
	failedDisable := api.MustDo(http.StatusServiceUnavailable, "POST", "/auth/mfa/disable", enrolled.Token,
		map[string]string{"password": apitest.TestPassword, "code": code})
	for _, resp := range []apitest.Response{failedEnable, failedRecovery, failedDisable} {
		if got := errorCode(t, resp); got != "audit_unavailable" {
			t.Errorf("broken audit chain returned %q, want audit_unavailable", got)
		}
	}

	var on []uuid.UUID
	rows, err := api.Pool.Query(context.Background(), `SELECT user_id FROM user_mfa WHERE enabled_at IS NOT NULL`)
	if err == nil {
		on, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	}
	if err != nil || len(on) != 1 || on[0] != enrolled.ID {
		t.Fatalf("two-factor login is on for %v, %v", on, err)
	}
	// A recovery code is not used up, and starts no session, without its entry either
	before := liveSessions(t, api, enrolled.ID)
	enrolled.mustLogin(t, http.StatusServiceUnavailable, "audit_unavailable", enrolled.codes[0])
	var used int
	if err := api.Pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM mfa_recovery_codes WHERE used_at IS NOT NULL`).Scan(&used); err != nil || used != 0 {
		t.Fatalf("%d recovery codes used up, %v", used, err)
	}
	if n := liveSessions(t, api, enrolled.ID); n != before {
		t.Fatalf("%d sessions, had %d", n, before)
	}
	repair()
	enrolled.mustLogin(t, http.StatusOK, "", enrolled.code(t))
}

func TestRefreshTokenThatExpiresWhileWaiting(t *testing.T) {
	api := apitest.New(t)
	user := api.CreateUser("Exa Pired")
	var login struct {
		RefreshToken string `json:"refresh_token"`
	}
	api.MustDo(http.StatusOK, "POST", "/auth/login", "", map[string]string{"email": user.Email, "password": apitest.TestPassword}).Decode(t, &login)
	if _, err := api.Pool.Exec(context.Background(), `UPDATE refresh_tokens SET expires_at = NOW() + interval '1500 milliseconds' WHERE user_id = $1`, user.ID); err != nil {
		t.Fatal(err)
	}
	resp := whileLocked(t, api, user.ID, func() apitest.Response {
		return api.Do("POST", "/auth/refresh", "", map[string]string{"refresh_token": login.RefreshToken})
	}, func(pgx.Tx) { time.Sleep(1600 * time.Millisecond) })
	if resp.Status != http.StatusUnauthorized {
		t.Fatalf("got %d %s", resp.Status, resp.Body)
	}
}
