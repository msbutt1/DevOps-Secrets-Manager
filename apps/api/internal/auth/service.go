package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/audit"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/crypto"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/email"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/organizations"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/tokens"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/users"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/validate"

	"github.com/google/uuid"
)

// Domain errors
var (
	ErrInvalidCredentials     = errors.New("invalid credentials")
	ErrInvalidToken           = errors.New("invalid token")
	ErrTokenRevoked           = errors.New("token has been revoked")
	ErrTokenExpired           = errors.New("token has expired")
	ErrUserNotFound           = errors.New("user not found")
	ErrEmailNotVerified       = errors.New("email not verified")
	ErrUserAlreadyExists      = errors.New("user already exists")
	ErrInvalidVerification    = errors.New("invalid or expired verification token")
	ErrSessionNotFound        = errors.New("session not found")
	ErrInvalidResetToken      = errors.New("invalid or expired password reset token")
	ErrInvalidCurrentPassword = errors.New("current password is incorrect")
)

// LockedError is returned while an account is locked after repeated failed logins.
type LockedError struct {
	Until time.Time
}

func (e *LockedError) Error() string {
	return "too many failed login attempts; try again later"
}

// RetryAfter is how long until the account may try again, rounded up to whole seconds.
func (e *LockedError) RetryAfter() time.Duration {
	d := time.Until(e.Until).Round(time.Second)
	if d < time.Second {
		return time.Second
	}
	return d
}

// dummyPasswordHash is compared against when the email is unknown, so a login attempt takes the
// same time whether or not the account exists.
var dummyPasswordHash, _ = crypto.HashPassword("dummy password used only for constant-time login checks")

// AuthResponse represents the response returned after successful authentication
type AuthResponse struct {
	AccessToken  string
	RefreshToken string
	ExpiresIn    int64
}

// UserProfile represents the user profile information
type UserProfile struct {
	ID        uuid.UUID
	Email     string
	Name      string
	CreatedAt time.Time
	// MFAEnabled reports whether logging in also needs a two-factor code.
	MFAEnabled bool
}

// RegisterRequest represents a user registration request
type RegisterRequest struct {
	Email    string
	Password string
	Name     string
	// InviteToken, when set, joins the invited organization instead of creating a personal one.
	// The invitation proves the address, so no verification email is needed.
	InviteToken string
}

// RegisterResult describes a new account.
type RegisterResult struct {
	UserID               uuid.UUID
	VerificationRequired bool
	OrganizationID       uuid.UUID
}

// AuthService defines the interface for authentication operations
type AuthService interface {
	// Login takes a two-factor code (authenticator or recovery) for accounts that need one; it is
	// empty otherwise.
	Login(ctx context.Context, email, password, code string) (*AuthResponse, error)
	SetupMFA(ctx context.Context, userID uuid.UUID, password string) (*MFASetup, error)
	EnableMFA(ctx context.Context, userID, currentSession uuid.UUID, code string) ([]string, error)
	DisableMFA(ctx context.Context, userID uuid.UUID, password, code string) error
	ReplaceRecoveryCodes(ctx context.Context, userID uuid.UUID, password, code string) ([]string, error)
	Refresh(ctx context.Context, refreshToken string) (*AuthResponse, error)
	Logout(ctx context.Context, refreshToken string) error
	Me(ctx context.Context, userID uuid.UUID) (*UserProfile, error)
	Register(ctx context.Context, req RegisterRequest) (*RegisterResult, error)
	VerifyEmail(ctx context.Context, token string) error
	// ResendVerification emails a new verification link if the address belongs to an unverified
	// account, replacing earlier links. It reports nothing about whether the account exists.
	ResendVerification(ctx context.Context, email string) error
	// RequestPasswordReset emails a single-use reset link if the address belongs to an account.
	// It reports nothing about whether the account exists.
	RequestPasswordReset(ctx context.Context, email string) error
	// ResetPassword sets a new password using a reset token and signs out every session.
	ResetPassword(ctx context.Context, token, newPassword string) error
	// ChangePassword sets a new password and signs out every other session of the user;
	// currentSession (the refresh token family of the caller) stays signed in.
	ChangePassword(ctx context.Context, userID, currentSession uuid.UUID, currentPassword, newPassword string) error
	// Sessions lists the user's active sessions.
	Sessions(ctx context.Context, userID uuid.UUID) ([]tokens.Session, error)
	// RevokeSession signs out one session of the user.
	RevokeSession(ctx context.Context, userID, sessionID uuid.UUID) error
	// RevokeOtherSessions signs out every session except currentSession and returns how many.
	RevokeOtherSessions(ctx context.Context, userID, currentSession uuid.UUID) (int64, error)
}

