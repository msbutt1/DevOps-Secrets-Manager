package apitest_test

import (
	"bytes"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/apitest"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/audit"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/crypto"
)

type requestCase struct {
	method, path, token string
	body                any
	cookie              *http.Cookie
}

func (r requestCase) send(s *apitest.Server) apitest.Response {
	if r.cookie != nil {
		return s.DoWithCookies(r.method, r.path, r.token, r.body, r.cookie)
	}
	return s.Do(r.method, r.path, r.token, r.body)
}

func requireStatus(t *testing.T, r apitest.Response, want int) {
	t.Helper()
	if r.Status != want {
		t.Fatalf("HTTP %d, want %d: %s", r.Status, want, r.Body)
	}
}

func requireError(t *testing.T, r apitest.Response, status int, code string) {
	t.Helper()
	if r.Status != status {
		t.Errorf("HTTP %d, want %d", r.Status, status)
	}
	var body struct{ Error string }
	r.Decode(t, &body)
	if body.Error != code {
		t.Errorf("error %q, want %q", body.Error, code)
	}
}

func requireAuditUnavailable(t *testing.T, r apitest.Response) {
	t.Helper()
	requireError(t, r, 503, "audit_unavailable")
	var body map[string]any
	r.Decode(t, &body)
	if !reflect.DeepEqual(slices.Sorted(maps.Keys(body)), []string{"error", "message"}) ||
		body["message"] != "This could not be recorded in the audit log, so it was not done. Nothing has changed." {
		t.Error("audit failure must contain only the documented error and message")
	}
	if len(r.Header.Values("Set-Cookie")) != 0 || r.Header.Get("Retry-After") != "" {
		t.Error("audit failure issued or cleared a cookie, or advertised a retry")
	}
}

// Full rows include timestamps, hashes, ciphertext and soft deletion markers.
// Sorting the JSON representation works for junction tables with composite keys too.
func atomicSnapshot(t *testing.T, s *apitest.Server, tables ...string) map[string]string {
	t.Helper()
	out := make(map[string]string)
	for _, table := range append(slices.Clone(tables), "audit_logs", "audit_chain") {
		stmt := fmt.Sprintf(`SELECT COALESCE(jsonb_agg(row_data ORDER BY row_data::text), '[]')::text
			FROM (SELECT to_jsonb(r) AS row_data FROM %s r) rows`, pgx.Identifier{table}.Sanitize())
		var json string
		if err := s.Pool.QueryRow(t.Context(), stmt).Scan(&json); err != nil {
			t.Fatalf("snapshot %s: %v", table, err)
		}
		out[table] = json
	}
	return out
}

func requireSnapshot(t *testing.T, s *apitest.Server, before map[string]string, tables ...string) {
	t.Helper()
	after := atomicSnapshot(t, s, tables...)
	for table, rows := range before {
		if after[table] != rows {
			t.Errorf("%s changed", table)
		}
	}
}

func mailCounts(t *testing.T, s *apitest.Server, req requestCase) map[string]int {
	t.Helper()
	rows, err := s.Pool.Query(t.Context(), "SELECT email FROM users UNION SELECT email FROM organization_invites")
	if err != nil {
		t.Fatal(err)
	}
	addresses, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	switch body := req.body.(type) {
	case map[string]string:
		addresses = append(addresses, body["email"])
	case map[string]any:
		if address, ok := body["email"].(string); ok {
			addresses = append(addresses, address)
		}
	}
	counts := make(map[string]int)
	for _, address := range addresses {
		counts[address] = s.Email.Count(address)
	}
	return counts
}

func damageAuditHead(t *testing.T, s *apitest.Server) func() {
	t.Helper()
	var head []byte
	if err := s.Pool.QueryRow(t.Context(), "SELECT head_mac FROM audit_chain").Scan(&head); err != nil {
		t.Fatal(err)
	}
	if independentSQL(t, s, "UPDATE audit_chain SET head_mac = sha256('test outage'::bytea)").RowsAffected() != 1 {
		t.Fatal("expected one audit head")
	}
	return func() { independentSQL(t, s, "UPDATE audit_chain SET head_mac = $1", head) }
}

// Fail only the selected append. With a deferred trigger the insert succeeds
// and PostgreSQL rejects COMMIT, exercising the confirmed rollback response.
func rejectAuditAction(t *testing.T, s *apitest.Server, action string, deferred bool) func() {
	t.Helper()
	independentSQL(t, s, `CREATE FUNCTION reject_test_audit_action() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF NEW.action = TG_ARGV[0] THEN RAISE EXCEPTION 'test audit append failure'; END IF;
			RETURN NEW;
		END $$`)
	timing := "TRIGGER reject_test_audit BEFORE INSERT ON audit_logs"
	if deferred {
		timing = "CONSTRAINT TRIGGER reject_test_audit AFTER INSERT ON audit_logs DEFERRABLE INITIALLY DEFERRED"
	}
	quotedAction := "'" + strings.ReplaceAll(action, "'", "''") + "'"
	independentSQL(t, s, "CREATE "+timing+
		" FOR EACH ROW EXECUTE FUNCTION reject_test_audit_action("+quotedAction+")")
	return func() {
		independentSQL(t, s, "DROP TRIGGER reject_test_audit ON audit_logs")
		independentSQL(t, s, "DROP FUNCTION reject_test_audit_action()")
	}
}

