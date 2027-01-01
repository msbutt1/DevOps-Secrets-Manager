package audit_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/audit"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/testutil"
)

func TestChangeKeepsNothingWithoutItsEntries(t *testing.T) {
	ctx := context.Background()
	pool := testutil.NewDatabase(t)
	user := newUser(t, pool)
	service := audit.NewAuditService(audit.NewPostgresRepository(pool, keyring), slog.New(slog.NewTextHandler(io.Discard, nil)))
	event := func(action string) audit.Event {
		return audit.Event{UserID: user, Action: action, TargetType: "user"}
	}
	var changes int
	change := func(events ...audit.Event) error {
		return service.Change(ctx, func(ctx context.Context, tx pgx.Tx) ([]audit.Event, error) {
			_, err := tx.Exec(ctx, `INSERT INTO organizations (name) VALUES ($1)`, uuid.NewString())
			return events, err
		})
	}
	count := func(want int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM organizations`).Scan(&changes); err != nil || changes != want {
			t.Fatalf("%d changes kept, want %d (%v)", changes, want, err)
		}
	}
	two := []audit.Event{event(audit.ActionLoginSuccess), event(audit.ActionLoggedOut)}

	// Without a chain nothing is done, and none is started
	if err := change(two...); !errors.Is(err, audit.ErrUnavailable) {
		t.Fatalf("without a chain: %v", err)
	}
	if err := service.Record(ctx, two[0]); err == nil {
		t.Fatal("recorded without a chain")
	}
	if err := service.CheckWritable(ctx); !errors.Is(err, audit.ErrUnavailable) {
		t.Fatalf("without a chain: %v", err)
	}
	count(0)

	if err := audit.EnsureChain(ctx, pool, keyring); err != nil {
		t.Fatal(err)
	}
	if err := service.CheckWritable(ctx); err != nil {
		t.Fatal(err)
	}
	if err := change(two...); err != nil {
		t.Fatal(err)
	}
	if err := change(); err != nil {
		t.Fatal(err)
	}
	count(1)
	wantOK(t, verify(t, pool, keyring, nil), 2)

	// The second entry failing, and a failure only at commit, keep neither change nor entry
	exec(t, pool, `CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'no'; END $$`)
	exec(t, pool, `CREATE FUNCTION skip() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$`)
	for _, trigger := range []string{
		`CREATE TRIGGER refuse BEFORE INSERT ON audit_logs FOR EACH ROW WHEN (NEW.action = 'user.logged_out') EXECUTE FUNCTION refuse()`,
		`CREATE CONSTRAINT TRIGGER refuse AFTER INSERT ON audit_logs DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION refuse()`,
		// Skips the sealing update without an error
		`CREATE TRIGGER refuse BEFORE UPDATE ON audit_logs FOR EACH ROW WHEN (OLD.action = 'user.logged_out') EXECUTE FUNCTION skip()`,
	} {
		exec(t, pool, trigger)
		if err := change(two...); !errors.Is(err, audit.ErrUnavailable) {
			t.Fatalf("%s: %v", trigger, err)
		}
		exec(t, pool, `DROP TRIGGER refuse ON audit_logs`)
		count(1)
		wantOK(t, verify(t, pool, keyring, nil), 2)
	}

	// The probe sees a refusal that would only come at commit
	exec(t, pool, `CREATE CONSTRAINT TRIGGER refuse AFTER INSERT ON audit_logs DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION refuse()`)
	if err := service.CheckWritable(ctx); !errors.Is(err, audit.ErrUnavailable) {
		t.Fatalf("probe with a deferred refusal: %v", err)
	}
}
