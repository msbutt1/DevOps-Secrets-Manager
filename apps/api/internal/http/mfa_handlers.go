package http

import (
	"errors"
	"net/http"

	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/auth"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/http/middleware"
)

const invalidMFACodeMessage = "That code is wrong or has already been used. Try the next one your app shows."

type mfaSetupRequest struct {
	Password string `json:"password"`
}

type mfaCodeRequest struct {
	Code string `json:"code"`
}

type mfaPasswordCodeRequest struct {
	Password string `json:"password"`
	Code     string `json:"code"`
}

type mfaSetupDTO struct {
	Secret     string `json:"secret"`
	OTPAuthURI string `json:"otpauth_uri"`
}

type recoveryCodesDTO struct {
	RecoveryCodes []string `json:"recovery_codes"`
}

// HandleMFASetup stores a pending two-factor secret and returns it for the authenticator app.
func (h *AuthHandlers) HandleMFASetup(w http.ResponseWriter, r *http.Request) {
	claims, err := middleware.GetUserClaims(r.Context())
	if err != nil {
		h.respondError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}
	var req mfaSetupRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Password == "" {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "Current password is required")
		return
	}
	setup, err := h.authService.SetupMFA(r.Context(), claims.UserID, req.Password)
	if err != nil {
		h.handleMFAError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	h.respondJSON(w, http.StatusOK, mfaSetupDTO{Secret: setup.Secret, OTPAuthURI: setup.OTPAuthURI})
}

// HandleMFAEnable confirms the pending secret and returns the recovery codes.
func (h *AuthHandlers) HandleMFAEnable(w http.ResponseWriter, r *http.Request) {
	claims, err := middleware.GetUserClaims(r.Context())
	if err != nil {
		h.respondError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}
	var req mfaCodeRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Code == "" {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "Code is required")
		return
	}
	codes, err := h.authService.EnableMFA(r.Context(), claims.UserID, claims.SessionID, req.Code)
	if err != nil {
		h.handleMFAError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	h.respondJSON(w, http.StatusOK, recoveryCodesDTO{RecoveryCodes: codes})
}

// HandleMFADisable turns two-factor login off.
func (h *AuthHandlers) HandleMFADisable(w http.ResponseWriter, r *http.Request) {
	claims, err := middleware.GetUserClaims(r.Context())
	if err != nil {
		h.respondError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}
	var req mfaPasswordCodeRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Password == "" || req.Code == "" {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "Current password and code are required")
		return
	}
	if err := h.authService.DisableMFA(r.Context(), claims.UserID, req.Password, req.Code); err != nil {
		h.handleMFAError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// HandleMFARecoveryCodes replaces every recovery code.
func (h *AuthHandlers) HandleMFARecoveryCodes(w http.ResponseWriter, r *http.Request) {
	claims, err := middleware.GetUserClaims(r.Context())
	if err != nil {
		h.respondError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}
	var req mfaPasswordCodeRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Password == "" || req.Code == "" {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "Current password and code are required")
		return
	}
	codes, err := h.authService.ReplaceRecoveryCodes(r.Context(), claims.UserID, req.Password, req.Code)
	if err != nil {
		h.handleMFAError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	h.respondJSON(w, http.StatusOK, recoveryCodesDTO{RecoveryCodes: codes})
}

// handleMFAError answers a wrong code with 400 for signed-in callers: 401 would tell clients
// that their session has ended.
func (h *AuthHandlers) handleMFAError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, auth.ErrInvalidMFACode) {
		h.respondError(w, http.StatusBadRequest, "invalid_mfa_code", invalidMFACodeMessage)
		return
	}
	h.handleAuthError(w, r, err)
}
