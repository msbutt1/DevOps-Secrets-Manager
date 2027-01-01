package audit_test

import (
	"context"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/audit"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/testutil"
)

// roundTrips counts the statements and batches sent to the server.
type roundTrips struct{ n atomic.Int64 }

func (c *roundTrips) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.n.Add(1)
	return ctx
}

func (c *roundTrips) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (c *roundTrips) TraceBatchStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceBatchStartData) context.Context {
	c.n.Add(1)
	return ctx
}

func (c *roundTrips) TraceBatchQuery(context.Context, *pgx.Conn, pgx.TraceBatchQueryData) {}
func (c *roundTrips) TraceBatchEnd(context.Context, *pgx.Conn, pgx.TraceBatchEndData)     {}

// Everyone who writes waits while a batch holds the chain, so its size must not add round trips.
func TestAppendingABatchTakesAConstantNumberOfRoundTrips(t *testing.T) {
	ctx := context.Background()
	pool := testutil.NewDatabase(t)
	user := newUser(t, pool)
	if err := audit.EnsureChain(ctx, pool, keyring); err != nil {
		t.Fatal(err)
	}
	counter := &roundTrips{}
	config := pool.Config()
	config.ConnConfig.Tracer = counter
	traced, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(traced.Close)
	service := audit.NewAuditService(audit.NewPostgresRepository(traced, keyring), slog.New(slog.NewTextHandler(io.Discard, nil)))

	appendEvents := func(n int) int64 {
		t.Helper()
		events := make([]audit.Event, n)
		for i := range events {
			events[i] = audit.Event{UserID: user, Action: audit.ActionLoginSuccess, TargetType: "user",
				TargetName: "Zoë", Metadata: map[string]interface{}{"z": i, "a": "x"}}
		}
		before := counter.n.Load()
		if err := service.Change(ctx, func(context.Context, pgx.Tx) ([]audit.Event, error) { return events, nil }); err != nil {
			t.Fatal(err)
		}
		return counter.n.Load() - before
	}
	one, many := appendEvents(1), appendEvents(502)
	if one != many {
		t.Errorf("%d round trips for one entry, %d for 502", one, many)
	}
	appendEvents(1) // and the chain goes on from a batch
	wantOK(t, verify(t, pool, keyring, nil), 504)
}
