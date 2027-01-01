package http_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/apitest"
)

// breakAudit damages the chain head, so that nothing can be appended until repair is called.
func breakAudit(t *testing.T, api *apitest.Server) (repair func()) {
	t.Helper()
	var head []byte
	if err := api.Pool.QueryRow(context.Background(), `SELECT head_mac FROM audit_chain`).Scan(&head); err != nil {
		t.Fatal(err)
	}
	set := func(query string, args ...any) {
		t.Helper()
		if _, err := api.Pool.Exec(context.Background(), query, args...); err != nil {
			t.Fatal(err)
		}
	}
	set(`UPDATE audit_chain SET head_mac = sha256('x')`)
	return func() { set(`UPDATE audit_chain SET head_mac = $1`, head) }
}

// rowsOf returns the whole content of the tables, to show that a refused change left them alone.
func rowsOf(t *testing.T, api *apitest.Server, tables ...string) string {
	t.Helper()
	var all string
	for _, table := range tables {
		var content string
		if err := api.Pool.QueryRow(context.Background(), `SELECT COALESCE(string_agg(r::text, E'\n' ORDER BY r::text), '') FROM `+table+` r`).Scan(&content); err != nil {
			t.Fatal(err)
		}
		all += table + ":\n" + content + "\n"
	}
	return all
}

// unrecorded sends a request while the log is broken, and checks that it is refused with nothing
// changed, nothing released and no mail sent.
func unrecorded(t *testing.T, api *apitest.Server, tables []string, method, path, token string, body any) {
	t.Helper()
	before := rowsOf(t, api, append(tables, "audit_logs")...)
	fields, _ := body.(map[string]string)
	mail := api.Email.Count(fields["email"])
	repair := breakAudit(t, api)
	defer repair()
	resp := api.MustDo(http.StatusServiceUnavailable, method, path, token, body)
	var answer map[string]any
	resp.Decode(t, &answer)
	if answer["error"] != "audit_unavailable" || len(answer) != 2 || resp.Header.Get("Set-Cookie") != "" {
		t.Fatalf("%s %s: %s %v", method, path, resp.Body, resp.Header)
	}
	if after := rowsOf(t, api, append(tables, "audit_logs")...); after != before {
		t.Fatalf("%s %s changed the database:\n%s\nwas:\n%s", method, path, after, before)
	}
	if api.Email.Count(fields["email"]) != mail {
		t.Fatalf("%s %s sent mail", method, path)
	}
}

