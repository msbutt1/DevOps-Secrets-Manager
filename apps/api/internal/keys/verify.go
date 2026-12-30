package keys

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/auth"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/crypto"
)

// maxReported bounds how many failures a Verification describes; all of them are counted.
const maxReported = 10

// Verification counts what VerifyData could and could not decrypt. Values are current secret
// values and their earlier versions, including those of deleted vaults and secrets.
type Verification struct {
	Vaults       int
	VaultsFailed int
	Values       int
	ValuesFailed int
	// MFASecrets are the two-factor secrets, sealed with the master key itself.
	MFASecrets       int
	MFASecretsFailed int
	// Failures names the first few failures by ID, never by content.
	Failures []string
}

// OK reports whether everything decrypted.
func (v Verification) OK() bool {
	return v.VaultsFailed == 0 && v.ValuesFailed == 0 && v.MFASecretsFailed == 0
}

func (v *Verification) fail(format string, args ...any) {
	if len(v.Failures) < maxReported {
		v.Failures = append(v.Failures, fmt.Sprintf(format, args...))
	}
}

// VerifyData unwraps every vault data key with the keyring and decrypts every stored value
// with it, discarding the plaintext. It only reads, from a single snapshot, so it is safe to
// run against a live database. It is the proof that a restored backup and the master key that
// is configured belong together.
func VerifyData(ctx context.Context, pool *pgxpool.Pool, keyring *crypto.Keyring) (Verification, error) {
	var result Verification
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return result, err
	}
	defer tx.Rollback(ctx)

	rows, err := tx.Query(ctx, `SELECT id, encrypted_dek, kek_version FROM vaults ORDER BY id`)
	if err != nil {
		return result, fmt.Errorf("list vaults: %w", err)
	}
	type vault struct {
		id      uuid.UUID
		wrapped []byte
		version int
	}
	vaults, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (vault, error) {
		var v vault
		return v, row.Scan(&v.id, &v.wrapped, &v.version)
	})
	if err != nil {
		return result, fmt.Errorf("list vaults: %w", err)
	}

	for _, v := range vaults {
		result.Vaults++
		dek, dekErr := keyring.UnwrapDEK(v.wrapped, v.version)
		if dekErr != nil {
			result.VaultsFailed++
			result.fail("vault %s: data key (master key version %d) does not unwrap", v.id, v.version)
		}

		// Version 0 stands for the current value
		values, err := tx.Query(ctx, `
			SELECT s.id, 0, s.encrypted_value, s.nonce
			FROM secrets s
			JOIN environments e ON e.id = s.environment_id
			WHERE e.vault_id = $1
			UNION ALL
			SELECT h.secret_id, h.version, h.encrypted_value, h.nonce
			FROM secret_versions h
			JOIN secrets s ON s.id = h.secret_id
			JOIN environments e ON e.id = s.environment_id
			WHERE e.vault_id = $1
		`, v.id)
		if err != nil {
			return result, fmt.Errorf("list values of vault %s: %w", v.id, err)
		}
		var secretID uuid.UUID
		var version int
		var ciphertext, nonce []byte
		_, err = pgx.ForEachRow(values, []any{&secretID, &version, &ciphertext, &nonce}, func() error {
			result.Values++
			if dekErr != nil {
				result.ValuesFailed++
				return nil
			}
			if _, err := crypto.DecryptValue(ciphertext, nonce, dek); err != nil {
				result.ValuesFailed++
				what := "current value"
				if version > 0 {
					what = fmt.Sprintf("version %d", version)
				}
				result.fail("vault %s: secret %s: %s does not decrypt", v.id, secretID, what)
			}
			return nil
		})
		if err != nil {
			return result, fmt.Errorf("read values of vault %s: %w", v.id, err)
		}
	}

	secrets, err := tx.Query(ctx, `SELECT user_id, encrypted_secret, kek_version FROM user_mfa ORDER BY user_id`)
	if err != nil {
		return result, fmt.Errorf("list two-factor secrets: %w", err)
	}
	var userID uuid.UUID
	var sealed []byte
	var kekVersion int
	_, err = pgx.ForEachRow(secrets, []any{&userID, &sealed, &kekVersion}, func() error {
		result.MFASecrets++
		if _, err := keyring.Open(sealed, kekVersion, auth.MFASecretContext(userID)); err != nil {
			result.MFASecretsFailed++
			result.fail("user %s: two-factor secret (master key version %d) does not decrypt", userID, kekVersion)
		}
		return nil
	})
	if err != nil {
		return result, fmt.Errorf("read two-factor secrets: %w", err)
	}
	return result, nil
}
