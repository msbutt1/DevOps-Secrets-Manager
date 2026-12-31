package http_test

import (
	"context"
	"encoding/base32"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/apitest"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/audit"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/auth"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/crypto"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/logging"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/totp"
)

// mfaUser is an account with two-factor login on.
type mfaUser struct {
	apitest.User
	api    *apitest.Server
	secret []byte
	codes  []string
}

type errorBody struct {
	Error string `json:"error"`
}

func errorCode(t *testing.T, r apitest.Response) string {
	t.Helper()
	var body errorBody
	r.Decode(t, &body)
	return body.Error
}

type recoveryCodesBody struct {
	RecoveryCodes []string `json:"recovery_codes"`
}

func setupMFA(t *testing.T, api *apitest.Server, user apitest.User) []byte {
	t.Helper()
	var setup struct {
		Secret string `json:"secret"`
		URI    string `json:"otpauth_uri"`
	}
	api.MustDo(http.StatusOK, "POST", "/auth/mfa/setup", user.Token, map[string]string{"password": apitest.TestPassword}).Decode(t, &setup)
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(setup.Secret)
	if err != nil || len(secret) != 20 {
		t.Fatalf("secret %q: %v", setup.Secret, err)
	}
	if !strings.HasPrefix(setup.URI, "otpauth://totp/") || !strings.Contains(setup.URI, "secret="+setup.Secret) {
		t.Fatalf("unexpected URI %q", setup.URI)
	}
	return secret
}

func enrol(t *testing.T, api *apitest.Server, name string) *mfaUser {
	t.Helper()
	user := api.CreateUser(name)
	secret := setupMFA(t, api, user)
	var body recoveryCodesBody
	api.MustDo(http.StatusOK, "POST", "/auth/mfa/enable", user.Token,
		map[string]string{"code": totp.Code(secret, totp.Step(time.Now()))}).Decode(t, &body)
	return &mfaUser{User: user, api: api, secret: secret, codes: body.RecoveryCodes}
}

// code returns a current authenticator code that has not been used yet, by forgetting the last
// accepted step first instead of waiting up to 30 seconds for the next one.
func (u *mfaUser) code(t *testing.T) string {
	t.Helper()
	u.exec(t, `UPDATE user_mfa SET last_used_step = 0 WHERE user_id = $1`, u.ID)
	return totp.Code(u.secret, totp.Step(time.Now()))
}

// wrongCode is six digits that no step near now produces.
func (u *mfaUser) wrongCode() string {
	for _, candidate := range []string{"000000", "111111", "222222", "333333", "444444"} {
		valid := false
		for offset := int64(-3); offset <= 3; offset++ {
			valid = valid || totp.Code(u.secret, totp.Step(time.Now())+offset) == candidate
		}
		if !valid {
			return candidate
		}
	}
	panic("no wrong code")
}

