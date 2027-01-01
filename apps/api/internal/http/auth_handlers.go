package http

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/auth"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/http/middleware"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/organizations"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/validate"
)

// Request DTOs
type LoginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	// UseCookie asks for the refresh token in an HttpOnly cookie instead of the body (web app).
	UseCookie bool `json:"use_cookie"`
	// Code is the two-factor code or a recovery code, for accounts that ask for one.
	Code string `json:"code"`
}

type RegisterRequest struct {
	Email       string `json:"email"`
	Password    string `json:"password"`
	Name        string `json:"name"`
	InviteToken string `json:"invite_token"`
}

type VerifyEmailRequest struct {
	Token string `json:"token"`
}

type RefreshRequest struct {
	RefreshToken string `json:"refresh_token"`
	UseCookie    bool   `json:"use_cookie"`
}

type LogoutRequest struct {
	RefreshToken string `json:"refresh_token"`
}

type ChangePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

// Response DTOs
type AuthResponseDTO struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token,omitempty"`
	ExpiresIn    int64  `json:"expires_in"`
}

type RegisterResponseDTO struct {
	UserID               uuid.UUID `json:"user_id"`
	Message              string    `json:"message"`
	VerificationRequired bool      `json:"verification_required"`
}

type VerifyEmailResponseDTO struct {
	Message string `json:"message"`
}

type ChangePasswordResponseDTO struct {
	Message string `json:"message"`
}

type UserProfileDTO struct {
	ID            uuid.UUID             `json:"id"`
	Email         string                `json:"email"`
	Name          string                `json:"name"`
	CreatedAt     time.Time             `json:"created_at"`
	Organizations []UserOrganizationDTO `json:"organizations"`
	MFAEnabled    bool                  `json:"mfa_enabled"`
}

type UserOrganizationDTO struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Role string    `json:"role"`
}

type ErrorResponse struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

// AuthHandlers handles authentication-related HTTP requests
type AuthHandlers struct {
	authService auth.AuthService
	db          *pgxpool.Pool
	logger      *slog.Logger
	cookie      RefreshCookie
}

// NewAuthHandlers creates a new instance of AuthHandlers
func NewAuthHandlers(authService auth.AuthService, db *pgxpool.Pool, logger *slog.Logger, cookie RefreshCookie) *AuthHandlers {
	return &AuthHandlers{
		authService: authService,
		db:          db,
		logger:      logger,
		cookie:      cookie,
	}
}

// HandleLogin handles user login requests
func (h *AuthHandlers) HandleLogin(w http.ResponseWriter, r *http.Request) {
	var req LoginRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	authResp, err := h.authService.Login(r.Context(), req.Email, req.Password, req.Code)
	if err != nil {
		h.handleAuthError(w, r, err)
		return
	}

	h.respondTokens(w, authResp, req.UseCookie)
}

// HandleRefresh handles token refresh requests
func (h *AuthHandlers) HandleRefresh(w http.ResponseWriter, r *http.Request) {
	var req RefreshRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	token, fromCookie := req.RefreshToken, false
	if token == "" {
		token, fromCookie = h.cookie.read(r)
	}

	authResp, err := h.authService.Refresh(r.Context(), token)
	if err != nil {
		// The cookie is left alone: another tab may have just rotated it, and clearing it
		// here would overwrite that tab's new cookie. A revoked token is useless anyway.
		h.handleAuthError(w, r, err)
		return
	}

	h.respondTokens(w, authResp, fromCookie || req.UseCookie)
}

