package http_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestOrgMFAListsAndDashboardLeaveBlockedTeamsOut(t *testing.T) {
	f := newFixture(t)
	dev := f.member(t, "Dee Developer", "developer", f.vaultID, "developer")
	outsider := f.api.CreateUser("Oscar Outsider")
	var own idResponse
	f.api.MustDo(http.StatusCreated, "POST", "/vaults", dev.Token, map[string]any{"name": "personal", "organization_id": dev.OrgID}).Decode(t, &own)
	// An action of the developer's in the team, also as an older row without its organization
	f.api.MustDo(http.StatusCreated, "POST", "/envs/"+f.envID+"/secrets", dev.Token, map[string]any{"key_name": "TEAM_KEY", "value": "x"})
	require := func() {
		t.Helper()
		if _, err := f.api.Pool.Exec(context.Background(), `UPDATE organizations SET require_mfa = TRUE WHERE id = $1`, f.owner.OrgID); err != nil {
			t.Fatal(err)
		}
		if _, err := f.api.Pool.Exec(context.Background(), `UPDATE audit_logs SET organization_id = NULL WHERE action = 'secret.created'`); err != nil {
			t.Fatal(err)
		}
	}
	require()

	team := f.owner.OrgID.String()
	for _, path := range []string{"/vaults", "/stats", "/alerts", "/search?q=TEAM", "/health-map", "/audit"} {
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		f.api.MustDo(http.StatusForbidden, "GET", path+sep+"organizationId="+team, dev.Token, nil)
		f.api.MustDo(http.StatusOK, "GET", path+sep+"organizationId="+team, outsider.Token, nil)
		body := string(f.api.MustDo(http.StatusOK, "GET", path, dev.Token, nil).Body)
		for _, hidden := range []string{team, f.vaultID, f.envID, "TEAM_KEY", "payments-api"} {
			if strings.Contains(body, hidden) {
				t.Fatalf("%s discloses %s: %s", path, hidden, body)
			}
		}
	}
	for _, query := range []string{"vaultId=" + f.vaultID, "environmentId=" + f.envID} {
		f.api.MustDo(http.StatusForbidden, "GET", "/audit?"+query, dev.Token, nil)
		f.api.MustDo(http.StatusOK, "GET", "/audit?"+query, outsider.Token, nil)
	}

	var page auditPage
	f.api.MustDo(http.StatusOK, "GET", "/audit?action=secret.created", dev.Token, nil).Decode(t, &page)
	if page.Total != 0 {
		t.Fatalf("own events in a blocked team are still counted: %+v", page)
	}
	f.api.MustDo(http.StatusOK, "GET", "/audit?action=login.success", dev.Token, nil).Decode(t, &page)
	if page.Total == 0 {
		t.Fatal("account events should stay")
	}

	// With no organization named, a vault goes to one that does not block the caller
	var made struct {
		OrganizationID uuid.UUID `json:"organization_id"`
	}
	if _, err := f.api.Pool.Exec(context.Background(),
		`UPDATE user_organizations SET created_at = now() - interval '1 year' WHERE user_id = $1 AND organization_id = $2`, dev.ID, f.owner.OrgID); err != nil {
		t.Fatal(err)
	}
	f.api.MustDo(http.StatusCreated, "POST", "/vaults", dev.Token, map[string]any{"name": "default"}).Decode(t, &made)
	if made.OrganizationID != dev.OrgID {
		t.Fatalf("vault created in %s", made.OrganizationID)
	}
	f.api.MustDo(http.StatusForbidden, "POST", "/vaults", f.owner.Token, map[string]any{"name": "default"})
}