type authService struct {
	userRepo              users.Repository
	refreshTokenRepo      tokens.RefreshTokenRepository
	verificationTokenRepo email.VerificationTokenRepository
	emailService          email.EmailService
	pool                  *pgxpool.Pool
	jwtSecret             string
	accessTokenTTL        time.Duration
	refreshTokenTTL       time.Duration
	verificationTokenTTL  time.Duration
	logger                *slog.Logger
	auditService          audit.AuditService
	invites               organizations.InviteService
	// keyring seals the two-factor secrets.
	keyring *crypto.Keyring
}

// NewAuthService creates a new authentication service
func NewAuthService(
	userRepo users.Repository,
	refreshTokenRepo tokens.RefreshTokenRepository,
	verificationTokenRepo email.VerificationTokenRepository,
	emailService email.EmailService,
	pool *pgxpool.Pool,
	jwtSecret string,
	accessTokenTTL time.Duration,
	refreshTokenTTL time.Duration,
	logger *slog.Logger,
	auditService audit.AuditService,
	invites organizations.InviteService,
	keyring *crypto.Keyring,
) AuthService {
	return &authService{
		userRepo:              userRepo,
		refreshTokenRepo:      refreshTokenRepo,
		verificationTokenRepo: verificationTokenRepo,
		emailService:          emailService,
		pool:                  pool,
		jwtSecret:             jwtSecret,
		accessTokenTTL:        accessTokenTTL,
		refreshTokenTTL:       refreshTokenTTL,
		verificationTokenTTL:  24 * time.Hour, // 24 hours
		logger:                logger,
		auditService:          auditService,
		invites:               invites,
		keyring:               keyring,
	}
}

// Login authenticates a user and returns access and refresh tokens
func (s *authService) Login(ctx context.Context, email, password, code string) (*AuthResponse, error) {
	// Get user by email
	user, err := s.userRepo.GetByEmail(ctx, users.NormalizeEmail(email))
	if err != nil {
		if errors.Is(err, users.ErrNotFound) {
			_ = crypto.VerifyPassword(password, dummyPasswordHash)
			return nil, ErrInvalidCredentials
		}
		return nil, err
	}

	// A locked account is refused before the password is checked, so guessing gains nothing
	if user.LoginLockedUntil != nil && user.LoginLockedUntil.After(time.Now()) {
		s.recordLoginFailure(ctx, user, "locked")
		return nil, &LockedError{Until: *user.LoginLockedUntil}
	}

	// Verify password
	if err := crypto.VerifyPassword(password, user.PasswordHash); err != nil {
		attempts, lockedUntil, lockErr := s.userRepo.RecordLoginFailure(ctx, user.ID)
		if lockErr != nil {
			return nil, lockErr
		}
		s.recordLoginFailure(ctx, user, "invalid_password")
		if lockedUntil != nil {
			s.recordLockout(ctx, user, attempts, *lockedUntil)
		}
		return nil, ErrInvalidCredentials
	}

	// The rest happens under the user's row lock, on the account as it is by then: turning on
	// two-factor login or changing the password takes the same lock, so neither can slip in
	// between a check here and the session that it leads to.
	var response *AuthResponse
	err = s.guarded(ctx, user, "", func(tx pgx.Tx, current *users.User) ([]audit.Event, error) {
		if current.PasswordHash != user.PasswordHash {
			return nil, ErrInvalidCredentials
		}
		// The failure count is cleared only once every factor has been accepted. Clearing it after
		// the password alone would let someone holding the password guess codes without a lockout.
		mfa, err := mfaEnabled(ctx, tx, user.ID)
		if err != nil {
			return nil, err
		}
		var recovery bool
		if mfa {
			if strings.TrimSpace(code) == "" {
				return nil, ErrMFARequired
			}
			if recovery, err = s.useCode(ctx, tx, user.ID, code); err != nil {
				return nil, err
			}
		}
		// A refusal: rolling back leaves the failure count and the code as they were
		if !current.EmailVerified {
			return nil, ErrEmailNotVerified
		}
		if err := s.userRepo.WithTx(tx).ResetLoginFailures(ctx, user.ID); err != nil {
			return nil, err
		}
		// Each login starts a session: a family of refresh tokens that rotate on use
		if response, err = s.issueTokens(ctx, tx, current, uuid.New()); err != nil {
			return nil, err
		}
		events := []audit.Event{userEvent(current, audit.ActionLoginSuccess, nil)}
		if recovery {
			used, err := recoveryUsedEvent(ctx, tx, current)
			if err != nil {
				return nil, err
			}
			events = append(events, used)
		}
		return events, nil
	})
	if errors.Is(err, ErrEmailNotVerified) {
		s.recordLoginFailure(ctx, user, "email_not_verified")
	}
	if err != nil {
		return nil, err
	}
	return response, nil
}

