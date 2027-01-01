package http

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/audit"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/environments"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/http/middleware"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/policy"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/secrets"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/validate"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/vaults"
)

// Request DTOs
type CreateSecretRequest struct {
	KeyName              string                 `json:"key_name"`
	Value                string                 `json:"value"`
	Description          *string                `json:"description"`
	RotationIntervalDays *int                   `json:"rotation_interval_days"`
	ExpiresAt            *time.Time             `json:"expires_at"`
	Metadata             map[string]interface{} `json:"metadata"`
}

type UpdateSecretRequest struct {
	// Value is optional: when omitted the stored value is kept and only metadata changes.
	Value                *string                `json:"value"`
	Description          *string                `json:"description"`
	RotationIntervalDays *int                   `json:"rotation_interval_days"`
	ExpiresAt            *time.Time             `json:"expires_at"`
	Metadata             map[string]interface{} `json:"metadata"`
}

// Response DTOs
type SecretMetadataResponse struct {
	ID                   uuid.UUID               `json:"id"`
	EnvironmentID        uuid.UUID               `json:"environment_id"`
	KeyName              string                  `json:"key_name"`
	Description          *string                 `json:"description,omitempty"`
	RotationIntervalDays *int                    `json:"rotation_interval_days,omitempty"`
	ExpiresAt            *time.Time              `json:"expires_at,omitempty"`
	LastRotatedAt        *time.Time              `json:"last_rotated_at,omitempty"`
	Metadata             map[string]interface{}  `json:"metadata,omitempty"`
	CreatedBy            uuid.UUID               `json:"created_by"`
	CreatedAt            time.Time               `json:"created_at"`
	UpdatedAt            time.Time               `json:"updated_at"`
	LastUpdatedAt        time.Time               `json:"last_updated_at"`
	LastUpdatedByID      *uuid.UUID              `json:"last_updated_by_id"`
	LastUpdatedBy        string                  `json:"last_updated_by"`
	RotationPolicy       *RotationPolicyResponse `json:"rotation_policy"`
	Version              int                     `json:"version"`
}

// SecretVersionResponse describes one value a secret has had, without the value.
type SecretVersionResponse struct {
	Version      int        `json:"version"`
	CreatedAt    time.Time  `json:"created_at"`
	CreatedByID  *uuid.UUID `json:"created_by_id"`
	CreatedBy    string     `json:"created_by"`
	RestoredFrom *int       `json:"restored_from"`
	Current      bool       `json:"current"`
}

// RotationPolicyResponse describes when a secret with a rotation interval is next due.
type RotationPolicyResponse struct {
	IntervalDays   int        `json:"interval_days"`
	LastRotatedAt  *time.Time `json:"last_rotated_at"`
	NextRotationAt time.Time  `json:"next_rotation_at"`
}

type SecretRevealResponse struct {
	ID      uuid.UUID `json:"id"`
	KeyName string    `json:"key_name"`
	Value   string    `json:"value"`
	// ExpiresIn is how many seconds clients should show the value before hiding it again.
	ExpiresIn int `json:"expires_in"`
}

// SecretHandlers handles secret-related HTTP requests
type SecretHandlers struct {
	secretService secrets.SecretService
	envService    environments.EnvironmentService
	policyService policy.PolicyService
	db            *pgxpool.Pool
	logger        *slog.Logger

	revealAutoHideSeconds int
}

// NewSecretHandlers creates a new instance of SecretHandlers
func NewSecretHandlers(secretService secrets.SecretService, envService environments.EnvironmentService, policyService policy.PolicyService, db *pgxpool.Pool, logger *slog.Logger, revealAutoHideSeconds int) *SecretHandlers {
	return &SecretHandlers{
		revealAutoHideSeconds: revealAutoHideSeconds,
		secretService:         secretService,
		envService:            envService,
		policyService:         policyService,
		db:                    db,
		logger:                logger,
	}
}