// HandleLogout handles user logout requests
func (h *AuthHandlers) HandleLogout(w http.ResponseWriter, r *http.Request) {
	var req LogoutRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	token := req.RefreshToken
	cookieToken, hasCookie := h.cookie.read(r)
	if token == "" {
		token = cookieToken
	}

	err := h.authService.Logout(r.Context(), token)
	// The cookie is dropped only once the session is over, or if the token is unknown. After any
	// other failure the session still works, so the browser keeps it.
	if hasCookie && (err == nil || errors.Is(err, auth.ErrInvalidToken)) {
		h.cookie.clear(w)
	}
	if err != nil {
		h.handleAuthError(w, r, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// HandleMe handles user profile requests
func (h *AuthHandlers) HandleMe(w http.ResponseWriter, r *http.Request) {
	// Get claims from context (set by AuthMiddleware)
	claims, err := middleware.GetUserClaims(r.Context())
	if err != nil {
		h.respondError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}

	// Get user profile using userID from claims
	profile, err := h.authService.Me(r.Context(), claims.UserID)
	if err != nil {
		h.handleAuthError(w, r, err)
		return
	}

	// Get user's organizations
	orgs, err := h.getUserOrganizations(r.Context(), claims.UserID)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "Failed to get user organizations", slog.Any("error", err))
		// Don't fail the request, just return empty organizations
		orgs = []UserOrganizationDTO{}
	}

	h.respondJSON(w, http.StatusOK, UserProfileDTO{
		ID:            profile.ID,
		Email:         profile.Email,
		Name:          profile.Name,
		CreatedAt:     profile.CreatedAt,
		Organizations: orgs,
		MFAEnabled:    profile.MFAEnabled,
	})
}

// getUserOrganizations fetches all organizations for a user
func (h *AuthHandlers) getUserOrganizations(ctx context.Context, userID uuid.UUID) ([]UserOrganizationDTO, error) {
	query := `
		SELECT o.id, o.name, uo.role
		FROM organizations o
		JOIN user_organizations uo ON o.id = uo.organization_id
		WHERE uo.user_id = $1
		ORDER BY o.name
	`

	rows, err := h.db.Query(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var orgs []UserOrganizationDTO
	for rows.Next() {
		var org UserOrganizationDTO
		if err := rows.Scan(&org.ID, &org.Name, &org.Role); err != nil {
			return nil, err
		}
		orgs = append(orgs, org)
	}

	if orgs == nil {
		orgs = []UserOrganizationDTO{}
	}

	return orgs, rows.Err()
}

// HandleRegister handles user registration requests
func (h *AuthHandlers) HandleRegister(w http.ResponseWriter, r *http.Request) {
	var req RegisterRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	// Validate input
	if req.Email == "" || req.Password == "" || req.Name == "" {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "Email, password, and name are required")
		return
	}
	if rejectInvalid(w, validate.First(validate.Name("name", req.Name), validate.Email(req.Email), validate.PasswordLength(req.Password))) {
		return
	}

	// Register user
	result, err := h.authService.Register(r.Context(), auth.RegisterRequest{
		Email:       req.Email,
		Password:    req.Password,
		Name:        req.Name,
		InviteToken: req.InviteToken,
	})
	if err != nil {
		h.handleAuthError(w, r, err)
		return
	}

	message := "Registration successful. Please check your email to verify your account."
	if !result.VerificationRequired {
		message = "Account created and invitation accepted. You can now log in."
	}
	h.respondJSON(w, http.StatusCreated, RegisterResponseDTO{
		UserID:               result.UserID,
		Message:              message,
		VerificationRequired: result.VerificationRequired,
	})
}

// HandleVerifyEmail handles email verification requests
func (h *AuthHandlers) HandleVerifyEmail(w http.ResponseWriter, r *http.Request) {
	var req VerifyEmailRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	// Validate input
	if req.Token == "" {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "Token is required")
		return
	}

	// Verify email
	if err := h.authService.VerifyEmail(r.Context(), req.Token); err != nil {
		h.handleAuthError(w, r, err)
		return
	}

	h.respondJSON(w, http.StatusOK, VerifyEmailResponseDTO{
		Message: "Email verified successfully. You can now log in.",
	})
}

// EmailRequest carries just an email address.
type EmailRequest struct {
	Email string `json:"email"`
}

// HandleResendVerification sends a new verification link. The response is the same whether or
// not the address belongs to an unverified account.
func (h *AuthHandlers) HandleResendVerification(w http.ResponseWriter, r *http.Request) {
	var req EmailRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if rejectInvalid(w, validate.Email(req.Email)) {
		return
	}
	if err := h.authService.ResendVerification(r.Context(), req.Email); err != nil {
		h.handleAuthError(w, r, err)
		return
	}
	h.respondJSON(w, http.StatusAccepted, VerifyEmailResponseDTO{
		Message: "If that address belongs to an account that still needs verifying, a new link is on its way.",
	})
}

// HandleForgotPassword emails a password reset link. The response is the same whether or not
// the address belongs to an account.
func (h *AuthHandlers) HandleForgotPassword(w http.ResponseWriter, r *http.Request) {
	var req EmailRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if rejectInvalid(w, validate.Email(req.Email)) {
		return
	}
	if err := h.authService.RequestPasswordReset(r.Context(), req.Email); err != nil {
		h.handleAuthError(w, r, err)
		return
	}
	h.respondJSON(w, http.StatusAccepted, VerifyEmailResponseDTO{
		Message: "If that address belongs to an account, a password reset link is on its way. It expires in one hour.",
	})
}

// ResetPasswordRequest sets a new password with a reset token.
type ResetPasswordRequest struct {
	Token       string `json:"token"`
	NewPassword string `json:"new_password"`
}

