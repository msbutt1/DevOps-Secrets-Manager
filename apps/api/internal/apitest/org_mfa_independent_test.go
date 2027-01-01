package apitest_test

import (
	"bytes"
	"fmt"
	"maps"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/apitest"
)

func requireOrgMFA(t *testing.T, r apitest.Response, id, name string) {
	t.Helper()
	requireError(t, r, 403, "org_mfa_required")
	var data struct {
		Organization struct{ ID, Name string }
		Message      string
	}
	r.Decode(t, &data)
	if data.Organization.ID != id || data.Organization.Name != name ||
		data.Message != name+" requires two-factor login. Turn it on in the console under Settings, then try again." ||
		r.Header.Get("Retry-After") != "" {
		t.Errorf("unexpected MFA gate response: %s", r.Body)
	}
}

func setOrgMFA(s *apitest.Server, owner apitest.User, enabled bool) apitest.Response {
	return s.Do("PATCH", "/orgs/"+owner.OrgID.String(), owner.Token, map[string]bool{"require_mfa": enabled})
}

func discoveryByID(t *testing.T, s *apitest.Server, token string) map[string]map[string]any {
	t.Helper()
	var entries []map[string]any
	s.MustDo(200, "GET", "/orgs", token, nil).Decode(t, &entries)
	out := make(map[string]map[string]any)
	for _, entry := range entries {
		id, _ := entry["id"].(string)
		if id == "" || out[id] != nil {
			t.Fatalf("invalid organization discovery response: %v", entries)
		}
		out[id] = entry
	}
	return out
}

func requireDiscovery(t *testing.T, row map[string]any, id, name, role string, required, blocked bool) {
	t.Helper()
	want := map[string]any{"id": id, "name": name, "role": role, "require_mfa": required, "mfa_blocked": blocked}
	if blocked && !maps.Equal(row, want) {
		t.Errorf("blocked organization must have exactly five discovery fields: %v", row)
	}
	if !blocked {
		for k, v := range want {
			if row[k] != v {
				t.Errorf("discovery %s=%v, want %v", k, row[k], v)
			}
		}
		for _, field := range []string{"member_count", "vault_count", "created_at", "updated_at"} {
			if row[field] == nil {
				t.Errorf("visible organization omitted %s", field)
			}
		}
	}
}

func sameDenial(t *testing.T, a, b apitest.Response) {
	t.Helper()
	if a.Status != b.Status || !bytes.Equal(a.Body, b.Body) {
		t.Errorf("distinguishable denial: (%d, %s) vs (%d, %s)", a.Status, a.Body, b.Status, b.Body)
	}
}