// issueTokens stores the next refresh token of a session and returns it with an access token. tx
// must hold the user's row lock (lockUser), and the caller must have checked every factor or be
// continuing a session that did.
func (s *authService) issueTokens(ctx context.Context, tx pgx.Tx, user *users.User, session uuid.UUID) (*AuthResponse, error) {
	accessToken, err := crypto.GenerateToken(user.ID, session, user.Email, crypto.TokenTypeAccess, s.jwtSecret, s.accessTokenTTL)
	if err != nil {
		return nil, err
	}
	// A trigger refuses sessions for two-factor accounts without this. Versions that know nothing
	// of two-factor login do not say it, so they cannot let anyone past it during a deploy or
	// after a rollback.
	if _, err := tx.Exec(ctx, `SELECT set_config('vault_console.two_factor', 'checked', true)`); err != nil {
		return nil, err
	}
	refreshToken := uuid.New().String()
	repo := s.refreshTokenRepo.WithTx(tx)
	if err := repo.Create(ctx, &tokens.RefreshToken{
		ID:          uuid.New(),
		UserID:      user.ID,
		TokenHash:   s.hashToken(refreshToken),
		TokenFamily: session,
		ExpiresAt:   time.Now().Add(s.refreshTokenTTL),
		CreatedAt:   time.Now(),
	}); err != nil {
		return nil, err
	}
	// Record the session's latest use with the request's address and user agent
	ip, _ := ctx.Value(audit.ContextKeyIPAddress).(string)
	userAgent, _ := ctx.Value(audit.ContextKeyUserAgent).(string)
	if err := repo.TouchSession(ctx, session, user.ID, ip, userAgent); err != nil {
		return nil, err
	}
	return &AuthResponse{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		ExpiresIn:    int64(s.accessTokenTTL.Seconds()),
	}, nil
}

