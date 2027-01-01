package organizations

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/audit"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/policy"
)

// Service applies the organization rules: members can see their organizations and colleagues;
// owners and admins can rename the organization and manage members; only owners can grant,
// change or remove the owner role or require two-factor login; an organization always keeps an
// owner. Members blocked for lack of two-factor login can only list their organizations.
type Service interface {
	List(ctx context.Context, callerID uuid.UUID) ([]*Organization, error)
	Get(ctx context.Context, callerID, orgID uuid.UUID) (*Organization, error)
	Update(ctx context.Context, callerID, orgID uuid.UUID, changes Changes) (*Organization, error)
	ListMembers(ctx context.Context, callerID, orgID uuid.UUID) ([]*Member, error)
	ChangeMemberRole(ctx context.Context, callerID, orgID, userID uuid.UUID, role string) (*Member, error)
	RemoveMember(ctx context.Context, callerID, orgID, userID uuid.UUID) error
}

// Changes are the organization settings to change; nil leaves a setting as it is.
type Changes struct {
	Name       *string
	RequireMFA *bool
}

type service struct {
	repo  Repository
	audit audit.AuditService
}

// NewService creates the organization service
func NewService(repo Repository, auditService audit.AuditService) Service {
	return &service{repo: repo, audit: auditService}
}

func (s *service) List(ctx context.Context, callerID uuid.UUID) ([]*Organization, error) {
	return s.repo.ListForUser(ctx, callerID)
}

func (s *service) Get(ctx context.Context, callerID, orgID uuid.UUID) (*Organization, error) {
	return memberOf(ctx, s.repo, callerID, orgID)
}

// memberOf returns the caller's organization, unless they are not in it or it blocks them.
func memberOf(ctx context.Context, repo Repository, callerID, orgID uuid.UUID) (*Organization, error) {
	org, err := repo.GetForUser(ctx, orgID, callerID)
	if err != nil {
		return nil, err
	}
	if org.MFABlocked {
		return nil, &policy.OrgMFARequiredError{OrganizationID: org.ID, OrganizationName: org.Name}
	}
	return org, nil
}

// managerOf returns the caller's organization when they are an owner or admin.
func managerOf(ctx context.Context, repo Repository, callerID, orgID uuid.UUID) (*Organization, error) {
	org, err := memberOf(ctx, repo, callerID, orgID)
	if err != nil {
		return nil, err
	}
	if !policy.OrgRoleAllows(org.Role, policy.ActionOrgManage) {
		return nil, ErrForbidden
	}
	return org, nil
}

// locked runs fn as one audited change, holding the organization so that the caller's role and
// the number of owners cannot change underneath it. The caller is checked again inside.
func (s *service) locked(ctx context.Context, callerID, orgID uuid.UUID, lockCaller bool,
	fn func(ctx context.Context, repo Repository, org *Organization) ([]audit.Event, error)) error {
	// Before the transaction, so that outsiders never lock anything
	if _, err := managerOf(ctx, s.repo, callerID, orgID); err != nil {
		return err
	}
	return s.audit.Change(ctx, func(ctx context.Context, tx pgx.Tx) ([]audit.Event, error) {
		repo := s.repo.WithTx(tx)
		if lockCaller {
			if err := repo.LockUser(ctx, callerID); err != nil {
				return nil, err
			}
		}
		if err := repo.Lock(ctx, orgID); err != nil {
			return nil, err
		}
		org, err := managerOf(ctx, repo, callerID, orgID)
		if err != nil {
			return nil, err
		}
		return fn(ctx, repo, org)
	})
}

