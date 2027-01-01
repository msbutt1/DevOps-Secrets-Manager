package audit

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/http/clientip"
)

// Context keys for extracting IP and User-Agent
type contextKey string

const (
	ContextKeyIPAddress contextKey = "ip_address"
	ContextKeyUserAgent contextKey = "user_agent"
)

// RequestContext is HTTP middleware that stores the client IP and User-Agent in the request
// context so audit events record where an action came from. It uses the address resolved by the
// clientip middleware (trusted proxies), falling back to the connection's address.
func RequestContext(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		ip := clientip.FromContext(ctx)
		if ip == "" {
			if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
				ip = host
			}
		}
		if ip != "" {
			ctx = context.WithValue(ctx, ContextKeyIPAddress, ip)
		}
		if ua := r.UserAgent(); ua != "" {
			if len(ua) > 512 {
				ua = ua[:512]
			}
			ctx = context.WithValue(ctx, ContextKeyUserAgent, ua)
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// AuditService defines the interface for audit operations
type AuditService interface {
	// Record is for refusals only: an entry in its own transaction, best effort.
	Record(ctx context.Context, event Event) error
	// RecordTx appends the events as the last step of tx, so that both happen or neither does. The
	// caller commits; prefer CommitWith, which also classifies a failed commit.
	RecordTx(ctx context.Context, tx pgx.Tx, events ...Event) error
	Query(ctx context.Context, filters QueryFilters) ([]*AuditEntry, int, error)
	// Change begins a transaction, runs fn, appends the events fn returns and commits. It returns
	// nil only after a confirmed commit, or when fn returned no events and nothing was kept. fn must
	// have no effect outside tx.
	Change(ctx context.Context, fn func(ctx context.Context, tx pgx.Tx) ([]Event, error)) error
	// CommitWith is the last step of a transaction the caller began: it appends the events and
	// commits, or rolls back. At least one event is required.
	CommitWith(ctx context.Context, tx pgx.Tx, events ...Event) error
	// CheckWritable locks the chain, checks its head and rolls back, for answers that must not
	// differ between requests that write an entry and requests that do not.
	CheckWritable(ctx context.Context) error
}

type auditService struct {
	repo   Repository
	logger *slog.Logger
}

// NewAuditService creates a new audit service
func NewAuditService(repo Repository, logger *slog.Logger) AuditService {
	return &auditService{
		repo:   repo,
		logger: logger,
	}
}

// Record appends an event to the audit log in a transaction of its own. A caller that gives up
// does not cancel it: what it describes has already happened.
func (s *auditService) Record(ctx context.Context, event Event) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), appendTimeout)
	defer cancel()
	tx, err := s.repo.Begin(ctx)
	if err == nil {
		defer tx.Rollback(ctx)
		if err = s.repo.AppendTx(ctx, tx, newEntry(ctx, event)); err == nil {
			err = tx.Commit(ctx)
		}
	}
	if err != nil {
		s.logFailure(ctx, err, event)
	}
	return err
}

func (s *auditService) logFailure(ctx context.Context, err error, events ...Event) {
	for _, event := range events {
		s.logger.ErrorContext(ctx, "failed to append audit log",
			"error", err,
			"actor_user_id", event.UserID,
			"action", event.Action,
			"resource_type", event.TargetType,
		)
	}
}

// newEntry fills in an entry from the event and the request in ctx.
func newEntry(ctx context.Context, event Event) *AuditEntry {
	// Extract IP address and User-Agent from context if available
	var ipAddress *string
	var userAgent *string

	if ip, ok := ctx.Value(ContextKeyIPAddress).(string); ok && net.ParseIP(ip) != nil {
		ipAddress = &ip
	}

	if ua, ok := ctx.Value(ContextKeyUserAgent).(string); ok && ua != "" {
		userAgent = &ua
	}

	var targetName *string
	if name := strings.TrimSpace(event.TargetName); name != "" {
		targetName = &name
	}

	return &AuditEntry{
		ID:             uuid.New(),
		Timestamp:      time.Now(),
		UserID:         event.UserID,
		ServiceTokenID: event.ServiceTokenID,
		OrganizationID: event.OrganizationID,
		VaultID:        event.VaultID,
		EnvironmentID:  event.EnvironmentID,
		Action:         event.Action,
		ResourceType:   event.TargetType,
		ResourceID:     event.TargetID,
		TargetName:     targetName,
		IPAddress:      ipAddress,
		UserAgent:      userAgent,
		Metadata:       event.Metadata,
	}
}

// Query retrieves one page of audit logs and the total match count
func (s *auditService) Query(ctx context.Context, filters QueryFilters) ([]*AuditEntry, int, error) {
	entries, total, err := s.repo.Query(ctx, filters)
	if err != nil {
		s.logger.ErrorContext(ctx, "failed to query audit logs", "error", err)
		return nil, 0, err
	}
	return entries, total, nil
}