func TestOrgMFADirectRoutesAndNonDisclosure(t *testing.T) {
	s := apitest.New(t)
	owner := s.CreateUser("Team Owner")
	admin := s.CreateUser("Team Admin")
	viewer := s.CreateUser("Team Viewer")
	restricted := s.CreateUser("Restricted Viewer")
	outsider := s.CreateUser("Team Outsider")
	team := owner.OrgID.String()
	org := "/orgs/" + team
	s.MustDo(200, "PATCH", org, owner.Token, map[string]string{"name": "Restricted Team"})
	for _, member := range []struct {
		user apitest.User
		role string
	}{{admin, "admin"}, {viewer, "viewer"}, {restricted, "viewer"}} {
		s.AddToOrg(member.user, owner.OrgID, member.role)
	}
	v := makeAtomicVault(t, s, owner, "restricted-vault", "private-history")
	vault, env, secret := "/vaults/"+v.vault, "/envs/"+v.env, "/secrets/"+v.secret
	s.MustDo(200, "PUT", secret, owner.Token, map[string]string{"value": "private-current"})
	s.MustDo(201, "POST", vault+"/members", owner.Token, map[string]string{"email": viewer.Email, "role": "viewer"})
	s.MustDo(201, "POST", vault+"/members", owner.Token, map[string]string{"email": admin.Email, "role": "admin"})
	service := createAtomicToken(t, s, admin.Token, v.env, "still-authorized")
	inviteID, _ := makeAtomicInvite(t, s, owner, "unaccepted@example.test", "viewer")
	independentSetup(t, s, viewer)
	ownerMFA := independentEnable(t, s, owner, independentSetup(t, s, owner))
	requireDiscovery(t, discoveryByID(t, s, viewer.Token)[team], team, "Restricted Team", "viewer", false, false)
	requireStatus(t, setOrgMFA(s, owner, true), 200)

	orgRoutes := []requestCase{
		apiRequest("GET", org, "", nil), apiRequest("GET", org+"/members", "", nil),
		apiRequest("PATCH", org, "", map[string]string{"name": "Blocked Rename"}),
		apiRequest("PUT", org+"/members/"+restricted.ID.String(), "", map[string]string{"role": "developer"}),
		apiRequest("DELETE", org+"/members/"+restricted.ID.String(), "", nil),
		apiRequest("GET", org+"/invites", "", nil),
		apiRequest("POST", org+"/invites", "", map[string]string{"email": "blocked@example.test", "role": "viewer"}),
		apiRequest("DELETE", org+"/invites/"+inviteID, "", nil),
	}
	vaultRoutes := []requestCase{
		apiRequest("GET", vault, "", nil), apiRequest("PUT", vault, "", map[string]string{"name": "blocked-vault"}),
		apiRequest("DELETE", vault, "", nil), apiRequest("POST", vault+"/rotate-key", "", nil),
		apiRequest("GET", vault+"/envs", "", nil), apiRequest("POST", vault+"/envs", "", map[string]string{"name": "blocked-env"}),
		apiRequest("GET", env, "", nil), apiRequest("PUT", env, "", map[string]string{"name": "blocked-env"}),
		apiRequest("DELETE", env, "", nil), apiRequest("GET", vault+"/members", "", nil),
		apiRequest("POST", vault+"/members", "", map[string]string{"email": restricted.Email, "role": "viewer"}),
		apiRequest("PUT", vault+"/members/"+viewer.ID.String(), "", map[string]string{"role": "developer"}),
		apiRequest("DELETE", vault+"/members/"+viewer.ID.String(), "", nil),
		apiRequest("GET", env+"/secrets", "", nil), apiRequest("GET", secret+"/versions", "", nil),
		apiRequest("POST", env+"/secrets", "", map[string]string{"key_name": "BLOCKED", "value": "fixture"}),
		apiRequest("PUT", secret, "", map[string]string{"value": "fixture"}),
		apiRequest("DELETE", secret, "", nil), apiRequest("POST", secret+"/reveal", "", nil),
		apiRequest("POST", secret+"/versions/1/reveal", "", nil), apiRequest("POST", secret+"/versions/1/restore", "", nil),
		apiRequest("POST", env+"/export", "", nil),
		apiRequest("POST", env+"/import", "", map[string]any{"secrets": []map[string]string{{"key": "BLOCKED", "value": "fixture"}}}),
		apiRequest("GET", env+"/tokens", "", nil), apiRequest("POST", env+"/tokens", "", map[string]string{"name": "blocked-token"}),
		apiRequest("DELETE", "/tokens/"+service.ID, "", nil),
	}
	s.MustDo(204, "POST", "/auth/mfa/disable", owner.Token, map[string]string{"password": apitest.TestPassword, "code": ownerMFA.Recovery[0]})
	for _, group := range []struct {
		routes []requestCase
		vault  bool
	}{{orgRoutes, false}, {vaultRoutes, true}} {
		for _, req := range group.routes {
			t.Run(req.method+" "+req.path, func(t *testing.T) {
				req.token = outsider.Token
				baseline := req.send(s)
				requireError(t, baseline, 404, "not_found")
				if group.vault {
					req.token = restricted.Token // guard:allow (scanner false positive: no value here)
					sameDenial(t, req.send(s), baseline)
				}
				for _, user := range []apitest.User{owner, admin, viewer} {
					req.token = user.Token
					requireOrgMFA(t, req.send(s), team, "Restricted Team")
				}
			})
		}
	}
	create := map[string]string{"name": "blocked-create", "organization_id": team}
	requireError(t, s.Do("POST", "/vaults", outsider.Token, create), 403, "forbidden")
	requireOrgMFA(t, s.Do("POST", "/vaults", viewer.Token, create), team, "Restricted Team")
	requireError(t, s.Do("GET", vault, "", nil), 401, "unauthorized")
	requireError(t, s.Do("GET", "/vaults/malformed", viewer.Token, nil), 400, "invalid_request")
	if values := exportedValues(t, s.Do("GET", "/token/secrets", service.Token, nil)); !maps.Equal(values, map[string]string{"SHARED_KEY": "private-current"}) {
		t.Error("token created by blocked admin lost access or read unexpected values")
	}
	requireDiscovery(t, discoveryByID(t, s, viewer.Token)[team], team, "Restricted Team", "viewer", true, true)
	requireDiscovery(t, discoveryByID(t, s, owner.Token)[team], team, "Restricted Team", "owner", true, true)
	requireDiscovery(t, discoveryByID(t, s, admin.Token)[team], team, "Restricted Team", "admin", true, true)
	if discoveryByID(t, s, outsider.Token)[team] != nil {
		t.Error("outsider discovered the restricted team")
	}
}