func (s *service) Update(ctx context.Context, callerID, orgID uuid.UUID, changes Changes) (*Organization, error) {
	var name string
	if changes.Name != nil {
		name = strings.TrimSpace(*changes.Name)
		if name == "" || utf8.RuneCountInString(name) > 100 {
			return nil, ErrInvalidName
		}
	}
	var updated *Organization
	err := s.locked(ctx, callerID, orgID, changes.RequireMFA != nil, func(ctx context.Context, repo Repository, org *Organization) ([]audit.Event, error) {
		if changes.RequireMFA != nil {
			if org.Role != policy.RoleOwner {
				return nil, ErrForbidden
			}
			if *changes.RequireMFA {
				enabled, err := repo.HasMFA(ctx, callerID)
				if err != nil {
					return nil, err
				}
				if !enabled {
					return nil, ErrMFANotEnabled
				}
			}
		}

		var events []audit.Event
		event := audit.Event{
			UserID: callerID, TargetType: "organization", TargetID: &orgID, TargetName: org.Name,
			OrganizationID: &orgID,
		}
		if changes.Name != nil && name != org.Name {
			if err := repo.Rename(ctx, orgID, name); err != nil {
				return nil, err
			}
			event.Action, event.TargetName = audit.ActionOrgUpdated, name
			event.Metadata = map[string]interface{}{"old_name": org.Name}
			events = append(events, event)
		}
		if changes.RequireMFA != nil && *changes.RequireMFA != org.RequireMFA {
			if err := repo.SetRequireMFA(ctx, orgID, *changes.RequireMFA); err != nil {
				return nil, err
			}
			event.Action, event.Metadata = audit.ActionOrgMFARequirementDisabled, nil
			if *changes.RequireMFA {
				event.Action = audit.ActionOrgMFARequirementEnabled
			}
			events = append(events, event)
		}

		var err error
		updated, err = repo.GetForUser(ctx, orgID, callerID)
		return events, err
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

func (s *service) ListMembers(ctx context.Context, callerID, orgID uuid.UUID) ([]*Member, error) {
	if _, err := memberOf(ctx, s.repo, callerID, orgID); err != nil {
		return nil, err
	}
	return s.repo.ListMembers(ctx, orgID)
}

func (s *service) ChangeMemberRole(ctx context.Context, callerID, orgID, userID uuid.UUID, role string) (*Member, error) {
	var member *Member
	err := s.locked(ctx, callerID, orgID, false, func(ctx context.Context, repo Repository, org *Organization) ([]audit.Event, error) {
		target, err := repo.GetMember(ctx, orgID, userID)
		if err != nil {
			return nil, err
		}
		if target.Role == role {
			member = target
			return nil, nil
		}
		if (role == policy.RoleOwner || target.Role == policy.RoleOwner) && org.Role != policy.RoleOwner {
			return nil, ErrForbidden
		}
		if target.Role == policy.RoleOwner {
			if owners, err := repo.CountOwners(ctx, orgID); err != nil {
				return nil, err
			} else if owners <= 1 {
				return nil, ErrLastOwner
			}
		}
		if err := repo.UpdateMemberRole(ctx, orgID, userID, role); err != nil {
			return nil, err
		}
		if member, err = repo.GetMember(ctx, orgID, userID); err != nil {
			return nil, err
		}
		return []audit.Event{{
			UserID: callerID, Action: audit.ActionOrgMemberRoleChanged,
			TargetType: "member", TargetID: &userID, TargetName: target.Email,
			OrganizationID: &orgID, Metadata: map[string]interface{}{"old_role": target.Role, "new_role": role},
		}}, nil
	})
	if err != nil {
		return nil, err
	}
	return member, nil
}

func (s *service) RemoveMember(ctx context.Context, callerID, orgID, userID uuid.UUID) error {
	return s.locked(ctx, callerID, orgID, false, func(ctx context.Context, repo Repository, org *Organization) ([]audit.Event, error) {
		if userID == callerID {
			return nil, ErrCannotRemoveSelf
		}
		target, err := repo.GetMember(ctx, orgID, userID)
		if err != nil {
			return nil, err
		}
		if target.Role == policy.RoleOwner {
			if org.Role != policy.RoleOwner {
				return nil, ErrForbidden
			}
			if owners, err := repo.CountOwners(ctx, orgID); err != nil {
				return nil, err
			} else if owners <= 1 {
				return nil, ErrLastOwner
			}
		}
		if err := repo.RemoveMember(ctx, orgID, userID); err != nil {
			return nil, err
		}
		return []audit.Event{{
			UserID: callerID, Action: audit.ActionOrgMemberRemoved,
			TargetType: "member", TargetID: &userID, TargetName: target.Email,
			OrganizationID: &orgID, Metadata: map[string]interface{}{"role": target.Role},
		}}, nil
	})
}
