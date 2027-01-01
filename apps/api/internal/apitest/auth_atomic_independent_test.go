package apitest_test

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/apitest"
)

var authAtomicTables = []string{
	"users", "organizations", "user_organizations", "organization_invites",
	"email_verification_tokens", "password_reset_tokens", "user_sessions",
	"refresh_tokens", "user_mfa", "mfa_recovery_codes",
}

func waitAtomicMail(t *testing.T, s *apitest.Server, address string, previous int) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for s.Email.Count(address) <= previous && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if count := s.Email.Count(address); count != previous+1 {
		t.Fatalf("mail count for %s = %d, want %d", address, count, previous+1)
	}
	return s.Email.WaitForToken(t, address)
}

func requireAccountActor(t *testing.T, events []atomicEvent, actor string) {
	t.Helper()
	for _, event := range events {
		if event.User != actor || event.Token != "" || event.Org != "" {
			t.Errorf("wrong account audit attribution: %+v", event)
		}
	}
}

func authAtomicRequest(t *testing.T, s *apitest.Server, req requestCase, status int, actions ...string) (apitest.Response, []atomicEvent) {
	t.Helper()
	return checkAtomicRequest(t, s, req, authAtomicTables, func() func() { return damageAuditHead(t, s) }, status, actions...)
}

func registration(email, invite string) map[string]string {
	body := map[string]string{"email": email, "name": "Atomic Registration", "password": apitest.TestPassword}
	if invite != "" {
		body["invite_token"] = invite
	}
	return body
}

func TestAuthAtomicRegistrationAndEmail(t *testing.T) {
	s := apitest.New(t)
	owner := s.CreateUser("Invitation Owner")
	address := "atomic-unverified@example.test"
	reg := apiRequest("POST", "/auth/register", "", registration(address, ""))
	ok, events := authAtomicRequest(t, s, reg, 201, "user.registered")
	var registered struct {
		UserID string `json:"user_id"`
	}
	ok.Decode(t, &registered)
	requireAccountActor(t, events, registered.UserID)
	original := waitAtomicMail(t, s, address, 0)
	resend := apiRequest("POST", "/auth/resend-verification", "", map[string]string{"email": address})
	_, events = authAtomicRequest(t, s, resend, 202, "user.verification_requested")
	requireAccountActor(t, events, registered.UserID)
	token := waitAtomicMail(t, s, address, 1)
	if original == token {
		t.Error("resend reused the original verification credential")
	}
	requireStatus(t, s.Do("POST", "/auth/verify-email", "", map[string]string{"token": original}), 400)
	_, events = authAtomicRequest(t, s, apiRequest("POST", "/auth/verify-email", "", map[string]string{"token": token}), 200, "user.email_verified")
	requireAccountActor(t, events, registered.UserID)
	requireStatus(t, s.Do("POST", "/auth/verify-email", "", map[string]string{"token": token}), 400)

	invited := "atomic-invited@example.test"
	_, invitation := makeAtomicInvite(t, s, owner, invited, "developer")
	join := apiRequest("POST", "/auth/register", "", registration(invited, invitation))
	for _, late := range []bool{false, true} {
		t.Run(map[bool]string{false: "broken head", true: "second event"}[late], func(t *testing.T) {
			var repair func()
			if late {
				repair = rejectAuditAction(t, s, "invite.accepted", false)
			} else {
				repair = damageAuditHead(t, s)
			}
			before := atomicSnapshot(t, s, authAtomicTables...)
			count := s.Email.Count(invited)
			requireAuditUnavailable(t, join.send(s))
			requireSnapshot(t, s, before, authAtomicTables...)
			if s.Email.Count(invited) != count {
				t.Error("invited registration sent mail during rollback")
			}
			repair()
			requireStatus(t, s.Do("POST", "/invites/lookup", "", map[string]string{"token": invitation}), 200)
		})
	}
	start := auditPosition(t, s)
	r := join.send(s)
	requireStatus(t, r, 201)
	var joined struct {
		UserID               string `json:"user_id"`
		VerificationRequired bool   `json:"verification_required"`
	}
	r.Decode(t, &joined)
	if joined.VerificationRequired || s.Email.Count(invited) != 1 {
		t.Error("invited registration unexpectedly required verification or sent verification mail")
	}
	events = eventsSince(t, s, start)
	requireEvents(t, events, "user.registered", "invite.accepted")
	if len(events) == 2 {
		requireAccountActor(t, events[:1], joined.UserID)
		if events[1].User != joined.UserID || events[1].Org != owner.OrgID.String() || events[1].Token != "" {
			t.Errorf("wrong invite acceptance actor: %+v", events[1])
		}
	}
	requireStatus(t, s.Do("POST", "/invites/lookup", "", map[string]string{"token": invitation}), 404)
	verifyAtomicChain(t, s)
}