// HandleListSecrets handles listing secrets for an environment
func (h *SecretHandlers) HandleListSecrets(w http.ResponseWriter, r *http.Request) {
	// Get user ID from context
	claims, err := middleware.GetUserClaims(r.Context())
	if err != nil {
		h.respondError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}

	// Parse environment ID from URL parameter
	envIDStr := chi.URLParam(r, "id")
	envID, err := uuid.Parse(envIDStr)
	if err != nil {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "Invalid environment ID format")
		return
	}

	// Resolve the environment, then check the caller's role on the vault that owns it
	environment, err := h.envService.GetEnvironment(r.Context(), envID)
	if err != nil {
		h.handleEnvironmentError(w, r, err)
		return
	}

	if _, ok := authorizeVault(w, r, h.policyService, claims.UserID, environment.VaultID, policy.ActionSecretRead, "Environment", h.logPolicyError); !ok {
		return
	}

	// List secrets by environment
	secretList, err := h.secretService.ListSecretsByEnvironment(r.Context(), envID)
	if err != nil {
		h.handleSecretError(w, r, err)
		return
	}

	// Convert to response DTOs
	responses := make([]SecretMetadataResponse, 0, len(secretList))
	for _, secret := range secretList {
		responses = append(responses, h.toSecretMetadataResponse(secret))
	}

	h.respondJSON(w, http.StatusOK, responses)
}

// HandleCreateSecret handles secret creation
func (h *SecretHandlers) HandleCreateSecret(w http.ResponseWriter, r *http.Request) {
	// Get user ID from context
	claims, err := middleware.GetUserClaims(r.Context())
	if err != nil {
		h.respondError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}

	// Parse environment ID from URL parameter
	envIDStr := chi.URLParam(r, "id")
	envID, err := uuid.Parse(envIDStr)
	if err != nil {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "Invalid environment ID format")
		return
	}

	// Resolve the environment, then check the caller's role on the vault that owns it
	environment, err := h.envService.GetEnvironment(r.Context(), envID)
	if err != nil {
		h.handleEnvironmentError(w, r, err)
		return
	}

	if _, ok := authorizeVault(w, r, h.policyService, claims.UserID, environment.VaultID, policy.ActionSecretWrite, "Environment", h.logPolicyError); !ok {
		return
	}

	// Parse request body
	var req CreateSecretRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if rejectInvalid(w, validate.First(
		validate.KeyName(req.KeyName),
		validate.SecretValue(req.Value),
		validate.Description(req.Description),
		validate.RotationDays(req.RotationIntervalDays),
		validate.Metadata(req.Metadata),
	)) {
		return
	}

	// Create secret
	secret, err := h.secretService.CreateSecret(
		r.Context(),
		envID,
		req.KeyName,
		req.Value,
		req.Description,
		req.RotationIntervalDays,
		req.ExpiresAt,
		req.Metadata,
		claims.UserID,
	)
	if err != nil {
		h.handleSecretError(w, r, err)
		return
	}

	h.respondJSON(w, http.StatusCreated, h.toSecretMetadataResponse(h.reload(r, secret)))
}