func TestOrgMFAFilteredListsAuditAndCopy(t *testing.T) {
	s := apitest.New(t)
	owner := s.CreateUser("Scope Team Owner")
	member := s.CreateUser("Scope Team Member")
	outsider := s.CreateUser("Scope Outsider")
	team := owner.OrgID.String()
	s.MustDo(200, "PATCH", "/orgs/"+team, owner.Token, map[string]string{"name": "Sealed Team"})
	s.AddToOrg(member, owner.OrgID, "developer")
	open := makeAtomicVault(t, s, member, "open-scope", "open-fixture")
	closed := makeAtomicVault(t, s, owner, "sealed-scope", "sealed-fixture")
	s.MustDo(201, "POST", "/vaults/"+closed.vault+"/members", owner.Token, map[string]string{"email": member.Email, "role": "admin"})
	createAtomicSecret(t, s, owner.Token, closed.env, "SEALED_ONLY", "sealed-only-value")
	for _, id := range []string{open.secret, closed.secret} {
		independentSQL(t, s, "UPDATE secrets SET expires_at=now()-interval '1 day' WHERE id=$1", id)
		s.MustDo(200, "POST", "/secrets/"+id+"/reveal", member.Token, nil)
	}
	independentEnable(t, s, owner, independentSetup(t, s, owner))

	// Before switching on the policy, each organization contributes fixtures to
	// the lists and the member has already written their own audit events in both.
	var stats struct{ Vaults, Environments, Secrets int }
	s.MustDo(200, "GET", "/stats", member.Token, nil).Decode(t, &stats)
	if stats.Vaults != 2 || stats.Environments != 2 || stats.Secrets != 3 {
		t.Fatalf("unexpected baseline stats: %+v", stats)
	}
	requireStatus(t, setOrgMFA(s, owner, true), 200)

	for _, wiring := range []struct{ target, source string }{{open.env, closed.env}, {closed.env, open.env}} {
		t.Run("copy "+wiring.target, func(t *testing.T) {
			before := atomicSnapshot(t, s, "secrets", "secret_versions")
			requireOrgMFA(t, s.Do("POST", "/envs/"+wiring.target+"/copy-from", member.Token,
				map[string]any{"source_environment_id": wiring.source, "overwrite": true}), team, "Sealed Team")
			// Access refusals may be logged. The value rows must stay unchanged.
			after := atomicSnapshot(t, s, "secrets", "secret_versions")
			for _, table := range []string{"secrets", "secret_versions"} {
				if before[table] != after[table] {
					t.Errorf("denied copy changed %s", table)
				}
			}
		})
	}
	// Model pre-organization audit rows in this disposable database. No
	// writes that require a valid chain follow these legacy fixture inserts.
	independentSQL(t, s, `INSERT INTO audit_logs (user_id, action, resource_type, target_name, vault_id)
		VALUES ($1,'secret.revealed','secret','sealed-legacy-vault',$2)`, member.ID, closed.vault)
	independentSQL(t, s, `INSERT INTO audit_logs (user_id, action, resource_type, target_name, environment_id)
		VALUES ($1,'secret.revealed','secret','sealed-legacy-environment',$2)`, member.ID, closed.env)

	for _, c := range []struct{ path, params string }{
		{"/vaults", ""}, {"/stats", ""}, {"/search", "q=SHARED_KEY"}, {"/alerts", ""}, {"/health-map", ""},
	} {
		t.Run(c.path, func(t *testing.T) {
			query := func(extra string) string {
				if c.params == "" {
					if extra == "" {
						return c.path
					}
					return c.path + "?" + extra
				}
				if extra == "" {
					return c.path + "?" + c.params
				}
				return c.path + "?" + c.params + "&" + extra
			}
			requireOrgMFA(t, s.Do("GET", query("organizationId="+team), member.Token, nil), team, "Sealed Team")
			out := s.MustDo(200, "GET", query("organizationId="+team), outsider.Token, nil)
			empty := s.MustDo(200, "GET", query("organizationId="+uuid.NewString()), outsider.Token, nil)
			if !bytes.Equal(out.Body, empty.Body) {
				t.Errorf("outsider scope disclosed the team's data: %s", out.Body)
			}
			r := s.MustDo(200, "GET", query(""), member.Token, nil)
			rejectValueInBody(t, r, closed.vault, closed.env, closed.secret, "sealed-scope", "SEALED_ONLY")
			scoped := s.MustDo(200, "GET", query("organizationId="+member.OrgID.String()), member.Token, nil)
			if !bytes.Equal(r.Body, scoped.Body) {
				t.Errorf("unscoped response differs from open team: %s vs %s", r.Body, scoped.Body)
			}
			switch c.path {
			case "/stats":
				r.Decode(t, &stats)
				if stats.Vaults != 1 || stats.Secrets != 1 || stats.Environments != 1 {
					t.Errorf("stats included hidden rows: %+v", stats)
				}
			case "/health-map":
				var health struct {
					Total   int
					Secrets []struct {
						SecretID string `json:"secret_id"`
					}
				}
				r.Decode(t, &health)
				if health.Total != 1 || len(health.Secrets) != 1 || health.Secrets[0].SecretID != open.secret {
					t.Errorf("unexpected health map: %s", r.Body)
				}
			default:
				var rows []map[string]any
				r.Decode(t, &rows)
				if len(rows) != 1 || !bytes.Contains(r.Body, []byte(open.vault)) {
					t.Errorf("expected one visible row: %s", r.Body)
				}
			}
		})
	}
	for _, scope := range []string{"organizationId=" + team, "vaultId=" + closed.vault, "environmentId=" + closed.env} {
		requireOrgMFA(t, s.Do("GET", "/audit?"+scope, member.Token, nil), team, "Sealed Team")
		out := s.MustDo(200, "GET", "/audit?"+scope, outsider.Token, nil)
		var data struct {
			Total int
			Data  []any
		}
		out.Decode(t, &data)
		if data.Total != 0 || len(data.Data) != 0 {
			t.Errorf("outsider audit scope %s was not empty", scope)
		}
	}

	var p struct {
		Total   int
		Data    []struct{ ID string }
		HasMore bool `json:"has_more"`
	}
	s.MustDo(200, "GET", "/audit?action=secret.revealed&limit=1", member.Token, nil).Decode(t, &p)
	if p.Total != 1 || len(p.Data) != 1 || p.HasMore {
		t.Errorf("audit page included hidden events: %+v", p)
	}
	s.MustDo(200, "GET", "/audit?action=secret.revealed&limit=1&page=2", member.Token, nil).Decode(t, &p)
	if p.Total != 1 || len(p.Data) != 0 || p.HasMore {
		t.Errorf("second audit page included hidden events: %+v", p)
	}
	if account := s.MustDo(200, "GET", "/audit?action=user.registered", member.Token, nil); !bytes.Contains(account.Body, []byte(member.ID.String())) {
		t.Error("the member's own account event disappeared from audit")
	}
}