func TestAuthAtomicNeedsTheAuditEntry(t *testing.T) {
	api := apitest.New(t)
	user := api.CreateUser("Ada Atomic")
	accounts := []string{"users", "organizations", "user_organizations", "refresh_tokens", "user_sessions",
		"email_verification_tokens", "password_reset_tokens", "user_mfa"}
	credentials := map[string]string{"email": user.Email, "password": apitest.TestPassword}
	var session struct {
		RefreshToken string `json:"refresh_token"`
	}
	api.MustDo(http.StatusOK, "POST", "/auth/login", "", credentials).Decode(t, &session)
	refresh := map[string]string{"refresh_token": session.RefreshToken}
	newcomer := map[string]string{"email": "new@example.test", "password": apitest.TestPassword, "name": "New"}

	for _, c := range []struct {
		method, path, token string
		body                any
	}{
		{"POST", "/auth/register", "", newcomer},
		{"POST", "/auth/login", "", credentials},
		{"POST", "/auth/refresh", "", refresh},
		{"POST", "/auth/logout", "", refresh},
		{"POST", "/auth/sessions/revoke-others", user.Token, nil},
		{"POST", "/auth/change-password", user.Token, map[string]string{"current_password": apitest.TestPassword, "new_password": apitest.TestPassword + "-2"}},
		{"POST", "/auth/forgot-password", "", map[string]string{"email": user.Email}},
		{"POST", "/auth/forgot-password", "", map[string]string{"email": "nobody@example.test"}},
		{"POST", "/auth/resend-verification", "", map[string]string{"email": user.Email}},
		{"POST", "/auth/resend-verification", "", map[string]string{"email": "nobody@example.test"}},
		{"POST", "/auth/mfa/setup", user.Token, map[string]string{"password": apitest.TestPassword}},
	} {
		unrecorded(t, api, accounts, c.method, c.path, c.token, c.body)
	}
	// A wrong password is still refused and counted
	repair := breakAudit(t, api)
	api.MustDo(http.StatusUnauthorized, "POST", "/auth/login", "", map[string]string{"email": user.Email, "password": "wrong-password"})
	repair()

	// The session survived, and ends once; a second logout has nothing left to record
	api.MustDo(http.StatusNoContent, "POST", "/auth/logout", "", refresh)
	api.MustDo(http.StatusNoContent, "POST", "/auth/logout", "", refresh)
	var logouts int
	if err := api.Pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM audit_logs WHERE action = 'user.logged_out'`).Scan(&logouts); err != nil || logouts != 1 {
		t.Fatalf("%d logout entries, %v", logouts, err)
	}
}

func TestAdminAtomicNeedsTheAuditEntry(t *testing.T) {
	f := newFixture(t)
	api, token := f.api, f.owner.Token
	teammate := f.member(t, "Tess Teammate", "developer", f.vaultID, "viewer")
	other := f.member(t, "Otto Other", "developer", "", "")
	member := "/vaults/" + f.vaultID + "/members/" + teammate.ID.String()
	vaultTables := []string{"vaults", "vault_members", "environments", "secrets", "secret_versions"}

	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"POST", "/vaults", map[string]string{"name": "unrecorded"}},
		{"PUT", "/vaults/" + f.vaultID, map[string]string{"name": "unrecorded"}},
		{"DELETE", "/vaults/" + f.vaultID, nil},
		{"POST", "/vaults/" + f.vaultID + "/rotate-key", nil},
		{"POST", "/vaults/" + f.vaultID + "/envs", map[string]string{"name": "unrecorded"}},
		{"PUT", "/envs/" + f.envID, map[string]string{"name": "unrecorded"}},
		{"DELETE", "/envs/" + f.envID, nil},
		{"POST", "/vaults/" + f.vaultID + "/members", map[string]string{"email": other.Email, "role": "viewer"}},
		{"PUT", member, map[string]string{"role": "oncall"}},
		{"DELETE", member, nil},
	} {
		unrecorded(t, api, vaultTables, c.method, c.path, token, c.body)
	}
	api.MustDo(http.StatusOK, "POST", "/secrets/"+f.secretID+"/reveal", token, nil)
}

func TestSecretAtomicNeedsTheAuditEntry(t *testing.T) {
	f := newFixture(t)
	api, token := f.api, f.owner.Token
	api.MustDo(http.StatusOK, "PUT", "/secrets/"+f.secretID, token, map[string]any{"value": "second"})
	target := f.createEnv(t, f.vaultID, "target")
	tables := []string{"secrets", "secret_versions"}
	secret := "/secrets/" + f.secretID
	pairs := []map[string]string{{"key": "IMPORTED", "value": "x"}, {"key": "ALSO", "value": "y"}}

	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"POST", "/envs/" + f.envID + "/secrets", map[string]string{"key_name": "UNRECORDED", "value": "x"}},
		{"PUT", secret, map[string]string{"value": "third"}},
		{"DELETE", secret, nil},
		{"POST", secret + "/versions/1/restore", nil},
		{"POST", secret + "/reveal", nil},
		{"POST", secret + "/versions/1/reveal", nil},
		{"POST", "/envs/" + f.envID + "/export", nil},
		{"POST", "/envs/" + f.envID + "/import", map[string]any{"secrets": pairs}},
		{"POST", "/envs/" + target + "/copy-from", map[string]any{"source_environment_id": f.envID}},
	} {
		unrecorded(t, api, tables, c.method, c.path, token, c.body)
	}

	// The summary entry fails after every key has been written: none of them stays
	if _, err := api.Pool.Exec(context.Background(), `
		CREATE FUNCTION refuse_summary() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE 'refused'; END $$;
		CREATE TRIGGER refuse_summary BEFORE INSERT ON audit_logs FOR EACH ROW
			WHEN (NEW.action = 'env.imported') EXECUTE FUNCTION refuse_summary()`); err != nil {
		t.Fatal(err)
	}
	before := rowsOf(t, api, append(tables, "audit_logs")...)
	api.MustDo(http.StatusServiceUnavailable, "POST", "/envs/"+f.envID+"/import", token, map[string]any{"secrets": pairs})
	api.MustDo(http.StatusServiceUnavailable, "POST", "/envs/"+target+"/copy-from", token, map[string]any{"source_environment_id": f.envID})
	if after := rowsOf(t, api, append(tables, "audit_logs")...); after != before {
		t.Fatalf("a failed batch changed the database:\n%s\nwas:\n%s", after, before)
	}
}

func TestTokenAtomicNeedsTheAuditEntry(t *testing.T) {
	f := newFixture(t)
	api, token := f.api, f.owner.Token
	var created struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	api.MustDo(http.StatusCreated, "POST", "/envs/"+f.envID+"/tokens", token, map[string]any{"name": "ci"}).Decode(t, &created)
	tables := []string{"service_tokens"}
	unrecorded(t, api, tables, "POST", "/envs/"+f.envID+"/tokens", token, map[string]any{"name": "unrecorded"})
	unrecorded(t, api, tables, "DELETE", "/tokens/"+created.ID, token, nil)
	unrecorded(t, api, tables, "GET", "/token/secrets", created.Token, nil)
	// Refusing an unknown token needs no entry
	repair := breakAudit(t, api)
	api.MustDo(http.StatusUnauthorized, "GET", "/token/secrets", "dsm_st_unknown", nil)
	repair()
	api.MustDo(http.StatusOK, "GET", "/token/secrets", created.Token, nil)
}