// HandleUpdateSecret handles secret updates
func (h *SecretHandlers) HandleUpdateSecret(w http.ResponseWriter, r *http.Request) {
	// Get user ID from context
	claims, err := middleware.GetUserClaims(r.Context())
	if err != nil {
		h.respondError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}

	// Parse secret ID from URL parameter
	secretIDStr := chi.URLParam(r, "id")
	secretID, err := uuid.Parse(secretIDStr)
	if err != nil {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "Invalid secret ID format")
		return
	}

	// Get secret metadata
	secret, err := h.secretService.GetSecretMetadata(r.Context(), secretID)
	if err != nil {
		h.handleSecretError(w, r, err)
		return
	}

	// Resolve the environment, then check the caller's role on the vault that owns it
	environment, err := h.envService.GetEnvironment(r.Context(), secret.EnvironmentID)
	if err != nil {
		if errors.Is(err, environments.ErrNotFound) {
			h.respondError(w, http.StatusNotFound, "not_found", "Secret not found")
			return
		}
		h.handleEnvironmentError(w, r, err)
		return
	}

	if _, ok := authorizeVault(w, r, h.policyService, claims.UserID, environment.VaultID, policy.ActionSecretWrite, "Secret", h.logPolicyError); !ok {
		return
	}

	// Parse request body
	var req UpdateSecretRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	var valueErr error
	if req.Value != nil {
		valueErr = validate.SecretValue(*req.Value)
	}
	if rejectInvalid(w, validate.First(
		valueErr,
		validate.Description(req.Description),
		validate.RotationDays(req.RotationIntervalDays),
		validate.Metadata(req.Metadata),
	)) {
		return
	}

	// Update secret
	updatedSecret, err := h.secretService.UpdateSecret(
		r.Context(),
		secretID,
		req.Value,
		req.Description,
		req.RotationIntervalDays,
		req.ExpiresAt,
		req.Metadata,
		claims.UserID,
	)
	if err != nil {
		h.handleSecretError(w, r, err)
		return
	}

	h.respondJSON(w, http.StatusOK, h.toSecretMetadataResponse(h.reload(r, updatedSecret)))
}

// HandleDeleteSecret handles secret deletion
func (h *SecretHandlers) HandleDeleteSecret(w http.ResponseWriter, r *http.Request) {
	// Get user ID from context
	claims, err := middleware.GetUserClaims(r.Context())
	if err != nil {
		h.respondError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}

	// Parse secret ID from URL parameter
	secretIDStr := chi.URLParam(r, "id")
	secretID, err := uuid.Parse(secretIDStr)
	if err != nil {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "Invalid secret ID format")
		return
	}

	// Get secret metadata
	secret, err := h.secretService.GetSecretMetadata(r.Context(), secretID)
	if err != nil {
		h.handleSecretError(w, r, err)
		return
	}

	// Resolve the environment, then check the caller's role on the vault that owns it
	environment, err := h.envService.GetEnvironment(r.Context(), secret.EnvironmentID)
	if err != nil {
		if errors.Is(err, environments.ErrNotFound) {
			h.respondError(w, http.StatusNotFound, "not_found", "Secret not found")
			return
		}
		h.handleEnvironmentError(w, r, err)
		return
	}

	if _, ok := authorizeVault(w, r, h.policyService, claims.UserID, environment.VaultID, policy.ActionSecretDelete, "Secret", h.logPolicyError); !ok {
		return
	}

	// Delete secret
	if err := h.secretService.DeleteSecret(r.Context(), secretID, claims.UserID); err != nil {
		h.handleSecretError(w, r, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// HandleRevealSecret handles secret value revelation
func (h *SecretHandlers) HandleRevealSecret(w http.ResponseWriter, r *http.Request) {
	// Get user ID from context
	claims, err := middleware.GetUserClaims(r.Context())
	if err != nil {
		h.respondError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}

	// Parse secret ID from URL parameter
	secretIDStr := chi.URLParam(r, "id")
	secretID, err := uuid.Parse(secretIDStr)
	if err != nil {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "Invalid secret ID format")
		return
	}

	// Get secret metadata
	secret, err := h.secretService.GetSecretMetadata(r.Context(), secretID)
	if err != nil {
		h.handleSecretError(w, r, err)
		return
	}

	// Resolve the environment, then check the caller's role on the vault that owns it
	environment, err := h.envService.GetEnvironment(r.Context(), secret.EnvironmentID)
	if err != nil {
		if errors.Is(err, environments.ErrNotFound) {
			h.respondError(w, http.StatusNotFound, "not_found", "Secret not found")
			return
		}
		h.handleEnvironmentError(w, r, err)
		return
	}

	if _, ok := authorizeVault(w, r, h.policyService, claims.UserID, environment.VaultID, policy.ActionSecretReveal, "Secret", h.logPolicyError); !ok {
		return
	}

	// Reveal secret (this will audit log the reveal action)
	plaintextValue, err := h.secretService.RevealSecret(r.Context(), secretID, claims.UserID)
	if err != nil {
		h.handleSecretError(w, r, err)
		return
	}

	response := SecretRevealResponse{
		ID:        secret.ID,
		KeyName:   secret.KeyName,
		Value:     plaintextValue,
		ExpiresIn: h.revealAutoHideSeconds,
	}

	h.respondJSON(w, http.StatusOK, response)
}

// authorizeEnvironment checks the caller's role on the vault that owns the environment in the URL.
func (h *SecretHandlers) authorizeEnvironment(w http.ResponseWriter, r *http.Request, action policy.Action) (uuid.UUID, uuid.UUID, bool) {
	claims, err := middleware.GetUserClaims(r.Context())
	if err != nil {
		h.respondError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return uuid.Nil, uuid.Nil, false
	}
	envID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "Invalid environment ID format")
		return uuid.Nil, uuid.Nil, false
	}
	environment, err := h.envService.GetEnvironment(r.Context(), envID)
	if err != nil {
		h.handleEnvironmentError(w, r, err)
		return uuid.Nil, uuid.Nil, false
	}
	if _, ok := authorizeVault(w, r, h.policyService, claims.UserID, environment.VaultID, action, "Environment", h.logPolicyError); !ok {
		return uuid.Nil, uuid.Nil, false
	}
	return claims.UserID, envID, true
}

