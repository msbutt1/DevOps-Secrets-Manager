// Package organizations manages teams: their names, members and member roles.
package organizations

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/storage"
)

var (
	// ErrNotFound means the organization does not exist or the caller is not a member.
	ErrNotFound = errors.New("organization not found")
	// ErrMemberNotFound means the user is not a member of the organization.
	ErrMemberNotFound = errors.New("member not found")
	// ErrForbidden means the caller's organization role does not allow the change.
	ErrForbidden = errors.New("forbidden")
	// ErrLastOwner protects organizations from losing their last owner.
	ErrLastOwner = errors.New("an organization must keep at least one owner")
	// ErrInvalidName is returned for empty or overlong names.
	ErrInvalidName = errors.New("organization names must be 1-100 characters")
	// ErrCannotRemoveSelf stops members from removing themselves.
	ErrCannotRemoveSelf = errors.New("you cannot remove yourself from the organization")
	// ErrMFANotEnabled stops an owner requiring what their own account does not have.
	ErrMFANotEnabled = errors.New("turn on two-factor login for your own account first")
)

// Organization is a team with the caller's role in it.
type Organization struct {
	ID         uuid.UUID
	Name       string
	Role       string
	RequireMFA bool
	// MFABlocked means the caller may learn no more than the fields above until they turn on
	// two-factor login.
	MFABlocked  bool
	MemberCount int
	VaultCount  int
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Member is a person in an organization.
type Member struct {
	UserID      uuid.UUID
	Email       string
	Name        string
	Role        string
	JoinedAt    time.Time
	LastLoginAt *time.Time
}

// Repository is the data access for organizations.
type Repository interface {
	// WithTx returns the repository working inside tx.
	WithTx(tx storage.Querier) Repository
	// Lock holds the organization against other membership and setting changes until the
	// transaction ends.
	Lock(ctx context.Context, orgID uuid.UUID) error
	// LockUser holds the user against changes to their two-factor login until the transaction ends.
	LockUser(ctx context.Context, userID uuid.UUID) error
	HasMFA(ctx context.Context, userID uuid.UUID) (bool, error)
	SetRequireMFA(ctx context.Context, orgID uuid.UUID, require bool) error
	ListForUser(ctx context.Context, userID uuid.UUID) ([]*Organization, error)
	GetForUser(ctx context.Context, orgID, userID uuid.UUID) (*Organization, error)
	Rename(ctx context.Context, orgID uuid.UUID, name string) error
	ListMembers(ctx context.Context, orgID uuid.UUID) ([]*Member, error)
	GetMember(ctx context.Context, orgID, userID uuid.UUID) (*Member, error)
	CountOwners(ctx context.Context, orgID uuid.UUID) (int, error)
	UpdateMemberRole(ctx context.Context, orgID, userID uuid.UUID, role string) error
	// RemoveMember deletes the membership and the user's memberships of the organization's vaults.
	// It needs a transaction.
	RemoveMember(ctx context.Context, orgID, userID uuid.UUID) error
}