// lockUser takes the user's row lock and returns the account as it is once the lock is held.
// Everything that starts, continues or ends sessions takes it, so that ending a session cannot
// miss the token that a refresh is about to store.
func (s *authService) lockUser(ctx context.Context, tx pgx.Tx, userID uuid.UUID) (*users.User, error) {
	// NO KEY UPDATE leaves inserts that reference the user (sessions, audit events) unblocked
	if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE`, userID); err != nil {
		return nil, fmt.Errorf("lock user: %w", err)
	}
	user, err := s.userRepo.WithTx(tx).GetByID(ctx, userID)
	if errors.Is(err, users.ErrNotFound) {
		return nil, ErrUserNotFound
	}
	return user, err
}

// withUser runs fn in a transaction that holds the user's row lock, and commits it together with
// the events fn returns. Without events nothing is kept.
func (s *authService) withUser(ctx context.Context, userID uuid.UUID, fn func(tx pgx.Tx, user *users.User) ([]audit.Event, error)) error {
	return s.auditService.Change(ctx, func(ctx context.Context, tx pgx.Tx) ([]audit.Event, error) {
		user, err := s.lockUser(ctx, tx, userID)
		if err != nil {
			return nil, err
		}
		return fn(tx, user)
	})
}

// Refresh validates a refresh token and issues new access and refresh tokens
func (s *authService) Refresh(ctx context.Context, refreshToken string) (*AuthResponse, error) {
	storedToken, err := s.refreshTokenRepo.GetByTokenHash(ctx, s.hashToken(refreshToken))
	if errors.Is(err, tokens.ErrTokenNotFound) {
		return nil, ErrInvalidToken
	}
	if err != nil {
		return nil, err
	}
	if storedToken.RevokedAt != nil {
		return nil, ErrTokenRevoked
	}
	if time.Now().After(storedToken.ExpiresAt) {
		return nil, ErrTokenExpired
	}

	var response *AuthResponse
	err = s.withUser(ctx, storedToken.UserID, func(tx pgx.Tx, user *users.User) ([]audit.Event, error) {
		// Waiting for the lock takes time
		if time.Now().After(storedToken.ExpiresAt) {
			return nil, ErrTokenExpired
		}
		// Of requests that share a token, only one gets to replace it
		err := s.refreshTokenRepo.WithTx(tx).RevokeByID(ctx, storedToken.ID)
		if errors.Is(err, tokens.ErrTokenNotFound) {
			return nil, ErrTokenRevoked
		}
		if err != nil {
			return nil, err
		}
		if response, err = s.issueTokens(ctx, tx, user, storedToken.TokenFamily); err != nil {
			return nil, err
		}
		return []audit.Event{userEvent(user, audit.ActionSessionRefreshed, nil)}, nil
	})
	if errors.Is(err, ErrUserNotFound) {
		return nil, ErrInvalidToken
	}
	if err != nil {
		return nil, err
	}
	return response, nil
}

// Logout revokes a refresh token
func (s *authService) Logout(ctx context.Context, refreshToken string) error {
	// Hash token
	tokenHash := s.hashToken(refreshToken)

	// Get token from repository
	storedToken, err := s.refreshTokenRepo.GetByTokenHash(ctx, tokenHash)
	if err != nil {
		if errors.Is(err, tokens.ErrTokenNotFound) {
			return ErrInvalidToken
		}
		return err
	}

	// The whole session ends, including a token another tab has just been given
	return s.withUser(ctx, storedToken.UserID, func(tx pgx.Tx, user *users.User) ([]audit.Event, error) {
		ended, err := s.refreshTokenRepo.WithTx(tx).RevokeSession(ctx, user.ID, storedToken.TokenFamily)
		if err != nil || !ended { // already over: nothing to do and nothing to record
			return nil, err
		}
		return []audit.Event{userEvent(user, audit.ActionLoggedOut, nil)}, nil
	})
}

// Me retrieves the current user profile by user ID
func (s *authService) Me(ctx context.Context, userID uuid.UUID) (*UserProfile, error) {
	// Get user by ID
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		if errors.Is(err, users.ErrNotFound) {
			return nil, ErrUserNotFound
		}
		return nil, err
	}

	mfa, err := mfaEnabled(ctx, s.pool, user.ID)
	if err != nil {
		return nil, err
	}

	return &UserProfile{
		ID:         user.ID,
		Email:      user.Email,
		Name:       user.Name,
		CreatedAt:  user.CreatedAt,
		MFAEnabled: mfa,
	}, nil
}

// recordLoginFailure records a refused login for a known account. The refusal does not depend on
// it; failures are logged by the audit service.
func (s *authService) recordLoginFailure(ctx context.Context, user *users.User, reason string) {
	s.recordUser(ctx, user, audit.ActionLoginFailure, map[string]interface{}{"reason": reason})
}

// recordLockout audits the start of a login lock.
func (s *authService) recordLockout(ctx context.Context, user *users.User, attempts int, until time.Time) {
	_ = s.auditService.Record(ctx, audit.Event{
		UserID:     user.ID,
		Action:     audit.ActionLoginLocked,
		TargetType: "user",
		TargetID:   &user.ID,
		TargetName: user.Email,
		Metadata:   map[string]interface{}{"failed_attempts": attempts, "locked_until": until.UTC().Format(time.RFC3339)},
	})
}

func (s *authService) Sessions(ctx context.Context, userID uuid.UUID) ([]tokens.Session, error) {
	return s.refreshTokenRepo.ListActiveSessions(ctx, userID)
}

func (s *authService) RevokeSession(ctx context.Context, userID, sessionID uuid.UUID) error {
	return s.withUser(ctx, userID, func(tx pgx.Tx, user *users.User) ([]audit.Event, error) {
		revoked, err := s.refreshTokenRepo.WithTx(tx).RevokeSession(ctx, userID, sessionID)
		if err != nil {
			return nil, err
		}
		if !revoked {
			return nil, ErrSessionNotFound
		}
		return []audit.Event{sessionsRevokedEvent(user, 1, "one")}, nil
	})
}

func (s *authService) RevokeOtherSessions(ctx context.Context, userID, currentSession uuid.UUID) (int64, error) {
	var revoked int64
	err := s.withUser(ctx, userID, func(tx pgx.Tx, user *users.User) (_ []audit.Event, err error) {
		revoked, err = s.refreshTokenRepo.WithTx(tx).RevokeAllByUserIDExceptFamily(ctx, userID, currentSession)
		if err != nil {
			return nil, err
		}
		return []audit.Event{sessionsRevokedEvent(user, revoked, "others")}, nil
	})
	if err != nil {
		return 0, err
	}
	return revoked, nil
}

func sessionsRevokedEvent(user *users.User, count int64, scope string) audit.Event {
	return userEvent(user, audit.ActionSessionsRevoked, map[string]interface{}{"sessions_revoked": count, "scope": scope})
}

// hashToken hashes a token using SHA-256
func (s *authService) hashToken(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}

// Register creates a new user account. Without an invitation it also creates the user's own
// organization and sends a verification email; with one it joins the invited organization.
func (s *authService) Register(ctx context.Context, req RegisterRequest) (*RegisterResult, error) {
	if err := validate.Password(req.Password, req.Email, req.Name); err != nil {
		return nil, err
	}

	// Hash the password
	passwordHash, err := crypto.HashPassword(req.Password)
	if err != nil {
		return nil, err
	}

	invited := strings.TrimSpace(req.InviteToken) != ""

	userID := uuid.New()
	user := &users.User{
		ID:            userID,
		Email:         users.NormalizeEmail(req.Email),
		PasswordHash:  passwordHash,
		Name:          req.Name,
		EmailVerified: invited,
		CreatedAt:     time.Now(),
		UpdatedAt:     time.Now(),
	}
	result := &RegisterResult{UserID: userID, VerificationRequired: !invited}
	var verificationToken string

	err = s.auditService.Change(ctx, func(ctx context.Context, tx pgx.Tx) ([]audit.Event, error) {
		if err := s.userRepo.WithTx(tx).Create(ctx, user); err != nil {
			if errors.Is(err, users.ErrDuplicate) {
				return nil, ErrUserAlreadyExists
			}
			return nil, err
		}
		events := []audit.Event{userEvent(user, audit.ActionUserRegistered, map[string]interface{}{"invited": invited})}

		if invited {
			invite, err := s.invites.ClaimForNewUser(ctx, tx, req.InviteToken, user.Email, userID)
			if err != nil {
				return nil, err
			}
			result.OrganizationID = invite.OrganizationID
			return append(events, organizations.AcceptedEvent(invite, userID)), nil
		}

		// Create auto-organization for the user
		result.OrganizationID = uuid.New()
		orgQuery := `
			INSERT INTO organizations (id, name, created_at, updated_at)
			VALUES ($1, $2, $3, $4)
		`
		if _, err := tx.Exec(ctx, orgQuery, result.OrganizationID, req.Name+"'s Organization", time.Now(), time.Now()); err != nil {
			return nil, err
		}

		// Add user to organization as owner
		userOrgQuery := `
			INSERT INTO user_organizations (user_id, organization_id, role, created_at)
			VALUES ($1, $2, $3, $4)
		`
		if _, err := tx.Exec(ctx, userOrgQuery, userID, result.OrganizationID, "owner", time.Now()); err != nil {
			return nil, err
		}

		verificationToken, err = s.issueVerificationToken(ctx, s.verificationTokenRepo.WithTx(tx), userID)
		if err != nil {
			return nil, err
		}
		return events, nil
	})
	if err != nil {
		return nil, err
	}

	if !invited {
		s.sendVerificationEmail(ctx, user, verificationToken)
	}
	return result, nil
}

func (s *authService) ResendVerification(ctx context.Context, address string) error {
	user, err := s.userRepo.GetByEmail(ctx, users.NormalizeEmail(address))
	if errors.Is(err, users.ErrNotFound) {
		// A broken audit log must answer the same whether or not there is an account
		return s.auditService.CheckWritable(ctx)
	}
	if err != nil {
		return err
	}
	if user.EmailVerified {
		return s.auditService.CheckWritable(ctx)
	}

	var token string
	err = s.withUser(ctx, user.ID, func(tx pgx.Tx, current *users.User) ([]audit.Event, error) {
		repo := s.verificationTokenRepo.WithTx(tx)
		if err := repo.InvalidateForUser(ctx, current.ID); err != nil {
			return nil, err
		}
		if token, err = s.issueVerificationToken(ctx, repo, current.ID); err != nil {
			return nil, err
		}
		return []audit.Event{userEvent(current, audit.ActionVerificationRequested, nil)}, nil
	})
	if err != nil {
		return err
	}
	s.sendVerificationEmail(ctx, user, token)
	return nil
}

// passwordResetTTL is how long a reset link works. It is short because the link is enough to
// take over the account.
const passwordResetTTL = time.Hour

func (s *authService) RequestPasswordReset(ctx context.Context, address string) error {
	user, err := s.userRepo.GetByEmail(ctx, users.NormalizeEmail(address))
	if errors.Is(err, users.ErrNotFound) {
		// A broken audit log must answer the same whether or not there is an account
		return s.auditService.CheckWritable(ctx)
	}
	if err != nil {
		return err
	}

	token, err := s.generateVerificationToken()
	if err != nil {
		return err
	}
	expiresAt := time.Now().Add(passwordResetTTL)
	err = s.withUser(ctx, user.ID, func(tx pgx.Tx, current *users.User) ([]audit.Event, error) {
		// Only the newest link works
		if _, err := tx.Exec(ctx, `UPDATE password_reset_tokens SET used_at = NOW() WHERE user_id = $1 AND used_at IS NULL`, current.ID); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO password_reset_tokens (user_id, token_hash, expires_at) VALUES ($1, $2, $3)`, current.ID, s.hashToken(token), expiresAt); err != nil {
			return nil, err
		}
		return []audit.Event{userEvent(current, audit.ActionPasswordResetRequested, nil)}, nil
	})
	if err != nil {
		return err
	}

	go func() {
		if err := s.emailService.SendPasswordResetEmail(context.WithoutCancel(ctx), user.Email, user.Name, token, expiresAt); err != nil {
			s.logger.ErrorContext(ctx, "failed to send password reset email", slog.String("user_id", user.ID.String()), slog.Any("error", err))
		}
	}()
	return nil
}