// ExportResponse holds every decrypted value of an environment.
type ExportResponse struct {
	Secrets []TokenSecret `json:"secrets"`
}

// HandleExportEnvironment decrypts all values of an environment for download (reveal
// permission). Audited once as env.exported with the keys.
func (h *SecretHandlers) HandleExportEnvironment(w http.ResponseWriter, r *http.Request) {
	userID, envID, ok := h.authorizeEnvironment(w, r, policy.ActionSecretReveal)
	if !ok {
		return
	}
	values, err := h.secretService.ExportEnvironment(r.Context(), envID, audit.Event{
		UserID:   userID,
		Metadata: map[string]interface{}{"via": "web_export"},
	})
	if err != nil {
		h.handleSecretError(w, r, err)
		return
	}
	out := ExportResponse{Secrets: make([]TokenSecret, 0, len(values))}
	for _, v := range values {
		out.Secrets = append(out.Secrets, TokenSecret{Key: v.Key, Value: v.Value, ExpiresAt: v.ExpiresAt})
	}
	h.respondJSON(w, http.StatusOK, out)
}

// MaxImportEntries bounds one import request.
const MaxImportEntries = secrets.MaxBatchKeys

// ImportRequest carries parsed .env pairs.
type ImportRequest struct {
	Secrets []struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	} `json:"secrets"`
	Overwrite bool `json:"overwrite"`
	DryRun    bool `json:"dry_run"`
}

// ImportResponse lists what the import did, or would do for a dry run.
type ImportResponse struct {
	Created   []string `json:"created"`
	Updated   []string `json:"updated"`
	Unchanged []string `json:"unchanged"`
	Skipped   []string `json:"skipped"`
	DryRun    bool     `json:"dry_run"`
}

// HandleImportEnvironment creates and optionally updates secrets from .env pairs (write permission).
func (h *SecretHandlers) HandleImportEnvironment(w http.ResponseWriter, r *http.Request) {
	userID, envID, ok := h.authorizeEnvironment(w, r, policy.ActionSecretWrite)
	if !ok {
		return
	}
	var req ImportRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if len(req.Secrets) == 0 || len(req.Secrets) > MaxImportEntries {
		h.respondError(w, http.StatusBadRequest, "validation_failed", fmt.Sprintf("secrets must contain between 1 and %d entries", MaxImportEntries))
		return
	}
	pairs := make([]secrets.KeyValue, 0, len(req.Secrets))
	seen := make(map[string]bool, len(req.Secrets))
	for _, s := range req.Secrets {
		if err := validate.First(validate.KeyName(s.Key), validate.SecretValue(s.Value)); err != nil {
			h.respondError(w, http.StatusBadRequest, "validation_failed", s.Key+": "+err.Error())
			return
		}
		if seen[s.Key] {
			h.respondError(w, http.StatusBadRequest, "validation_failed", "duplicate key "+s.Key)
			return
		}
		seen[s.Key] = true
		pairs = append(pairs, secrets.KeyValue{Key: s.Key, Value: s.Value})
	}
	result, err := h.secretService.ImportEnvironment(r.Context(), envID, pairs, req.Overwrite, req.DryRun, userID)
	if err != nil {
		h.handleSecretError(w, r, err)
		return
	}
	h.respondJSON(w, http.StatusOK, ImportResponse{
		Created: result.Created, Updated: result.Updated, Unchanged: result.Unchanged,
		Skipped: result.Skipped, DryRun: req.DryRun,
	})
}

