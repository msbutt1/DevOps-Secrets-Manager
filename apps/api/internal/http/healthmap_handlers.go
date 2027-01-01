package http

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/http/middleware"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/policy"
)

const (
	// healthExpirySoon and healthRotationSoon match the badges the console shows on a vault.
	healthExpirySoon   = 14 * 24 * time.Hour
	healthRotationSoon = 7 * 24 * time.Hour
	// maxHealthMapSecrets caps one response; Total still counts everything.
	maxHealthMapSecrets = 5000
)

// HealthMapSecret is one secret's schedule. It carries names and dates only, never a value.
type HealthMapSecret struct {
	SecretID        string `json:"secret_id"`
	KeyName         string `json:"key_name"`
	VaultID         string `json:"vault_id"`
	VaultName       string `json:"vault_name"`
	EnvironmentID   string `json:"environment_id"`
	EnvironmentName string `json:"environment_name"`
	// State is the most urgent thing that is true: expired, overdue (rotation), soon, ok, or
	// none when the secret has neither an expiry date nor a rotation interval.
	State         string     `json:"state"`
	ExpiresAt     *time.Time `json:"expires_at"`
	RotationDueAt *time.Time `json:"rotation_due_at"`
}

// HealthMapResponse lists secrets by vault, environment and key name.
type HealthMapResponse struct {
	Secrets []HealthMapSecret `json:"secrets"`
	Total   int               `json:"total"`
}

// HandleHealthMap handles GET /health-map: the expiry and rotation state of every secret in the
// vaults the caller can access. Every role may see secret names, so read access is enough.
func (h *StatsHandlers) HandleHealthMap(w http.ResponseWriter, r *http.Request) {
	claims, err := middleware.GetUserClaims(r.Context())
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}
	orgFilter, ok := h.organizationScope(w, r, claims.UserID)
	if !ok {
		return
	}
	fail := func(err error) {
		h.logger.ErrorContext(r.Context(), "Failed to load the health map", slog.Any("error", err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Failed to load the health map")
	}

	rows, err := h.db.Query(r.Context(), `WITH`+accessibleVaultsCTE+`,
		scheduled AS (
			SELECT s.id, s.key_name, v.id AS vault_id, v.name AS vault_name, e.id AS env_id, e.name AS env_name,
				s.expires_at,
				CASE WHEN s.rotation_interval_days > 0
					THEN COALESCE(s.last_rotated_at, s.created_at) + make_interval(days => s.rotation_interval_days)
				END AS rotation_due
			FROM accessible a
			JOIN vaults v ON v.id = a.id
			JOIN environments e ON e.vault_id = v.id AND e.deleted_at IS NULL
			JOIN secrets s ON s.environment_id = e.id AND s.deleted_at IS NULL
		)
		SELECT id, key_name, vault_id, vault_name, env_id, env_name,
			CASE
				WHEN expires_at <= now() THEN 'expired'
				WHEN rotation_due <= now() THEN 'overdue'
				WHEN expires_at <= now() + $4::interval OR rotation_due <= now() + $5::interval THEN 'soon'
				WHEN expires_at IS NULL AND rotation_due IS NULL THEN 'none'
				ELSE 'ok'
			END,
			expires_at, rotation_due, COUNT(*) OVER ()
		FROM scheduled
		ORDER BY vault_name, vault_id, env_name, env_id, key_name
		LIMIT $6
	`, claims.UserID, orgFilter, policy.Session(r.Context()), healthExpirySoon, healthRotationSoon, maxHealthMapSecrets)
	if err != nil {
		fail(err)
		return
	}
	defer rows.Close()

	response := HealthMapResponse{Secrets: make([]HealthMapSecret, 0)}
	for rows.Next() {
		var s HealthMapSecret
		if err := rows.Scan(&s.SecretID, &s.KeyName, &s.VaultID, &s.VaultName, &s.EnvironmentID, &s.EnvironmentName,
			&s.State, &s.ExpiresAt, &s.RotationDueAt, &response.Total); err != nil {
			fail(err)
			return
		}
		response.Secrets = append(response.Secrets, s)
	}
	if err := rows.Err(); err != nil {
		fail(err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}