func (s *authService) ResetPassword(ctx context.Context, token, newPassword string) error {
	tokenHash := s.hashToken(token)
	var userID uuid.UUID
	err := s.pool.QueryRow(ctx, `
		SELECT user_id FROM password_reset_tokens
		WHERE token_hash = $1 AND used_at IS NULL AND expires_at > NOW()
	`, tokenHash).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrInvalidResetToken
	}
	if err != nil {
		return err
	}
	user, err := s.userRepo.GetByID(ctx, userID)
	if errors.Is(err, users.ErrNotFound) {
		return ErrInvalidResetToken
	}
	if err != nil {
		return err
	}
	// Check the password before using up the token, so a rejected password can be retried
	if err := validate.Password(newPassword, user.Email, user.Name); err != nil {
		return err
	}
	passwordHash, err := crypto.HashPassword(newPassword)
	if err != nil {
		return err
	}

	err = s.withUser(ctx, userID, func(tx pgx.Tx, current *users.User) ([]audit.Event, error) {
		result, err := tx.Exec(ctx, `
			UPDATE password_reset_tokens SET used_at = NOW()
			WHERE token_hash = $1 AND used_at IS NULL AND expires_at > NOW()
		`, tokenHash)
		if err != nil {
			return nil, err
		}
		if result.RowsAffected() == 0 {
			return nil, ErrInvalidResetToken // used by a concurrent request
		}
		// Following the link proves the address, and the new password ends any lockout
		if _, err := tx.Exec(ctx, `
			UPDATE users SET password_hash = $2, email_verified = true, failed_login_attempts = 0,
				login_locked_until = NULL, updated_at = NOW()
			WHERE id = $1
		`, userID, passwordHash); err != nil {
			return nil, err
		}
		revoked, err := tx.Exec(ctx, `UPDATE refresh_tokens SET revoked_at = NOW() WHERE user_id = $1 AND revoked_at IS NULL AND expires_at > NOW()`, userID)
		if err != nil {
			return nil, err
		}
		return []audit.Event{userEvent(current, audit.ActionPasswordReset,
			map[string]interface{}{"refresh_tokens_revoked": revoked.RowsAffected()})}, nil
	})
	if errors.Is(err, ErrUserNotFound) {
		return ErrInvalidResetToken
	}
	return err
}

