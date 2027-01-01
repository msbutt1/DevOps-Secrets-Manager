package auth

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/audit"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/crypto"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/totp"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/users"
)

// Two-factor errors.
var (
	// ErrMFARequired is only ever returned after the password was correct.
	ErrMFARequired       = errors.New("two-factor code required")
	ErrInvalidMFACode    = errors.New("invalid two-factor code")
	ErrMFAAlreadyEnabled = errors.New("two-factor login is already on")
	ErrMFANotEnabled     = errors.New("two-factor login is not on")
	ErrMFANotPending     = errors.New("two-factor setup has not been started")
)

const (
	mfaIssuer         = "Vault Console"
	recoveryCodeCount = 10
	// recoveryCodeBytes is 80 random bits, far beyond guessing, so a fast hash is enough.
	recoveryCodeBytes = 10
)

// MFASetup is a pending two-factor secret for the user to add to an authenticator app.
type MFASetup struct {
	Secret     string
	OTPAuthURI string
}

// MFASecretContext binds a sealed two-factor secret to its owner.
func MFASecretContext(userID uuid.UUID) []byte {
	return []byte("totp-secret:" + userID.String())
}

// guarded runs check in a transaction holding the user's row lock. A user's password and code
// checks therefore happen one at a time, so parallel requests cannot make more guesses than the
// lockout allows. check is given the account as it is once the lock is held, and returns the events
// that are committed with what it did. A wrong password or code returned by check is counted, and
// then recorded as far as the audit log allows.
func (s *authService) guarded(ctx context.Context, user *users.User, operation string, check func(tx pgx.Tx, current *users.User) ([]audit.Event, error)) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	current, err := s.lockUser(ctx, tx, user.ID)
	if err != nil {
		return err
	}
	if until := current.LoginLockedUntil; until != nil && until.After(time.Now()) {
		return &LockedError{Until: *until}
	}

	events, checkErr := check(tx, current)
	var reason string
	switch {
	case errors.Is(checkErr, ErrInvalidMFACode):
		reason = "invalid_mfa_code"
	case errors.Is(checkErr, ErrInvalidCurrentPassword):
		reason = "invalid_password"
	case checkErr != nil:
		return checkErr
	default:
		return s.auditService.CommitWith(ctx, tx, events...)
	}

	attempts, lockedUntil, err := s.userRepo.WithTx(tx).RecordLoginFailure(ctx, user.ID)
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	metadata := map[string]interface{}{"reason": reason}
	if operation != "" {
		metadata["operation"] = operation
	}
	s.recordUser(ctx, user, audit.ActionLoginFailure, metadata)
	if lockedUntil != nil {
		s.recordLockout(ctx, user, attempts, *lockedUntil)
	}
	return checkErr
}

// userEvent describes something a user did to their own account.
func userEvent(user *users.User, action string, metadata map[string]interface{}) audit.Event {
	return audit.Event{
		UserID:     user.ID,
		Action:     action,
		TargetType: "user",
		TargetID:   &user.ID,
		TargetName: user.Email,
		Metadata:   metadata,
	}
}

// recordUser records a refusal, best effort. Everything that changes something commits its entry
// with the change instead.
func (s *authService) recordUser(ctx context.Context, user *users.User, action string, metadata map[string]interface{}) {
	_ = s.auditService.Record(ctx, userEvent(user, action, metadata))
}

// recoveryUsedEvent describes the use of a recovery code, in the transaction that used it up.
func recoveryUsedEvent(ctx context.Context, tx pgx.Tx, user *users.User) (audit.Event, error) {
	var remaining int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM mfa_recovery_codes WHERE user_id = $1 AND used_at IS NULL`, user.ID).Scan(&remaining); err != nil {
		return audit.Event{}, err
	}
	return userEvent(user, audit.ActionMFARecoveryUsed, map[string]interface{}{"codes_remaining": remaining}), nil
}

func mfaEnabled(ctx context.Context, db interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}, userID uuid.UUID) (bool, error) {
	var enabled bool
	err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM user_mfa WHERE user_id = $1 AND enabled_at IS NOT NULL)`, userID).Scan(&enabled)
	if err != nil {
		return false, fmt.Errorf("read two-factor status: %w", err)
	}
	return enabled, nil
}

