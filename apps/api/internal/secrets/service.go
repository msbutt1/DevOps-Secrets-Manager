package secrets

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used (retry jitter only)
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/audit"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/crypto"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/environments"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/vaults"
)

// SecretService defines the interface for secret operations
type SecretService interface {
	CreateSecret(ctx context.Context, envID uuid.UUID, keyName, plaintextValue string, description *string, rotationDays *int, expiresAt *time.Time, metadata map[string]interface{}, createdBy uuid.UUID) (*Secret, error)
	GetSecretMetadata(ctx context.Context, secretID uuid.UUID) (*Secret, error)
	ListSecretsByEnvironment(ctx context.Context, envID uuid.UUID) ([]*Secret, error)
	UpdateSecret(ctx context.Context, secretID uuid.UUID, newPlaintextValue *string, description *string, rotationDays *int, expiresAt *time.Time, metadata map[string]interface{}, updatedBy uuid.UUID) (*Secret, error)
	DeleteSecret(ctx context.Context, secretID, deletedBy uuid.UUID) error
	RevealSecret(ctx context.Context, secretID, requestedBy uuid.UUID) (string, error)
	// ExportEnvironment decrypts every secret in an environment. It records one env.exported
	// audit event for the given actor (a user, or a service token with uuid.Nil as user).
	ExportEnvironment(ctx context.Context, envID uuid.UUID, actor audit.Event) ([]KeyValue, error)
	// ExportTx is ExportEnvironment as part of the caller's transaction. It returns the event to
	// commit; the values must not be released before that commit.
	ExportTx(ctx context.Context, tx pgx.Tx, envID uuid.UUID, actor audit.Event) ([]KeyValue, audit.Event, error)
	// ImportEnvironment creates missing keys and, with overwrite, updates keys whose value
	// differs. With dryRun nothing is written. One env.imported event summarises a real import.
	ImportEnvironment(ctx context.Context, envID uuid.UUID, pairs []KeyValue, overwrite, dryRun bool, importedBy uuid.UUID) (*ImportResult, error)
	// CopySecrets copies chosen keys (all of them when keys is empty) from one environment to
	// another in the same vault, following the same rules as an import.
	CopySecrets(ctx context.Context, sourceEnvID, targetEnvID uuid.UUID, keys []string, overwrite, dryRun bool, copiedBy uuid.UUID) (*ImportResult, error)
	// ListVersions lists a secret's earlier and current values without decrypting them.
	ListVersions(ctx context.Context, secretID uuid.UUID) ([]Version, error)
	// RevealVersion decrypts one version of a secret and audits it like a reveal.
	RevealVersion(ctx context.Context, secretID uuid.UUID, version int, requestedBy uuid.UUID) (string, error)
	// RestoreVersion makes an earlier value current again as a new version.
	RestoreVersion(ctx context.Context, secretID uuid.UUID, version int, restoredBy uuid.UUID) (*Secret, error)
}

// ImportResult lists which keys an import creates, updates, leaves alone because the value is
// the same, or skips because they exist and overwrite was off.
type ImportResult struct {
	Created   []string
	Updated   []string
	Unchanged []string
	Skipped   []string
}

// KeyValue is a decrypted secret.
type KeyValue struct {
	Key       string
	Value     string
	ExpiresAt *time.Time
}

type secretService struct {
	secretRepo   Repository
	envRepo      environments.Repository
	vaultRepo    vaults.Repository
	auditService audit.AuditService
	keyring      *crypto.Keyring
}

// NewSecretService creates a new secret service instance
func NewSecretService(
	secretRepo Repository,
	envRepo environments.Repository,
	vaultRepo vaults.Repository,
	auditService audit.AuditService,
	keyring *crypto.Keyring,
) SecretService {
	return &secretService{
		secretRepo:   secretRepo,
		envRepo:      envRepo,
		vaultRepo:    vaultRepo,
		auditService: auditService,
		keyring:      keyring,
	}
}

// in returns the service working in the transaction.
func (s *secretService) in(tx pgx.Tx) *secretService {
	t := *s
	t.secretRepo, t.envRepo, t.vaultRepo = s.secretRepo.WithTx(tx), s.envRepo.WithTx(tx), s.vaultRepo.WithTx(tx)
	return &t
}

