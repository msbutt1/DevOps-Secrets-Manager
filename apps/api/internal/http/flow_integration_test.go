package http_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/apitest"
)

type tokenPair struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
}

func TestAuthLifecycle(t *testing.T) {
	api := apitest.New(t)
	email := "grace@example.test"

	api.MustDo(http.StatusCreated, "POST", "/auth/register", "", map[string]string{"email": email, "password": apitest.TestPassword, "name": "Grace Hopper"})
	api.MustDo(http.StatusConflict, "POST", "/auth/register", "", map[string]string{"email": email, "password": apitest.TestPassword, "name": "Grace Again"})
	api.MustDo(http.StatusBadRequest, "POST", "/auth/register", "", map[string]string{"email": "", "password": "x", "name": "x"})

	// Unverified accounts cannot log in.
	api.MustDo(http.StatusForbidden, "POST", "/auth/login", "", map[string]string{"email": email, "password": apitest.TestPassword})

	token := api.Email.WaitForToken(t, email)
	api.MustDo(http.StatusBadRequest, "POST", "/auth/verify-email", "", map[string]string{"token": "not-a-token"})
	api.MustDo(http.StatusOK, "POST", "/auth/verify-email", "", map[string]string{"token": token})
	api.MustDo(http.StatusBadRequest, "POST", "/auth/verify-email", "", map[string]string{"token": token}) // single use

	api.MustDo(http.StatusUnauthorized, "POST", "/auth/login", "", map[string]string{"email": email, "password": "wrong-password"})

	var first tokenPair
	api.MustDo(http.StatusOK, "POST", "/auth/login", "", map[string]string{"email": email, "password": apitest.TestPassword}).Decode(t, &first)
	if first.AccessToken == "" || first.RefreshToken == "" || first.ExpiresIn != 900 {
		t.Fatalf("unexpected tokens: %+v", first)
	}
	api.MustDo(http.StatusOK, "GET", "/auth/me", first.AccessToken, nil)
	api.MustDo(http.StatusUnauthorized, "GET", "/auth/me", "garbage", nil)

	// Refresh rotates the refresh token; the old one stops working.
	var second tokenPair
	api.MustDo(http.StatusOK, "POST", "/auth/refresh", "", map[string]string{"refresh_token": first.RefreshToken}).Decode(t, &second)
	if second.RefreshToken == first.RefreshToken {
		t.Fatal("refresh token was not rotated")
	}
	api.MustDo(http.StatusUnauthorized, "POST", "/auth/refresh", "", map[string]string{"refresh_token": first.RefreshToken})
	api.MustDo(http.StatusOK, "GET", "/auth/me", second.AccessToken, nil)

	// Logout revokes the refresh token.
	api.MustDo(http.StatusNoContent, "POST", "/auth/logout", "", map[string]string{"refresh_token": second.RefreshToken})
	api.MustDo(http.StatusUnauthorized, "POST", "/auth/refresh", "", map[string]string{"refresh_token": second.RefreshToken})

	// Change password: the old password stops working.
	var third tokenPair
	api.MustDo(http.StatusOK, "POST", "/auth/login", "", map[string]string{"email": email, "password": apitest.TestPassword}).Decode(t, &third)
	api.MustDo(http.StatusBadRequest, "POST", "/auth/change-password", third.AccessToken, map[string]string{"current_password": "wrong", "new_password": "Another-Passw0rd!"})
	api.MustDo(http.StatusOK, "POST", "/auth/change-password", third.AccessToken, map[string]string{"current_password": apitest.TestPassword, "new_password": "Another-Passw0rd!"})
	api.MustDo(http.StatusUnauthorized, "POST", "/auth/login", "", map[string]string{"email": email, "password": apitest.TestPassword})
	api.MustDo(http.StatusOK, "POST", "/auth/login", "", map[string]string{"email": email, "password": "Another-Passw0rd!"}) // guard:allow (not a real secret)
}

