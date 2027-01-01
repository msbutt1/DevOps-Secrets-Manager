package apitest_test

import (
	"testing"
	"time"

	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/apitest"
)

var adminAtomicTables = []string{
	"organizations", "user_organizations", "organization_invites",
	"vaults", "vault_members", "environments", "secrets", "secret_versions", "service_tokens",
}

func makeAtomicInvite(t *testing.T, s *apitest.Server, owner apitest.User, email, role string) (string, string) {
	t.Helper()
	var invite struct{ ID string }
	s.MustDo(201, "POST", "/orgs/"+owner.OrgID.String()+"/invites", owner.Token,
		map[string]string{"email": email, "role": role}).Decode(t, &invite)
	return invite.ID, s.Email.WaitForToken(t, email)
}

func TestAdminAtomicOrganizationsAndInvites(t *testing.T) {
	s := apitest.New(t)
	owner := s.CreateUser("Administration Owner")
	independentEnable(t, s, owner, independentSetup(t, s, owner))
	person := s.CreateUser("Administration Member")
	joiner := s.CreateUser("Administration Joiner")
	stranger := s.CreateUser("Administration Stranger")
	s.AddToOrg(person, owner.OrgID, "developer")
	v := makeAtomicVault(t, s, owner, "administration", "protected")
	s.MustDo(201, "POST", "/vaults/"+v.vault+"/members", owner.Token, map[string]string{"email": person.Email, "role": "viewer"})
	org := "/orgs/" + owner.OrgID.String()
	revokeID, _ := makeAtomicInvite(t, s, owner, "admin-revoke@example.test", "viewer")
	_, replacement := makeAtomicInvite(t, s, owner, "admin-replace@example.test", "viewer")
	_, accept := makeAtomicInvite(t, s, owner, joiner.Email, "oncall")
	for _, c := range []struct {
		name    string
		req     requestCase
		status  int
		actions []string
		actor   string
		late    string
		mail    string
	}{
		{"enable policy", apiRequest("PATCH", org, owner.Token, map[string]any{"require_mfa": true}), 200, []string{"org.mfa_requirement_enabled"}, owner.ID.String(), "", ""},
		{"disable policy", apiRequest("PATCH", org, owner.Token, map[string]any{"require_mfa": false}), 200, []string{"org.mfa_requirement_disabled"}, owner.ID.String(), "", ""},
		{"rename", apiRequest("PATCH", org, owner.Token, map[string]string{"name": "Renamed Administration"}), 200, []string{"org.updated"}, owner.ID.String(), "", ""},
		{"combined rename and enable", apiRequest("PATCH", org, owner.Token, map[string]any{"name": "Combined Administration", "require_mfa": true}), 200, []string{"org.updated", "org.mfa_requirement_enabled"}, owner.ID.String(), "org.mfa_requirement_enabled", ""},
		{"change organization role", apiRequest("PUT", org+"/members/"+person.ID.String(), owner.Token, map[string]string{"role": "viewer"}), 200, []string{"org.member_role_changed"}, owner.ID.String(), "", ""},
		{"remove organization member with vault access", apiRequest("DELETE", org+"/members/"+person.ID.String(), owner.Token, nil), 204, []string{"org.member_removed"}, owner.ID.String(), "", ""},
		{"create invite", apiRequest("POST", org+"/invites", owner.Token, map[string]string{"email": "admin-new@example.test", "role": "viewer"}), 201, []string{"invite.created"}, owner.ID.String(), "", "admin-new@example.test"},
		{"replace invite", apiRequest("POST", org+"/invites", owner.Token, map[string]string{"email": "admin-replace@example.test", "role": "developer"}), 201, []string{"invite.created"}, owner.ID.String(), "", "admin-replace@example.test"},
		{"revoke invite", apiRequest("DELETE", org+"/invites/"+revokeID, owner.Token, nil), 204, []string{"invite.revoked"}, owner.ID.String(), "", ""},
		{"accept invite", apiRequest("POST", "/invites/accept", joiner.Token, map[string]string{"token": accept}), 200, []string{"invite.accepted"}, joiner.ID.String(), "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			count := s.Email.Count(c.mail)
			_, events := checkAtomicRequest(t, s, c.req, adminAtomicTables, func() func() {
				if c.late != "" {
					return rejectAuditAction(t, s, c.late, false)
				}
				return damageAuditHead(t, s)
			}, c.status, c.actions...)
			for _, event := range events {
				if event.User != c.actor || event.Token != "" || event.Org != owner.OrgID.String() {
					t.Errorf("wrong administrative audit attribution: %+v", event)
				}
			}
			if c.mail != "" {
				waitAtomicMail(t, s, c.mail, count)
			}
			switch c.name {
			case "enable policy", "disable policy", "combined rename and enable":
				var required bool
				if err := s.Pool.QueryRow(t.Context(), "SELECT require_mfa FROM organizations WHERE id=$1", owner.OrgID).Scan(&required); err != nil || required != (c.name != "disable policy") {
					t.Errorf("stored policy = %v: %v", required, err)
				}
			case "replace invite":
				requireStatus(t, s.Do("POST", "/invites/lookup", "", map[string]string{"token": replacement}), 404)
				var replaced bool
				if err := s.Pool.QueryRow(t.Context(), "SELECT (metadata->>'replaced')::boolean FROM audit_logs WHERE seq=(SELECT max(seq) FROM audit_logs)").Scan(&replaced); err != nil || !replaced {
					t.Errorf("replacement event omitted replaced=true: %v", err)
				}
			case "remove organization member with vault access":
				var count int
				if err := s.Pool.QueryRow(t.Context(), "SELECT count(*) FROM vault_members WHERE vault_id=$1 AND user_id=$2", v.vault, person.ID).Scan(&count); err != nil || count != 0 {
					t.Errorf("removed organization member retained vault access: %v", err)
				}
			}
		})
	}
	repair := damageAuditHead(t, s)
	before := atomicSnapshot(t, s, adminAtomicTables...)
	requireError(t, s.Do("PATCH", org, stranger.Token, map[string]string{"name": "unauthorized"}), 404, "not_found")
	requireSnapshot(t, s, before, adminAtomicTables...)
	repair()
	verifyAtomicChain(t, s)
}