func TestOrgMFAPolicyLifecycleAndInvitations(t *testing.T) {
	s := apitest.New(t)
	owner := s.CreateUser("Lifecycle Team Owner")
	joiner := s.CreateUser("Lifecycle Joiner")
	admin := s.CreateUser("Lifecycle Admin")
	s.AddToOrg(admin, owner.OrgID, "admin")
	org, team := "/orgs/"+owner.OrgID.String(), owner.OrgID.String()
	s.MustDo(200, "PATCH", org, owner.Token, map[string]string{"name": "Lifecycle Team"})
	closed := makeAtomicVault(t, s, owner, "lifecycle-closed", "lifecycle-vault-value")
	open := makeAtomicVault(t, s, joiner, "lifecycle-open", "lifecycle-open-value")
	requireDiscovery(t, discoveryByID(t, s, owner.Token)[team], team, "Lifecycle Team", "owner", false, false)
	for _, body := range []any{map[string]any{}, map[string]any{"require_mfa": nil}, map[string]any{"name": nil}, map[string]bool{"unknown": true}} {
		requireError(t, s.Do("PATCH", org, owner.Token, body), 400, "invalid_request")
	}
	for _, policy := range []bool{true, false} {
		requireError(t, setOrgMFA(s, apitest.User{OrgID: owner.OrgID, Token: admin.Token}, policy), 403, "forbidden")
		requireError(t, s.Do("PATCH", org, admin.Token, map[string]any{"name": "Forbidden Rename", "require_mfa": policy}), 403, "forbidden")
	}
	requireStatus(t, s.Do("PATCH", org, admin.Token, map[string]string{"name": "Lifecycle Team"}), 200)
	requireError(t, setOrgMFA(s, owner, true), 409, "mfa_not_enabled")
	pendingOwner := independentSetup(t, s, owner)
	requireError(t, setOrgMFA(s, owner, true), 409, "mfa_not_enabled")
	ownerMFA := independentEnable(t, s, owner, pendingOwner)
	prior := atomicSnapshot(t, s, "organizations")
	requireStatus(t, setOrgMFA(s, owner, false), 200)
	requireSnapshot(t, s, prior, "organizations")
	requireStatus(t, setOrgMFA(s, owner, true), 200)
	prior = atomicSnapshot(t, s, "organizations")
	requireStatus(t, setOrgMFA(s, owner, true), 200)
	requireSnapshot(t, s, prior, "organizations")

	for _, person := range []struct {
		address, role string
		exists        bool
	}{{joiner.Email, "developer", true}, {"lifecycle-invited@example.test", "oncall", false}} {
		_, invite := makeAtomicInvite(t, s, owner, person.address, person.role)
		body := map[string]string{"token": invite}
		var lookup map[string]any
		s.MustDo(200, "POST", "/invites/lookup", "", body).Decode(t, &lookup)
		if lookup["account_exists"] != person.exists || lookup["role"] != person.role || lookup["organization_name"] != "Lifecycle Team" {
			t.Errorf("wrong invitation lookup: %v", lookup)
		}
		for _, field := range []string{"require_mfa", "mfa_blocked", "organization"} {
			if _, exists := lookup[field]; exists {
				t.Errorf("lookup exposed %s", field)
			}
		}
		token := joiner.Token
		if person.exists {
			var joined map[string]any
			s.MustDo(200, "POST", "/invites/accept", token, body).Decode(t, &joined)
			requireDiscovery(t, joined, team, "Lifecycle Team", person.role, true, true)
		} else {
			s.MustDo(201, "POST", "/auth/register", "", registration(person.address, invite))
			token = s.Login(person.address, apitest.TestPassword)
			if teams := discoveryByID(t, s, token); len(teams) != 1 {
				t.Errorf("invited registration provisioned %d teams", len(teams))
			}
		}
		requireDiscovery(t, discoveryByID(t, s, token)[team], team, "Lifecycle Team", person.role, true, true)
		requireOrgMFA(t, s.Do("GET", org, token, nil), team, "Lifecycle Team")
	}
	closedVault := "/vaults/" + closed.vault
	openVault := "/vaults/" + open.vault
	s.MustDo(201, "POST", closedVault+"/members", owner.Token, map[string]string{"email": joiner.Email, "role": "viewer"})
	// Login, refresh, and password change remain available while the team is gated.
	var session independentTokens
	s.MustDo(200, "POST", "/auth/login", "", map[string]string{"email": joiner.Email, "password": apitest.TestPassword}).Decode(t, &session)
	s.MustDo(200, "POST", "/auth/refresh", "", map[string]string{"refresh_token": session.Refresh}).Decode(t, &session)
	joiner.Token = session.Access
	var me struct{ Organizations []map[string]any }
	s.MustDo(200, "GET", "/auth/me", joiner.Token, nil).Decode(t, &me)
	found := false
	for _, row := range me.Organizations {
		if row["id"] == team {
			found = true
			if !maps.Equal(row, map[string]any{"id": team, "name": "Lifecycle Team", "role": "developer"}) {
				t.Errorf("unexpected /auth/me organization: %v", row)
			}
		}
	}
	if !found {
		t.Error("/auth/me omitted the blocked team")
	}
	s.MustDo(200, "GET", "/auth/sessions", joiner.Token, nil)
	s.MustDo(200, "POST", "/auth/change-password", joiner.Token, map[string]string{"current_password": apitest.TestPassword, "new_password": apitest.TestPassword + "-changed"})
	var setup independentMFA
	s.MustDo(200, "POST", "/auth/mfa/setup", joiner.Token, map[string]string{"password": apitest.TestPassword + "-changed"}).Decode(t, &setup)
	requireOrgMFA(t, s.Do("GET", closedVault, joiner.Token, nil), team, "Lifecycle Team")
	s.MustDo(200, "GET", openVault, joiner.Token, nil)
	mfa := independentEnable(t, s, joiner, setup)
	s.MustDo(200, "GET", closedVault, joiner.Token, nil)
	requireError(t, s.Do("POST", closedVault+"/rotate-key", joiner.Token, nil), 403, "forbidden")
	s.MustDo(204, "POST", "/auth/mfa/disable", joiner.Token, map[string]string{"password": apitest.TestPassword + "-changed", "code": mfa.Recovery[0]})
	requireOrgMFA(t, s.Do("GET", closedVault, joiner.Token, nil), team, "Lifecycle Team")
	s.MustDo(200, "GET", openVault, joiner.Token, nil)
	// Operator recovery closes access on the same session as well.
	s.MustDo(200, "POST", "/auth/mfa/setup", joiner.Token, map[string]string{"password": apitest.TestPassword + "-changed"}).Decode(t, &setup)
	independentEnable(t, s, joiner, setup)
	keys := independentKeys{bin: independentBuildKeys(t), server: s, key: apitest.TestKEK, version: 1}
	keys.mustRun(t, "disable-mfa", joiner.Email)
	requireOrgMFA(t, s.Do("GET", closedVault, joiner.Token, nil), team, "Lifecycle Team")
	s.MustDo(200, "GET", openVault, joiner.Token, nil)
	s.MustDo(204, "POST", "/auth/logout", "", map[string]string{"refresh_token": session.Refresh})

	s.MustDo(204, "POST", "/auth/mfa/disable", owner.Token, map[string]string{"password": apitest.TestPassword, "code": ownerMFA.Recovery[0]})
	for _, required := range []bool{false, true} {
		requireOrgMFA(t, setOrgMFA(s, owner, required), team, "Lifecycle Team")
	}
	independentEnable(t, s, owner, independentSetup(t, s, owner))
	requireStatus(t, setOrgMFA(s, owner, false), 200)
	s.MustDo(200, "GET", closedVault, joiner.Token, nil)
}