func TestAuthAtomicTokenRequestsAndPasswordReset(t *testing.T) {
	s := apitest.New(t)
	u := s.CreateUser("Atomic Reset")
	unverified := "unverified-privacy@example.test"
	s.MustDo(201, "POST", "/auth/register", "", registration(unverified, ""))
	waitAtomicMail(t, s, unverified, 0)
	deleted := s.CreateUser("Deleted Mail Fixture")
	independentSQL(t, s, "UPDATE users SET deleted_at=now() WHERE id=$1", deleted.ID)
	for _, flow := range []struct {
		path, real string
		others     []string
	}{
		{"/auth/resend-verification", unverified, []string{u.Email, deleted.Email, "unknown@example.test"}},
		{"/auth/forgot-password", u.Email, []string{deleted.Email, "unknown@example.test"}},
	} {
		t.Run(flow.path, func(t *testing.T) {
			send := func(address string) apitest.Response {
				return s.Do("POST", flow.path, "", map[string]string{"email": address})
			}
			repair := damageAuditHead(t, s)
			before := atomicSnapshot(t, s, authAtomicTables...)
			req := apiRequest("POST", flow.path, "", map[string]string{"email": flow.real})
			mail := mailCounts(t, s, req)
			r := send(flow.real)
			requireAuditUnavailable(t, r)
			for _, address := range flow.others {
				failed := send(address)
				requireAuditUnavailable(t, failed)
				if !bytes.Equal(r.Body, failed.Body) || s.Email.Count(address) != mail[address] {
					t.Errorf("outage disclosed eligibility for %s", address)
				}
			}
			requireSnapshot(t, s, before, authAtomicTables...)
			if s.Email.Count(flow.real) != mail[flow.real] {
				t.Error("outage sent mail")
			}
			repair()
			ok := send(flow.real)
			requireStatus(t, ok, 202)
			waitAtomicMail(t, s, flow.real, mail[flow.real])
			before = atomicSnapshot(t, s, authAtomicTables...)
			for _, address := range flow.others {
				other := send(address)
				requireStatus(t, other, 202)
				if !bytes.Equal(ok.Body, other.Body) || s.Email.Count(address) != mail[address] {
					t.Errorf("healthy response disclosed eligibility for %s", address)
				}
			}
			requireSnapshot(t, s, before, authAtomicTables...)
		})
	}
	count := s.Email.Count(u.Email)
	_, events := authAtomicRequest(t, s, apiRequest("POST", "/auth/forgot-password", "", map[string]string{"email": u.Email}), 202, "user.password_reset_requested")
	requireAccountActor(t, events, u.ID.String())
	token := waitAtomicMail(t, s, u.Email, count)
	requireStatus(t, independentLogin(s, u.Email, "wrong-password", ""), 401)
	password := "New-Credential-63!Strong"
	_, events = authAtomicRequest(t, s, apiRequest("POST", "/auth/reset-password", "", map[string]string{"token": token, "new_password": password}), 200, "user.password_reset")
	requireAccountActor(t, events, u.ID.String())
	requireStatus(t, s.Do("POST", "/auth/reset-password", "", map[string]string{"token": token, "new_password": password + "-again"}), 400)
	requireStatus(t, independentLogin(s, u.Email, password, ""), 200)
	verifyAtomicChain(t, s)
}