// HandleResetPassword sets a new password from a reset link and signs out every session.
func (h *AuthHandlers) HandleResetPassword(w http.ResponseWriter, r *http.Request) {
	var req ResetPasswordRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Token == "" || req.NewPassword == "" {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "Token and new password are required")
		return
	}
	if rejectInvalid(w, validate.PasswordLength(req.NewPassword)) {
		return
	}
	if err := h.authService.ResetPassword(r.Context(), req.Token, req.NewPassword); err != nil {
		h.handleAuthError(w, r, err)
		return
	}
	if _, ok := h.cookie.read(r); ok {
		h.cookie.clear(w)
	}
	h.respondJSON(w, http.StatusOK, VerifyEmailResponseDTO{
		Message: "Your password has been reset and all sessions were signed out. You can now log in.",
	})
}

// HandleChangePassword handles password change requests
func (h *AuthHandlers) HandleChangePassword(w http.ResponseWriter, r *http.Request) {
	// Get claims from context (set by AuthMiddleware)
	claims, err := middleware.GetUserClaims(r.Context())
	if err != nil {
		h.respondError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}

	var req ChangePasswordRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	// Validate input
	if req.CurrentPassword == "" {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "Current password is required")
		return
	}

	if req.NewPassword == "" {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "New password is required")
		return
	}

	if rejectInvalid(w, validate.PasswordLength(req.NewPassword)) {
		return
	}

	// Change password
	if err := h.authService.ChangePassword(r.Context(), claims.UserID, claims.SessionID, req.CurrentPassword, req.NewPassword); err != nil {
		h.handleAuthError(w, r, err)
		return
	}

	h.respondJSON(w, http.StatusOK, ChangePasswordResponseDTO{
		Message: "Password changed. Your other sessions have been signed out.",
	})
}