// CopyRequest copies keys from another environment of the same vault.
type CopyRequest struct {
	SourceEnvironmentID uuid.UUID `json:"source_environment_id"`
	// Keys limits the copy; empty means every key in the source environment.
	Keys      []string `json:"keys"`
	Overwrite bool     `json:"overwrite"`
	DryRun    bool     `json:"dry_run"`
}

// HandleCopySecrets copies values from another environment. It needs write permission on the
// vault (checked for the target) and reveal permission to read the source values.
func (h *SecretHandlers) HandleCopySecrets(w http.ResponseWriter, r *http.Request) {
	userID, targetEnvID, ok := h.authorizeEnvironment(w, r, policy.ActionSecretWrite)
	if !ok {
		return
	}
	var req CopyRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.SourceEnvironmentID == uuid.Nil {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "source_environment_id is required")
		return
	}
	if len(req.Keys) > MaxImportEntries {
		h.respondError(w, http.StatusBadRequest, "validation_failed", fmt.Sprintf("keys must contain at most %d entries", MaxImportEntries))
		return
	}
	// Reading the source values is a decryption, so the caller must be allowed to reveal
	source, err := h.envService.GetEnvironment(r.Context(), req.SourceEnvironmentID)
	if err != nil {
		if errors.Is(err, environments.ErrNotFound) {
			h.respondError(w, http.StatusNotFound, "not_found", "Environment not found")
			return
		}
		h.handleEnvironmentError(w, r, err)
		return
	}
	if _, ok := authorizeVault(w, r, h.policyService, userID, source.VaultID, policy.ActionSecretReveal, "Environment", h.logPolicyError); !ok {
		return
	}

	result, err := h.secretService.CopySecrets(r.Context(), req.SourceEnvironmentID, targetEnvID, req.Keys, req.Overwrite, req.DryRun, userID)
	if err != nil {
		h.handleSecretError(w, r, err)
		return
	}
	h.respondJSON(w, http.StatusOK, ImportResponse{
		Created: result.Created, Updated: result.Updated, Unchanged: result.Unchanged,
		Skipped: result.Skipped, DryRun: req.DryRun,
	})
}

// authorizeSecret resolves the secret in the URL and checks the caller's role on its vault. It
// writes the error response and returns false when the request cannot continue.
func (h *SecretHandlers) authorizeSecret(w http.ResponseWriter, r *http.Request, action policy.Action) (uuid.UUID, *secrets.Secret, bool) {
	claims, err := middleware.GetUserClaims(r.Context())
	if err != nil {
		h.respondError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return uuid.Nil, nil, false
	}
	secretID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "Invalid secret ID format")
		return uuid.Nil, nil, false
	}
	secret, err := h.secretService.GetSecretMetadata(r.Context(), secretID)
	if err != nil {
		h.handleSecretError(w, r, err)
		return uuid.Nil, nil, false
	}
	environment, err := h.envService.GetEnvironment(r.Context(), secret.EnvironmentID)
	if err != nil {
		if errors.Is(err, environments.ErrNotFound) {
			h.respondError(w, http.StatusNotFound, "not_found", "Secret not found")
			return uuid.Nil, nil, false
		}
		h.handleEnvironmentError(w, r, err)
		return uuid.Nil, nil, false
	}
	if _, ok := authorizeVault(w, r, h.policyService, claims.UserID, environment.VaultID, action, "Secret", h.logPolicyError); !ok {
		return uuid.Nil, nil, false
	}
	return claims.UserID, secret, true
}

