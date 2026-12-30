package keys

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/auth"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/crypto"
)

// MFAVersionCounts returns how many two-factor secrets use each master key version.
func MFAVersionCounts(ctx context.Context, pool *pgxpool.Pool) (map[int]int, error) {
	rows, err := pool.Query(ctx, `SELECT kek_version, COUNT(*) FROM user_mfa GROUP BY kek_version`)
	if err != nil {
		return nil, fmt.Errorf("count two-factor secrets by master key version: %w", err)
	}
	result := map[int]int{}
	var version, count int
	if _, err := pgx.ForEachRow(rows, []any{&version, &count}, func() error {
		result[version] = count
		return nil
	}); err != nil {
		return nil, fmt.Errorf("count two-factor secrets by master key version: %w", err)
	}
	return result, nil
}

// rotateMFASecrets re-encrypts two-factor secrets under the current master key, one short
// transaction each, so a run that stops part-way can be repeated.
func rotateMFASecrets(ctx context.Context, pool *pgxpool.Pool, keyring *crypto.Keyring) (int, error) {
	rows, err := pool.Query(ctx, `SELECT user_id FROM user_mfa WHERE kek_version <> $1 ORDER BY user_id`, keyring.CurrentVersion())
	if err != nil {
		return 0, fmt.Errorf("list two-factor secrets to rotate: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return 0, fmt.Errorf("list two-factor secrets to rotate: %w", err)
	}
	rotated := 0
	for _, id := range ids {
		done, err := resealMFASecret(ctx, pool, keyring, id)
		if err != nil {
			return rotated, fmt.Errorf("two-factor secret of user %s: %w", id, err)
		}
		if done {
			rotated++
		}
	}
	return rotated, nil
}

func resealMFASecret(ctx context.Context, pool *pgxpool.Pool, keyring *crypto.Keyring, userID uuid.UUID) (bool, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)

	var sealed []byte
	var version int
	err = tx.QueryRow(ctx, `SELECT encrypted_secret, kek_version FROM user_mfa WHERE user_id = $1 FOR UPDATE`, userID).Scan(&sealed, &version)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil // turned off since listing
	}
	if err != nil {
		return false, err
	}
	if version == keyring.CurrentVersion() {
		return false, nil // done by a concurrent run or a new setup
	}
	secret, err := keyring.Open(sealed, version, auth.MFASecretContext(userID))
	if err != nil {
		return false, err
	}
	resealed, current, err := keyring.Seal(secret, auth.MFASecretContext(userID))
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE user_mfa SET encrypted_secret = $2, kek_version = $3 WHERE user_id = $1`, userID, resealed, current); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}