// Both transactions start while the user row is locked. The disable request
// queues first, so the subsequent policy request must see the removed factor.
func TestOrgMFAPolicyRechecksConcurrentDisable(t *testing.T) {
	s := apitest.New(t)
	owner := s.CreateUser("Concurrent Policy Owner")
	mfa := independentEnable(t, s, owner, independentSetup(t, s, owner))
	tx := lockAtomicRow(t, s, "SELECT 1 FROM users WHERE id=$1 FOR NO KEY UPDATE", owner.ID)
	disable := asyncAtomicRequest(t, s, apiRequest("POST", "/auth/mfa/disable", owner.Token, map[string]string{
		"password": apitest.TestPassword, "code": mfa.Recovery[0],
	}))
	waitAtomicLocks(t, s, 1)
	toggle := asyncAtomicRequest(t, s, apiRequest("PATCH", "/orgs/"+owner.OrgID.String(), owner.Token, map[string]bool{"require_mfa": true}))
	waitAtomicLocks(t, s, 2)
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, awaitAtomicResponse(t, disable, 5*time.Second), 204)
	requireError(t, awaitAtomicResponse(t, toggle, 5*time.Second), 409, "mfa_not_enabled")
	row := discoveryByID(t, s, owner.Token)[owner.OrgID.String()]
	if row["require_mfa"] != false {
		t.Errorf("concurrent disable left policy enabled: %s", fmt.Sprint(row))
	}
}

