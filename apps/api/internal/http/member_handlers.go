package http

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/audit"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/http/middleware"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/policy"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/storage"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/users"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/validate"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/vaults"
)

// Request DTOs
type AddMemberRequest struct {
	Email string `json:"email"`
	Role  string `json:"role"`
}

type UpdateMemberRequest struct {
	Role string `json:"role"`
}

// Response DTOs
type MemberResponse struct {
	UserID      uuid.UUID         `json:"user_id"`
	Email       string            `json:"email"`
	Name        string            `json:"name"`
	Role        string            `json:"role"`
	Permissions MemberPermissions `json:"permissions"`
	AddedAt     time.Time         `json:"added_at"`
	AddedBy     string            `json:"added_by"` // display name; empty when unknown
	AddedByID   *uuid.UUID        `json:"added_by_id"`
}

type MemberPermissions struct {
	CanRead          bool `json:"can_read"`
	CanWrite         bool `json:"can_write"`
	CanReveal        bool `json:"can_reveal"`
	CanManageMembers bool `json:"can_manage_members"`
	CanDelete        bool `json:"can_delete"`
}

// MemberHandlers handles member-related HTTP requests
type MemberHandlers struct {
	vaultService  vaults.VaultService
	auditService  audit.AuditService
	policyService policy.PolicyService
	db            *pgxpool.Pool
	logger        *slog.Logger
}

// NewMemberHandlers creates a new instance of MemberHandlers
func NewMemberHandlers(vaultService vaults.VaultService, auditService audit.AuditService, policyService policy.PolicyService, db *pgxpool.Pool, logger *slog.Logger) *MemberHandlers {
	return &MemberHandlers{
		vaultService:  vaultService,
		auditService:  auditService,
		policyService: policyService,
		db:            db,
		logger:        logger,
	}
}

const invalidRoleMessage = "Invalid role. Must be one of: owner, admin, developer, oncall, viewer"

// HandleListMembers lists all members of a vault
func (h *MemberHandlers) HandleListMembers(w http.ResponseWriter, r *http.Request) {
	claims, err := middleware.GetUserClaims(r.Context())
	if err != nil {
		h.respondError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}

	vaultID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "Invalid vault ID format")
		return
	}

	if _, ok := authorizeVault(w, r, h.policyService, claims.UserID, vaultID, policy.ActionMemberRead, "Vault", h.logPolicyError); !ok {
		return
	}

	members, err := h.getVaultMembers(r.Context(), vaultID)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "Failed to get vault members", slog.Any("error", err))
		h.respondError(w, http.StatusInternalServerError, "internal_error", "Failed to get members")
		return
	}

	h.respondJSON(w, http.StatusOK, members)
}

// HandleAddMember adds a new member to the vault
func (h *MemberHandlers) HandleAddMember(w http.ResponseWriter, r *http.Request) {
	claims, err := middleware.GetUserClaims(r.Context())
	if err != nil {
		h.respondError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}

	vaultID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "Invalid vault ID format")
		return
	}

	var req AddMemberRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Email = users.NormalizeEmail(req.Email)
	if rejectInvalid(w, validate.Email(req.Email)) {
		return
	}

	if !policy.IsValidRole(req.Role) {
		h.respondError(w, http.StatusBadRequest, "invalid_request", invalidRoleMessage)
		return
	}

	if _, ok := authorizeVault(w, r, h.policyService, claims.UserID, vaultID, policy.ActionMemberManage, "Vault", h.logPolicyError); !ok {
		return
	}

	var member MemberResponse
	err = h.change(r.Context(), claims.UserID, vaultID, func(ctx context.Context, tx pgx.Tx, vault *vaults.Vault, callerRole string) ([]audit.Event, error) {
		// Only owners may grant the owner role, since owners can delete the vault
		if req.Role == policy.RoleOwner && callerRole != policy.RoleOwner {
			return nil, &refusal{http.StatusForbidden, "forbidden", "Only vault owners can add another owner"}
		}

		targetUser, err := h.getUserByEmail(ctx, tx, req.Email)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, &refusal{http.StatusNotFound, "not_found", "User not found with that email"}
		}
		if err != nil {
			return nil, fmt.Errorf("find user: %w", err)
		}

		if member, err := h.checkOrganizationMembership(ctx, tx, targetUser.ID, vault.OrganizationID); err != nil {
			return nil, err
		} else if !member {
			return nil, &refusal{http.StatusBadRequest, "invalid_request", "User must be a member of the organization first"}
		}

		if _, err := h.getVaultMemberRole(ctx, tx, targetUser.ID, vaultID); err == nil {
			return nil, &refusal{http.StatusConflict, "conflict", "User is already a member of this vault"}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("get member role: %w", err)
		}

		if err := h.addUserToVault(ctx, tx, targetUser.ID, vaultID, req.Role, claims.UserID); err != nil {
			return nil, fmt.Errorf("add member: %w", err)
		}
		if member, err = h.getVaultMember(ctx, tx, vaultID, targetUser.ID); err != nil {
			return nil, fmt.Errorf("load added member: %w", err)
		}
		return []audit.Event{memberEvent(claims.UserID, audit.ActionMemberAdded, vaultID, member, map[string]interface{}{"role": member.Role})}, nil
	})
	if err != nil {
		h.handleMemberError(w, r, err)
		return
	}

	h.respondJSON(w, http.StatusCreated, member)
}

