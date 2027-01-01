package policy

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/storage"
)

// policyService implements the PolicyService interface
type policyService struct {
	db storage.Querier
}

// NewPolicyService creates a new instance of PolicyService. Every call reads the database, so a
// service made on a transaction checks the caller inside it.
func NewPolicyService(db storage.Querier) PolicyService {
	return &policyService{db: db}
}

// GetUserRole retrieves the user's role in a specific organization
func (s *policyService) GetUserRole(ctx context.Context, userID, orgID uuid.UUID) (string, error) {
	query := `
		SELECT uo.role, o.name, ` + blockedCondition("$1", "$3") + `
		FROM user_organizations uo
		JOIN organizations o ON o.id = uo.organization_id
		WHERE uo.user_id = $1 AND uo.organization_id = $2
	`
	var role, name string
	var blocked bool
	if err := s.db.QueryRow(ctx, query, userID, orgID, Session(ctx)).Scan(&role, &name, &blocked); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrNoRole
		}
		return "", err
	}
	if blocked {
		return "", &OrgMFARequiredError{OrganizationID: orgID, OrganizationName: name}
	}
	return role, nil
}

// CanOnOrg checks an organization-scoped action; users outside the organization get ErrNoRole.
func (s *policyService) CanOnOrg(ctx context.Context, userID, orgID uuid.UUID, action Action) (bool, error) {
	role, err := s.GetUserRole(ctx, userID, orgID)
	if err != nil {
		return false, err
	}
	return OrgRoleAllows(role, action), nil
}

// VaultRole returns the caller's effective role on a live vault.
func (s *policyService) VaultRole(ctx context.Context, userID, vaultID uuid.UUID) (string, error) {
	query := `
		SELECT COALESCE(vm.role, ''), COALESCE(uo.role, ''), o.id, o.name, ` + blockedCondition("$1", "$3") + `
		FROM vaults v
		JOIN organizations o ON o.id = v.organization_id
		LEFT JOIN vault_members vm ON vm.vault_id = v.id AND vm.user_id = $1
		LEFT JOIN user_organizations uo ON uo.organization_id = v.organization_id AND uo.user_id = $1
		WHERE v.id = $2 AND v.deleted_at IS NULL
	`
	var vaultRole, orgRole string
	var org OrgMFARequiredError
	var blocked bool
	if err := s.db.QueryRow(ctx, query, userID, vaultID, Session(ctx)).Scan(&vaultRole, &orgRole, &org.OrganizationID, &org.OrganizationName, &blocked); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrVaultNotFound
		}
		return "", err
	}

	role := EffectiveVaultRole(vaultRole, orgRole)
	if role == "" {
		return "", ErrVaultNotFound
	}
	// After the role, so that someone with none learns nothing
	if blocked {
		return "", &org
	}
	return role, nil
}

// CanOnVault checks a vault-scoped action against the caller's effective vault role.
func (s *policyService) CanOnVault(ctx context.Context, userID, vaultID uuid.UUID, action Action) (bool, error) {
	role, err := s.VaultRole(ctx, userID, vaultID)
	if err != nil {
		return false, err
	}
	return RoleAllows(role, action), nil
}
