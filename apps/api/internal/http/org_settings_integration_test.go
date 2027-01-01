package http_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/apitest"
)

// confirmTwoFactor gives a user a confirmed two-factor enrollment without the enrollment flow.
func confirmTwoFactor(t *testing.T, api *apitest.Server, userID uuid.UUID) {
	t.Helper()
	if _, err := api.Pool.Exec(context.Background(),
		`INSERT INTO user_mfa (user_id, encrypted_secret, kek_version, enabled_at) VALUES ($1, '\x00', 1, now())`, userID); err != nil {
		t.Fatal(err)
	}
}

func count(t *testing.T, api *apitest.Server, query string, args ...any) (n int) {
	t.Helper()
	if err := api.Pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestOrganizationTwoFactorSetting(t *testing.T) {
	f := newFixture(t)
	org := "/orgs/" + f.owner.OrgID.String()
	admin := f.member(t, "Ada Admin", "admin", "", "")
	dev := f.member(t, "Dee Developer", "developer", "", "")
	outsider := f.api.CreateUser("Oscar Outsider")
	on := map[string]any{"require_mfa": true}
	events := `SELECT count(*) FROM audit_logs WHERE action LIKE 'org.%'`

	f.api.MustDo(http.StatusBadRequest, "PATCH", org, f.owner.Token, map[string]any{})
	f.api.MustDo(http.StatusNotFound, "PATCH", org, outsider.Token, on)
	f.api.MustDo(http.StatusForbidden, "PATCH", org, admin.Token, map[string]any{"name": "Taken", "require_mfa": false})
	f.api.MustDo(http.StatusConflict, "PATCH", org, f.owner.Token, map[string]any{"name": "Taken", "require_mfa": true})
	f.api.MustDo(http.StatusOK, "PATCH", org, f.owner.Token, map[string]any{"require_mfa": false})
	if n := count(t, f.api, events); n != 0 {
		t.Fatalf("refusals and no-ops wrote %d entries", n)
	}

	confirmTwoFactor(t, f.api, f.owner.ID)
	f.api.MustDo(http.StatusOK, "PATCH", org, f.owner.Token, map[string]any{"name": "Acme", "require_mfa": true})
	if n := count(t, f.api, events); n != 2 {
		t.Fatalf("want a rename and a policy entry, got %d", n)
	}

	var list []map[string]json.RawMessage
	f.api.MustDo(http.StatusOK, "GET", "/orgs", dev.Token, nil).Decode(t, &list)
	blocked := 0
	for _, o := range list {
		if string(o["mfa_blocked"]) == "true" {
			blocked++
			if len(o) != 5 {
				t.Fatalf("blocked entry shows %v", o)
			}
		} else if len(o) != 9 {
			t.Fatalf("open entry lacks fields: %v", o)
		}
	}
	if blocked != 1 || len(list) != 2 {
		t.Fatalf("unexpected organizations: %v", list)
	}

	for _, req := range []struct{ method, path string }{
		{"GET", org}, {"GET", org + "/members"}, {"GET", org + "/invites"},
		{"DELETE", org + "/invites/" + uuid.NewString()},
		{"DELETE", org + "/members/" + dev.ID.String()},
	} {
		for _, token := range []string{admin.Token, dev.Token} {
			f.api.MustDo(http.StatusForbidden, req.method, req.path, token, nil)
		}
		f.api.MustDo(http.StatusNotFound, req.method, req.path, outsider.Token, nil)
	}
	f.api.MustDo(http.StatusForbidden, "PATCH", org, admin.Token, map[string]any{"name": "No"})

	// Accepting is allowed and answers with the discovery shape
	f.api.MustDo(http.StatusCreated, "POST", org+"/invites", f.owner.Token, map[string]any{"email": outsider.Email, "role": "viewer"})
	f.api.MustDo(http.StatusCreated, "POST", org+"/invites", f.owner.Token, map[string]any{"email": outsider.Email, "role": "viewer"})
	if n := count(t, f.api, `SELECT count(*) FROM audit_logs WHERE action = 'invite.created' AND metadata->>'replaced' = 'true'`); n != 1 {
		t.Fatalf("want one replacing invitation, got %d", n)
	}
	var joined map[string]json.RawMessage
	f.api.MustDo(http.StatusOK, "POST", "/invites/accept", outsider.Token,
		map[string]string{"token": f.api.Email.WaitForToken(t, outsider.Email)}).Decode(t, &joined) // guard:allow (scanner false positive: no value here)
	if len(joined) != 5 || string(joined["mfa_blocked"]) != "true" {
		t.Fatalf("unexpected answer to a blocked new member: %v", joined)
	}
}

func TestOrganizationChangesNeedTheirAuditEntry(t *testing.T) {
	f := newFixture(t)
	org := "/orgs/" + f.owner.OrgID.String()
	dev := f.member(t, "Dee Developer", "developer", f.vaultID, "developer")
	var invite idResponse
	f.api.MustDo(http.StatusCreated, "POST", org+"/invites", f.owner.Token, map[string]any{"email": "a@example.test", "role": "viewer"}).Decode(t, &invite)
	joiner := f.api.CreateUser("Jo Joiner")
	f.api.MustDo(http.StatusCreated, "POST", org+"/invites", f.owner.Token, map[string]any{"email": joiner.Email, "role": "viewer"})
	token := f.api.Email.WaitForToken(t, joiner.Email)
	confirmTwoFactor(t, f.api, f.owner.ID)

	const state = `SELECT
		(SELECT count(*) FROM organizations WHERE name = 'Renamed' OR require_mfa) +
		100 * (SELECT count(*) FROM user_organizations) +
		10000 * (SELECT count(*) FROM vault_members) +
		1000000 * (SELECT count(*) FROM organization_invites WHERE revoked_at IS NULL AND accepted_at IS NULL) +
		100000000 * (SELECT count(*) FROM user_organizations WHERE role = 'admin')`
	before := count(t, f.api, state)
	if _, err := f.api.Pool.Exec(context.Background(), `UPDATE audit_chain SET head_mac = sha256('x')`); err != nil {
		t.Fatal(err)
	}
	sent := f.api.Email.Count("b@example.test")
	member := org + "/members/" + dev.ID.String()
	for _, req := range []struct {
		method, path, token string
		body                any
	}{
		{"PATCH", org, f.owner.Token, map[string]any{"name": "Renamed", "require_mfa": true}},
		{"PUT", member, f.owner.Token, map[string]any{"role": "admin"}},
		{"DELETE", member, f.owner.Token, nil},
		{"POST", org + "/invites", f.owner.Token, map[string]any{"email": "b@example.test", "role": "viewer"}},
		{"DELETE", org + "/invites/" + invite.ID, f.owner.Token, nil},
		{"POST", "/invites/accept", joiner.Token, map[string]string{"token": token}},
	} {
		var refused struct {
			Error string `json:"error"`
		}
		f.api.MustDo(http.StatusServiceUnavailable, req.method, req.path, req.token, req.body).Decode(t, &refused)
		if refused.Error != "audit_unavailable" {
			t.Fatalf("%s %s: %s", req.method, req.path, refused.Error)
		}
		if after := count(t, f.api, state); after != before {
			t.Fatalf("%s %s changed the database: %d, was %d", req.method, req.path, after, before)
		}
	}
	if f.api.Email.Count("b@example.test") != sent {
		t.Fatal("an invitation was emailed although it was not created")
	}
}