// HandleUpdateMember updates a member's role
func (h *MemberHandlers) HandleUpdateMember(w http.ResponseWriter, r *http.Request) {
	claims, err := middleware.GetUserClaims(r.Context())
	if err != nil {
		h.respondError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}

	vaultID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "Invalid vault ID format")
		return
	}

	targetUserID, err := uuid.Parse(chi.URLParam(r, "userId"))
	if err != nil {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "Invalid user ID format")
		return
	}

	var req UpdateMemberRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	if !policy.IsValidRole(req.Role) {
		h.respondError(w, http.StatusBadRequest, "invalid_request", invalidRoleMessage)
		return
	}

	if _, ok := authorizeVault(w, r, h.policyService, claims.UserID, vaultID, policy.ActionMemberManage, "Vault", h.logPolicyError); !ok {
		return
	}

	var member MemberResponse
	err = h.change(r.Context(), claims.UserID, vaultID, func(ctx context.Context, tx pgx.Tx, _ *vaults.Vault, callerRole string) ([]audit.Event, error) {
		currentRole, err := h.getVaultMemberRole(ctx, tx, targetUserID, vaultID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, &refusal{http.StatusNotFound, "not_found", "Member not found in this vault"}
		}
		if err != nil {
			return nil, fmt.Errorf("get member role: %w", err)
		}

		if (req.Role == policy.RoleOwner || currentRole == policy.RoleOwner) && callerRole != policy.RoleOwner {
			return nil, &refusal{http.StatusForbidden, "forbidden", "Only vault owners can grant or change the owner role"}
		}

		if currentRole == policy.RoleOwner && req.Role != policy.RoleOwner {
			if err := h.keepAnOwner(ctx, tx, vaultID); err != nil {
				return nil, err
			}
		}

		if currentRole != req.Role {
			if err := h.updateVaultMemberRole(ctx, tx, targetUserID, vaultID, req.Role); err != nil {
				return nil, fmt.Errorf("update member role: %w", err)
			}
		}
		if member, err = h.getVaultMember(ctx, tx, vaultID, targetUserID); err != nil {
			return nil, fmt.Errorf("load updated member: %w", err)
		}
		if currentRole == req.Role {
			return nil, nil
		}
		return []audit.Event{memberEvent(claims.UserID, audit.ActionMemberRoleChanged, vaultID, member, map[string]interface{}{"old_role": currentRole, "new_role": req.Role})}, nil
	})
	if err != nil {
		h.handleMemberError(w, r, err)
		return
	}

	h.respondJSON(w, http.StatusOK, member)
}

