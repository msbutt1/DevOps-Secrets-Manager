package audit

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type commitTx struct {
	pgx.Tx
	err error
}

func (t commitTx) Commit(context.Context) error   { return t.err }
func (t commitTx) Rollback(context.Context) error { return nil }

type appendRepo struct{ Repository }

func (appendRepo) AppendTx(context.Context, pgx.Tx, ...*AuditEntry) error { return nil }

func TestFailedCommitOutcome(t *testing.T) {
	service := NewAuditService(appendRepo{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	for name, c := range map[string]struct {
		commit, want error
	}{
		"confirmed":       {nil, nil},
		"connection lost": {io.ErrUnexpectedEOF, ErrOutcomeUnknown},
		"fatal":           {&pgconn.PgError{SeverityUnlocalized: "FATAL"}, ErrOutcomeUnknown},
		"error":           {&pgconn.PgError{SeverityUnlocalized: "ERROR"}, ErrUnavailable},
		"rolled back":     {pgx.ErrTxCommitRollback, ErrUnavailable},
	} {
		err := service.CommitWith(context.Background(), commitTx{err: c.commit}, Event{Action: ActionLoggedOut})
		if !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", name, err, c.want)
		}
	}
	if err := service.CommitWith(context.Background(), commitTx{}); err == nil {
		t.Error("committed a change without an event")
	}
}