func TestOrgMFADefaultVaultTeamSkipsBlockedMembership(t *testing.T) {
	s := apitest.New(t)
	owner, dual := s.CreateUser("Blocked Default Owner"), s.CreateUser("Two Team Member")
	org := "/orgs/" + owner.OrgID.String()
	s.MustDo(200, "PATCH", org, owner.Token, map[string]string{"name": "Blocked Default Team"})
	s.AddToOrg(dual, owner.OrgID, "developer")
	independentSQL(t, s, "UPDATE user_organizations SET created_at=now()-interval '1 day' WHERE user_id=$1 AND organization_id=$2", dual.ID, owner.OrgID)
	independentEnable(t, s, owner, independentSetup(t, s, owner))
	requireStatus(t, setOrgMFA(s, owner, true), 200)
	var vault struct{ ID string }
	s.MustDo(201, "POST", "/vaults", dual.Token, map[string]string{"name": "default-open-team"}).Decode(t, &vault)
	var orgID string
	if err := s.Pool.QueryRow(t.Context(), "SELECT organization_id FROM vaults WHERE id=$1", vault.ID).Scan(&orgID); err != nil || orgID != dual.OrgID.String() {
		t.Errorf("default vault went to organization %q, want %s: %v", orgID, dual.OrgID, err)
	}
	address := "only-blocked-team@example.test"
	_, invite := makeAtomicInvite(t, s, owner, address, "developer")
	s.MustDo(201, "POST", "/auth/register", "", registration(address, invite))
	token := s.Login(address, apitest.TestPassword)
	requireOrgMFA(t, s.Do("POST", "/vaults", token, map[string]string{"name": "default-blocked-team"}), owner.OrgID.String(), "Blocked Default Team")
}