// normalizeCode drops the spaces and dashes people type or copy along with a code.
func normalizeCode(code string) string {
	return strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(code)))
}

func isTOTPCode(code string) bool {
	return len(code) == totp.Digits && strings.Trim(code, "0123456789") == ""
}

// matchSecret reads the user's secret and reports which time step a normalized code belongs to.
func (s *authService) matchSecret(ctx context.Context, tx pgx.Tx, userID uuid.UUID, code string) (step int64, enabled bool, err error) {
	var sealed []byte
	var version int
	var enabledAt *time.Time
	err = tx.QueryRow(ctx, `SELECT encrypted_secret, kek_version, enabled_at FROM user_mfa WHERE user_id = $1 FOR UPDATE`, userID).Scan(&sealed, &version, &enabledAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, ErrMFANotPending
	}
	if err != nil {
		return 0, false, fmt.Errorf("read two-factor secret: %w", err)
	}
	secret, err := s.keyring.Open(sealed, version, MFASecretContext(userID))
	if err != nil {
		return 0, false, fmt.Errorf("decrypt two-factor secret: %w", err)
	}
	step, ok := totp.Match(secret, code, time.Now())
	if !ok {
		return 0, enabledAt != nil, ErrInvalidMFACode
	}
	return step, enabledAt != nil, nil
}

// useTOTP accepts an authenticator code once. The single UPDATE that advances the last accepted
// step is what stops a code being used twice.
func (s *authService) useTOTP(ctx context.Context, tx pgx.Tx, userID uuid.UUID, code string) error {
	if !isTOTPCode(code) {
		return ErrInvalidMFACode
	}
	step, _, err := s.matchSecret(ctx, tx, userID, code)
	if errors.Is(err, ErrMFANotPending) {
		return ErrInvalidMFACode
	}
	if err != nil {
		return err
	}
	result, err := tx.Exec(ctx, `UPDATE user_mfa SET last_used_step = $2 WHERE user_id = $1 AND enabled_at IS NOT NULL AND last_used_step < $2`, userID, step)
	if err != nil {
		return fmt.Errorf("record two-factor code: %w", err)
	}
	if result.RowsAffected() == 0 {
		return ErrInvalidMFACode // already used
	}
	return nil
}

// useCode accepts an authenticator code or a recovery code, each only once.
func (s *authService) useCode(ctx context.Context, tx pgx.Tx, userID uuid.UUID, code string) (recovery bool, err error) {
	code = normalizeCode(code)
	if isTOTPCode(code) {
		return false, s.useTOTP(ctx, tx, userID, code)
	}
	result, err := tx.Exec(ctx, `
		UPDATE mfa_recovery_codes c SET used_at = NOW()
		FROM user_mfa m
		WHERE c.user_id = $1 AND c.code_hash = $2 AND c.used_at IS NULL
			AND m.user_id = c.user_id AND m.enabled_at IS NOT NULL
	`, userID, s.hashToken(code))
	if err != nil {
		return false, fmt.Errorf("use recovery code: %w", err)
	}
	if result.RowsAffected() == 0 {
		return false, ErrInvalidMFACode
	}
	return true, nil
}

// replaceRecoveryCodes discards the user's recovery codes and returns a new set, which is the
// only time they exist in readable form.
func (s *authService) replaceRecoveryCodes(ctx context.Context, tx pgx.Tx, userID uuid.UUID) ([]string, error) {
	if _, err := tx.Exec(ctx, `DELETE FROM mfa_recovery_codes WHERE user_id = $1`, userID); err != nil {
		return nil, fmt.Errorf("delete recovery codes: %w", err)
	}
	codes := make([]string, recoveryCodeCount)
	for i := range codes {
		raw := make([]byte, recoveryCodeBytes)
		if _, err := rand.Read(raw); err != nil {
			return nil, fmt.Errorf("generate recovery code: %w", err)
		}
		code := base32.StdEncoding.EncodeToString(raw)
		if _, err := tx.Exec(ctx, `INSERT INTO mfa_recovery_codes (user_id, code_hash) VALUES ($1, $2)`, userID, s.hashToken(code)); err != nil {
			return nil, fmt.Errorf("store recovery code: %w", err)
		}
		// Groups of four are easier to copy by hand; the dashes are ignored on entry
		codes[i] = code[0:4] + "-" + code[4:8] + "-" + code[8:12] + "-" + code[12:16]
	}
	return codes, nil
}