// SessionDTO describes one signed-in session of the caller.
type SessionDTO struct {
	ID         uuid.UUID `json:"id"`
	CreatedAt  time.Time `json:"created_at"`
	LastUsedAt time.Time `json:"last_used_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	IPAddress  *string   `json:"ip_address"`
	UserAgent  *string   `json:"user_agent"`
	Current    bool      `json:"current"`
}

// HandleListSessions lists the caller's active sessions.
func (h *AuthHandlers) HandleListSessions(w http.ResponseWriter, r *http.Request) {
	claims, err := middleware.GetUserClaims(r.Context())
	if err != nil {
		h.respondError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}
	sessions, err := h.authService.Sessions(r.Context(), claims.UserID)
	if err != nil {
		h.handleAuthError(w, r, err)
		return
	}
	out := make([]SessionDTO, 0, len(sessions))
	for _, s := range sessions {
		out = append(out, SessionDTO{
			ID: s.ID, CreatedAt: s.CreatedAt, LastUsedAt: s.LastUsedAt, ExpiresAt: s.ExpiresAt,
			IPAddress: s.IPAddress, UserAgent: s.UserAgent, Current: s.ID == claims.SessionID,
		})
	}
	h.respondJSON(w, http.StatusOK, out)
}

// HandleRevokeSession signs out one of the caller's sessions, possibly the current one.
func (h *AuthHandlers) HandleRevokeSession(w http.ResponseWriter, r *http.Request) {
	claims, err := middleware.GetUserClaims(r.Context())
	if err != nil {
		h.respondError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}
	sessionID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		h.respondError(w, http.StatusBadRequest, "invalid_request", "Invalid session ID format")
		return
	}
	if err := h.authService.RevokeSession(r.Context(), claims.UserID, sessionID); err != nil {
		h.handleAuthError(w, r, err)
		return
	}
	if sessionID == claims.SessionID {
		if _, ok := h.cookie.read(r); ok {
			h.cookie.clear(w)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// RevokeSessionsResponseDTO reports how many sessions were signed out.
type RevokeSessionsResponseDTO struct {
	SessionsRevoked int64 `json:"sessions_revoked"`
}

// HandleRevokeOtherSessions signs out every session except the caller's.
func (h *AuthHandlers) HandleRevokeOtherSessions(w http.ResponseWriter, r *http.Request) {
	claims, err := middleware.GetUserClaims(r.Context())
	if err != nil {
		h.respondError(w, http.StatusUnauthorized, "unauthorized", "Authentication required")
		return
	}
	revoked, err := h.authService.RevokeOtherSessions(r.Context(), claims.UserID, claims.SessionID)
	if err != nil {
		h.handleAuthError(w, r, err)
		return
	}
	h.respondJSON(w, http.StatusOK, RevokeSessionsResponseDTO{SessionsRevoked: revoked})
}

// handleAuthError maps auth service errors to appropriate HTTP responses
func (h *AuthHandlers) handleAuthError(w http.ResponseWriter, r *http.Request, err error) {
	if writeTxError(w, err) {
		return
	}
	var locked *auth.LockedError
	switch {
	case errors.As(err, &locked):
		w.Header().Set("Retry-After", strconv.Itoa(int(locked.RetryAfter().Seconds())))
		h.respondError(w, http.StatusTooManyRequests, "account_locked", "Too many failed login attempts. Try again in "+locked.RetryAfter().String()+".")
	case errors.Is(err, auth.ErrMFARequired):
		h.respondError(w, http.StatusUnauthorized, "mfa_required", "This account uses two-factor login. Enter a code from your authenticator app or a recovery code. If there is no field for it, reload the page or update the command line tool.")
	case errors.Is(err, auth.ErrInvalidMFACode):
		h.respondError(w, http.StatusUnauthorized, "invalid_mfa_code", invalidMFACodeMessage)
	case errors.Is(err, auth.ErrMFAAlreadyEnabled):
		h.respondError(w, http.StatusConflict, "mfa_already_enabled", "Two-factor login is already on")
	case errors.Is(err, auth.ErrMFANotEnabled):
		h.respondError(w, http.StatusConflict, "mfa_not_enabled", "Two-factor login is not on")
	case errors.Is(err, auth.ErrMFANotPending):
		h.respondError(w, http.StatusConflict, "mfa_not_pending", "Start two-factor setup first")
	case errors.Is(err, auth.ErrInvalidCredentials):
		h.respondError(w, http.StatusUnauthorized, "invalid_credentials", "Invalid email or password")
	case errors.Is(err, auth.ErrInvalidToken):
		h.respondError(w, http.StatusUnauthorized, "invalid_token", "Invalid or malformed token")
	case errors.Is(err, auth.ErrTokenExpired):
		h.respondError(w, http.StatusUnauthorized, "token_expired", "Token has expired")
	case errors.Is(err, auth.ErrTokenRevoked):
		h.respondError(w, http.StatusUnauthorized, "token_revoked", "Token has been revoked")
	case errors.Is(err, auth.ErrInvalidResetToken):
		h.respondError(w, http.StatusBadRequest, "invalid_reset_token", "This password reset link is invalid, expired or already used")
	case errors.Is(err, auth.ErrSessionNotFound):
		h.respondError(w, http.StatusNotFound, "not_found", "Session not found")
	case errors.Is(err, auth.ErrUserNotFound):
		h.respondError(w, http.StatusNotFound, "user_not_found", "User not found")
	case errors.Is(err, auth.ErrEmailNotVerified):
		h.respondError(w, http.StatusForbidden, "email_not_verified", "Please verify your email address before logging in")
	case errors.Is(err, auth.ErrUserAlreadyExists):
		h.respondError(w, http.StatusConflict, "user_already_exists", "An account with this email already exists")
	case errors.Is(err, auth.ErrInvalidVerification):
		h.respondError(w, http.StatusBadRequest, "invalid_verification", "Invalid or expired verification token")
	case errors.Is(err, auth.ErrInvalidCurrentPassword):
		h.respondError(w, http.StatusBadRequest, "invalid_current_password", "Current password is incorrect")
	case validate.IsValidationError(err):
		h.respondError(w, http.StatusBadRequest, "validation_failed", err.Error())
	case errors.Is(err, organizations.ErrInviteNotFound):
		h.respondError(w, http.StatusBadRequest, "invalid_invite", "This invitation is invalid, expired or already used")
	case errors.Is(err, organizations.ErrInviteEmailMismatch):
		h.respondError(w, http.StatusBadRequest, "invite_email_mismatch", "Register with the email address the invitation was sent to")
	default:
		h.logger.ErrorContext(r.Context(), "Unexpected auth error", slog.Any("error", err))
		h.respondError(w, http.StatusInternalServerError, "internal_error", "An unexpected error occurred")
	}
}

// respondTokens writes new tokens, moving the refresh token into the cookie when asked.
func (h *AuthHandlers) respondTokens(w http.ResponseWriter, authResp *auth.AuthResponse, useCookie bool) {
	dto := AuthResponseDTO{
		AccessToken:  authResp.AccessToken,
		RefreshToken: authResp.RefreshToken,
		ExpiresIn:    authResp.ExpiresIn,
	}
	if useCookie {
		h.cookie.set(w, authResp.RefreshToken)
		dto.RefreshToken = ""
	}
	h.respondJSON(w, http.StatusOK, dto)
}

// respondJSON writes a JSON response
func (h *AuthHandlers) respondJSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		h.logger.Error("Failed to encode JSON response", slog.Any("error", err))
	}
}

// respondError writes an error response
func (h *AuthHandlers) respondError(w http.ResponseWriter, status int, error string, message string) {
	h.respondJSON(w, status, ErrorResponse{
		Error:   error,
		Message: message,
	})
}
