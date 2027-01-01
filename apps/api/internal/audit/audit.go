package audit

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Action constants define the types of auditable actions. The same names, in the same order,
// are listed in AUDIT_ACTIONS in apps/web/src/types/api.ts; a test keeps the two in sync.
const (
	ActionLoginSuccess      = "login.success"
	ActionLoginFailure      = "login.failure"
	ActionLoginLocked       = "login.locked"
	ActionSecretCreated     = "secret.created"
	ActionSecretUpdated     = "secret.updated"
	ActionSecretDeleted     = "secret.deleted"
	ActionSecretRevealed    = "secret.revealed"
	ActionMemberAdded       = "member.added"
	ActionMemberRemoved     = "member.removed"
	ActionMemberRoleChanged = "member.role_changed"
	ActionVaultCreated      = "vault.created"
	ActionVaultUpdated      = "vault.updated"
	ActionVaultDeleted      = "vault.deleted"
	ActionVaultKeyRotated   = "vault.key_rotated"
	ActionPasswordChanged   = "user.password_changed"
	ActionSessionsRevoked   = "user.sessions_revoked"
	ActionPasswordReset     = "user.password_reset"
	ActionSecretRestored    = "secret.restored"
	ActionEnvImported       = "env.imported"
	ActionEnvCreated        = "env.created"
	ActionEnvUpdated        = "env.updated"
	ActionEnvDeleted        = "env.deleted"

	ActionOrgUpdated           = "org.updated"
	ActionOrgMemberRoleChanged = "org.member_role_changed"
	ActionOrgMemberRemoved     = "org.member_removed"
	ActionInviteCreated        = "invite.created"
	ActionInviteRevoked        = "invite.revoked"
	ActionInviteAccepted       = "invite.accepted"
	ActionTokenCreated         = "token.created"
	ActionTokenRevoked         = "token.revoked"
	// ActionEnvExported records reading every value in an environment at once (service tokens).
	ActionEnvExported = "env.exported"
	// ActionAuditGapAccepted records an operator taking unnumbered entries into the chain
	// (keys accept-audit-gap). It has no actor.
	ActionAuditGapAccepted = "audit.gap_accepted"

	ActionMFAEnabled               = "user.mfa_enabled"
	ActionMFADisabled              = "user.mfa_disabled"
	ActionMFARecoveryUsed          = "user.mfa_recovery_used"
	ActionMFARecoveryCodesReplaced = "user.mfa_recovery_codes_replaced"

	ActionOrgMFARequirementEnabled  = "org.mfa_requirement_enabled"
	ActionOrgMFARequirementDisabled = "org.mfa_requirement_disabled"
	ActionUserRegistered            = "user.registered"
	ActionEmailVerified             = "user.email_verified"
	ActionVerificationRequested     = "user.verification_requested"
	ActionPasswordResetRequested    = "user.password_reset_requested"
	ActionLoggedOut                 = "user.logged_out"
	ActionSessionRefreshed          = "user.session_refreshed"
	ActionMFASetupStarted           = "user.mfa_setup_started"
)

// Actions lists every action the API records.
var Actions = []string{
	ActionLoginSuccess,
	ActionLoginFailure,
	ActionLoginLocked,
	ActionSecretCreated,
	ActionSecretUpdated,
	ActionSecretDeleted,
	ActionSecretRevealed,
	ActionMemberAdded,
	ActionMemberRemoved,
	ActionMemberRoleChanged,
	ActionVaultCreated,
	ActionVaultUpdated,
	ActionVaultDeleted,
	ActionVaultKeyRotated,
	ActionEnvCreated,
	ActionEnvUpdated,
	ActionEnvDeleted,
	ActionOrgUpdated,
	ActionOrgMemberRoleChanged,
	ActionOrgMemberRemoved,
	ActionInviteCreated,
	ActionInviteRevoked,
	ActionInviteAccepted,
	ActionTokenCreated,
	ActionTokenRevoked,
	ActionEnvExported,
	ActionPasswordChanged,
	ActionSessionsRevoked,
	ActionPasswordReset,
	ActionSecretRestored,
	ActionEnvImported,
	ActionAuditGapAccepted,
	ActionMFAEnabled,
	ActionMFADisabled,
	ActionMFARecoveryUsed,
	ActionMFARecoveryCodesReplaced,
	ActionOrgMFARequirementEnabled,
	ActionOrgMFARequirementDisabled,
	ActionUserRegistered,
	ActionEmailVerified,
	ActionVerificationRequested,
	ActionPasswordResetRequested,
	ActionLoggedOut,
	ActionSessionRefreshed,
	ActionMFASetupStarted,
}

// Event describes something to record in the audit log. The actor is UserID, or ServiceTokenID
// for machine access (UserID is then uuid.Nil).
type Event struct {
	UserID         uuid.UUID
	ServiceTokenID *uuid.UUID
	Action         string
	TargetType     string
	TargetID       *uuid.UUID
	TargetName     string
	OrganizationID *uuid.UUID
	VaultID        *uuid.UUID
	EnvironmentID  *uuid.UUID
	Metadata       map[string]interface{}
}

// AuditEntry represents a single audit log entry
type AuditEntry struct {
	ID             uuid.UUID
	Timestamp      time.Time
	UserID         uuid.UUID // uuid.Nil when a service token acted
	ServiceTokenID *uuid.UUID
	OrganizationID *uuid.UUID
	VaultID        *uuid.UUID
	EnvironmentID  *uuid.UUID
	Action         string
	ResourceType   string
	ResourceID     *uuid.UUID
	TargetName     *string
	IPAddress      *string
	UserAgent      *string
	Metadata       map[string]interface{}

	// Joined for display; empty when the row does not reference them. For service tokens
	// UserEmail is "token:<name>".
	UserEmail       string
	VaultName       *string
	EnvironmentName *string
}

// QueryFilters defines the filters for querying audit logs
type QueryFilters struct {
	// ViewerID limits results to events the viewer may see: their own events, every event in
	// organizations they own or administer, and events in vaults where they are owner or admin.
	ViewerID      *uuid.UUID
	UserID        *uuid.UUID
	UserEmail     *string // case-insensitive substring
	OrgID         *uuid.UUID
	VaultID       *uuid.UUID
	EnvironmentID *uuid.UUID
	Action        *string
	// ExcludeActions drops events with any of these actions (e.g. logins on the dashboard).
	ExcludeActions []string
	ResourceType   *string
	StartTime      *time.Time // inclusive
	EndTime        *time.Time // exclusive
	Limit          int
	Offset         int
}

// Repository defines the interface for audit log data access
type Repository interface {
	Append(ctx context.Context, entry *AuditEntry) error
	// AppendTx appends entries as the last step of tx, for a change that must not happen without them.
	AppendTx(ctx context.Context, tx pgx.Tx, entries ...*AuditEntry) error
	// Begin starts a transaction on the log's database.
	Begin(ctx context.Context) (pgx.Tx, error)
	Query(ctx context.Context, filters QueryFilters) ([]*AuditEntry, int, error)
}
