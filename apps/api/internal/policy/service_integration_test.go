package policy_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/policy"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/testutil"
)

func TestOrgMFAPolicy(t *testing.T) {
	ctx := context.Background()
	pool := testutil.NewDatabase(t)
	insert := func(sql string, args ...any) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := pool.QueryRow(ctx, sql, args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	user := insert(`INSERT INTO users (email, password_hash, name) VALUES ('member@example.test', 'x', 'Member') RETURNING id`)
	org := insert(`INSERT INTO organizations (name, require_mfa) VALUES ('Acme', TRUE) RETURNING id`)
	insert(`INSERT INTO user_organizations (user_id, organization_id, role) VALUES ($1, $2, 'developer') RETURNING user_id`, user, org)
	vault := insert(`INSERT INTO vaults (organization_id, name, encrypted_dek) VALUES ($1, 'granted', 'x') RETURNING id`, org)
	hidden := insert(`INSERT INTO vaults (organization_id, name, encrypted_dek) VALUES ($1, 'hidden', 'x') RETURNING id`, org)
	insert(`INSERT INTO vault_members (vault_id, user_id, role, added_by) VALUES ($1, $2, 'viewer', $2) RETURNING vault_id`, vault, user)

	session := insert(`INSERT INTO refresh_tokens (user_id, token_hash, token_family, expires_at)
		VALUES ($1, 'x', gen_random_uuid(), NOW() + INTERVAL '1 hour') RETURNING token_family`, user)
	// Turning two-factor login on below does not go through the API, so the session stays
	ctx = policy.WithSession(ctx, session)

	service := policy.NewPolicyService(pool)
	blockedList := func() (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM (`+policy.BlockedOrganizationsSQL("$1", "$2")+`) b`, user, policy.Session(ctx)).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	check := func(blocked bool) {
		t.Helper()
		_, vaultErr := service.VaultRole(ctx, user, vault)
		// An action the role does not allow is still answered with the requirement
		_, writeErr := service.CanOnVault(ctx, user, vault, policy.ActionVaultDelete)
		_, orgErr := service.CanOnOrg(ctx, user, org, policy.ActionOrgManage)
		for _, err := range []error{vaultErr, writeErr, orgErr} {
			if errors.Is(err, policy.ErrOrgMFARequired) != blocked || (!blocked && err != nil) {
				t.Fatalf("blocked %v: got %v", blocked, err)
			}
		}
		var details *policy.OrgMFARequiredError
		if blocked && (!errors.As(vaultErr, &details) || details.OrganizationID != org || details.OrganizationName != "Acme") {
			t.Fatalf("details: %+v", details)
		}
		if want := map[bool]int{true: 1}[blocked]; blockedList() != want {
			t.Fatalf("blocked %v: list has %d", blocked, blockedList())
		}
		// No role on the vault: the same answer either way
		if _, err := service.VaultRole(ctx, user, hidden); !errors.Is(err, policy.ErrVaultNotFound) {
			t.Fatalf("hidden vault: %v", err)
		}
	}

	check(true)
	insert(`INSERT INTO user_mfa (user_id, encrypted_secret, kek_version) VALUES ($1, 'x', 1) RETURNING user_id`, user)
	check(true) // a pending setup
	insert(`UPDATE user_mfa SET enabled_at = NOW() RETURNING user_id`)
	check(false)
	insert(`UPDATE user_mfa SET enabled_at = NULL RETURNING user_id`)
	insert(`UPDATE organizations SET require_mfa = FALSE RETURNING id`)
	check(false)

	// With the requirement on, a revoked session and no session at all are blocked
	insert(`UPDATE organizations SET require_mfa = TRUE RETURNING id`)
	insert(`UPDATE user_mfa SET enabled_at = NOW() RETURNING user_id`)
	check(false)
	live := ctx
	ctx = context.Background()
	check(true)
	ctx = live
	// An expired session cannot be signed out, so it does not count either
	insert(`UPDATE refresh_tokens SET expires_at = NOW() - INTERVAL '1 second' RETURNING id`)
	check(true)
	insert(`UPDATE refresh_tokens SET expires_at = NOW() + INTERVAL '1 hour' RETURNING id`)
	check(false)
	insert(`UPDATE refresh_tokens SET revoked_at = NOW() RETURNING id`)
	check(true)
	insert(`UPDATE organizations SET require_mfa = FALSE RETURNING id`)
	check(false)
}
