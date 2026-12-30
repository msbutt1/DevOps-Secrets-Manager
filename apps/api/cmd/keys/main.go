// Command keys maintains the master keys that wrap vault data keys.
//
//	keys status      show which master key version each vault's data key uses
//	keys rotate-kek  re-wrap every data key with the current master key (MASTER_KEK)
//	keys disable-mfa <email>
//	                 turn two-factor login off for someone who lost their authenticator and
//	                 recovery codes; it also signs them out and ends any login lock
//
// To rotate the master key: move the old key to MASTER_KEK_PREVIOUS as "1:<old hex key>",
// set MASTER_KEK to a new key and MASTER_KEK_VERSION to 2, restart the API, run
// "keys rotate-kek", then remove the old key from MASTER_KEK_PREVIOUS and restart again.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"slices"
	"sort"

	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/audit"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/auth"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/config"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/crypto"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/keys"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/storage"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "keys: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	disable := len(args) == 2 && args[0] == "disable-mfa"
	if !disable && (len(args) != 1 || (args[0] != "status" && args[0] != "rotate-kek")) {
		return fmt.Errorf("usage: keys status | rotate-kek | disable-mfa <email>")
	}

	if err := config.Load(); err != nil {
		return err
	}
	if disable {
		return disableMFA(args[1])
	}
	keyring, err := crypto.LoadKeyringFromEnv()
	if err != nil {
		return err
	}

	ctx := context.Background()
	pool, err := storage.NewPostgresPool(ctx, config.Database())
	if err != nil {
		return err
	}
	defer pool.Close()

	if args[0] == "rotate-kek" {
		result, err := keys.RotateKEK(ctx, pool, keyring)
		fmt.Printf("Re-wrapped %d vault data key(s) with master key version %d\n", result.Rewrapped, result.Current)
		fmt.Printf("Re-encrypted %d two-factor secret(s)\n", result.MFASecrets)
		if err != nil {
			return err
		}
	}

	counts, err := keys.VersionCounts(ctx, pool)
	if err != nil {
		return err
	}
	versions := make([]int, 0, len(counts))
	for v := range counts {
		versions = append(versions, v)
	}
	sort.Ints(versions)

	fmt.Printf("Current master key version: %d (configured: %v)\n", keyring.CurrentVersion(), keyring.Versions())
	if len(versions) == 0 {
		fmt.Println("No vaults yet")
	}
	for _, v := range versions {
		note := ""
		switch {
		case !keyring.Has(v):
			note = "  NOT CONFIGURED: these vaults cannot be decrypted"
		case v != keyring.CurrentVersion():
			note = "  run: keys rotate-kek"
		}
		fmt.Printf("  version %d: %d vault(s)%s\n", v, counts[v], note)
	}
	mfaCounts, err := keys.MFAVersionCounts(ctx, pool)
	if err != nil {
		return err
	}
	for _, v := range slices.Sorted(maps.Keys(mfaCounts)) {
		note := ""
		switch {
		case !keyring.Has(v):
			note = "  NOT CONFIGURED: these people cannot log in"
		case v != keyring.CurrentVersion():
			note = "  run: keys rotate-kek"
		}
		fmt.Printf("  version %d: %d two-factor secret(s)%s\n", v, mfaCounts[v], note)
	}

	var retirable []int
	for _, v := range keyring.Versions() {
		if v != keyring.CurrentVersion() && counts[v] == 0 && mfaCounts[v] == 0 {
			retirable = append(retirable, v)
		}
	}
	if len(retirable) > 0 {
		fmt.Printf("Nothing uses version(s) %v any more; they can be removed from MASTER_KEK_PREVIOUS\n", retirable)
	}
	return keys.CheckKeyring(ctx, pool, keyring)
}

func disableMFA(email string) error {
	ctx := context.Background()
	pool, err := storage.NewPostgresPool(ctx, config.Database())
	if err != nil {
		return err
	}
	defer pool.Close()

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	auditService := audit.NewAuditService(audit.NewPostgresRepository(pool), logger)
	err = auth.DisableMFAByOperator(ctx, pool, auditService, email)
	switch {
	case errors.Is(err, auth.ErrUserNotFound):
		return fmt.Errorf("no account with the email %s", email)
	case errors.Is(err, auth.ErrMFANotEnabled):
		return fmt.Errorf("two-factor login is not set up for %s", email)
	case err != nil:
		return err
	}
	fmt.Printf("Two-factor login is off for %s. Their sessions were signed out.\n", email)
	return nil
}
