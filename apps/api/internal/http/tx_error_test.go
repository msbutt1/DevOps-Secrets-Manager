package http

import (
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/audit"
)

func TestWriteTxError(t *testing.T) {
	for _, c := range []struct {
		err        error
		status     int
		code       string
		retryAfter string
	}{
		// A lock wait that timed out on the chain is an audit failure, not a busy vault
		{fmt.Errorf("%w: %w", audit.ErrUnavailable, &pgconn.PgError{Code: "55P03"}), 503, "audit_unavailable", ""},
		{fmt.Errorf("save: %w", audit.ErrOutcomeUnknown), 500, "outcome_unknown", ""},
		{fmt.Errorf("lock vault: %w", &pgconn.PgError{Code: "55P03"}), 503, "vault_busy", "1"},
	} {
		w := httptest.NewRecorder()
		if !writeTxError(w, c.err) || w.Code != c.status || !strings.Contains(w.Body.String(), c.code) ||
			w.Header().Get("Retry-After") != c.retryAfter {
			t.Errorf("%v: got %d %s", c.err, w.Code, w.Body)
		}
	}
	if writeTxError(httptest.NewRecorder(), errors.New("anything else")) {
		t.Error("claimed an unrelated error")
	}
}