func atomicCookie(t *testing.T, r apitest.Response) *http.Cookie {
	t.Helper()
	for _, c := range (&http.Response{Header: r.Header}).Cookies() {
		if c.Name == "__Host-dsm_refresh" {
			return c
		}
	}
	t.Fatal("response omitted refresh cookie")
	return nil
}

func TestAuthAtomicLoginSessionsAndCookies(t *testing.T) {
	s := apitest.New(t)
	u := s.CreateUser("Atomic Sessions")
	requireStatus(t, independentLogin(s, u.Email, "wrong-password", ""), 401)
	login := apiRequest("POST", "/auth/login", "", map[string]any{"email": u.Email, "password": apitest.TestPassword, "use_cookie": true})
	r, events := authAtomicRequest(t, s, login, 200, "login.success")
	requireAccountActor(t, events, u.ID.String())
	first := atomicCookie(t, r)
	var session independentTokens
	r.Decode(t, &session)
	if session.Access == "" || session.Refresh != "" {
		t.Error("cookie login returned incorrect credentials")
	}
	refresh := apiRequest("POST", "/auth/refresh", "", map[string]any{})
	refresh.cookie = first
	r, events = authAtomicRequest(t, s, refresh, 200, "user.session_refreshed")
	requireAccountActor(t, events, u.ID.String())
	second := atomicCookie(t, r)
	if second.Value == first.Value || second.Value == "" {
		t.Error("refresh did not rotate its cookie")
	}
	requireStatus(t, refresh.send(s), 401)
	logout := apiRequest("POST", "/auth/logout", "", map[string]any{})
	logout.cookie = second
	r, events = authAtomicRequest(t, s, logout, 204, "user.logged_out")
	requireAccountActor(t, events, u.ID.String())
	if atomicCookie(t, r).MaxAge >= 0 {
		t.Error("committed logout did not clear the cookie")
	}
	refresh.cookie = second
	requireStatus(t, refresh.send(s), 401)
	start := auditPosition(t, s)
	requireStatus(t, logout.send(s), 204)
	requireEvents(t, eventsSince(t, s, start))

	var sid string
	s.Login(u.Email, apitest.TestPassword)
	if err := s.Pool.QueryRow(t.Context(), "SELECT id FROM user_sessions WHERE user_id=$1 ORDER BY created_at DESC, id DESC LIMIT 1", u.ID).Scan(&sid); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		req    requestCase
		status int
		action string
	}{
		{apiRequest("DELETE", "/auth/sessions/"+sid, u.Token, nil), 204, "user.sessions_revoked"},
		{apiRequest("POST", "/auth/sessions/revoke-others", u.Token, nil), 200, "user.sessions_revoked"},
		{apiRequest("POST", "/auth/change-password", u.Token, map[string]string{"current_password": apitest.TestPassword, "new_password": apitest.TestPassword + "-changed"}), 200, "user.password_changed"},
	} {
		t.Run(c.req.path, func(t *testing.T) {
			if c.req.method == "POST" {
				s.Login(u.Email, apitest.TestPassword)
			}
			_, events := authAtomicRequest(t, s, c.req, c.status, c.action)
			requireAccountActor(t, events, u.ID.String())
			if c.req.path == "/auth/sessions/revoke-others" {
				seq := auditPosition(t, s)
				var body struct {
					Revoked int `json:"sessions_revoked"`
				}
				s.MustDo(200, "POST", c.req.path, u.Token, nil).Decode(t, &body)
				if body.Revoked != 0 {
					t.Errorf("repeated revoke-others revoked %d sessions, want zero", body.Revoked)
				}
				requireEvents(t, eventsSince(t, s, seq), c.action)
			}
		})
	}
	verifyAtomicChain(t, s)
}