// HandleRemoveMember removes a member from the vault
func (h *MemberHandlers) HandleRemoveMember(w http.ResponseWriter, r *http.Request) {
	claims, err := middleware.GetUserClaims(r.Context())
	if err != nil {
		h.respondError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}

	vaultID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "Invalid vault ID format")
		return
	}

	targetUserID, err := uuid.Parse(chi.URLParam(r, "userId"))
	if err != nil {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "Invalid user ID format")
		return
	}

	if _, ok := authorizeVault(w, r, h.policyService, claims.UserID, vaultID, policy.ActionMemberManage, "Vault", h.logPolicyError); !ok {
		return
	}

	// Prevent removing yourself
	if targetUserID == claims.UserID {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "Cannot remove yourself from the vault")
		return
	}

	err = h.change(r.Context(), claims.UserID, vaultID, func(ctx context.Context, tx pgx.Tx, _ *vaults.Vault, callerRole string) ([]audit.Event, error) {
		removed, err := h.getVaultMember(ctx, tx, vaultID, targetUserID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, &refusal{http.StatusNotFound, "not_found", "Member not found in this vault"}
		}
		if err != nil {
			return nil, fmt.Errorf("load member: %w", err)
		}

		if removed.Role == policy.RoleOwner {
			if callerRole != policy.RoleOwner {
				return nil, &refusal{http.StatusForbidden, "forbidden", "Only vault owners can remove an owner"}
			}
			if err := h.keepAnOwner(ctx, tx, vaultID); err != nil {
				return nil, err
			}
		}

		if err := h.removeUserFromVault(ctx, tx, targetUserID, vaultID); err != nil {
			return nil, fmt.Errorf("remove member: %w", err)
		}
		return []audit.Event{memberEvent(claims.UserID, audit.ActionMemberRemoved, vaultID, removed, map[string]interface{}{"role": removed.Role})}, nil
	})
	if err != nil {
		h.handleMemberError(w, r, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// Helper types and methods

type userInfo struct {
	ID    uuid.UUID
	Email string
	Name  string
}

// change runs one membership change holding the vault, so that the caller's role and the number of
// owners cannot change underneath it. The caller is checked again inside.
func (h *MemberHandlers) change(ctx context.Context, callerID, vaultID uuid.UUID,
	fn func(ctx context.Context, tx pgx.Tx, vault *vaults.Vault, callerRole string) ([]audit.Event, error)) error {
	return h.auditService.Change(ctx, func(ctx context.Context, tx pgx.Tx) ([]audit.Event, error) {
		vault, err := vaults.Lock(ctx, tx, vaultID, vaults.LockWrite)
		if err != nil {
			return nil, err
		}
		role, err := authorizeInTx(ctx, tx, callerID, vaultID, policy.ActionMemberManage)
		if err != nil {
			return nil, err
		}
		return fn(ctx, tx, vault, role)
	})
}

// memberEvent describes a membership change, targeting the member.
func memberEvent(actorID uuid.UUID, action string, vaultID uuid.UUID, member MemberResponse, metadata map[string]interface{}) audit.Event {
	return audit.Event{
		UserID: actorID, Action: action,
		TargetType: "member", TargetID: &member.UserID, TargetName: member.Email,
		VaultID: &vaultID, Metadata: metadata,
	}
}

func (h *MemberHandlers) handleMemberError(w http.ResponseWriter, r *http.Request, err error) {
	var refused *refusal
	var blocked *policy.OrgMFARequiredError
	switch {
	case writeTxError(w, err):
	case errors.As(err, &refused):
		h.respondError(w, refused.status, refused.code, refused.message)
	case errors.As(err, &blocked):
		writeOrgMFARequired(w, blocked)
	case errors.Is(err, vaults.ErrNotFound):
		h.respondError(w, http.StatusNotFound, "not_found", "Vault not found")
	default:
		h.logger.ErrorContext(r.Context(), "Unexpected member error", slog.Any("error", err))
		h.respondError(w, http.StatusInternalServerError, "internal_error", "An unexpected error occurred")
	}
}

func (h *MemberHandlers) logPolicyError(ctx context.Context, err error) {
	h.logger.ErrorContext(ctx, "Failed to check vault permissions", slog.Any("error", err))
}

func (h *MemberHandlers) checkOrganizationMembership(ctx context.Context, q storage.Querier, userID, organizationID uuid.UUID) (bool, error) {
	var exists bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM user_organizations WHERE user_id = $1 AND organization_id = $2)`, userID, organizationID).Scan(&exists)
	return exists, err
}

const memberSelect = `
	SELECT u.id, u.email, u.name, vm.role, vm.created_at, vm.added_by, COALESCE(adder.name, '')
	FROM users u
	JOIN vault_members vm ON u.id = vm.user_id
	LEFT JOIN users adder ON adder.id = vm.added_by
	WHERE vm.vault_id = $1
`

func (h *MemberHandlers) scanMember(row pgx.Row) (MemberResponse, error) {
	var m MemberResponse
	if err := row.Scan(&m.UserID, &m.Email, &m.Name, &m.Role, &m.AddedAt, &m.AddedByID, &m.AddedBy); err != nil {
		return m, err
	}
	m.Permissions = h.getRolePermissions(m.Role)
	return m, nil
}

func (h *MemberHandlers) getVaultMembers(ctx context.Context, vaultID uuid.UUID) ([]MemberResponse, error) {
	rows, err := h.db.Query(ctx, memberSelect+` ORDER BY vm.created_at`, vaultID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	members := make([]MemberResponse, 0)
	for rows.Next() {
		m, err := h.scanMember(rows)
		if err != nil {
			return nil, err
		}
		members = append(members, m)
	}
	return members, rows.Err()
}

func (h *MemberHandlers) getVaultMember(ctx context.Context, q storage.Querier, vaultID, userID uuid.UUID) (MemberResponse, error) {
	return h.scanMember(q.QueryRow(ctx, memberSelect+` AND vm.user_id = $2`, vaultID, userID))
}

func (h *MemberHandlers) getUserByEmail(ctx context.Context, q storage.Querier, email string) (*userInfo, error) {
	query := `SELECT id, email, name FROM users WHERE email = $1 AND deleted_at IS NULL`
	var u userInfo
	err := q.QueryRow(ctx, query, email).Scan(&u.ID, &u.Email, &u.Name)
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (h *MemberHandlers) addUserToVault(ctx context.Context, q storage.Querier, userID, vaultID uuid.UUID, role string, addedBy uuid.UUID) error {
	query := `INSERT INTO vault_members (user_id, vault_id, role, added_by, created_at) VALUES ($1, $2, $3, $4, NOW())`
	_, err := q.Exec(ctx, query, userID, vaultID, role, addedBy)
	return err
}

func (h *MemberHandlers) updateVaultMemberRole(ctx context.Context, q storage.Querier, userID, vaultID uuid.UUID, role string) error {
	query := `UPDATE vault_members SET role = $1 WHERE user_id = $2 AND vault_id = $3`
	_, err := q.Exec(ctx, query, role, userID, vaultID)
	return err
}

func (h *MemberHandlers) removeUserFromVault(ctx context.Context, q storage.Querier, userID, vaultID uuid.UUID) error {
	query := `DELETE FROM vault_members WHERE user_id = $1 AND vault_id = $2`
	_, err := q.Exec(ctx, query, userID, vaultID)
	return err
}

func (h *MemberHandlers) getVaultMemberRole(ctx context.Context, q storage.Querier, userID, vaultID uuid.UUID) (string, error) {
	query := `SELECT role FROM vault_members WHERE vault_id = $1 AND user_id = $2`
	var role string
	err := q.QueryRow(ctx, query, vaultID, userID).Scan(&role)
	return role, err
}

// keepAnOwner refuses to take away the last owner of a vault.
func (h *MemberHandlers) keepAnOwner(ctx context.Context, q storage.Querier, vaultID uuid.UUID) error {
	var owners int
	if err := q.QueryRow(ctx, `SELECT COUNT(*) FROM vault_members WHERE vault_id = $1 AND role = 'owner'`, vaultID).Scan(&owners); err != nil {
		return fmt.Errorf("count vault owners: %w", err)
	}
	if owners <= 1 {
		return &refusal{http.StatusBadRequest, "invalid_request", "A vault must keep at least one owner"}
	}
	return nil
}

func (h *MemberHandlers) getRolePermissions(role string) MemberPermissions {
	p := policy.PermissionsFor(role)
	return MemberPermissions{
		CanRead:          p.CanRead,
		CanWrite:         p.CanWrite,
		CanReveal:        p.CanReveal,
		CanManageMembers: p.CanManageMembers,
		CanDelete:        p.CanDelete,
	}
}

func (h *MemberHandlers) respondJSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

func (h *MemberHandlers) respondError(w http.ResponseWriter, status int, errorCode string, message string) {
	h.respondJSON(w, status, ErrorResponse{
		Error:   errorCode,
		Message: message,
	})
}