func (u *mfaUser) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := u.api.Pool.Exec(context.Background(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func (u *mfaUser) failures(t *testing.T) (attempts int, locked bool) {
	t.Helper()
	if err := u.api.Pool.QueryRow(context.Background(),
		`SELECT failed_login_attempts, COALESCE(login_locked_until > now(), false) FROM users WHERE id = $1`, u.ID).Scan(&attempts, &locked); err != nil {
		t.Fatal(err)
	}
	return attempts, locked
}

func (u *mfaUser) unlock(t *testing.T) {
	u.exec(t, `UPDATE users SET failed_login_attempts = 0, login_locked_until = NULL WHERE id = $1`, u.ID)
}

func (u *mfaUser) login(code string) apitest.Response {
	body := map[string]string{"email": u.Email, "password": apitest.TestPassword}
	if code != "" {
		body["code"] = code
	}
	return u.api.Do("POST", "/auth/login", "", body)
}

func (u *mfaUser) mustLogin(t *testing.T, want int, errCode, code string) {
	t.Helper()
	resp := u.login(code)
	if resp.Status != want {
		t.Fatalf("login with %q: status %d %s, want %d %s", code, resp.Status, resp.Body, want, errCode)
	}
	if errCode != "" {
		if got := errorCode(t, resp); got != errCode {
			t.Fatalf("login with %q: error %q, want %q", code, got, errCode)
		}
		if strings.Contains(string(resp.Body), "access_token") {
			t.Fatal("refused login returned tokens")
		}
	}
}

func auditCount(t *testing.T, api *apitest.Server, token, action string) int {
	t.Helper()
	var page auditPage
	api.MustDo(http.StatusOK, "GET", "/audit?action="+action, token, nil).Decode(t, &page)
	return page.Total
}

func TestTwoFactorEnrolment(t *testing.T) {
	api := apitest.New(t)
	user := api.CreateUser("Tina Factor")

	var me struct {
		MFAEnabled *bool `json:"mfa_enabled"`
	}
	api.MustDo(http.StatusOK, "GET", "/auth/me", user.Token, nil).Decode(t, &me)
	if me.MFAEnabled == nil || *me.MFAEnabled {
		t.Fatalf("mfa_enabled before setup: %v", me.MFAEnabled)
	}

	resp := api.MustDo(http.StatusBadRequest, "POST", "/auth/mfa/setup", user.Token, map[string]string{"password": "wrong"})
	if got := errorCode(t, resp); got != "invalid_current_password" {
		t.Fatalf("setup with a wrong password: %q", got)
	}
	resp = api.MustDo(http.StatusConflict, "POST", "/auth/mfa/enable", user.Token, map[string]string{"code": "000000"})
	if got := errorCode(t, resp); got != "mfa_not_pending" {
		t.Fatalf("enable without setup: %q", got)
	}

	// A second sign-in, which turning two-factor on must end
	var other struct {
		RefreshToken string `json:"refresh_token"`
	}
	api.MustDo(http.StatusOK, "POST", "/auth/login", "", map[string]string{"email": user.Email, "password": apitest.TestPassword}).Decode(t, &other)
	var current struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	api.MustDo(http.StatusOK, "POST", "/auth/login", "", map[string]string{"email": user.Email, "password": apitest.TestPassword}).Decode(t, &current)
	user.Token = current.AccessToken // guard:allow (scanner false positive: no value here)

	setupMFA(t, api, user)
	secret := setupMFA(t, api, user) // replaces the unconfirmed one

	// Pending does not affect login, and the secret is not stored in the clear
	api.MustDo(http.StatusOK, "POST", "/auth/login", "", map[string]string{"email": user.Email, "password": apitest.TestPassword})
	var stored []byte
	if err := api.Pool.QueryRow(context.Background(), `SELECT encrypted_secret FROM user_mfa WHERE user_id = $1`, user.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(stored), string(secret)) {
		t.Fatal("secret stored unencrypted")
	}

	u := &mfaUser{User: user, api: api, secret: secret}
	resp = api.MustDo(http.StatusBadRequest, "POST", "/auth/mfa/enable", user.Token, map[string]string{"code": u.wrongCode()})
	if got := errorCode(t, resp); got != "invalid_mfa_code" {
		t.Fatalf("enable with a wrong code: %q", got)
	}
	code := totp.Code(secret, totp.Step(time.Now()))
	var body recoveryCodesBody
	api.MustDo(http.StatusOK, "POST", "/auth/mfa/enable", user.Token, map[string]string{"code": code}).Decode(t, &body)

	format := regexp.MustCompile(`^[A-Z2-7]{4}(-[A-Z2-7]{4}){3}$`)
	seen := map[string]bool{}
	for _, c := range body.RecoveryCodes {
		if !format.MatchString(c) || seen[c] {
			t.Fatalf("bad or repeated recovery code")
		}
		seen[c] = true
		var plain int
		if err := api.Pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM mfa_recovery_codes WHERE code_hash IN ($1, $2)`, c, strings.ReplaceAll(c, "-", "")).Scan(&plain); err != nil {
			t.Fatal(err)
		}
		if plain != 0 {
			t.Fatal("recovery code stored unhashed")
		}
	}
	if len(seen) != 10 {
		t.Fatalf("got %d recovery codes", len(seen))
	}

	// Other sessions are signed out; this one stays
	api.MustDo(http.StatusUnauthorized, "POST", "/auth/refresh", "", map[string]string{"refresh_token": other.RefreshToken})
	api.MustDo(http.StatusOK, "POST", "/auth/refresh", "", map[string]string{"refresh_token": current.RefreshToken})

	// The code that enabled it cannot be used again to log in
	u.mustLogin(t, http.StatusUnauthorized, "invalid_mfa_code", code)

	api.MustDo(http.StatusOK, "GET", "/auth/me", user.Token, nil).Decode(t, &me)
	if me.MFAEnabled == nil || !*me.MFAEnabled {
		t.Fatal("mfa_enabled not reported")
	}
	for _, path := range []string{"/auth/mfa/setup", "/auth/mfa/enable"} {
		req := map[string]string{"password": apitest.TestPassword}
		if path == "/auth/mfa/enable" {
			req = map[string]string{"code": u.code(t)}
		}
		if got := errorCode(t, api.MustDo(http.StatusConflict, "POST", path, user.Token, req)); got != "mfa_already_enabled" {
			t.Fatalf("%s when on: %q", path, got)
		}
	}
	if n := auditCount(t, api, user.Token, "user.mfa_enabled"); n != 1 {
		t.Fatalf("%d enable events", n)
	}
}

func TestTwoFactorLogin(t *testing.T) {
	api := apitest.New(t)
	u := enrol(t, api, "Lena Login")

	u.mustLogin(t, http.StatusUnauthorized, "mfa_required", "")
	// Without the password nothing says whether the account uses two-factor login
	for _, code := range []string{"", u.code(t)} {
		resp := api.MustDo(http.StatusUnauthorized, "POST", "/auth/login", "", map[string]string{"email": u.Email, "password": "wrong-password", "code": code})
		if got := errorCode(t, resp); got != "invalid_credentials" {
			t.Fatalf("wrong password: %q", got)
		}
	}
	u.unlock(t)

	code := u.code(t)
	u.mustLogin(t, http.StatusOK, "", code[:3]+" "+code[3:])
	u.mustLogin(t, http.StatusUnauthorized, "invalid_mfa_code", code)

	// One step ahead of the last accepted one is fine; one step behind it is not
	step := totp.Step(time.Now())
	u.exec(t, `UPDATE user_mfa SET last_used_step = $2 WHERE user_id = $1`, u.ID, step)
	u.mustLogin(t, http.StatusUnauthorized, "invalid_mfa_code", totp.Code(u.secret, step-1))
	u.mustLogin(t, http.StatusOK, "", totp.Code(u.secret, step+1))

	// Each recovery code works once, however it is typed
	u.mustLogin(t, http.StatusOK, "", " "+strings.ToLower(u.codes[0])+" ")
	u.mustLogin(t, http.StatusUnauthorized, "invalid_mfa_code", u.codes[0])
	u.mustLogin(t, http.StatusOK, "", strings.ReplaceAll(u.codes[1], "-", ""))
	if n := auditCount(t, api, u.Token, "user.mfa_recovery_used"); n != 2 {
		t.Fatalf("%d recovery events", n)
	}

	// No code or secret reaches the audit log
	var leaked int
	if err := api.Pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM audit_logs WHERE metadata::text LIKE '%' || $1 || '%' OR metadata::text LIKE '%' || $2 || '%' OR metadata::text LIKE '%' || $3 || '%'`,
		u.codes[0], totp.Encode(u.secret), code).Scan(&leaked); err != nil {
		t.Fatal(err)
	}
	if leaked != 0 {
		t.Fatal("audit metadata contains a code or secret")
	}
}

// TestTwoFactorBelongsToOnePerson covers someone with an account of their own, or with write access
// to the database, who also holds another person's password.
func TestTwoFactorBelongsToOnePerson(t *testing.T) {
	api := apitest.New(t)
	victim, attacker := enrol(t, api, "Vic Victim"), enrol(t, api, "Mal Mallory")

	victim.mustLogin(t, http.StatusUnauthorized, "invalid_mfa_code", attacker.code(t))
	victim.mustLogin(t, http.StatusUnauthorized, "invalid_mfa_code", attacker.codes[0])
	attacker.mustLogin(t, http.StatusOK, "", attacker.codes[0])

	// A sealed secret copied to another account does not open there
	victim.exec(t, `UPDATE user_mfa SET encrypted_secret = a.encrypted_secret, kek_version = a.kek_version, last_used_step = 0
		FROM user_mfa a WHERE a.user_id = $2 AND user_mfa.user_id = $1`, victim.ID, attacker.ID)
	victim.mustLogin(t, http.StatusInternalServerError, "internal_error", attacker.code(t))
}

// TestTwoFactorCodeGuessingLocksTheAccount covers someone who holds the password.
func TestTwoFactorCodeGuessingLocksTheAccount(t *testing.T) {
	api := apitest.New(t)
	u := enrol(t, api, "Gail Guessed")

	for i := 0; i < 4; i++ {
		u.mustLogin(t, http.StatusUnauthorized, "invalid_mfa_code", u.wrongCode())
		// Proving the password again must not clear the count
		u.mustLogin(t, http.StatusUnauthorized, "mfa_required", "")
	}
	if attempts, locked := u.failures(t); attempts != 4 || locked {
		t.Fatalf("after four wrong codes: %d attempts, locked %v", attempts, locked)
	}
	u.mustLogin(t, http.StatusUnauthorized, "invalid_mfa_code", "AAAA-BBBB-CCCC-DDDD")
	u.mustLogin(t, http.StatusTooManyRequests, "account_locked", u.code(t))
	u.mustLogin(t, http.StatusTooManyRequests, "account_locked", "")
	u.mustLogin(t, http.StatusTooManyRequests, "account_locked", u.codes[0])
	var unused int
	if err := api.Pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM mfa_recovery_codes WHERE user_id = $1 AND used_at IS NULL`, u.ID).Scan(&unused); err != nil || unused != 10 {
		t.Fatalf("a locked login used a recovery code: %d unused, %v", unused, err)
	}

	// A correct code after the lock expires clears the count
	u.exec(t, `UPDATE users SET login_locked_until = now() - interval '1 second' WHERE id = $1`, u.ID)
	u.mustLogin(t, http.StatusOK, "", u.code(t))
	if attempts, _ := u.failures(t); attempts != 0 {
		t.Fatalf("count not cleared: %d", attempts)
	}
	if n := auditCount(t, api, u.Token, "login.locked"); n != 1 {
		t.Fatalf("%d lock events", n)
	}
}

// parallel runs the requests at once and counts the responses by status.
func parallel(n int, request func(i int) apitest.Response) map[int]int {
	var wg sync.WaitGroup
	var mu sync.Mutex
	statuses := map[int]int{}
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			status := request(i).Status
			mu.Lock()
			defer mu.Unlock()
			statuses[status]++
		}()
	}
	close(start)
	wg.Wait()
	return statuses
}

func TestTwoFactorParallelRequests(t *testing.T) {
	api := apitest.New(t)
	u := enrol(t, api, "Pia Parallel")

	t.Run("one authenticator code", func(t *testing.T) {
		code := u.code(t)
		got := parallel(4, func(int) apitest.Response { return u.login(code) })
		if got[http.StatusOK] != 1 || got[http.StatusUnauthorized] != 3 {
			t.Fatalf("one code, four logins: %v", got)
		}
		u.unlock(t)
	})

	t.Run("one recovery code", func(t *testing.T) {
		got := parallel(4, func(int) apitest.Response { return u.login(u.codes[0]) })
		if got[http.StatusOK] != 1 || got[http.StatusUnauthorized] != 3 {
			t.Fatalf("one recovery code, four logins: %v", got)
		}
		u.unlock(t)
	})

	t.Run("guesses cannot outrun the lockout", func(t *testing.T) {
		wrong := u.wrongCode()
		got := parallel(20, func(int) apitest.Response { return u.login(wrong) })
		if got[http.StatusUnauthorized] != 5 || got[http.StatusTooManyRequests] != 15 {
			t.Fatalf("20 parallel wrong codes: %v, want exactly 5 checked", got)
		}
		u.unlock(t)
	})

	t.Run("guesses through the settings endpoints too", func(t *testing.T) {
		wrong := u.wrongCode()
		got := parallel(20, func(int) apitest.Response {
			return api.Do("POST", "/auth/mfa/disable", u.Token, map[string]string{"password": apitest.TestPassword, "code": wrong})
		})
		if got[http.StatusBadRequest] != 5 || got[http.StatusTooManyRequests] != 15 {
			t.Fatalf("20 parallel wrong codes: %v, want exactly 5 checked", got)
		}
		u.unlock(t)
	})
}

func TestTwoFactorManagement(t *testing.T) {
	api := apitest.New(t)
	u := enrol(t, api, "Mo Manage")
	call := func(want int, errCode, path, password, code string) apitest.Response {
		t.Helper()
		resp := api.MustDo(want, "POST", path, u.Token, map[string]string{"password": password, "code": code})
		if errCode != "" {
			if got := errorCode(t, resp); got != errCode {
				t.Fatalf("%s: error %q, want %q", path, got, errCode)
			}
		}
		return resp
	}

	call(http.StatusBadRequest, "invalid_current_password", "/auth/mfa/recovery-codes", "wrong", u.code(t))
	call(http.StatusBadRequest, "invalid_mfa_code", "/auth/mfa/recovery-codes", apitest.TestPassword, u.codes[0])
	if attempts, _ := u.failures(t); attempts != 2 {
		t.Fatalf("wrong password and code not counted: %d", attempts)
	}

	var fresh recoveryCodesBody
	call(http.StatusOK, "", "/auth/mfa/recovery-codes", apitest.TestPassword, u.code(t)).Decode(t, &fresh)
	if len(fresh.RecoveryCodes) != 10 || fresh.RecoveryCodes[0] == u.codes[0] {
		t.Fatal("codes were not replaced")
	}
	u.mustLogin(t, http.StatusUnauthorized, "invalid_mfa_code", u.codes[0])
	u.unlock(t)

	// Wrong passwords here lock the account like failed logins
	for i := 0; i < 5; i++ {
		call(http.StatusBadRequest, "invalid_current_password", "/auth/mfa/disable", "wrong", u.code(t))
	}
	call(http.StatusTooManyRequests, "account_locked", "/auth/mfa/disable", apitest.TestPassword, u.code(t))
	u.unlock(t)

	call(http.StatusBadRequest, "invalid_mfa_code", "/auth/mfa/disable", apitest.TestPassword, u.wrongCode())
	call(http.StatusNoContent, "", "/auth/mfa/disable", apitest.TestPassword, fresh.RecoveryCodes[3])
	call(http.StatusConflict, "mfa_not_enabled", "/auth/mfa/disable", apitest.TestPassword, "000000")
	call(http.StatusConflict, "mfa_not_enabled", "/auth/mfa/recovery-codes", apitest.TestPassword, "000000")
	u.mustLogin(t, http.StatusOK, "", "")
	// A leftover code is ignored once two-factor login is off
	u.mustLogin(t, http.StatusOK, "", "123456")

	for action, want := range map[string]int{"user.mfa_disabled": 1, "user.mfa_recovery_codes_replaced": 1, "user.mfa_recovery_used": 1} {
		if n := auditCount(t, api, u.Token, action); n != want {
			t.Fatalf("%s: %d events, want %d", action, n, want)
		}
	}
}

func TestPasswordResetKeepsTwoFactor(t *testing.T) {
	api := apitest.New(t)
	u := enrol(t, api, "Rita Reset")

	api.MustDo(http.StatusAccepted, "POST", "/auth/forgot-password", "", map[string]string{"email": u.Email})
	token := api.Email.WaitForToken(t, u.Email)
	const newPassword = "A-different-Passw0rd-9!"
	api.MustDo(http.StatusOK, "POST", "/auth/reset-password", "", map[string]string{"token": token, "new_password": newPassword})

	resp := api.MustDo(http.StatusUnauthorized, "POST", "/auth/login", "", map[string]string{"email": u.Email, "password": newPassword})
	if got := errorCode(t, resp); got != "mfa_required" {
		t.Fatalf("after reset: %q", got)
	}
}

func TestOperatorCanTurnTwoFactorOff(t *testing.T) {
	ctx := context.Background()
	api := apitest.New(t)
	u := enrol(t, api, "Lost Phone")
	for i := 0; i < 5; i++ {
		u.login(u.wrongCode())
	}
	recorder := audit.NewAuditService(audit.NewPostgresRepository(api.Pool, crypto.SingleKeyring(apitest.TestKEK)), logging.New(testWriter{t}, 0))

	if err := auth.DisableMFAByOperator(ctx, api.Pool, recorder, "  "+strings.ToUpper(u.Email)); err != nil {
		t.Fatal(err)
	}
	var sessions int
	if err := api.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM refresh_tokens WHERE user_id = $1 AND revoked_at IS NULL`, u.ID).Scan(&sessions); err != nil || sessions != 0 {
		t.Fatalf("%d sessions outlived the reset: %v", sessions, err)
	}
	u.mustLogin(t, http.StatusOK, "", "")
	var live int
	if err := api.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM user_mfa WHERE user_id = $1`, u.ID).Scan(&live); err != nil || live != 0 {
		t.Fatalf("row left behind: %d %v", live, err)
	}
	var byOperator int
	if err := api.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM audit_logs WHERE action = 'user.mfa_disabled' AND metadata->>'by' = 'operator'`).Scan(&byOperator); err != nil || byOperator != 1 {
		t.Fatalf("operator action not audited: %d %v", byOperator, err)
	}

	if err := auth.DisableMFAByOperator(ctx, api.Pool, recorder, u.Email); err != auth.ErrMFANotEnabled {
		t.Fatalf("second run: %v", err)
	}
	if err := auth.DisableMFAByOperator(ctx, api.Pool, recorder, "nobody@example.test"); err != auth.ErrUserNotFound {
		t.Fatalf("unknown account: %v", err)
	}
}

type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Log(string(p))
	return len(p), nil
}

func TestPasswordCheckingEndpointsAreRateLimited(t *testing.T) {
	api := apitest.NewWithOptions(t, apitest.Options{RateLimits: true})
	user := api.CreateUser("Ray Limited")
	for _, path := range []string{"/auth/mfa/setup", "/auth/mfa/enable", "/auth/mfa/disable", "/auth/mfa/recovery-codes", "/auth/change-password", "/client-errors"} {
		var last int
		for i := 0; i < 11; i++ {
			// An empty body is refused before it can count towards a lockout
			last = api.Do("POST", path, user.Token, map[string]string{}).Status
		}
		if last != http.StatusTooManyRequests {
			t.Errorf("%s: eleventh request got %d", path, last)
		}
	}
}