// TestSecretLifecycleIsAudited walks a team through the main flow and checks that the audit log
// tells the same story, in order.
func TestSecretLifecycleIsAudited(t *testing.T) {
	api := apitest.New(t)
	owner := api.CreateUser("Olga Owner")
	oncall := api.CreateUser("Omar Oncall")
	api.AddToOrg(oncall, owner.OrgID, "developer")

	var vault idResponse
	api.MustDo(http.StatusCreated, "POST", "/vaults", owner.Token, map[string]any{"name": "checkout"}).Decode(t, &vault)
	var env idResponse
	api.MustDo(http.StatusCreated, "POST", "/vaults/"+vault.ID+"/envs", owner.Token, map[string]any{"name": "production"}).Decode(t, &env)
	var secret idResponse
	api.MustDo(http.StatusCreated, "POST", "/envs/"+env.ID+"/secrets", owner.Token, map[string]any{"key_name": "PAYMENT_KEY", "value": "v1"}).Decode(t, &secret)

	api.MustDo(http.StatusCreated, "POST", "/vaults/"+vault.ID+"/members", owner.Token, map[string]any{"email": oncall.Email, "role": "viewer"})
	api.MustDo(http.StatusForbidden, "POST", "/secrets/"+secret.ID+"/reveal", oncall.Token, nil)
	api.MustDo(http.StatusOK, "PUT", "/vaults/"+vault.ID+"/members/"+oncall.ID.String(), owner.Token, map[string]any{"role": "oncall"})

	var reveal struct {
		Value string `json:"value"`
	}
	api.MustDo(http.StatusOK, "POST", "/secrets/"+secret.ID+"/reveal", oncall.Token, nil).Decode(t, &reveal)
	if reveal.Value != "v1" {
		t.Fatalf("revealed %q", reveal.Value)
	}
	api.MustDo(http.StatusForbidden, "PUT", "/secrets/"+secret.ID, oncall.Token, map[string]any{"value": "v2"})
	api.MustDo(http.StatusOK, "PUT", "/secrets/"+secret.ID, owner.Token, map[string]any{"value": "v2"})
	api.MustDo(http.StatusNoContent, "DELETE", "/secrets/"+secret.ID, owner.Token, nil)
	api.MustDo(http.StatusNotFound, "POST", "/secrets/"+secret.ID+"/reveal", owner.Token, nil)

	var page auditPage
	api.MustDo(http.StatusOK, "GET", "/audit?vaultId="+vault.ID, owner.Token, nil).Decode(t, &page)
	var got []string
	for i := len(page.Data) - 1; i >= 0; i-- { // oldest first
		e := page.Data[i]
		got = append(got, e.Action+" by "+e.UserEmail)
	}
	want := []string{
		"vault.created by " + owner.Email,
		"env.created by " + owner.Email,
		"secret.created by " + owner.Email,
		"member.added by " + owner.Email,
		"member.role_changed by " + owner.Email,
		"secret.revealed by " + oncall.Email,
		"secret.updated by " + owner.Email,
		"secret.deleted by " + owner.Email,
	}
	if len(got) != len(want) {
		t.Fatalf("audit trail:\n got %v\nwant %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("audit trail step %d: got %q, want %q\nfull: %v", i, got[i], want[i], got)
		}
	}
}

// TestRegistrationIsAtomic makes the organization insert fail and checks that no user or
// verification token is left behind, so the email can be registered again later.
func TestRegistrationIsAtomic(t *testing.T) {
	api := apitest.New(t)
	ctx := context.Background()
	if _, err := api.Pool.Exec(ctx, `
		CREATE FUNCTION fail_org_insert() RETURNS trigger AS $$ BEGIN RAISE EXCEPTION 'boom'; END $$ LANGUAGE plpgsql;
		CREATE TRIGGER fail_org BEFORE INSERT ON organizations FOR EACH ROW EXECUTE FUNCTION fail_org_insert();`); err != nil {
		t.Fatal(err)
	}

	body := map[string]string{"email": "atomic@example.test", "password": apitest.TestPassword, "name": "Atomic"}
	api.MustDo(http.StatusInternalServerError, "POST", "/auth/register", "", body)

	var users int
	if err := api.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE email = 'atomic@example.test'`).Scan(&users); err != nil {
		t.Fatal(err)
	}
	if users != 0 {
		t.Fatalf("failed registration left %d user rows behind", users)
	}

	if _, err := api.Pool.Exec(ctx, `DROP TRIGGER fail_org ON organizations`); err != nil {
		t.Fatal(err)
	}
	api.MustDo(http.StatusCreated, "POST", "/auth/register", "", body)
}

func TestEmailAddressesAreCaseInsensitive(t *testing.T) {
	api := apitest.New(t)
	api.MustDo(http.StatusCreated, "POST", "/auth/register", "", map[string]string{"email": "  Mixed.Case@Example.TEST ", "password": apitest.TestPassword, "name": "Mixed"})
	api.MustDo(http.StatusConflict, "POST", "/auth/register", "", map[string]string{"email": "mixed.case@example.test", "password": apitest.TestPassword, "name": "Dupe"})

	token := api.Email.WaitForToken(t, "mixed.case@example.test")
	api.MustDo(http.StatusOK, "POST", "/auth/verify-email", "", map[string]string{"token": token})
	api.Login("MIXED.CASE@example.test", apitest.TestPassword)

	owner := api.CreateUser("Case Owner")
	var vault idResponse
	api.MustDo(http.StatusCreated, "POST", "/vaults", owner.Token, map[string]any{"name": "case-vault"}).Decode(t, &vault)
	var user struct {
		ID string `json:"id"`
	}
	api.MustDo(http.StatusOK, "GET", "/auth/me", api.Login("mixed.case@example.test", apitest.TestPassword), nil).Decode(t, &user)
	if _, err := api.Pool.Exec(context.Background(), `INSERT INTO user_organizations (user_id, organization_id, role) VALUES ($1, $2, 'developer')`, user.ID, owner.OrgID); err != nil {
		t.Fatal(err)
	}
	api.MustDo(http.StatusCreated, "POST", "/vaults/"+vault.ID+"/members", owner.Token, map[string]any{"email": "Mixed.Case@EXAMPLE.test", "role": "viewer"})
}