// issueVerificationToken stores the hash of a new verification token and returns the token.
func (s *authService) issueVerificationToken(ctx context.Context, repo email.VerificationTokenRepository, userID uuid.UUID) (string, error) {
	token, err := s.generateVerificationToken()
	if err != nil {
		return "", err
	}
	err = repo.Create(ctx, &email.VerificationToken{
		ID:        uuid.New(),
		UserID:    userID,
		TokenHash: s.hashToken(token),
		ExpiresAt: time.Now().Add(s.verificationTokenTTL),
		CreatedAt: time.Now(),
	})
	return token, err
}

// sendVerificationEmail sends in the background, so response time does not reveal whether an
// account exists, and a mail failure does not fail the request.
func (s *authService) sendVerificationEmail(ctx context.Context, user *users.User, token string) {
	go func() {
		if err := s.emailService.SendVerificationEmail(context.WithoutCancel(ctx), user.Email, user.Name, token); err != nil {
			s.logger.ErrorContext(ctx, "failed to send verification email", slog.String("user_id", user.ID.String()), slog.Any("error", err))
		}
	}()
}

// VerifyEmail verifies a user's email using a verification token
func (s *authService) VerifyEmail(ctx context.Context, token string) error {
	// Hash the token
	tokenHash := s.hashToken(token)

	// Get verification token
	verificationToken, err := s.verificationTokenRepo.GetByTokenHash(ctx, tokenHash)
	if err != nil {
		if errors.Is(err, email.ErrTokenNotFound) {
			return ErrInvalidVerification
		}
		return err
	}

	// Check if token is already used
	if verificationToken.UsedAt != nil {
		return ErrInvalidVerification
	}

	// Check if token is expired
	if time.Now().After(verificationToken.ExpiresAt) {
		return ErrInvalidVerification
	}

	// Using the token and verifying the address happen together, and only once
	err = s.withUser(ctx, verificationToken.UserID, func(tx pgx.Tx, user *users.User) ([]audit.Event, error) {
		if err := s.verificationTokenRepo.WithTx(tx).MarkAsUsed(ctx, verificationToken.ID); err != nil {
			return nil, err
		}
		if err := s.userRepo.WithTx(tx).MarkEmailVerified(ctx, user.ID); err != nil {
			return nil, err
		}
		return []audit.Event{userEvent(user, audit.ActionEmailVerified, nil)}, nil
	})
	if errors.Is(err, email.ErrTokenNotFound) || errors.Is(err, ErrUserNotFound) {
		return ErrInvalidVerification
	}
	return err
}

