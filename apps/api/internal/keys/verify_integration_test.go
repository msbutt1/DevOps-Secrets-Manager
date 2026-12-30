package keys_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/apitest"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/crypto"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/keys"
)

func TestVerifyData(t *testing.T) {
	ctx := context.Background()
	api := apitest.New(t)
	user := api.CreateUser("Restore Checker")
	keyring := crypto.SingleKeyring(apitest.TestKEK)

	empty, err := keys.VerifyData(ctx, api.Pool, keyring)
	if err != nil || !empty.OK() || empty.Vaults != 0 || empty.Values != 0 {
		t.Fatalf("empty database: %+v %v", empty, err)
	}

	vaultID, secretID := createSecret(t, api, user.Token, "payments", "first-plaintext")
	api.MustDo(http.StatusOK, "PUT", "/secrets/"+secretID, user.Token, map[string]any{"value": "second-plaintext"})
	deletedVault, _ := createSecret(t, api, user.Token, "retired", "deleted-plaintext")
	api.MustDo(http.StatusNoContent, "DELETE", "/vaults/"+deletedVault, user.Token, nil)

	// Two vaults; two current values and three recorded versions, deleted ones included
	good, err := keys.VerifyData(ctx, api.Pool, keyring)
	if err != nil || !good.OK() || good.Vaults != 2 || good.Values != 5 {
		t.Fatalf("right key: %+v %v", good, err)
	}

	otherKey, _ := crypto.GenerateDEK()
	wrong, err := keys.VerifyData(ctx, api.Pool, crypto.SingleKeyring(otherKey))
	if err != nil || wrong.OK() || wrong.VaultsFailed != 2 || wrong.ValuesFailed != 5 {
		t.Fatalf("wrong key: %+v %v", wrong, err)
	}
	missing, err := crypto.NewKeyring(2, otherKey, nil)
	if err != nil {
		t.Fatal(err)
	}
	unknown, err := keys.VerifyData(ctx, api.Pool, missing)
	if err != nil || unknown.VaultsFailed != 2 {
		t.Fatalf("missing key version: %+v %v", unknown, err)
	}

	// One damaged earlier version is found even though the current value is fine
	if _, err := api.Pool.Exec(ctx, `
		UPDATE secret_versions SET encrypted_value = set_byte(encrypted_value, 0, get_byte(encrypted_value, 0) # 1)
		WHERE secret_id = $1 AND version = 1`, secretID); err != nil {
		t.Fatal(err)
	}
	damaged, err := keys.VerifyData(ctx, api.Pool, keyring)
	if err != nil || damaged.OK() || damaged.VaultsFailed != 0 || damaged.ValuesFailed != 1 {
		t.Fatalf("damaged version: %+v %v", damaged, err)
	}
	report := strings.Join(damaged.Failures, "\n")
	if !strings.Contains(report, vaultID) || !strings.Contains(report, secretID) || strings.Contains(report, "plaintext") {
		t.Fatalf("failure report should name the vault and secret only: %q", report)
	}
}