func TestAuthAtomicMFAAndOperator(t *testing.T) {
	s := apitest.New(t)
	u := s.CreateUser("Atomic MFA")
	password := map[string]string{"password": apitest.TestPassword}
	r, events := authAtomicRequest(t, s, apiRequest("POST", "/auth/mfa/setup", u.Token, password), 200, "user.mfa_setup_started")
	requireAccountActor(t, events, u.ID.String())
	var setup independentMFA
	r.Decode(t, &setup)
	s.Login(u.Email, apitest.TestPassword)
	// Use the accepted preceding step for enrollment so the current step
	// is available for recovery-code replacement.
	if now := time.Now(); now.Unix()%30 >= 26 {
		time.Sleep(time.Until(time.Unix((now.Unix()/30+1)*30, 0)) + 50*time.Millisecond)
	}
	enable := apiRequest("POST", "/auth/mfa/enable", u.Token, map[string]string{"code": independentTOTP(t, setup.Secret, time.Now().Unix()/30-1)})
	r, events = authAtomicRequest(t, s, enable, 200, "user.mfa_enabled")
	requireAccountActor(t, events, u.ID.String())
	r.Decode(t, &setup)
	if len(setup.Recovery) < 3 {
		t.Fatal("enable omitted recovery codes")
	}
	login := apiRequest("POST", "/auth/login", "", map[string]any{"email": u.Email, "password": apitest.TestPassword, "code": setup.Recovery[0], "use_cookie": true})
	repair := damageAuditHead(t, s)
	before := atomicSnapshot(t, s, authAtomicTables...)
	requireAuditUnavailable(t, login.send(s))
	requireSnapshot(t, s, before, authAtomicTables...)
	repair()
	_, events = checkAtomicRequest(t, s, login, authAtomicTables, func() func() {
		return rejectAuditAction(t, s, "user.mfa_recovery_used", false)
	}, 200)
	requireRecoveryEvents(t, events, "login.success")
	requireAccountActor(t, events, u.ID.String())
	replace := apiRequest("POST", "/auth/mfa/recovery-codes", u.Token, map[string]string{"password": apitest.TestPassword, "code": independentTOTP(t, setup.Secret, time.Now().Unix()/30)})
	r, events = authAtomicRequest(t, s, replace, 200, "user.mfa_recovery_codes_replaced")
	requireAccountActor(t, events, u.ID.String())
	r.Decode(t, &setup)
	if len(setup.Recovery) == 0 {
		t.Fatal("replacement omitted recovery codes")
	}
	disable := apiRequest("POST", "/auth/mfa/disable", u.Token, map[string]string{"password": apitest.TestPassword, "code": setup.Recovery[0]})
	repair = damageAuditHead(t, s)
	before = atomicSnapshot(t, s, authAtomicTables...)
	requireAuditUnavailable(t, disable.send(s))
	requireSnapshot(t, s, before, authAtomicTables...)
	repair()
	_, events = checkAtomicRequest(t, s, disable, authAtomicTables, func() func() {
		return rejectAuditAction(t, s, "user.mfa_disabled", false)
	}, 204)
	requireRecoveryEvents(t, events, "user.mfa_disabled")
	requireAccountActor(t, events, u.ID.String())

	independentEnable(t, s, u, independentSetup(t, s, u))
	keys := independentKeys{bin: independentBuildKeys(t), server: s, key: apitest.TestKEK, version: 1}
	repair = damageAuditHead(t, s)
	before = atomicSnapshot(t, s, authAtomicTables...)
	out, exit := keys.run(t, "disable-mfa", u.Email)
	if exit != 1 || !strings.Contains(strings.ToLower(out), "audit log") {
		t.Errorf("operator command exit %d, want failure naming the audit log: %s", exit, out)
	}
	requireSnapshot(t, s, before, authAtomicTables...)
	repair()
	seq := auditPosition(t, s)
	keys.mustRun(t, "disable-mfa", u.Email)
	events = eventsSince(t, s, seq)
	requireEvents(t, events, "user.mfa_disabled")
	requireAccountActor(t, events, u.ID.String())
	var by string
	if err := s.Pool.QueryRow(t.Context(), "SELECT metadata->>'by' FROM audit_logs WHERE seq>$1", seq).Scan(&by); err != nil || by != "operator" {
		t.Errorf("operator event metadata by=%q: %v", by, err)
	}
	keys.head(t)
}