// withPassword runs a two-factor change: guarded, and only for the right current password.
func (s *authService) withPassword(ctx context.Context, userID uuid.UUID, password, operation string, change func(tx pgx.Tx, user *users.User) ([]audit.Event, error)) (*users.User, error) {
	user, err := s.userRepo.GetByID(ctx, userID)
	if errors.Is(err, users.ErrNotFound) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	return user, s.guarded(ctx, user, operation, func(tx pgx.Tx, current *users.User) ([]audit.Event, error) {
		if crypto.VerifyPassword(password, current.PasswordHash) != nil {
			return nil, ErrInvalidCurrentPassword
		}
		return change(tx, current)
	})
}

// SetupMFA stores a new pending secret. Two-factor login stays off until EnableMFA confirms it.
func (s *authService) SetupMFA(ctx context.Context, userID uuid.UUID, password string) (*MFASetup, error) {
	var setup *MFASetup
	_, err := s.withPassword(ctx, userID, password, "mfa_setup", func(tx pgx.Tx, user *users.User) ([]audit.Event, error) {
		secret, err := totp.GenerateSecret()
		if err != nil {
			return nil, err
		}
		sealed, version, err := s.keyring.Seal(secret, MFASecretContext(userID))
		if err != nil {
			return nil, err
		}
		result, err := tx.Exec(ctx, `
			INSERT INTO user_mfa (user_id, encrypted_secret, kek_version) VALUES ($1, $2, $3)
			ON CONFLICT (user_id) DO UPDATE SET
				encrypted_secret = EXCLUDED.encrypted_secret, kek_version = EXCLUDED.kek_version,
				last_used_step = 0, created_at = CURRENT_TIMESTAMP
			WHERE user_mfa.enabled_at IS NULL
		`, userID, sealed, version)
		if err != nil {
			return nil, fmt.Errorf("store two-factor secret: %w", err)
		}
		if result.RowsAffected() == 0 {
			return nil, ErrMFAAlreadyEnabled
		}
		setup = &MFASetup{Secret: totp.Encode(secret), OTPAuthURI: totp.URI(mfaIssuer, user.Email, secret)}
		return []audit.Event{userEvent(user, audit.ActionMFASetupStarted, nil)}, nil
	})
	if err != nil {
		return nil, err
	}
	return setup, nil
}

// EnableMFA confirms the pending secret with a code from it, returns the recovery codes and signs
// out every session except currentSession.
func (s *authService) EnableMFA(ctx context.Context, userID, currentSession uuid.UUID, code string) ([]string, error) {
	user, err := s.userRepo.GetByID(ctx, userID)
	if errors.Is(err, users.ErrNotFound) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	var codes []string
	err = s.guarded(ctx, user, "mfa_enable", func(tx pgx.Tx, _ *users.User) ([]audit.Event, error) {
		step, enabled, err := s.matchSecret(ctx, tx, userID, normalizeCode(code))
		if enabled {
			return nil, ErrMFAAlreadyEnabled
		}
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `UPDATE user_mfa SET enabled_at = NOW(), last_used_step = $2 WHERE user_id = $1`, userID, step); err != nil {
			return nil, fmt.Errorf("enable two-factor: %w", err)
		}
		if codes, err = s.replaceRecoveryCodes(ctx, tx, userID); err != nil {
			return nil, err
		}
		// Sessions opened with the password alone must not outlive the change
		result, err := tx.Exec(ctx, `UPDATE refresh_tokens SET revoked_at = NOW() WHERE user_id = $1 AND token_family <> $2 AND revoked_at IS NULL`, userID, currentSession)
		if err != nil {
			return nil, fmt.Errorf("sign out other sessions: %w", err)
		}
		return []audit.Event{userEvent(user, audit.ActionMFAEnabled,
			map[string]interface{}{"refresh_tokens_revoked": result.RowsAffected()})}, nil
	})
	if err != nil {
		return nil, err
	}
	return codes, nil
}