// lock holds the environment's vault for the rest of tx, and returns the service bound to tx with
// the environment and vault as they are by then.
func (s *secretService) lock(ctx context.Context, tx pgx.Tx, envID uuid.UUID, mode vaults.LockMode) (*secretService, *environments.Environment, *vaults.Vault, error) {
	t := s.in(tx)
	env, err := t.envRepo.GetByID(ctx, envID)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("failed to get environment: %w", err)
	}
	vault, err := vaults.Lock(ctx, tx, env.VaultID, mode)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("failed to get vault: %w", err)
	}
	// It may have been renamed or deleted while waiting
	if env, err = t.envRepo.GetByID(ctx, envID); err != nil {
		return nil, nil, nil, fmt.Errorf("failed to get environment: %w", err)
	}
	return t, env, vault, nil
}

// change runs fn with the environment's vault held and commits what it did together with the
// events it returns. Nothing fn reads may leave the service unless change returns nil.
func (s *secretService) change(ctx context.Context, envID uuid.UUID, mode vaults.LockMode,
	fn func(ctx context.Context, tx pgx.Tx, t *secretService, env *environments.Environment, vault *vaults.Vault) ([]audit.Event, error)) error {
	return retryOnKeyChange(ctx, func() error {
		return s.auditService.Change(ctx, func(ctx context.Context, tx pgx.Tx) ([]audit.Event, error) {
			t, env, vault, err := s.lock(ctx, tx, envID, mode)
			if err != nil {
				return nil, err
			}
			return fn(ctx, tx, t, env, vault)
		})
	})
}

// changeSecret is change for one secret, which it reads again once the vault is held.
func (s *secretService) changeSecret(ctx context.Context, secretID uuid.UUID, mode vaults.LockMode,
	fn func(ctx context.Context, t *secretService, secret *Secret, vault *vaults.Vault) (audit.Event, error)) error {
	found, err := s.secretRepo.GetByID(ctx, secretID)
	if err != nil {
		return fmt.Errorf("failed to get secret: %w", err)
	}
	return s.change(ctx, found.EnvironmentID, mode, func(ctx context.Context, _ pgx.Tx, t *secretService, _ *environments.Environment, vault *vaults.Vault) ([]audit.Event, error) {
		secret, err := t.secretRepo.GetByID(ctx, secretID)
		if err != nil {
			return nil, fmt.Errorf("failed to get secret: %w", err)
		}
		event, err := fn(ctx, t, secret, vault)
		if err != nil {
			return nil, err
		}
		return []audit.Event{event}, nil
	})
}

// secretEvent describes something done to a secret.
func secretEvent(userID uuid.UUID, action string, secret *Secret, vault *vaults.Vault, metadata map[string]interface{}) audit.Event {
	return audit.Event{
		UserID:         userID,
		Action:         action,
		TargetType:     "secret",
		TargetID:       &secret.ID,
		TargetName:     secret.KeyName,
		OrganizationID: &vault.OrganizationID,
		VaultID:        &vault.ID,
		EnvironmentID:  &secret.EnvironmentID,
		Metadata:       metadata,
	}
}