func requireRecoveryEvents(t *testing.T, events []atomicEvent, action string) {
	t.Helper()
	requireEvents(t, events, action, "user.mfa_recovery_used")
}

func TestAuthAtomicRefusedLoginStillLocksAccount(t *testing.T) {
	s := apitest.New(t)
	u := s.CreateUser("Atomic Lockout")
	repair := damageAuditHead(t, s)
	before := atomicSnapshot(t, s, "refresh_tokens", "user_sessions")
	for attempt := 1; attempt <= 5; attempt++ {
		requireError(t, independentLogin(s, u.Email, "known-wrong-password", ""), 401, "invalid_credentials")
		var count int
		var locked bool
		err := s.Pool.QueryRow(t.Context(), "SELECT failed_login_attempts, COALESCE(login_locked_until>now(),false) FROM users WHERE id=$1", u.ID).Scan(&count, &locked)
		if err != nil || count != attempt || locked != (attempt == 5) {
			t.Errorf("attempt %d: counter %d, locked %v: %v", attempt, count, locked, err)
		}
	}
	r := independentLogin(s, u.Email, apitest.TestPassword, "")
	requireError(t, r, 429, "account_locked")
	if r.Header.Get("Retry-After") == "" || len(r.Header.Values("Set-Cookie")) != 0 {
		t.Error("lockout omitted retry time or returned a cookie")
	}
	requireSnapshot(t, s, before, "refresh_tokens", "user_sessions")
	repair()
	verifyAtomicChain(t, s)
}

func TestAuthAtomicMailWaitsForCommit(t *testing.T) {
	s := apitest.New(t)
	address := "mail-commit@example.test"
	requireMailAfterCommit(t, s, apiRequest("POST", "/auth/register", "", registration(address, "")), address, "user.registered", 201)
	requireMailAfterCommit(t, s, apiRequest("POST", "/auth/resend-verification", "", map[string]string{"email": address}),
		address, "user.verification_requested", 202)
	verified := s.CreateUser("Mail Commit Reset")
	requireMailAfterCommit(t, s, apiRequest("POST", "/auth/forgot-password", "", map[string]string{"email": verified.Email}),
		verified.Email, "user.password_reset_requested", 202)
	verifyAtomicChain(t, s)
}

func TestAuthAtomicAuthenticatorLoginDoesNotSpendStep(t *testing.T) {
	s := apitest.New(t)
	u := s.CreateUser("Authenticator Atomic Login")
	mfa := independentEnable(t, s, u, independentSetup(t, s, u))
	if next := time.Unix((mfa.Step+1)*30, 0); time.Until(next) > 0 {
		time.Sleep(time.Until(next) + 50*time.Millisecond)
	}
	code := independentTOTP(t, mfa.Secret, time.Now().Unix()/30)
	req := apiRequest("POST", "/auth/login", "", map[string]string{"email": u.Email, "password": apitest.TestPassword, "code": code})
	_, events := authAtomicRequest(t, s, req, 200, "login.success")
	requireAccountActor(t, events, u.ID.String())
	requireError(t, req.send(s), 401, "invalid_mfa_code")
	verifyAtomicChain(t, s)
}
