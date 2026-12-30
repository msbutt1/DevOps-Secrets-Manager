package apitest_test

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/apitest"
)

type independentTokens struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
}

type independentMFA struct {
	Secret   string   `json:"secret"`
	URI      string   `json:"otpauth_uri"`
	Recovery []string `json:"recovery_codes"`
	Step     int64    `json:"-"`
}

func independentSetup(t *testing.T, s *apitest.Server, u apitest.User) independentMFA {
	t.Helper()
	var setup independentMFA
	s.MustDo(200, "POST", "/auth/mfa/setup", u.Token, map[string]string{"password": apitest.TestPassword}).Decode(t, &setup)
	if setup.Secret == "" || setup.URI == "" {
		t.Fatal("setup omitted authenticator credentials")
	}
	return setup
}

// Generate codes independently from the server using the parameters in OpenAPI.
func independentTOTP(t *testing.T, secret string, step int64) string {
	t.Helper()
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.TrimRight(secret, "="))
	if err != nil {
		t.Fatal("setup returned an invalid base32 secret")
	}
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step))
	mac := hmac.New(sha1.New, key)
	mac.Write(counter[:])
	digest := mac.Sum(nil)
	offset := digest[len(digest)-1] & 15
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(digest[offset:])&0x7fffffff)%1000000)
}

func independentEnable(t *testing.T, s *apitest.Server, u apitest.User, setup independentMFA) independentMFA {
	t.Helper()
	now := time.Now()
	if now.Unix()%30 >= 29 {
		time.Sleep(time.Until(time.Unix((now.Unix()/30+1)*30, 0)) + 50*time.Millisecond)
	}
	enable := func(step int64) apitest.Response {
		setup.Step = step
		return s.Do("POST", "/auth/mfa/enable", u.Token, map[string]string{
			"code": independentTOTP(t, setup.Secret, step),
		})
	}
	// Try the preceding step for setup so the current one can be tested
	// immediately. A server without clock skew tolerance may require the
	// current step, in which case the replay test waits for the next one.
	r := enable(time.Now().Unix()/30 - 1)
	if r.Status == http.StatusBadRequest {
		r = enable(time.Now().Unix() / 30)
	}
	if r.Status != http.StatusOK {
		t.Fatalf("MFA enable returned HTTP %d", r.Status)
	}
	r.Decode(t, &setup)
	unique := make(map[string]bool)
	for _, code := range setup.Recovery {
		if code == "" || unique[code] {
			t.Fatal("enable returned an empty or duplicate recovery code")
		}
		unique[code] = true
	}
	if len(unique) != 10 {
		t.Fatalf("enable returned %d recovery codes, want 10", len(unique))
	}
	return setup
}

func independentLogin(s *apitest.Server, email, password, code string) apitest.Response {
	body := map[string]string{"email": email, "password": password}
	if code != "" {
		body["code"] = code
	}
	return s.Do("POST", "/auth/login", "", body)
}

func independentLoginError(t *testing.T, r apitest.Response, status int, code string) {
	t.Helper()
	var body struct {
		Error string `json:"error"`
	}
	r.Decode(t, &body)
	if r.Status != status || body.Error != code {
		t.Fatalf("login got (%d, %q), want (%d, %q)", r.Status, body.Error, status, code)
	}
	for _, field := range []string{"access_token", "refresh_token", "mfa_enabled"} {
		if bytes.Contains(r.Body, []byte(`"`+field+`"`)) {
			t.Errorf("failed login exposed %s", field)
		}
	}
	if r.Header.Get("Set-Cookie") != "" {
		t.Error("failed login set a cookie")
	}
}

func TestIndependentMFALockout(t *testing.T) {
	t.Parallel()
	s := apitest.New(t)
	u := s.CreateUser("Lockout")
	mfa := independentEnable(t, s, u, independentSetup(t, s, u))
	step := time.Now().Unix() / 30
	valid := make(map[string]bool)
	for offset := int64(-1); offset <= 2; offset++ {
		valid[independentTOTP(t, mfa.Secret, step+offset)] = true
	}
	wrongCode := "000000"
	for n := 1; valid[wrongCode]; n++ {
		wrongCode = fmt.Sprintf("%06d", n)
	}
	for i := 0; i < 5; i++ {
		independentLoginError(t, independentLogin(s, u.Email, apitest.TestPassword, ""), 401, "mfa_required")
		r := independentLogin(s, u.Email, apitest.TestPassword, wrongCode)
		if i == 4 && r.Status == 429 {
			independentLoginError(t, r, 429, "account_locked")
		} else {
			independentLoginError(t, r, 401, "invalid_mfa_code")
		}
	}
	r := independentLogin(s, u.Email, apitest.TestPassword, mfa.Recovery[0])
	independentLoginError(t, r, 429, "account_locked")
	if retry, err := strconv.Atoi(r.Header.Get("Retry-After")); err != nil || retry <= 0 {
		t.Error("account lockout omitted a positive Retry-After")
	}
}