// CreateSecret creates a new secret with encrypted value
func (s *secretService) CreateSecret(
	ctx context.Context,
	envID uuid.UUID,
	keyName, plaintextValue string,
	description *string,
	rotationDays *int,
	expiresAt *time.Time,
	metadata map[string]interface{},
	createdBy uuid.UUID,
) (*Secret, error) {
	secret := &Secret{
		ID:                   uuid.New(),
		EnvironmentID:        envID,
		KeyName:              keyName,
		Description:          description,
		RotationIntervalDays: rotationDays,
		ExpiresAt:            expiresAt,
		Metadata:             metadata,
		CreatedBy:            createdBy,
		CreatedAt:            time.Now(),
		UpdatedAt:            time.Now(),
	}

	err := s.change(ctx, envID, vaults.LockShare, func(ctx context.Context, _ pgx.Tx, t *secretService, _ *environments.Environment, vault *vaults.Vault) ([]audit.Event, error) {
		event, err := t.create(ctx, vault, secret, plaintextValue)
		return []audit.Event{event}, err
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create secret: %w", err)
	}
	return secret, nil
}

// create encrypts and stores a new secret, in the transaction s is bound to.
func (s *secretService) create(ctx context.Context, vault *vaults.Vault, secret *Secret, plaintextValue string) (audit.Event, error) {
	var err error
	if secret.EncryptedValue, secret.Nonce, err = s.encrypt(vault, plaintextValue); err != nil {
		return audit.Event{}, err
	}
	if err := s.secretRepo.Create(ctx, secret, vault.EncryptedDEK); err != nil {
		return audit.Event{}, err
	}
	return secretEvent(secret.CreatedBy, audit.ActionSecretCreated, secret, vault, nil), nil
}

// GetSecretMetadata retrieves secret metadata (without decrypted value)
func (s *secretService) GetSecretMetadata(ctx context.Context, secretID uuid.UUID) (*Secret, error) {
	secret, err := s.secretRepo.GetByID(ctx, secretID)
	if err != nil {
		return nil, fmt.Errorf("failed to get secret: %w", err)
	}

	return secret, nil
}

// ListSecretsByEnvironment lists all secrets in an environment
func (s *secretService) ListSecretsByEnvironment(ctx context.Context, envID uuid.UUID) ([]*Secret, error) {
	secrets, err := s.secretRepo.ListByEnvironmentID(ctx, envID)
	if err != nil {
		return nil, fmt.Errorf("failed to list secrets: %w", err)
	}

	return secrets, nil
}

// UpdateSecret updates an existing secret with new encrypted value
func (s *secretService) UpdateSecret(
	ctx context.Context,
	secretID uuid.UUID,
	newPlaintextValue *string,
	description *string,
	rotationDays *int,
	expiresAt *time.Time,
	metadata map[string]interface{},
	updatedBy uuid.UUID,
) (*Secret, error) {
	var updated *Secret
	err := s.changeSecret(ctx, secretID, vaults.LockShare, func(ctx context.Context, t *secretService, secret *Secret, vault *vaults.Vault) (audit.Event, error) {
		secret.Description = description
		secret.RotationIntervalDays = rotationDays
		secret.ExpiresAt = expiresAt
		secret.Metadata = metadata
		updated = secret
		return t.update(ctx, vault, secret, newPlaintextValue, updatedBy)
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// update stores the secret, in the transaction s is bound to. It re-encrypts only when a new
// value was supplied; otherwise the stored ciphertext is kept.
func (s *secretService) update(ctx context.Context, vault *vaults.Vault, secret *Secret, newPlaintextValue *string, updatedBy uuid.UUID) (audit.Event, error) {
	if newPlaintextValue != nil {
		var err error
		if secret.EncryptedValue, secret.Nonce, err = s.encrypt(vault, *newPlaintextValue); err != nil {
			return audit.Event{}, err
		}
		now := time.Now()
		secret.LastRotatedAt = &now
	}
	secret.UpdatedAt = time.Now()
	secret.UpdatedBy = &updatedBy

	if err := s.secretRepo.Update(ctx, secret, vault.EncryptedDEK, newPlaintextValue != nil, nil); err != nil {
		return audit.Event{}, fmt.Errorf("failed to update secret: %w", err)
	}
	return secretEvent(updatedBy, audit.ActionSecretUpdated, secret, vault,
		map[string]interface{}{"value_changed": newPlaintextValue != nil, "version": secret.Version}), nil
}

// DeleteSecret soft deletes a secret
func (s *secretService) DeleteSecret(ctx context.Context, secretID, deletedBy uuid.UUID) error {
	return s.changeSecret(ctx, secretID, vaults.LockKeyShare, func(ctx context.Context, t *secretService, secret *Secret, vault *vaults.Vault) (audit.Event, error) {
		if err := t.secretRepo.Delete(ctx, secretID); err != nil {
			return audit.Event{}, fmt.Errorf("failed to delete secret: %w", err)
		}
		return secretEvent(deletedBy, audit.ActionSecretDeleted, secret, vault, nil), nil
	})
}

// RevealSecret decrypts and returns the plaintext value of a secret
func (s *secretService) RevealSecret(ctx context.Context, secretID, requestedBy uuid.UUID) (string, error) {
	var plaintext []byte
	err := s.changeSecret(ctx, secretID, vaults.LockKeyShare, func(ctx context.Context, t *secretService, secret *Secret, vault *vaults.Vault) (_ audit.Event, err error) {
		if plaintext, err = t.decrypt(vault, secret); err != nil {
			return audit.Event{}, err
		}
		return secretEvent(requestedBy, audit.ActionSecretRevealed, secret, vault, nil), nil
	})
	if err != nil {
		return "", err
	}
	return string(plaintext), nil
}

func (s *secretService) ExportEnvironment(ctx context.Context, envID uuid.UUID, actor audit.Event) ([]KeyValue, error) {
	var values []KeyValue
	err := s.change(ctx, envID, vaults.LockKeyShare, func(ctx context.Context, _ pgx.Tx, t *secretService, env *environments.Environment, vault *vaults.Vault) (_ []audit.Event, err error) {
		var event audit.Event
		values, event, err = t.export(ctx, env, vault, actor)
		return []audit.Event{event}, err
	})
	if err != nil {
		return nil, err
	}
	return values, nil
}

func (s *secretService) ExportTx(ctx context.Context, tx pgx.Tx, envID uuid.UUID, actor audit.Event) ([]KeyValue, audit.Event, error) {
	t, env, vault, err := s.lock(ctx, tx, envID, vaults.LockKeyShare)
	if err != nil {
		return nil, audit.Event{}, err
	}
	return t.export(ctx, env, vault, actor)
}

// export decrypts every secret of the environment and describes doing so.
func (s *secretService) export(ctx context.Context, env *environments.Environment, vault *vaults.Vault, actor audit.Event) ([]KeyValue, audit.Event, error) {
	secrets, err := s.secretRepo.ListByEnvironmentID(ctx, env.ID)
	if err != nil {
		return nil, audit.Event{}, fmt.Errorf("failed to list secrets: %w", err)
	}
	values := make([]KeyValue, 0, len(secrets))
	keys := make([]string, 0, len(secrets))
	for _, secret := range secrets {
		plaintext, err := s.decrypt(vault, secret)
		if err != nil {
			return nil, audit.Event{}, err
		}
		values = append(values, KeyValue{Key: secret.KeyName, Value: string(plaintext), ExpiresAt: secret.ExpiresAt})
		keys = append(keys, secret.KeyName)
	}

	actor.Action = audit.ActionEnvExported
	actor.TargetType = "environment"
	actor.TargetID = &env.ID
	actor.TargetName = env.Name
	actor.OrganizationID = &vault.OrganizationID
	actor.VaultID = &vault.ID
	actor.EnvironmentID = &env.ID
	if actor.Metadata == nil {
		actor.Metadata = map[string]interface{}{}
	}
	actor.Metadata["keys"] = keys
	return values, actor, nil
}

func (s *secretService) ImportEnvironment(ctx context.Context, envID uuid.UUID, pairs []KeyValue, overwrite, dryRun bool, importedBy uuid.UUID) (*ImportResult, error) {
	if dryRun {
		env, err := s.envRepo.GetByID(ctx, envID)
		if err != nil {
			return nil, fmt.Errorf("failed to get environment: %w", err)
		}
		vault, err := s.vaultRepo.GetByID(ctx, env.VaultID)
		if err != nil {
			return nil, fmt.Errorf("failed to get vault: %w", err)
		}
		result, _, err := s.importPairs(ctx, env, vault, pairs, overwrite, true, importedBy, nil)
		return result, err
	}
	var result *ImportResult
	err := s.change(ctx, envID, vaults.LockShare, func(ctx context.Context, tx pgx.Tx, t *secretService, env *environments.Environment, vault *vaults.Vault) (events []audit.Event, err error) {
		if err := lockEnvironment(ctx, tx, envID); err != nil {
			return nil, err
		}
		result, events, err = t.importPairs(ctx, env, vault, pairs, overwrite, false, importedBy, nil)
		return events, err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// lockEnvironment makes writes of many keys to one environment wait for each other, as two of
// them could otherwise each hold a row the other needs.
func lockEnvironment(ctx context.Context, tx pgx.Tx, envID uuid.UUID) error {
	if _, err := tx.Exec(ctx, `SELECT 1 FROM environments WHERE id = $1 FOR NO KEY UPDATE`, envID); err != nil {
		return fmt.Errorf("failed to lock environment: %w", err)
	}
	return nil
}

// CopySecrets copies chosen keys from one environment to another in the same vault. The values
// are read (which needs reveal permission and is audited on the source) and written like an
// import, so they are encrypted again for the target.
func (s *secretService) CopySecrets(ctx context.Context, sourceEnvID, targetEnvID uuid.UUID, keys []string, overwrite, dryRun bool, copiedBy uuid.UUID) (*ImportResult, error) {
	if sourceEnvID == targetEnvID {
		return nil, ErrSameEnvironment
	}
	source, err := s.envRepo.GetByID(ctx, sourceEnvID)
	if err != nil {
		return nil, fmt.Errorf("failed to get environment: %w", err)
	}
	target, err := s.envRepo.GetByID(ctx, targetEnvID)
	if err != nil {
		return nil, fmt.Errorf("failed to get environment: %w", err)
	}
	if source.VaultID != target.VaultID {
		return nil, ErrDifferentVaults
	}
	wanted := make(map[string]bool, len(keys))
	for _, key := range keys {
		wanted[key] = true
	}

	var result *ImportResult
	if dryRun {
		var pairs []KeyValue
		var vault *vaults.Vault
		err = retryOnKeyChange(ctx, func() error {
			// Read again on every attempt: it carries the data key
			var err error
			if vault, err = s.vaultRepo.GetByID(ctx, source.VaultID); err != nil {
				return fmt.Errorf("failed to get vault: %w", err)
			}
			pairs, err = s.readPairs(ctx, vault, sourceEnvID, wanted)
			return err
		})
		if err != nil {
			return nil, err
		}
		if vault, err = s.vaultRepo.GetByID(ctx, target.VaultID); err != nil {
			return nil, fmt.Errorf("failed to get vault: %w", err)
		}
		result, _, err = s.importPairs(ctx, target, vault, pairs, overwrite, true, copiedBy, nil)
		return result, err
	}

	// Source and target share the vault, so holding it covers both
	err = s.change(ctx, targetEnvID, vaults.LockShare, func(ctx context.Context, tx pgx.Tx, t *secretService, target *environments.Environment, vault *vaults.Vault) ([]audit.Event, error) {
		if err := lockEnvironment(ctx, tx, targetEnvID); err != nil {
			return nil, err
		}
		source, err := t.envRepo.GetByID(ctx, sourceEnvID)
		if err != nil {
			return nil, fmt.Errorf("failed to get environment: %w", err)
		}
		pairs, err := t.readPairs(ctx, vault, sourceEnvID, wanted)
		if err != nil {
			return nil, err
		}
		copied := make([]string, 0, len(pairs))
		for _, pair := range pairs {
			copied = append(copied, pair.Key)
		}
		var events []audit.Event
		result, events, err = t.importPairs(ctx, target, vault, pairs, overwrite, false, copiedBy, map[string]interface{}{"copied_from": source.Name})
		if err != nil {
			return nil, err
		}
		// Reading the values is a decryption of the source environment, so record it there
		return append([]audit.Event{{
			UserID:         copiedBy,
			Action:         audit.ActionEnvExported,
			TargetType:     "environment",
			TargetID:       &source.ID,
			TargetName:     source.Name,
			OrganizationID: &vault.OrganizationID,
			VaultID:        &vault.ID,
			EnvironmentID:  &source.ID,
			Metadata:       map[string]interface{}{"via": "copy", "keys": copied, "copied_to": target.Name},
		}}, events...), nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// readPairs decrypts the wanted keys of an environment, all of them when wanted is empty.
func (s *secretService) readPairs(ctx context.Context, vault *vaults.Vault, envID uuid.UUID, wanted map[string]bool) ([]KeyValue, error) {
	secrets, err := s.secretRepo.ListByEnvironmentID(ctx, envID)
	if err != nil {
		return nil, fmt.Errorf("failed to list secrets: %w", err)
	}
	var pairs []KeyValue
	for _, secret := range secrets {
		if len(wanted) > 0 && !wanted[secret.KeyName] {
			continue
		}
		if len(pairs) == MaxBatchKeys {
			return nil, ErrTooManyKeys
		}
		plaintext, err := s.decrypt(vault, secret)
		if err != nil {
			return nil, err
		}
		pairs = append(pairs, KeyValue{Key: secret.KeyName, Value: string(plaintext)})
	}
	if len(pairs) == 0 {
		return nil, ErrNoMatchingKeys
	}
	return pairs, nil
}

// importPairs writes the pairs in the transaction s is bound to and returns the events for it,
// one per written key and then the summary. With dryRun it only reports what it would do.
func (s *secretService) importPairs(ctx context.Context, env *environments.Environment, vault *vaults.Vault, pairs []KeyValue, overwrite, dryRun bool, importedBy uuid.UUID, extra map[string]interface{}) (*ImportResult, []audit.Event, error) {
	existing, err := s.secretRepo.ListByEnvironmentID(ctx, env.ID)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list secrets: %w", err)
	}
	byKey := make(map[string]*Secret, len(existing))
	for _, secret := range existing {
		byKey[secret.KeyName] = secret
	}

	var events []audit.Event
	result := &ImportResult{Created: []string{}, Updated: []string{}, Unchanged: []string{}, Skipped: []string{}}
	for _, pair := range pairs {
		current, exists := byKey[pair.Key]
		switch {
		case !exists:
			result.Created = append(result.Created, pair.Key)
			if !dryRun {
				now := time.Now()
				event, err := s.create(ctx, vault, &Secret{ID: uuid.New(), EnvironmentID: env.ID, KeyName: pair.Key, CreatedBy: importedBy, CreatedAt: now, UpdatedAt: now}, pair.Value)
				if err != nil {
					return nil, nil, fmt.Errorf("import %s: %w", pair.Key, err)
				}
				events = append(events, event)
			}
		case !overwrite:
			result.Skipped = append(result.Skipped, pair.Key)
		default:
			// Compare inside the API so an identical value does not add a version
			plaintext, err := s.decrypt(vault, current)
			if err == nil && string(plaintext) == pair.Value {
				result.Unchanged = append(result.Unchanged, pair.Key)
				continue
			}
			result.Updated = append(result.Updated, pair.Key)
			if !dryRun {
				value := pair.Value
				event, err := s.update(ctx, vault, current, &value, importedBy)
				if err != nil {
					return nil, nil, fmt.Errorf("import %s: %w", pair.Key, err)
				}
				events = append(events, event)
			}
		}
	}

	if !dryRun {
		metadata := map[string]interface{}{
			"created": result.Created, "updated": result.Updated,
			"unchanged": len(result.Unchanged), "skipped": len(result.Skipped),
		}
		for k, v := range extra {
			metadata[k] = v
		}
		events = append(events, audit.Event{
			UserID:         importedBy,
			Action:         audit.ActionEnvImported,
			TargetType:     "environment",
			TargetID:       &env.ID,
			TargetName:     env.Name,
			OrganizationID: &vault.OrganizationID,
			VaultID:        &vault.ID,
			EnvironmentID:  &env.ID,
			Metadata:       metadata,
		})
	}
	return result, events, nil
}

func (s *secretService) ListVersions(ctx context.Context, secretID uuid.UUID) ([]Version, error) {
	if _, err := s.secretRepo.GetByID(ctx, secretID); err != nil {
		return nil, fmt.Errorf("failed to get secret: %w", err)
	}
	return s.secretRepo.ListVersions(ctx, secretID)
}

func (s *secretService) RevealVersion(ctx context.Context, secretID uuid.UUID, version int, requestedBy uuid.UUID) (string, error) {
	var plaintext []byte
	err := s.changeSecret(ctx, secretID, vaults.LockKeyShare, func(ctx context.Context, t *secretService, secret *Secret, vault *vaults.Vault) (audit.Event, error) {
		v, err := t.secretRepo.GetVersion(ctx, secretID, version)
		if err != nil {
			return audit.Event{}, err
		}
		plaintext, err = t.decrypt(vault, &Secret{KeyName: secret.KeyName, EncryptedValue: v.EncryptedValue, Nonce: v.Nonce})
		if err != nil {
			return audit.Event{}, err
		}
		return secretEvent(requestedBy, audit.ActionSecretRevealed, secret, vault, map[string]interface{}{"version": version}), nil
	})
	if err != nil {
		return "", err
	}
	return string(plaintext), nil
}

func (s *secretService) RestoreVersion(ctx context.Context, secretID uuid.UUID, version int, restoredBy uuid.UUID) (*Secret, error) {
	var restored *Secret
	err := s.changeSecret(ctx, secretID, vaults.LockShare, func(ctx context.Context, t *secretService, secret *Secret, vault *vaults.Vault) (audit.Event, error) {
		if version == secret.Version {
			return audit.Event{}, ErrVersionIsCurrent
		}
		v, err := t.secretRepo.GetVersion(ctx, secretID, version)
		if err != nil {
			return audit.Event{}, err
		}
		// Versions are kept under the vault's current data key, so the ciphertext is reused as is
		now := time.Now()
		secret.EncryptedValue, secret.Nonce = v.EncryptedValue, v.Nonce
		secret.LastRotatedAt = &now
		secret.UpdatedAt = now
		secret.UpdatedBy = &restoredBy
		if err := t.secretRepo.Update(ctx, secret, vault.EncryptedDEK, true, &version); err != nil {
			return audit.Event{}, err
		}
		restored = secret
		return secretEvent(restoredBy, audit.ActionSecretRestored, secret, vault,
			map[string]interface{}{"restored_version": version, "version": secret.Version}), nil
	})
	if err != nil {
		return nil, err
	}
	return restored, nil
}

// A read or write that races with a data key rotation is tried again. The wait between attempts
// doubles and is randomised, because a request that retries at once keeps meeting the next
// rotation in a run of them. All attempts together wait at most about 1.3 seconds.
const (
	maxKeyAttempts  = 9
	firstKeyBackoff = 5 * time.Millisecond
)

// retryOnKeyChange runs fn again when it fails because the vault's data key changed. It gives up
// with an error wrapping ErrKeyChanged after maxKeyAttempts, or with the context's error once that is done.
func retryOnKeyChange(ctx context.Context, fn func() error) error {
	backoff := firstKeyBackoff
	for attempt := 1; ; attempt++ {
		err := fn()
		if !errors.Is(err, ErrKeyChanged) {
			return err
		}
		if attempt == maxKeyAttempts {
			return fmt.Errorf("gave up after %d attempts: %w", attempt, err)
		}
		timer := time.NewTimer(backoff/2 + rand.N(backoff/2))
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		backoff *= 2
	}
}

// encrypt encrypts a value under the vault's data key.
func (s *secretService) encrypt(vault *vaults.Vault, plaintext string) (ciphertext, nonce []byte, err error) {
	dek, err := s.keyring.UnwrapDEK(vault.EncryptedDEK, vault.KEKVersion)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to decrypt vault DEK: %w", err)
	}
	ciphertext, nonce, err = crypto.EncryptValue([]byte(plaintext), dek)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to encrypt value: %w", err)
	}
	return ciphertext, nonce, nil
}

// decrypt decrypts a secret's value. The vault and the secret are read in separate queries, so a
// data key rotation committing in between makes decryption fail; that is reported as
// ErrKeyChanged so the caller reads both again.
func (s *secretService) decrypt(vault *vaults.Vault, secret *Secret) ([]byte, error) {
	dek, err := s.keyring.UnwrapDEK(vault.EncryptedDEK, vault.KEKVersion)
	if err != nil {
		return nil, fmt.Errorf("failed to decrypt vault DEK: %w", err)
	}
	plaintext, err := crypto.DecryptValue(secret.EncryptedValue, secret.Nonce, dek)
	if err != nil {
		return nil, fmt.Errorf("%w %s: %w (%w)", ErrUndecryptable, secret.KeyName, err, ErrKeyChanged)
	}
	return plaintext, nil
}