func TestAdminAtomicVaultsEnvironmentsMembersAndRotation(t *testing.T) {
	s := apitest.New(t)
	owner := s.CreateUser("Vault Administration Owner")
	member := s.CreateUser("Vault Administration Member")
	s.AddToOrg(member, owner.OrgID, "developer")
	v := makeAtomicVault(t, s, owner, "vault-administration", "history-before-rotation")
	vault, env, secret := "/vaults/"+v.vault, "/envs/"+v.env, "/secrets/"+v.secret
	s.MustDo(200, "PUT", secret, owner.Token, map[string]string{"value": "current-before-rotation"})
	otherEnv := independentCreateNamed(t, s, vault+"/envs", owner.Token, "other-environment")
	otherSecret := createAtomicSecret(t, s, owner.Token, otherEnv, "OTHER", "second-environment-value")
	disposable := makeAtomicVault(t, s, owner, "delete-vault", "delete-vault-value")
	disposableEnv := independentCreateNamed(t, s, vault+"/envs", owner.Token, "delete-environment")
	createAtomicSecret(t, s, owner.Token, disposableEnv, "SOFT_DELETE", "delete-environment-value")
	for _, c := range []struct {
		name, action string
		req          requestCase
		status       int
	}{
		{"create vault", "vault.created", apiRequest("POST", "/vaults", owner.Token, map[string]string{"name": "new-vault", "organization_id": owner.OrgID.String()}), 201},
		{"update vault", "vault.updated", apiRequest("PUT", vault, owner.Token, map[string]string{"name": "changed-vault"}), 200},
		{"delete vault", "vault.deleted", apiRequest("DELETE", "/vaults/"+disposable.vault, owner.Token, nil), 204},
		{"create environment", "env.created", apiRequest("POST", vault+"/envs", owner.Token, map[string]string{"name": "created-environment"}), 201},
		{"update environment", "env.updated", apiRequest("PUT", env, owner.Token, map[string]string{"name": "changed-environment"}), 200},
		{"delete environment", "env.deleted", apiRequest("DELETE", "/envs/"+disposableEnv, owner.Token, nil), 204},
		{"add vault member", "member.added", apiRequest("POST", vault+"/members", owner.Token, map[string]string{"email": member.Email, "role": "viewer"}), 201},
		{"change vault member role", "member.role_changed", apiRequest("PUT", vault+"/members/"+member.ID.String(), owner.Token, map[string]string{"role": "developer"}), 200},
		{"remove vault member", "member.removed", apiRequest("DELETE", vault+"/members/"+member.ID.String(), owner.Token, nil), 204},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, events := checkAtomicRequest(t, s, c.req, adminAtomicTables, func() func() {
				return damageAuditHead(t, s)
			}, c.status, c.action)
			for _, event := range events {
				if event.User != owner.ID.String() || event.Token != "" || event.Org != owner.OrgID.String() {
					t.Errorf("wrong vault audit attribution: %+v", event)
				}
			}
			if c.name == "create vault" {
				var created struct{ ID string }
				r.Decode(t, &created)
				var role string
				if err := s.Pool.QueryRow(t.Context(), "SELECT role FROM vault_members WHERE vault_id=$1 AND user_id=$2", created.ID, owner.ID).Scan(&role); err != nil || role != "owner" {
					t.Errorf("creator role = %q: %v", role, err)
				}
			}
		})
	}
	t.Run("rotate data key", func(t *testing.T) {
		req := apiRequest("POST", vault+"/rotate-key", owner.Token, nil)
		readValues := func() {
			requireValue(t, s.Do("POST", secret+"/reveal", owner.Token, nil), "current-before-rotation")
			requireValue(t, s.Do("POST", secret+"/versions/1/reveal", owner.Token, nil), "history-before-rotation")
			requireValue(t, s.Do("POST", "/secrets/"+otherSecret+"/reveal", owner.Token, nil), "second-environment-value")
		}
		repair := damageAuditHead(t, s)
		before := atomicSnapshot(t, s, adminAtomicTables...)
		requireAuditUnavailable(t, req.send(s))
		requireSnapshot(t, s, before, adminAtomicTables...)
		repair()
		readValues()
		start := auditPosition(t, s)
		requireStatus(t, req.send(s), 200)
		events := eventsSince(t, s, start)
		requireEvents(t, events, "vault.key_rotated")
		for _, event := range events {
			if event.User != owner.ID.String() || event.Org != owner.OrgID.String() || event.Token != "" {
				t.Errorf("wrong rotation actor: %+v", event)
			}
		}
		after := atomicSnapshot(t, s, adminAtomicTables...)
		for _, table := range []string{"vaults", "secrets", "secret_versions"} {
			if before[table] == after[table] {
				t.Errorf("rotation did not rewrite %s", table)
			}
		}
		readValues()
	})
	verifyAtomicChain(t, s)
}