func TestIndependentMFASingleUseAndAccountIsolation(t *testing.T) {
	t.Parallel()
	var logs independentLog
	s := apitest.NewWithOptions(t, apitest.Options{LogOutput: &logs})
	alice := s.CreateUser("Alice Two Factor")
	bob := s.CreateUser("Bob Two Factor")
	a := independentEnable(t, s, alice, independentSetup(t, s, alice))
	b := independentEnable(t, s, bob, independentSetup(t, s, bob))

	t.Run("recovery code belongs to its account", func(t *testing.T) {
		independentLoginError(t, independentLogin(s, bob.Email, apitest.TestPassword, a.Recovery[0]), 401, "invalid_mfa_code")
		independentLoginError(t, independentLogin(s, alice.Email, apitest.TestPassword, b.Recovery[0]), 401, "invalid_mfa_code")
		independentMFAParallelLogin(t, s, alice, a.Recovery[0])
	})

	t.Run("authenticator code belongs to its account", func(t *testing.T) {
		// Enable already spent a code. Wait for a new RFC 6238 step without
		// altering the server's replay protection or assuming a grace window.
		next := time.Unix((max(a.Step, b.Step)+1)*30, 0)
		if delay := time.Until(next); delay > 0 {
			time.Sleep(delay + 50*time.Millisecond)
		}
		step := time.Now().Unix() / 30
		if time.Now().Unix()%30 >= 27 {
			time.Sleep(time.Until(time.Unix((step+1)*30, 0)) + 50*time.Millisecond)
			step = time.Now().Unix() / 30
		}
		code := independentTOTP(t, a.Secret, step)
		for offset := int64(-1); offset <= 1; offset++ {
			if code == independentTOTP(t, b.Secret, step+offset) {
				t.Skip("test accounts produced the same numeric authenticator code")
			}
		}
		independentLoginError(t, independentLogin(s, bob.Email, apitest.TestPassword, code), 401, "invalid_mfa_code")
		independentMFAParallelLogin(t, s, alice, code)
		bobCode := independentTOTP(t, b.Secret, step)
		if r := independentLogin(s, bob.Email, apitest.TestPassword, bobCode); r.Status != 200 {
			t.Fatalf("owner's fresh authenticator code got HTTP %d", r.Status)
		}
		independentCheckOTPPrivacy(t, logs.String(), independentAuditJSON(t, s), code, bobCode)
	})
}

func independentMFAParallelLogin(t *testing.T, s *apitest.Server, u apitest.User, code string) {
	t.Helper()
	start := make(chan struct{})
	var wg sync.WaitGroup
	const requests = 4
	results := make([]apitest.Response, requests)
	for i := range results {
		wg.Go(func() {
			<-start
			results[i] = independentLogin(s, u.Email, apitest.TestPassword, code)
		})
	}
	close(start)
	wg.Wait()

	succeeded := 0
	for _, r := range results {
		if r.Status == http.StatusOK {
			var tokens independentTokens
			r.Decode(t, &tokens)
			if tokens.Access == "" || tokens.Refresh == "" {
				t.Error("accepted login did not create a session")
			}
			succeeded++
		} else {
			independentLoginError(t, r, 401, "invalid_mfa_code")
		}
	}
	if succeeded != 1 {
		t.Errorf("same code created %d sessions across %d parallel requests, want exactly one", succeeded, requests)
	}
}

type independentLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *independentLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *independentLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func TestIndependentMFASessionsAndPrivacy(t *testing.T) {
	t.Parallel()
	var logs independentLog
	s := apitest.NewWithOptions(t, apitest.Options{LogOutput: &logs})
	u := s.CreateUser("Session Owner")
	plain := s.CreateUser("Una Ramos")
	pending := independentSetup(t, s, u)
	var old independentTokens
	independentLogin(s, u.Email, apitest.TestPassword, "").Decode(t, &old)
	if old.Refresh == "" {
		t.Fatal("pending setup prevented a password-only session")
	}
	mfa := independentEnable(t, s, u, pending)
	badPassword := "Wrong-Passw0rd-Canary!"
	for _, code := range []string{"", mfa.Recovery[0]} {
		var want map[string]any
		for _, email := range []string{plain.Email, u.Email, "missing@example.test"} {
			r := independentLogin(s, email, badPassword, code)
			independentLoginError(t, r, 401, "invalid_credentials")
			var got map[string]any
			r.Decode(t, &got)
			if want == nil {
				want = got
			} else if !reflect.DeepEqual(want, got) {
				t.Error("wrong-password response differs by account or MFA status")
			}
		}
	}
	independentLoginError(t, independentLogin(s, u.Email, apitest.TestPassword, ""), 401, "mfa_required")
	independentLoginError(t, s.Do("POST", "/auth/login", "", map[string]any{
		"email": u.Email, "password": apitest.TestPassword, "use_cookie": true,
	}), 401, "mfa_required")

	refresh := func(want int, token string) {
		t.Helper()
		s.MustDo(want, "POST", "/auth/refresh", "", map[string]string{"refresh_token": token})
	}
	refresh(401, old.Refresh)
	login := func(password, recovery string) independentTokens {
		t.Helper()
		r := independentLogin(s, u.Email, password, recovery)
		if r.Status != 200 {
			t.Fatalf("recovery login got HTTP %d", r.Status)
		}
		var tokens independentTokens
		r.Decode(t, &tokens)
		if tokens.Access == "" || tokens.Refresh == "" {
			t.Fatal("recovery login did not issue a session")
		}
		return tokens
	}

	current := login(apitest.TestPassword, mfa.Recovery[0])
	other := login(apitest.TestPassword, mfa.Recovery[1])
	const changed = "Updated-Passw0rd-Canary!"
	const reset = "Restored-Passw0rd-Canary!"
	s.MustDo(200, "POST", "/auth/change-password", current.Access, map[string]string{
		"current_password": apitest.TestPassword, "new_password": changed,
	})
	refresh(401, other.Refresh)
	independentLoginError(t, independentLogin(s, u.Email, changed, ""), 401, "mfa_required")

	before := s.Email.Count(u.Email)
	s.MustDo(202, "POST", "/auth/forgot-password", "", map[string]string{"email": u.Email})
	for deadline := time.Now().Add(5 * time.Second); s.Email.Count(u.Email) == before; {
		if time.Now().After(deadline) {
			t.Fatal("password reset email never arrived")
		}
		time.Sleep(10 * time.Millisecond)
	}
	resetToken := s.Email.WaitForToken(t, u.Email)
	s.MustDo(200, "POST", "/auth/reset-password", "", map[string]string{"token": resetToken, "new_password": reset})
	refresh(401, current.Refresh)
	independentLoginError(t, independentLogin(s, u.Email, reset, ""), 401, "mfa_required")
	fresh := login(reset, mfa.Recovery[2])
	s.MustDo(400, "POST", "/auth/mfa/recovery-codes", fresh.Access, map[string]string{"password": reset, "code": mfa.Recovery[3]})
	s.MustDo(204, "POST", "/auth/mfa/disable", fresh.Access, map[string]string{"password": reset, "code": mfa.Recovery[3]})
	s.Login(u.Email, reset)

	audit := independentAuditJSON(t, s)
	for _, action := range []string{"user.mfa_enabled", "user.mfa_disabled", "user.mfa_recovery_used", "user.password_changed", "user.password_reset"} {
		if !bytes.Contains(audit, []byte(`"`+action+`"`)) {
			t.Errorf("missing audit event %s", action)
		}
	}
	logged := logs.String()
	if !strings.Contains(logged, "/auth/mfa/enable") {
		t.Error("no API access logs captured for MFA flow")
	}
	canaries := map[string]string{
		"password": apitest.TestPassword, "wrong password": badPassword, "changed password": changed,
		"reset password": reset, "reset token": resetToken, "TOTP secret": mfa.Secret, "TOTP URI": mfa.URI,
		"previous refresh token": old.Refresh, "active refresh token": fresh.Refresh, "access token": fresh.Access,
	}
	for i, code := range mfa.Recovery {
		canaries[fmt.Sprintf("recovery code %d", i)] = code
	}
	for label, canary := range canaries {
		if strings.Contains(logged, canary) || bytes.Contains(audit, []byte(canary)) {
			t.Errorf("%s appeared in logs or audit data", label)
		}
	}
	independentCheckOTPPrivacy(t, logged, audit, independentTOTP(t, mfa.Secret, mfa.Step))
}

func independentAuditJSON(t *testing.T, s *apitest.Server) []byte {
	t.Helper()
	var audit []byte
	if err := s.Pool.QueryRow(t.Context(), `SELECT jsonb_agg(to_jsonb(a) ORDER BY seq) FROM audit_logs a`).Scan(&audit); err != nil {
		t.Fatal(err)
	}
	return audit
}

func independentCheckOTPPrivacy(t *testing.T, logged string, audit []byte, codes ...string) {
	t.Helper()
	// Match a six-digit TOTP as a JSON string or an isolated word, so a
	// coincidental substring of a timestamp, duration or identifier cannot fail the test.
	for _, record := range append(bytes.Split([]byte(logged), []byte("\n")), audit) {
		var value any
		if json.Unmarshal(record, &value) != nil {
			continue
		}
		for _, code := range codes {
			if independentHasCode(value, code) {
				t.Error("authenticator code appeared in logs or audit data")
			}
		}
	}
}

func independentHasCode(value any, code string) bool {
	switch value := value.(type) {
	case string:
		for _, word := range strings.FieldsFunc(value, func(r rune) bool {
			return (r < '0' || r > '9') && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z')
		}) {
			if word == code {
				return true
			}
		}
	case map[string]any:
		for key, field := range value {
			if independentHasCode(key, code) || independentHasCode(field, code) {
				return true
			}
		}
	case []any:
		for _, field := range value {
			if independentHasCode(field, code) {
				return true
			}
		}
	case float64:
		number, _ := strconv.Atoi(code)
		return number >= 100000 && value == float64(number)
	}
	return false
}