func auditPosition(t *testing.T, s *apitest.Server) int64 {
	t.Helper()
	var seq int64
	if err := s.Pool.QueryRow(t.Context(), "SELECT COALESCE(max(seq), 0) FROM audit_logs").Scan(&seq); err != nil {
		t.Fatal(err)
	}
	return seq
}

type atomicEvent struct {
	Action, User, Token, Org string
}

func eventsSince(t *testing.T, s *apitest.Server, seq int64) []atomicEvent {
	t.Helper()
	rows, err := s.Pool.Query(t.Context(), `SELECT action, COALESCE(user_id::text, ''),
		COALESCE(service_token_id::text, ''), COALESCE(organization_id::text, '')
		FROM audit_logs WHERE seq > $1 ORDER BY seq`, seq)
	if err != nil {
		t.Fatal(err)
	}
	events, err := pgx.CollectRows(rows, pgx.RowToStructByPos[atomicEvent])
	if err != nil {
		t.Fatal(err)
	}
	return events
}

func requireEvents(t *testing.T, events []atomicEvent, actions ...string) {
	t.Helper()
	got := make([]string, 0, len(events))
	for _, event := range events {
		got = append(got, event.Action)
	}
	if !slices.Equal(got, actions) {
		t.Errorf("audit actions %v, want %v", got, actions)
	}
}

func verifyAtomicChain(t *testing.T, s *apitest.Server) {
	t.Helper()
	report, err := audit.Verify(t.Context(), s.Pool, crypto.SingleKeyring(apitest.TestKEK), nil)
	if err != nil || report == nil || len(report.Breaks) != 0 {
		t.Fatalf("verify audit chain: %+v, %v", report, err)
	}
}

func checkAtomicRequest(t *testing.T, s *apitest.Server, req requestCase, tables []string,
	fault func() func(), status int, actions ...string,
) (apitest.Response, []atomicEvent) {
	t.Helper()
	repair := fault()
	before, mail := atomicSnapshot(t, s, tables...), mailCounts(t, s, req)
	failed := req.send(s)
	requireSnapshot(t, s, before, tables...)
	if !reflect.DeepEqual(mailCounts(t, s, req), mail) {
		t.Error("failed request changed mail counts")
	}
	repair()
	requireAuditUnavailable(t, failed)
	seq := auditPosition(t, s)
	ok := req.send(s)
	requireStatus(t, ok, status)
	events := eventsSince(t, s, seq)
	if actions != nil {
		requireEvents(t, events, actions...)
	}
	return ok, events
}

func rejectValueInBody(t *testing.T, r apitest.Response, values ...string) {
	t.Helper()
	for _, value := range values {
		if value != "" && bytes.Contains(r.Body, []byte(value)) {
			t.Error("failed response disclosed a fixture value")
		}
	}
}

// A deferred trigger pauses COMMIT after the audit INSERT while the entry is
// still invisible to other connections. This also catches mail sent after the
// append but before the commit.
func requireMailAfterCommit(t *testing.T, s *apitest.Server, req requestCase, address, action string, status int) {
	t.Helper()
	const lockID = 847136
	independentSQL(t, s, `CREATE FUNCTION pause_test_audit_commit() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF NEW.action = TG_ARGV[0] THEN PERFORM pg_advisory_xact_lock(847136); END IF;
			RETURN NEW;
		END $$`)
	independentSQL(t, s, "CREATE CONSTRAINT TRIGGER pause_test_commit AFTER INSERT ON audit_logs "+
		"DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION pause_test_audit_commit('"+
		strings.ReplaceAll(action, "'", "''")+"')")
	gate := lockAtomicRow(t, s, "SELECT pg_advisory_xact_lock($1)", int64(lockID))
	seq, count := auditPosition(t, s), s.Email.Count(address)
	response := asyncAtomicRequest(t, s, req)
	waitAtomicLocks(t, s, 1)
	if s.Email.Count(address) != count || auditPosition(t, s) != seq {
		t.Error("mail or audit event became visible while the write was still awaiting commit")
	}
	if err := gate.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitAtomicMail(t, s, address, count)
	requireEvents(t, eventsSince(t, s, seq), action)
	requireStatus(t, awaitAtomicResponse(t, response, 5*time.Second), status)
	independentSQL(t, s, "DROP TRIGGER pause_test_commit ON audit_logs")
	independentSQL(t, s, "DROP FUNCTION pause_test_audit_commit()")
}