// DisableMFA turns two-factor login off with the password and an authenticator or recovery code.
func (s *authService) DisableMFA(ctx context.Context, userID uuid.UUID, password, code string) error {
	_, err := s.withPassword(ctx, userID, password, "mfa_disable", func(tx pgx.Tx, user *users.User) ([]audit.Event, error) {
		if err := requireEnabled(ctx, tx, userID); err != nil {
			return nil, err
		}
		recovery, err := s.useCode(ctx, tx, userID, code)
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM user_mfa WHERE user_id = $1`, userID); err != nil {
			return nil, fmt.Errorf("disable two-factor: %w", err)
		}
		if err := s.userRepo.WithTx(tx).ResetLoginFailures(ctx, userID); err != nil {
			return nil, err
		}
		events := []audit.Event{userEvent(user, audit.ActionMFADisabled, nil)}
		if recovery {
			events = append(events, userEvent(user, audit.ActionMFARecoveryUsed, nil))
		}
		return events, nil
	})
	return err
}

// ReplaceRecoveryCodes issues a new set of recovery codes. It takes an authenticator code, not a
// recovery code, so one leaked recovery code cannot be turned into ten.
func (s *authService) ReplaceRecoveryCodes(ctx context.Context, userID uuid.UUID, password, code string) ([]string, error) {
	var codes []string
	_, err := s.withPassword(ctx, userID, password, "mfa_recovery_codes", func(tx pgx.Tx, user *users.User) ([]audit.Event, error) {
		if err := requireEnabled(ctx, tx, userID); err != nil {
			return nil, err
		}
		if err := s.useTOTP(ctx, tx, userID, normalizeCode(code)); err != nil {
			return nil, err
		}
		var err error
		if codes, err = s.replaceRecoveryCodes(ctx, tx, userID); err != nil {
			return nil, err
		}
		if err := s.userRepo.WithTx(tx).ResetLoginFailures(ctx, userID); err != nil {
			return nil, err
		}
		return []audit.Event{userEvent(user, audit.ActionMFARecoveryCodesReplaced, nil)}, nil
	})
	if err != nil {
		return nil, err
	}
	return codes, nil
}

func requireEnabled(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	enabled, err := mfaEnabled(ctx, tx, userID)
	if err != nil {
		return err
	}
	if !enabled {
		return ErrMFANotEnabled
	}
	return nil
}

// DisableMFAByOperator turns two-factor login off for someone who has lost both their
// authenticator and their recovery codes. It also ends their sessions and any login lock, so
// they can sign in again with their password. It is run from the server, not through the API.
func DisableMFAByOperator(ctx context.Context, pool *pgxpool.Pool, auditService audit.AuditService, email string) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var userID uuid.UUID
	var address string
	err = tx.QueryRow(ctx, `SELECT id, email FROM users WHERE email = $1 AND deleted_at IS NULL FOR NO KEY UPDATE`, users.NormalizeEmail(email)).Scan(&userID, &address)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUserNotFound
	}
	if err != nil {
		return err
	}
	result, err := tx.Exec(ctx, `DELETE FROM user_mfa WHERE user_id = $1`, userID)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return ErrMFANotEnabled
	}
	if _, err := tx.Exec(ctx, `UPDATE refresh_tokens SET revoked_at = NOW() WHERE user_id = $1 AND revoked_at IS NULL`, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET failed_login_attempts = 0, login_locked_until = NULL WHERE id = $1`, userID); err != nil {
		return err
	}
	err = auditService.CommitWith(ctx, tx, audit.Event{
		UserID:     userID,
		Action:     audit.ActionMFADisabled,
		TargetType: "user",
		TargetID:   &userID,
		TargetName: address,
		Metadata:   map[string]interface{}{"by": "operator"},
	})
	if errors.Is(err, audit.ErrUnavailable) {
		return fmt.Errorf("nothing was changed, because the audit entry could not be written: %w", err)
	}
	return err
}
