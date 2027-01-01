package http

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/audit"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/policy"
)

// vaultAccessResult is the outcome of an authorization check on a vault.
type vaultAccessResult int

const (
	accessAllowed vaultAccessResult = iota
	// accessNotFound: the vault is missing or the caller has no role on it. Responding 404
	// keeps IDs belonging to other teams from being confirmed.
	accessNotFound
	// accessForbidden: the caller can see the vault but their role lacks the permission.
	accessForbidden
	// accessMFARequired: the caller has a role, but the organization requires two-factor login.
	accessMFARequired
	accessError
)

// checkVaultAccess resolves the caller's effective vault role and checks the action.
func checkVaultAccess(ctx context.Context, ps policy.PolicyService, userID, vaultID uuid.UUID, action policy.Action) (string, vaultAccessResult, error) {
	role, err := ps.VaultRole(ctx, userID, vaultID)
	if err != nil {
		if errors.Is(err, policy.ErrVaultNotFound) {
			return "", accessNotFound, nil
		}
		if errors.Is(err, policy.ErrOrgMFARequired) {
			return "", accessMFARequired, err
		}
		return "", accessError, err
	}
	if !policy.RoleAllows(role, action) {
		return role, accessForbidden, nil
	}
	return role, accessAllowed, nil
}

// authorizeVault checks the action and writes the error response when it is not allowed.
// resource names what was requested ("Vault", "Environment", "Secret") for the 404 message.
// It returns the caller's effective role and whether the handler may continue.
func authorizeVault(w http.ResponseWriter, r *http.Request, ps policy.PolicyService, userID, vaultID uuid.UUID, action policy.Action, resource string, logError func(context.Context, error)) (string, bool) {
	role, result, err := checkVaultAccess(r.Context(), ps, userID, vaultID, action)
	var blocked *policy.OrgMFARequiredError
	switch result {
	case accessAllowed:
		return role, true
	case accessMFARequired:
		errors.As(err, &blocked)
		writeOrgMFARequired(w, blocked)
	case accessNotFound:
		writeError(w, http.StatusNotFound, "not_found", resource+" not found")
	case accessForbidden:
		writeError(w, http.StatusForbidden, "forbidden", "Your role on this vault does not allow this action")
	default:
		logError(r.Context(), err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Failed to check permissions")
	}
	return role, false
}

// writeOrgMFARequired tells a member which organization needs them to turn on two-factor login.
func writeOrgMFARequired(w http.ResponseWriter, blocked *policy.OrgMFARequiredError) {
	type organization struct {
		ID   uuid.UUID `json:"id"`
		Name string    `json:"name"`
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	_ = json.NewEncoder(w).Encode(struct {
		ErrorResponse
		Organization organization `json:"organization"`
	}{
		ErrorResponse{
			Error:   "org_mfa_required",
			Message: blocked.OrganizationName + " requires two-factor login. Turn it on in the console under Settings, then try again.",
		},
		organization{blocked.OrganizationID, blocked.OrganizationName},
	})
}

// writeTxError answers the errors any audited change can end with, and reports whether err was one.
// It comes first in a handler's error mapping.
func writeTxError(w http.ResponseWriter, err error) bool {
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, audit.ErrUnavailable):
		writeError(w, http.StatusServiceUnavailable, "audit_unavailable",
			"This could not be recorded in the audit log, so it was not done. Nothing has changed.")
	case errors.Is(err, audit.ErrOutcomeUnknown):
		writeError(w, http.StatusInternalServerError, "outcome_unknown",
			"The connection to the database was lost while saving. Check whether the change was made before trying again.")
	case errors.As(err, &pgErr) && pgErr.Code == "55P03": // lock_not_available
		w.Header().Set("Retry-After", "1")
		writeError(w, http.StatusServiceUnavailable, "vault_busy",
			"The vault is in use by other work, usually a key rotation. Nothing has changed. Try again in a moment.")
	default:
		return false
	}
	return true
}

// refusal is an answer decided inside a transaction; returning it rolls the transaction back.
type refusal struct {
	status        int
	code, message string
}

func (e *refusal) Error() string { return e.message }

// authorizeInTx checks the caller again on the locked rows of tx.
func authorizeInTx(ctx context.Context, tx pgx.Tx, userID, vaultID uuid.UUID, action policy.Action) (string, error) {
	role, result, err := checkVaultAccess(ctx, policy.NewPolicyService(tx), userID, vaultID, action)
	switch result {
	case accessAllowed:
		return role, nil
	case accessNotFound:
		return "", &refusal{http.StatusNotFound, "not_found", "Vault not found"}
	case accessForbidden:
		return "", &refusal{http.StatusForbidden, "forbidden", "Your role on this vault does not allow this action"}
	default:
		return "", err
	}
}

// writeError writes a JSON error response.
func writeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(ErrorResponse{Error: code, Message: message})
}
