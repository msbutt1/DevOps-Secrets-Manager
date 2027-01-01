package apitest_test

import (
	"testing"

	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/apitest"
)

// An access token from a password-only session must not start working when its owner turns two-factor
// login on: that signs the session out, and the team's gate has to notice before the token expires.
func TestOrgMFARefusesTheTokenOfARevokedSession(t *testing.T) {
	s := apitest.New(t)
	owner := s.CreateUser("Session Owner")
	independentEnable(t, s, owner, independentSetup(t, s, owner))
	requireStatus(t, setOrgMFA(s, owner, true), 200)

	member := s.CreateUser("Session Member")
	s.AddToOrg(member, owner.OrgID, "admin")
	stolen := s.Login(member.Email, apitest.TestPassword)
	v := makeAtomicVault(t, s, owner, "session-vault", "session-value")
	team := owner.OrgID.String()

	independentEnable(t, s, member, independentSetup(t, s, member))

	// The session that enrolled carries on
	requireStatus(t, s.Do("POST", "/secrets/"+v.secret+"/reveal", member.Token, nil), 200)
	for _, req := range []requestCase{
		apiRequest("POST", "/secrets/"+v.secret+"/reveal", stolen, nil),
		apiRequest("POST", "/envs/"+v.env+"/export", stolen, nil),
		apiRequest("GET", "/orgs/"+team, stolen, nil),
		apiRequest("GET", "/stats?organizationId="+team, stolen, nil),
		apiRequest("GET", "/audit?organizationId="+team, stolen, nil),
	} {
		requireError(t, req.send(s), 403, "org_mfa_required")
	}
	requireDiscovery(t, discoveryByID(t, s, stolen)[team], team, "Session Owner's Organization", "admin", true, true)
	var found []any
	s.MustDo(200, "GET", "/search?q=SHARED", stolen, nil).Decode(t, &found)
	if len(found) != 0 {
		t.Errorf("search showed the team's secrets to a revoked session: %v", found)
	}
}
