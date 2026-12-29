package secrets

import (
	"bytes"
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/crypto"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/environments"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/vaults"
)

type fakeEnvs struct {
	environments.Repository
	vaultID uuid.UUID
}

func (f fakeEnvs) GetByID(_ context.Context, id uuid.UUID) (*environments.Environment, error) {
	return &environments.Environment{ID: id, VaultID: f.vaultID}, nil
}

// rotatingVaults returns the old data key on the first read and the new one afterwards.
type rotatingVaults struct {
	vaults.Repository
	reads []*vaults.Vault
	calls int
}

func (r *rotatingVaults) GetByID(context.Context, uuid.UUID) (*vaults.Vault, error) {
	vault := r.reads[min(r.calls, len(r.reads)-1)]
	r.calls++
	return vault, nil
}

type fakeSecrets struct {
	Repository
	source  uuid.UUID
	secrets []*Secret
}

func (f fakeSecrets) ListByEnvironmentID(_ context.Context, id uuid.UUID) ([]*Secret, error) {
	if id == f.source {
		return f.secrets, nil
	}
	return nil, nil
}

// A rotation that commits between reading the vault and its secrets must not fail the copy.
func TestCopySecretsReadsTheVaultAgainAfterARotation(t *testing.T) {
	keyring := crypto.SingleKeyring(bytes.Repeat([]byte{7}, 32))
	vaultID, source, target := uuid.New(), uuid.New(), uuid.New()
	newVault := func() (*vaults.Vault, []byte) {
		dek, err := crypto.GenerateDEK()
		if err != nil {
			t.Fatal(err)
		}
		wrapped, version, err := keyring.WrapDEK(dek)
		if err != nil {
			t.Fatal(err)
		}
		return &vaults.Vault{ID: vaultID, EncryptedDEK: wrapped, KEKVersion: version}, dek
	}
	before, _ := newVault()
	after, dek := newVault()
	ciphertext, nonce, err := crypto.EncryptValue([]byte("value"), dek)
	if err != nil {
		t.Fatal(err)
	}

	service := &secretService{
		secretRepo: fakeSecrets{source: source, secrets: []*Secret{{KeyName: "KEY", EncryptedValue: ciphertext, Nonce: nonce}}},
		envRepo:    fakeEnvs{vaultID: vaultID},
		vaultRepo:  &rotatingVaults{reads: []*vaults.Vault{before, after}},
		keyring:    keyring,
	}
	result, err := service.CopySecrets(context.Background(), source, target, nil, false, true, uuid.New())
	if err != nil {
		t.Fatalf("copy failed: %v", err)
	}
	if !slices.Equal(result.Created, []string{"KEY"}) {
		t.Fatalf("created %v, want [KEY]", result.Created)
	}
}