// versionParam parses the {version} URL parameter.
func (h *SecretHandlers) versionParam(w http.ResponseWriter, r *http.Request) (int, bool) {
	version, err := strconv.Atoi(chi.URLParam(r, "version"))
	if err != nil || version < 1 {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "Version must be a positive integer")
		return 0, false
	}
	return version, true
}

// HandleListVersions lists a secret's versions (read permission).
func (h *SecretHandlers) HandleListVersions(w http.ResponseWriter, r *http.Request) {
	_, secret, ok := h.authorizeSecret(w, r, policy.ActionSecretRead)
	if !ok {
		return
	}
	versions, err := h.secretService.ListVersions(r.Context(), secret.ID)
	if err != nil {
		h.handleSecretError(w, r, err)
		return
	}
	out := make([]SecretVersionResponse, 0, len(versions))
	for _, v := range versions {
		out = append(out, SecretVersionResponse{
			Version: v.Version, CreatedAt: v.CreatedAt, CreatedByID: v.CreatedBy, CreatedBy: v.CreatedByName,
			RestoredFrom: v.RestoredFrom, Current: v.Version == secret.Version,
		})
	}
	h.respondJSON(w, http.StatusOK, out)
}

// HandleRevealVersion decrypts one earlier value (reveal permission, audited).
func (h *SecretHandlers) HandleRevealVersion(w http.ResponseWriter, r *http.Request) {
	userID, secret, ok := h.authorizeSecret(w, r, policy.ActionSecretReveal)
	if !ok {
		return
	}
	version, ok := h.versionParam(w, r)
	if !ok {
		return
	}
	value, err := h.secretService.RevealVersion(r.Context(), secret.ID, version, userID)
	if err != nil {
		h.handleSecretError(w, r, err)
		return
	}
	h.respondJSON(w, http.StatusOK, SecretRevealResponse{ID: secret.ID, KeyName: secret.KeyName, Value: value, ExpiresIn: h.revealAutoHideSeconds})
}

// HandleRestoreVersion makes an earlier value current again (write permission, audited).
func (h *SecretHandlers) HandleRestoreVersion(w http.ResponseWriter, r *http.Request) {
	userID, secret, ok := h.authorizeSecret(w, r, policy.ActionSecretWrite)
	if !ok {
		return
	}
	version, ok := h.versionParam(w, r)
	if !ok {
		return
	}
	restored, err := h.secretService.RestoreVersion(r.Context(), secret.ID, version, userID)
	if err != nil {
		h.handleSecretError(w, r, err)
		return
	}
	h.respondJSON(w, http.StatusOK, h.toSecretMetadataResponse(h.reload(r, restored)))
}

// logPolicyError logs a failed permission lookup
func (h *SecretHandlers) logPolicyError(ctx context.Context, err error) {
	h.logger.ErrorContext(ctx, "Failed to check vault permissions", slog.Any("error", err))
}

// toSecretMetadataResponse converts a Secret domain model to SecretMetadataResponse DTO
func (h *SecretHandlers) toSecretMetadataResponse(secret *secrets.Secret) SecretMetadataResponse {
	return SecretMetadataResponse{
		ID:                   secret.ID,
		EnvironmentID:        secret.EnvironmentID,
		KeyName:              secret.KeyName,
		Description:          secret.Description,
		RotationIntervalDays: secret.RotationIntervalDays,
		ExpiresAt:            secret.ExpiresAt,
		LastRotatedAt:        secret.LastRotatedAt,
		Metadata:             secret.Metadata,
		CreatedBy:            secret.CreatedBy,
		CreatedAt:            secret.CreatedAt,
		UpdatedAt:            secret.UpdatedAt,
		LastUpdatedAt:        secret.UpdatedAt,
		LastUpdatedByID:      secret.UpdatedBy,
		LastUpdatedBy:        secret.UpdatedByName,
		RotationPolicy:       rotationPolicy(secret),
		Version:              secret.Version,
	}
}

