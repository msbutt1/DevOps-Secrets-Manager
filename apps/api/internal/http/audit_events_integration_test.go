package http_test

import (
	"context"
	"net/http"
	"sort"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/apitest"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/audit"
)

// TestEveryAuditActionIsRecorded performs each auditable operation once and checks that the
// audit log then contains every action the API and web app list.
func TestEveryAuditActionIsRecorded(t *testing.T) {
	f := newFixture(t) // vault.created, env.created, secret.created, login.success
	api := f.api

	api.MustDo(http.StatusOK, "PUT", "/vaults/"+f.vaultID, f.owner.Token, map[string]any{"name": "payments-core"})
	api.MustDo(http.StatusOK, "PUT", "/envs/"+f.envID, f.owner.Token, map[string]any{"name": "prod"})
	api.MustDo(http.StatusOK, "PUT", "/secrets/"+f.secretID, f.owner.Token, map[string]any{"value": "new"})
	api.MustDo(http.StatusOK, "POST", "/secrets/"+f.secretID+"/versions/1/restore", f.owner.Token, nil)
	api.MustDo(http.StatusOK, "POST", "/envs/"+f.envID+"/import", f.owner.Token, map[string]any{"secrets": []map[string]string{{"key": "IMPORTED", "value": "x"}}})
	api.MustDo(http.StatusOK, "POST", "/secrets/"+f.secretID+"/reveal", f.owner.Token, nil)
	api.MustDo(http.StatusOK, "POST", "/vaults/"+f.vaultID+"/rotate-key", f.owner.Token, nil)
	api.MustDo(http.StatusOK, "POST", "/auth/sessions/revoke-others", f.owner.Token, nil)
	api.MustDo(http.StatusOK, "POST", "/auth/change-password", f.owner.Token, map[string]string{"current_password": apitest.TestPassword, "new_password": apitest.TestPassword + "-2"})
	api.MustDo(http.StatusOK, "POST", "/auth/change-password", f.owner.Token, map[string]string{"current_password": apitest.TestPassword + "-2", "new_password": apitest.TestPassword})
	// Two-factor: on, new recovery codes, then off with one of them
	u := &mfaUser{User: f.owner, api: api, secret: setupMFA(t, api, f.owner)}
	api.MustDo(http.StatusOK, "POST", "/auth/mfa/enable", f.owner.Token, map[string]string{"code": u.code(t)})
	var recovery recoveryCodesBody
	api.MustDo(http.StatusOK, "POST", "/auth/mfa/recovery-codes", f.owner.Token, map[string]string{"password": apitest.TestPassword, "code": u.code(t)}).Decode(t, &recovery)
	// Only an owner with two-factor login on can require it of the team
	for _, required := range []bool{true, false} {
		api.MustDo(http.StatusOK, "PATCH", "/orgs/"+f.owner.OrgID.String(), f.owner.Token, map[string]any{"require_mfa": required})
	}
	api.MustDo(http.StatusNoContent, "POST", "/auth/mfa/disable", f.owner.Token, map[string]string{"password": apitest.TestPassword, "code": recovery.RecoveryCodes[0]})
	api.MustDo(http.StatusNoContent, "DELETE", "/secrets/"+f.createSecret(t, f.envID, "TEMP", "x"), f.owner.Token, nil)
	api.MustDo(http.StatusNoContent, "DELETE", "/envs/"+f.createEnv(t, f.vaultID, "scratch"), f.owner.Token, nil)

	teammate := f.member(t, "Tess Teammate", "developer", f.vaultID, "viewer") // member.added
	api.MustDo(http.StatusOK, "PUT", "/vaults/"+f.vaultID+"/members/"+teammate.ID.String(), f.owner.Token, map[string]any{"role": "oncall"})
	api.MustDo(http.StatusNoContent, "DELETE", "/vaults/"+f.vaultID+"/members/"+teammate.ID.String(), f.owner.Token, nil)

	api.MustDo(http.StatusUnauthorized, "POST", "/auth/login", "", map[string]string{"email": f.owner.Email, "password": "wrong-password"})
	api.Login(f.owner.Email, apitest.TestPassword)
	// Five failures in a row lock the owner's logins (their existing token keeps working)
	for i := 0; i < 5; i++ {
		api.MustDo(http.StatusUnauthorized, "POST", "/auth/login", "", map[string]string{"email": f.owner.Email, "password": "wrong-password"})
	}

	api.MustDo(http.StatusNoContent, "DELETE", "/vaults/"+f.createVault(t, "short-lived"), f.owner.Token, nil)

	org := f.owner.OrgID.String()
	api.MustDo(http.StatusOK, "PATCH", "/orgs/"+org, f.owner.Token, map[string]any{"name": "Renamed Org"})
	colleague := f.member(t, "Cole Colleague", "developer", "", "")
	api.MustDo(http.StatusOK, "PUT", "/orgs/"+org+"/members/"+colleague.ID.String(), f.owner.Token, map[string]any{"role": "viewer"})
	api.MustDo(http.StatusNoContent, "DELETE", "/orgs/"+org+"/members/"+colleague.ID.String(), f.owner.Token, nil)
	var tok struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	api.MustDo(http.StatusCreated, "POST", "/envs/"+f.envID+"/tokens", f.owner.Token, map[string]any{"name": "ci"}).Decode(t, &tok)
	api.MustDo(http.StatusOK, "GET", "/token/secrets", tok.Token, nil)
	api.MustDo(http.StatusNoContent, "DELETE", "/tokens/"+tok.ID, f.owner.Token, nil)
	var inv struct {
		ID string `json:"id"`
	}
	api.MustDo(http.StatusCreated, "POST", "/orgs/"+org+"/invites", f.owner.Token, map[string]any{"email": "revoked@example.test", "role": "viewer"}).Decode(t, &inv)
	api.MustDo(http.StatusNoContent, "DELETE", "/orgs/"+org+"/invites/"+inv.ID, f.owner.Token, nil)
	api.MustDo(http.StatusCreated, "POST", "/orgs/"+org+"/invites", f.owner.Token, map[string]any{"email": "joiner@example.test", "role": "viewer"})
	api.MustDo(http.StatusCreated, "POST", "/auth/register", "", map[string]string{
		"email": "joiner@example.test", "password": apitest.TestPassword, "name": "Joiner",
		"invite_token": api.Email.WaitForToken(t, "joiner@example.test"),
	})

	var session struct {
		RefreshToken string `json:"refresh_token"`
	}
	api.MustDo(http.StatusOK, "POST", "/auth/login", "", map[string]string{"email": teammate.Email, "password": apitest.TestPassword}).Decode(t, &session)
	api.MustDo(http.StatusOK, "POST", "/auth/refresh", "", map[string]string{"refresh_token": session.RefreshToken}).Decode(t, &session)
	api.MustDo(http.StatusNoContent, "POST", "/auth/logout", "", map[string]string{"refresh_token": session.RefreshToken})
	// Someone who has registered and not yet verified asks for another link
	api.MustDo(http.StatusCreated, "POST", "/auth/register", "", map[string]string{
		"email": "unverified@example.test", "password": apitest.TestPassword, "name": "Unverified",
	})
	originalVerification := api.Email.WaitForToken(t, "unverified@example.test")
	api.MustDo(http.StatusAccepted, "POST", "/auth/resend-verification", "", map[string]string{"email": "unverified@example.test"})
	verification := waitForNewToken(t, api, "unverified@example.test", originalVerification)
	api.MustDo(http.StatusOK, "POST", "/auth/verify-email", "", map[string]string{"token": verification})

	// Last, because it signs the owner out everywhere (the access token keeps working briefly)
	previousToken := api.Email.WaitForToken(t, f.owner.Email)
	api.MustDo(http.StatusAccepted, "POST", "/auth/forgot-password", "", map[string]string{"email": f.owner.Email})
	resetToken := waitForNewToken(t, api, f.owner.Email, previousToken)
	api.MustDo(http.StatusOK, "POST", "/auth/reset-password", "", map[string]string{"token": resetToken, "new_password": apitest.TestPassword + "-reset"})

	var page auditPage
	api.MustDo(http.StatusOK, "GET", "/audit?limit=200", f.owner.Token, nil).Decode(t, &page)

	seen := map[string]auditEvent{}
	for _, e := range page.Data {
		if _, ok := seen[e.Action]; !ok {
			seen[e.Action] = e
		}
	}
	// Account events belong to no organization, so only the account they are about sees them
	rows, err := api.Pool.Query(context.Background(), `SELECT DISTINCT action FROM audit_logs WHERE user_id <> $1 AND action LIKE 'user.%'`, f.owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	others, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range others {
		if _, ok := seen[action]; !ok {
			seen[action] = auditEvent{}
		}
	}

	var missing []string
	for _, action := range audit.Actions {
		// Written only by "keys accept-audit-gap", never by the API (see audit/gap_integration_test.go)
		if action == audit.ActionAuditGapAccepted {
			continue
		}
		if _, ok := seen[action]; !ok {
			missing = append(missing, action)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("actions never recorded: %v", missing)
	}

	checks := map[string]string{
		audit.ActionMemberRoleChanged: teammate.Email,
		audit.ActionVaultUpdated:      "payments-core",
		audit.ActionEnvDeleted:        "scratch",
		audit.ActionLoginFailure:      f.owner.Email,
	}
	for action, target := range checks {
		if got := seen[action].TargetName; got == nil || *got != target {
			t.Errorf("%s target name: want %q, got %v", action, target, got)
		}
	}
	if v := seen[audit.ActionEnvDeleted].VaultName; v == nil || *v != "payments-core" {
		t.Errorf("env.deleted vault name: got %v", v)
	}
}
