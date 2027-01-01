package audit

// A change and the entries that describe it are committed together: nothing is kept unless the
// log has it.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	// ErrUnavailable means the entry could not be written, and nothing was done.
	ErrUnavailable = errors.New("the audit log cannot be written")
	// ErrOutcomeUnknown means the connection was lost while committing: the change and its entry are
	// both there or both absent. Do not retry, and release nothing.
	ErrOutcomeUnknown = errors.New("the outcome of the commit is unknown")
)

// commitTimeout bounds the append and the commit together.
const commitTimeout = 5 * time.Second

func (s *auditService) Change(ctx context.Context, fn func(context.Context, pgx.Tx) ([]Event, error)) error {
	tx, err := s.repo.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer rollback(ctx, tx)

	events, err := fn(ctx, tx)
	if err != nil || len(events) == 0 {
		return err
	}
	return s.CommitWith(ctx, tx, events...)
}

func (s *auditService) CommitWith(ctx context.Context, tx pgx.Tx, events ...Event) error {
	defer rollback(ctx, tx)
	if len(events) == 0 {
		return errors.New("a change needs an audit event")
	}
	// A caller that has given up gets nothing done; from here on the work is not interrupted
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commitTimeout)
	defer cancel()
	if err := s.append(ctx, tx, events); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		if rolledBack(err) {
			err = fmt.Errorf("%w: commit: %w", ErrUnavailable, err)
		} else {
			err = fmt.Errorf("%w: %w", ErrOutcomeUnknown, err)
		}
		s.logFailure(ctx, err, events...)
		return err
	}
	return nil
}

func (s *auditService) RecordTx(ctx context.Context, tx pgx.Tx, events ...Event) error {
	if len(events) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commitTimeout)
	defer cancel()
	return s.append(ctx, tx, events)
}

func (s *auditService) CheckWritable(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, commitTimeout)
	defer cancel()
	tx, err := s.repo.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer rollback(ctx, tx)
	// A real entry, so that whatever refuses inserts shows here too. It is rolled back, and is of the
	// one kind that needs no actor, as there may be no account to name.
	probe := newEntry(ctx, Event{Action: ActionAuditGapAccepted, TargetType: "audit_log"})
	err = s.repo.AppendTx(ctx, tx, probe)
	if err == nil {
		// What would only refuse at commit has to refuse now, as there is none
		_, err = tx.Exec(ctx, `SET CONSTRAINTS ALL IMMEDIATE`)
	}
	if err != nil {
		s.logger.ErrorContext(ctx, "the audit log cannot be written", "error", err)
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return nil
}

// append adds the events to the chain as part of tx.
func (s *auditService) append(ctx context.Context, tx pgx.Tx, events []Event) error {
	entries := make([]*AuditEntry, len(events))
	for i, event := range events {
		entries[i] = newEntry(ctx, event)
	}
	if err := s.repo.AppendTx(ctx, tx, entries...); err != nil {
		s.logFailure(ctx, err, events...)
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return nil
}

// rolledBack reports whether a failed commit is known to have kept nothing.
func rolledBack(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		// FATAL and PANIC end the session, possibly after the commit was written
		return pgErr.SeverityUnlocalized == "ERROR" || (pgErr.SeverityUnlocalized == "" && pgErr.Severity == "ERROR")
	}
	return errors.Is(err, pgx.ErrTxCommitRollback) || pgconn.SafeToRetry(err)
}

// rollback ends tx if it is still open, also for a caller that has given up.
func rollback(ctx context.Context, tx pgx.Tx) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commitTimeout)
	defer cancel()
	_ = tx.Rollback(ctx)
}