func TestOrgMFASearchAndAlertLimitsApplyAfterFiltering(t *testing.T) {
	s := apitest.New(t)
	owner, member := s.CreateUser("Limit Team Owner"), s.CreateUser("Limit Team Member")
	s.AddToOrg(member, owner.OrgID, "developer")
	open := makeAtomicVault(t, s, member, "visible-limit-vault", "visible-value")
	closed := makeAtomicVault(t, s, owner, "hidden-limit-vault", "hidden-value")
	s.MustDo(201, "POST", "/vaults/"+closed.vault+"/members", owner.Token, map[string]string{"email": member.Email, "role": "viewer"})
	independentSQL(t, s, "UPDATE secrets SET expires_at=now()+interval '1 day' WHERE id=$1", open.secret)
	rows := make([]map[string]string, 51)
	for i := range rows {
		rows[i] = map[string]string{"key": fmt.Sprintf("SHARED_KEY_HIDDEN_%02d", i), "value": "hidden-fixture"}
	}
	s.MustDo(200, "POST", "/envs/"+closed.env+"/import", owner.Token, map[string]any{"secrets": rows})
	independentSQL(t, s, "UPDATE secrets SET expires_at=now()-interval '1 day' WHERE environment_id=$1", closed.env)
	independentEnable(t, s, owner, independentSetup(t, s, owner))
	for _, path := range []string{"/search?q=SHARED_KEY", "/alerts"} {
		var list []map[string]any
		r := s.MustDo(200, "GET", path, member.Token, nil)
		r.Decode(t, &list)
		if len(list) != 50 {
			t.Errorf("%s precondition: got %d entries before the gate, want 50", path, len(list))
		}
	}
	requireStatus(t, setOrgMFA(s, owner, true), 200)
	for _, path := range []string{"/search?q=SHARED_KEY", "/alerts"} {
		var list []map[string]any
		r := s.MustDo(200, "GET", path, member.Token, nil)
		r.Decode(t, &list)
		if len(list) != 1 || !bytes.Contains(r.Body, []byte(open.vault)) {
			t.Errorf("%s did not retain the visible result after filtering: %s", path, r.Body)
		}
	}
}
