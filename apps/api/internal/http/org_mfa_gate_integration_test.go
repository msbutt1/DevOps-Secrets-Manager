package http_test

import (
	"context"
	"net/http"
	"testing"
)

func TestOrgMFAGateOnVaultRoutes(t *testing.T) {
	f := newFixture(t)
	if _, err := f.api.Pool.Exec(context.Background(), `UPDATE organizations SET require_mfa = TRUE`); err != nil {
		t.Fatal(err)
	}

	var refused struct {
		Error        string `json:"error"`
		Organization struct {
			ID string `json:"id"`
		} `json:"organization"`
	}
	for _, path := range []string{"/vaults/" + f.vaultID, "/envs/" + f.envID, "/envs/" + f.envID + "/secrets"} {
		f.api.MustDo(http.StatusForbidden, http.MethodGet, path, f.owner.Token, nil).Decode(t, &refused)
		if refused.Error != "org_mfa_required" || refused.Organization.ID != f.owner.OrgID.String() {
			t.Fatalf("%s: %+v", path, refused)
		}
	}
	f.api.MustDo(http.StatusForbidden, http.MethodPost, "/vaults", f.owner.Token,
		map[string]any{"name": "more", "organization_id": f.owner.OrgID})

	outsider := f.api.CreateUser("Oscar Outsider")
	f.api.MustDo(http.StatusNotFound, http.MethodGet, "/vaults/"+f.vaultID, outsider.Token, nil)
}