// reload re-reads a secret after a write so joined fields such as the editor's name are filled in.
func (h *SecretHandlers) reload(r *http.Request, secret *secrets.Secret) *secrets.Secret {
	fresh, err := h.secretService.GetSecretMetadata(r.Context(), secret.ID)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "Failed to reload secret", slog.Any("error", err))
		return secret
	}
	return fresh
}

// rotationPolicy computes the rotation schedule; secrets without an interval have none. A secret
// that has never been rotated is due one interval after it was created.
func rotationPolicy(secret *secrets.Secret) *RotationPolicyResponse {
	if secret.RotationIntervalDays == nil || *secret.RotationIntervalDays <= 0 {
		return nil
	}
	from := secret.CreatedAt
	if secret.LastRotatedAt != nil {
		from = *secret.LastRotatedAt
	}
	return &RotationPolicyResponse{
		IntervalDays:   *secret.RotationIntervalDays,
		LastRotatedAt:  secret.LastRotatedAt,
		NextRotationAt: from.AddDate(0, 0, *secret.RotationIntervalDays),
	}
}

// handleSecretError maps secret service errors to appropriate HTTP responses
func (h *SecretHandlers) handleSecretError(w http.ResponseWriter, r *http.Request, err error) {
	if writeTxError(w, err) {
		return
	}
	switch {
	case errors.Is(err, environments.ErrNotFound), errors.Is(err, vaults.ErrNotFound):
		h.respondError(w, http.StatusNotFound, "not_found", "Environment not found")
	case errors.Is(err, secrets.ErrNotFound):
		h.respondError(w, http.StatusNotFound, "not_found", "Secret not found")
	case errors.Is(err, secrets.ErrSameEnvironment), errors.Is(err, secrets.ErrDifferentVaults), errors.Is(err, secrets.ErrNoMatchingKeys),
		errors.Is(err, secrets.ErrTooManyKeys):
		h.respondError(w, http.StatusBadRequest, "validation_failed", err.Error())
	case errors.Is(err, secrets.ErrVersionNotFound):
		h.respondError(w, http.StatusNotFound, "not_found", "Secret version not found")
	case errors.Is(err, secrets.ErrVersionIsCurrent):
		h.respondError(w, http.StatusConflict, "version_is_current", "That version is already the current value")
	case errors.Is(err, secrets.ErrDuplicate):
		h.respondError(w, http.StatusConflict, "duplicate", "Secret with this key already exists in the environment")
	case errors.Is(err, secrets.ErrKeyChanged) && !errors.Is(err, secrets.ErrUndecryptable):
		w.Header().Set("Retry-After", "1")
		h.respondError(w, http.StatusServiceUnavailable, "vault_busy", "The vault's encryption key is being rotated. Try again in a moment.")
	default:
		h.logger.ErrorContext(r.Context(), "Unexpected secret error", slog.Any("error", err))
		h.respondError(w, http.StatusInternalServerError, "internal_error", "An unexpected error occurred")
	}
}

// handleEnvironmentError maps environment service errors to appropriate HTTP responses
func (h *SecretHandlers) handleEnvironmentError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, environments.ErrNotFound):
		h.respondError(w, http.StatusNotFound, "not_found", "Environment not found")
	default:
		h.logger.ErrorContext(r.Context(), "Unexpected environment error", slog.Any("error", err))
		h.respondError(w, http.StatusInternalServerError, "internal_error", "An unexpected error occurred")
	}
}

// respondJSON writes a JSON response
func (h *SecretHandlers) respondJSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		h.logger.Error("Failed to encode JSON response", slog.Any("error", err))
	}
}

// respondError writes an error response
func (h *SecretHandlers) respondError(w http.ResponseWriter, status int, error string, message string) {
	h.respondJSON(w, status, ErrorResponse{
		Error:   error,
		Message: message,
	})
}