// generateVerificationToken generates a secure random verification token
func (s *authService) generateVerificationToken() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}

// ChangePassword changes a user's password after verifying their current password
func (s *authService) ChangePassword(ctx context.Context, userID, currentSession uuid.UUID, currentPassword, newPassword string) error {
	// Get user by ID
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		if errors.Is(err, users.ErrNotFound) {
			return ErrUserNotFound
		}
		return err
	}

	// Verify current password
	if err := crypto.VerifyPassword(currentPassword, user.PasswordHash); err != nil {
		return ErrInvalidCurrentPassword
	}

	if err := validate.Password(newPassword, user.Email, user.Name); err != nil {
		return err
	}

	// Hash new password
	newPasswordHash, err := crypto.HashPassword(newPassword)
	if err != nil {
		return err
	}

	return s.withUser(ctx, userID, func(tx pgx.Tx, current *users.User) ([]audit.Event, error) {
		if current.PasswordHash != user.PasswordHash {
			return nil, ErrInvalidCurrentPassword // changed or reset meanwhile
		}
		if err := s.userRepo.WithTx(tx).UpdatePassword(ctx, userID, newPasswordHash); err != nil {
			return nil, err
		}
		// Whoever knew the old password may hold a session; end all of them except the caller's
		revoked, err := s.refreshTokenRepo.WithTx(tx).RevokeAllByUserIDExceptFamily(ctx, userID, currentSession)
		if err != nil {
			return nil, err
		}
		return []audit.Event{userEvent(current, audit.ActionPasswordChanged,
			map[string]interface{}{"sessions_revoked": revoked})}, nil
	})
}