func TestAdminAtomicInviteMailWaitsForCommit(t *testing.T) {
	s := apitest.New(t)
	owner := s.CreateUser("Invite Mail Owner")
	address := "invite-commit@example.test"
	_, old := makeAtomicInvite(t, s, owner, address, "viewer")
	req := apiRequest("POST", "/orgs/"+owner.OrgID.String()+"/invites", owner.Token,
		map[string]string{"email": address, "role": "developer"})
	requireMailAfterCommit(t, s, req, address, "invite.created", 201)
	if replacement := s.Email.WaitForToken(t, address); old == replacement {
		t.Error("replacement did not send a new invite credential")
	}
	verifyAtomicChain(t, s)
}

func TestAdminAtomicConcurrentOwnerRemovals(t *testing.T) {
	for _, scope := range []string{"organization", "vault"} {
		t.Run(scope, func(t *testing.T) {
			s := apitest.New(t)
			a, b := s.CreateUser("First Owner"), s.CreateUser("Second Owner")
			s.AddToOrg(b, a.OrgID, "owner")
			path, action := "/orgs/"+a.OrgID.String()+"/members/", "org.member_removed"
			lockSQL := "SELECT 1 FROM organizations WHERE id=$1 FOR NO KEY UPDATE"
			countSQL := "SELECT count(*) FROM user_organizations WHERE organization_id=$1 AND role='owner'"
			id := a.OrgID.String()
			if scope == "vault" {
				v := makeAtomicVault(t, s, a, "two-owners", "fixture")
				s.MustDo(201, "POST", "/vaults/"+v.vault+"/members", a.Token, map[string]string{"email": b.Email, "role": "owner"})
				path, action = "/vaults/"+v.vault+"/members/", "member.removed"
				lockSQL = "SELECT 1 FROM vaults WHERE id=$1 FOR NO KEY UPDATE"
				countSQL = "SELECT count(*) FROM vault_members WHERE vault_id=$1 AND role='owner'"
				id = v.vault
			}
			start := auditPosition(t, s)
			gate := lockAtomicRow(t, s, lockSQL, id)
			first := asyncAtomicRequest(t, s, apiRequest("DELETE", path+b.ID.String(), a.Token, nil))
			second := asyncAtomicRequest(t, s, apiRequest("DELETE", path+a.ID.String(), b.Token, nil))
			waitAtomicLocks(t, s, 2)
			if err := gate.Rollback(t.Context()); err != nil {
				t.Fatal(err)
			}
			responses := []apitest.Response{awaitAtomicResponse(t, first, 5*time.Second), awaitAtomicResponse(t, second, 5*time.Second)}
			var successes int
			for _, r := range responses {
				if r.Status == 204 {
					successes++
				} else if scope == "vault" {
					// The removed vault member is still an organization owner,
					// so the vault's last-owner guard must refuse their request.
					requireError(t, r, 400, "invalid_request")
				} else {
					requireError(t, r, 404, "not_found")
				}
			}
			var owners int
			if err := s.Pool.QueryRow(t.Context(), countSQL, id).Scan(&owners); err != nil || owners != 1 || successes != 1 {
				t.Errorf("remaining owners=%d, successful removals=%d: %v", owners, successes, err)
			}
			requireEvents(t, eventsSince(t, s, start), action)
			verifyAtomicChain(t, s)
		})
	}
}
