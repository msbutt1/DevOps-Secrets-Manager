package http

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/audit"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/crypto"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/http/middleware"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/keys"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/policy"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/validate"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/vaults"
)

// rotateKeyTimeout is how long a data key rotation may take before its response is dropped.
const rotateKeyTimeout = 2 * time.Minute

// Request DTOs
type CreateVaultRequest struct {
	OrganizationID uuid.UUID `json:"organization_id"`
	Name           string    `json:"name"`
	Description    *string   `json:"description"`
}

type UpdateVaultRequest struct {
	Name        string  `json:"name"`
	Description *string `json:"description"`
}

// Response DTOs
type VaultResponse struct {
	ID               uuid.UUID  `json:"id"`
	OrganizationID   uuid.UUID  `json:"organization_id"`
	OrganizationName string     `json:"organization_name"`
	Name             string     `json:"name"`
	Description      *string    `json:"description"`
	UserRole         string     `json:"user_role"`
	SecretCount      int        `json:"secret_count"`
	EnvCount         int        `json:"env_count"`
	CreatedByID      *uuid.UUID `json:"created_by_id"`
	CreatedBy        string     `json:"created_by"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

// VaultHandlers handles vault-related HTTP requests
type VaultHandlers struct {
	vaultService  vaults.VaultService
	auditService  audit.AuditService
	policyService policy.PolicyService
	db            *pgxpool.Pool
	keyring       *crypto.Keyring
	logger        *slog.Logger
}

// NewVaultHandlers creates a new instance of VaultHandlers
func NewVaultHandlers(vaultService vaults.VaultService, auditService audit.AuditService, policyService policy.PolicyService, db *pgxpool.Pool, keyring *crypto.Keyring, logger *slog.Logger) *VaultHandlers {
	return &VaultHandlers{
		vaultService:  vaultService,
		auditService:  auditService,
		policyService: policyService,
		db:            db,
		keyring:       keyring,
		logger:        logger,
	}
}

// VaultKeyRotationResponse reports a data key rotation.
type VaultKeyRotationResponse struct {
	VaultID            uuid.UUID `json:"vault_id"`
	SecretsReencrypted int       `json:"secrets_reencrypted"`
	RotatedAt          time.Time `json:"rotated_at"`
}

// HandleRotateKey replaces the vault's data key and re-encrypts its secrets.
func (h *VaultHandlers) HandleRotateKey(w http.ResponseWriter, r *http.Request) {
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
	if _, ok := authorizeVault(w, r, h.policyService, claims.UserID, vaultID, policy.ActionVaultRotateKey, "Vault", h.logPolicyError); !ok {
		return
	}
	// A large vault can take longer than the server's usual write timeout, which would drop the
	// answer to a rotation that went through
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(rotateKeyTimeout)); err != nil {
		h.logger.WarnContext(r.Context(), "Could not extend the write deadline", slog.Any("error", err))
	}
	result, err := keys.RotateVaultDEK(r.Context(), h.db, h.keyring, h.auditService, vaultID, claims.UserID)
	if writeTxError(w, err) {
		return
	}
	if errors.Is(err, keys.ErrVaultNotFound) {
		h.respondError(w, http.StatusNotFound, "not_found", "Vault not found")
		return
	}
	if err != nil {
		h.logger.ErrorContext(r.Context(), "Failed to rotate vault data key", slog.String("vault_id", vaultID.String()), slog.Any("error", err))
		h.respondError(w, http.StatusInternalServerError, "internal_error", "Failed to rotate the vault key")
		return
	}

	h.respondJSON(w, http.StatusOK, VaultKeyRotationResponse{
		VaultID:            vaultID,
		SecretsReencrypted: result.SecretsReencrypted,
		RotatedAt:          time.Now().UTC(),
	})
}

// HandleCreateVault handles vault creation requests
func (h *VaultHandlers) HandleCreateVault(w http.ResponseWriter, r *http.Request) {
	// Get user ID from context
	claims, err := middleware.GetUserClaims(r.Context())
	if err != nil {
		h.respondError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}

	// Parse request body
	var req CreateVaultRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if rejectInvalid(w, validate.First(validate.Name("name", req.Name), validate.Description(req.Description))) {
		return
	}

	orgID := req.OrganizationID
	if orgID == uuid.Nil {
		orgID, err = h.defaultOrganization(r.Context(), claims.UserID)
		if errors.Is(err, pgx.ErrNoRows) {
			h.respondError(w, http.StatusBadRequest, "invalid_request", "No organization found for user")
			return
		}
		if err != nil {
			h.handleVaultError(w, r, err)
			return
		}
	}

	// Organization owners, admins and developers may create vaults; the creator becomes the vault owner
	allowed, err := h.policyService.CanOnOrg(r.Context(), claims.UserID, orgID, policy.ActionOrgVaultCreate)
	if err != nil {
		var blocked *policy.OrgMFARequiredError
		if errors.As(err, &blocked) {
			writeOrgMFARequired(w, blocked)
			return
		}
		if errors.Is(err, policy.ErrNoRole) {
			h.respondError(w, http.StatusForbidden, "forbidden", "User is not a member of this organization")
			return
		}
		h.logPolicyError(r.Context(), err)
		h.respondError(w, http.StatusInternalServerError, "internal_error", "Failed to check permissions")
		return
	}
	if !allowed {
		h.respondError(w, http.StatusForbidden, "forbidden", "Your organization role does not allow creating vaults")
		return
	}

	// The vault and its creator's membership are one change
	var vault *vaults.Vault
	err = h.auditService.Change(r.Context(), func(ctx context.Context, tx pgx.Tx) ([]audit.Event, error) {
		var err error
		if vault, err = h.vaultService.WithTx(tx).CreateVault(ctx, orgID, req.Name, req.Description, claims.UserID); err != nil {
			return nil, err
		}
		// Add creator as owner in vault_members
		if _, err := tx.Exec(ctx,
			`INSERT INTO vault_members (vault_id, user_id, role, added_by, created_at) VALUES ($1, $2, 'owner', $2, NOW())`,
			vault.ID, claims.UserID); err != nil {
			return nil, fmt.Errorf("add creator to vault members: %w", err)
		}
		return []audit.Event{vaultEvent(claims.UserID, audit.ActionVaultCreated, vault)}, nil
	})
	if err != nil {
		h.handleVaultError(w, r, err)
		return
	}

	// Return response without encrypted_dek
	h.respondJSON(w, http.StatusCreated, h.toVaultResponse(r.Context(), vault, claims.UserID))
}

// HandleListVaults handles vault listing requests - returns only vaults user is a member of
func (h *VaultHandlers) HandleListVaults(w http.ResponseWriter, r *http.Request) {
	// Get user ID from context
	claims, err := middleware.GetUserClaims(r.Context())
	if err != nil {
		h.respondError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}

	// Vaults the user is a member of, plus every vault in organizations they own or administer.
	// Vault membership only counts while the user is still in the vault's organization.
	query := `WITH` + accessibleVaultsCTE + `
		SELECT a.id FROM accessible a
		JOIN vaults v ON v.id = a.id
		ORDER BY v.created_at DESC
	`
	orgFilter, ok := organizationFilter(w, r)
	if !ok || refuseBlockedOrganization(w, r, h.policyService, h.logger, claims.UserID, orgFilter) {
		return
	}
	rows, err := h.db.Query(r.Context(), query, claims.UserID, orgFilter, policy.Session(r.Context()))
	if err != nil {
		h.logger.ErrorContext(r.Context(), "Failed to query user vaults", slog.Any("error", err))
		h.respondError(w, http.StatusInternalServerError, "internal_error", "Failed to list vaults")
		return
	}
	defer rows.Close()

	responses := make([]VaultResponse, 0)
	for rows.Next() {
		var vaultID uuid.UUID
		if err := rows.Scan(&vaultID); err != nil {
			h.logger.ErrorContext(r.Context(), "Failed to scan vault ID", slog.Any("error", err))
			continue
		}

		vault, err := h.vaultService.GetVault(r.Context(), vaultID)
		if err != nil {
			h.logger.ErrorContext(r.Context(), "Failed to get vault", slog.Any("error", err))
			continue
		}

		responses = append(responses, h.toVaultResponse(r.Context(), vault, claims.UserID))
	}

	h.respondJSON(w, http.StatusOK, responses)
}

// HandleGetVault handles vault retrieval requests
func (h *VaultHandlers) HandleGetVault(w http.ResponseWriter, r *http.Request) {
	// Get user ID from context
	claims, err := middleware.GetUserClaims(r.Context())
	if err != nil {
		h.respondError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}

	// Parse vault ID from URL parameter
	vaultIDStr := chi.URLParam(r, "id")
	vaultID, err := uuid.Parse(vaultIDStr)
	if err != nil {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "Invalid vault ID format")
		return
	}

	if _, ok := authorizeVault(w, r, h.policyService, claims.UserID, vaultID, policy.ActionVaultRead, "Vault", h.logPolicyError); !ok {
		return
	}

	// Get vault
	vault, err := h.vaultService.GetVault(r.Context(), vaultID)
	if err != nil {
		h.handleVaultError(w, r, err)
		return
	}

	h.respondJSON(w, http.StatusOK, h.toVaultResponse(r.Context(), vault, claims.UserID))
}

// HandleUpdateVault handles vault update requests
func (h *VaultHandlers) HandleUpdateVault(w http.ResponseWriter, r *http.Request) {
	// Get user ID from context
	claims, err := middleware.GetUserClaims(r.Context())
	if err != nil {
		h.respondError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}

	// Parse vault ID from URL parameter
	vaultIDStr := chi.URLParam(r, "id")
	vaultID, err := uuid.Parse(vaultIDStr)
	if err != nil {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "Invalid vault ID format")
		return
	}

	// Parse request body
	var req UpdateVaultRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if rejectInvalid(w, validate.First(validate.Name("name", req.Name), validate.Description(req.Description))) {
		return
	}

	if _, ok := authorizeVault(w, r, h.policyService, claims.UserID, vaultID, policy.ActionVaultWrite, "Vault", h.logPolicyError); !ok {
		return
	}

	// Update vault
	var updatedVault *vaults.Vault
	err = h.auditService.Change(r.Context(), func(ctx context.Context, tx pgx.Tx) ([]audit.Event, error) {
		if _, err := vaults.Lock(ctx, tx, vaultID, vaults.LockWrite); err != nil {
			return nil, err
		}
		var err error
		if updatedVault, err = h.vaultService.WithTx(tx).UpdateVault(ctx, vaultID, req.Name, req.Description); err != nil {
			return nil, err
		}
		return []audit.Event{vaultEvent(claims.UserID, audit.ActionVaultUpdated, updatedVault)}, nil
	})
	if err != nil {
		h.handleVaultError(w, r, err)
		return
	}

	h.respondJSON(w, http.StatusOK, h.toVaultResponse(r.Context(), updatedVault, claims.UserID))
}

// HandleDeleteVault handles vault deletion requests
func (h *VaultHandlers) HandleDeleteVault(w http.ResponseWriter, r *http.Request) {
	// Get user ID from context
	claims, err := middleware.GetUserClaims(r.Context())
	if err != nil {
		h.respondError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}

	// Parse vault ID from URL parameter
	vaultIDStr := chi.URLParam(r, "id")
	vaultID, err := uuid.Parse(vaultIDStr)
	if err != nil {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "Invalid vault ID format")
		return
	}

	if _, ok := authorizeVault(w, r, h.policyService, claims.UserID, vaultID, policy.ActionVaultDelete, "Vault", h.logPolicyError); !ok {
		return
	}

	// Delete vault
	err = h.auditService.Change(r.Context(), func(ctx context.Context, tx pgx.Tx) ([]audit.Event, error) {
		vault, err := vaults.Lock(ctx, tx, vaultID, vaults.LockWrite)
		if err != nil {
			return nil, err
		}
		if err := h.vaultService.WithTx(tx).DeleteVault(ctx, vaultID); err != nil {
			return nil, err
		}
		return []audit.Event{vaultEvent(claims.UserID, audit.ActionVaultDeleted, vault)}, nil
	})
	if err != nil {
		h.handleVaultError(w, r, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// vaultEvent describes something done to a vault.
func vaultEvent(userID uuid.UUID, action string, vault *vaults.Vault) audit.Event {
	return audit.Event{
		UserID: userID, Action: action,
		TargetType: "vault", TargetID: &vault.ID, TargetName: vault.Name,
		OrganizationID: &vault.OrganizationID, VaultID: &vault.ID,
	}
}

// defaultOrganization is where a vault goes when the request names none: the caller's oldest
// membership that does not block them, or failing that the oldest, for the refusal to name.
func (h *VaultHandlers) defaultOrganization(ctx context.Context, userID uuid.UUID) (uuid.UUID, error) {
	var orgID uuid.UUID
	err := h.db.QueryRow(ctx, `
		SELECT o.id FROM user_organizations uo
		JOIN organizations o ON o.id = uo.organization_id AND o.deleted_at IS NULL
		WHERE uo.user_id = $1
		ORDER BY o.id IN (`+policy.BlockedOrganizationsSQL("$1", "$2")+`), uo.created_at, o.id
		LIMIT 1`, userID, policy.Session(ctx)).Scan(&orgID)
	return orgID, err
}

// toVaultResponse converts a Vault domain model to VaultResponse DTO
func (h *VaultHandlers) toVaultResponse(ctx context.Context, vault *vaults.Vault, userID uuid.UUID) VaultResponse {
	// Get organization name
	orgName := h.getOrgName(ctx, vault.OrganizationID)

	// Get user's role for this vault from vault_members
	userRole := h.getVaultUserRole(ctx, vault.ID, userID)

	// Get counts
	envCount, secretCount := h.getVaultCounts(ctx, vault.ID)

	return VaultResponse{
		ID:               vault.ID,
		OrganizationID:   vault.OrganizationID,
		OrganizationName: orgName,
		Name:             vault.Name,
		Description:      vault.Description,
		UserRole:         userRole,
		SecretCount:      secretCount,
		EnvCount:         envCount,
		CreatedByID:      vault.CreatedBy,
		CreatedBy:        h.getCreatorName(ctx, vault.CreatedBy),
		CreatedAt:        vault.CreatedAt,
		UpdatedAt:        vault.UpdatedAt,
	}
}

// getOrgName fetches organization name
func (h *VaultHandlers) getOrgName(ctx context.Context, orgID uuid.UUID) string {
	var orgName string
	h.db.QueryRow(ctx, "SELECT name FROM organizations WHERE id = $1", orgID).Scan(&orgName)
	if orgName == "" {
		return "Unknown"
	}
	return orgName
}

// getCreatorName returns the vault creator's display name, or "" when unknown
func (h *VaultHandlers) getCreatorName(ctx context.Context, userID *uuid.UUID) string {
	if userID == nil {
		return ""
	}
	var name string
	if err := h.db.QueryRow(ctx, "SELECT name FROM users WHERE id = $1", *userID).Scan(&name); err != nil {
		return ""
	}
	return name
}

// getVaultUserRole gets the user's effective role on a vault (vault membership or inherited
// organization owner/admin role)
func (h *VaultHandlers) getVaultUserRole(ctx context.Context, vaultID, userID uuid.UUID) string {
	role, err := h.policyService.VaultRole(ctx, userID, vaultID)
	if err != nil {
		if !errors.Is(err, policy.ErrVaultNotFound) {
			h.logPolicyError(ctx, err)
		}
		return ""
	}
	return role
}

// logPolicyError logs a failed permission lookup
func (h *VaultHandlers) logPolicyError(ctx context.Context, err error) {
	h.logger.ErrorContext(ctx, "Failed to check permissions", slog.Any("error", err))
}

// getVaultCounts returns environment and secret counts for a vault
func (h *VaultHandlers) getVaultCounts(ctx context.Context, vaultID uuid.UUID) (envCount, secretCount int) {
	// Count environments
	h.db.QueryRow(ctx, "SELECT COUNT(*) FROM environments WHERE vault_id = $1", vaultID).Scan(&envCount)

	// Count secrets across all environments in this vault
	h.db.QueryRow(ctx, `
		SELECT COUNT(*) FROM secrets s
		JOIN environments e ON s.environment_id = e.id
		WHERE e.vault_id = $1
	`, vaultID).Scan(&secretCount)

	return envCount, secretCount
}

// handleVaultError maps vault service errors to appropriate HTTP responses
func (h *VaultHandlers) handleVaultError(w http.ResponseWriter, r *http.Request, err error) {
	if writeTxError(w, err) {
		return
	}
	switch {
	case errors.Is(err, vaults.ErrNotFound):
		h.respondError(w, http.StatusNotFound, "not_found", "Vault not found")
	case errors.Is(err, vaults.ErrDuplicate):
		h.respondError(w, http.StatusConflict, "duplicate", "Vault already exists")
	default:
		h.logger.ErrorContext(r.Context(), "Unexpected vault error", slog.Any("error", err))
		h.respondError(w, http.StatusInternalServerError, "internal_error", "An unexpected error occurred")
	}
}

// respondJSON writes a JSON response
func (h *VaultHandlers) respondJSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		h.logger.Error("Failed to encode JSON response", slog.Any("error", err))
	}
}

// respondError writes an error response
func (h *VaultHandlers) respondError(w http.ResponseWriter, status int, error string, message string) {
	h.respondJSON(w, status, ErrorResponse{
		Error:   error,
		Message: message,
	})
}
