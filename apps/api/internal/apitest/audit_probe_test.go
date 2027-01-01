package apitest_test

import (
	"testing"

	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/apitest"
)

// When entries cannot be inserted although the chain's head is fine (a full disk, a number already
// taken), an address without an account must not be answered differently from one with.
func TestAuthAtomicAnswersAlikeWhenInsertsFail(t *testing.T) {
	s := apitest.New(t)
	user := s.CreateUser("Probe User")
	s.MustDo(201, "POST", "/auth/register", "", map[string]string{
		"email": "unverified@example.test", "password": apitest.TestPassword, "name": "Unverified",
	})
	requests := []requestCase{
		apiRequest("POST", "/auth/forgot-password", "", map[string]string{"email": user.Email}),
		apiRequest("POST", "/auth/forgot-password", "", map[string]string{"email": "nobody@example.test"}),
		apiRequest("POST", "/auth/resend-verification", "", map[string]string{"email": "unverified@example.test"}),
		apiRequest("POST", "/auth/resend-verification", "", map[string]string{"email": user.Email}),
		apiRequest("POST", "/auth/resend-verification", "", map[string]string{"email": "nobody@example.test"}),
	}
	// Someone else holds the next number
	independentSQL(t, s, `INSERT INTO audit_logs (user_id, action, resource_type, seq)
		SELECT $1, 'login.success', 'user', head_seq + 1 FROM audit_chain`, user.ID)
	for _, req := range requests {
		requireAuditUnavailable(t, req.send(s))
	}
	independentSQL(t, s, `DELETE FROM audit_logs WHERE seq > (SELECT head_seq FROM audit_chain)`)

	position := auditPosition(t, s)
	for _, i := range []int{1, 3, 4} {
		requireStatus(t, requests[i].send(s), 202)
	}
	// The probe leaves nothing behind
	if events := eventsSince(t, s, position); len(events) != 0 {
		t.Errorf("answers for unknown addresses wrote entries: %+v", events)
	}
	verifyAtomicChain(t, s)
}
