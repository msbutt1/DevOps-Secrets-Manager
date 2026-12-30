// Command keys maintains the master keys that wrap vault data keys.
//
//	keys status      show which master key version each vault's data key uses
//	keys rotate-kek  re-wrap every data key with the current master key (MASTER_KEK)
//	keys verify-audit [--expect-head SEQ:HASH]
//	                 check the audit log's hash chain; exits 1 if it is broken
//
// To rotate the master key: move the old key to MASTER_KEK_PREVIOUS as "1:<old hex key>",
// set MASTER_KEK to a new key and MASTER_KEK_VERSION to 2, restart the API, run
// "keys rotate-kek", then remove the old key from MASTER_KEK_PREVIOUS and restart again.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/audit"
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
	const usage = "usage: keys status | rotate-kek | verify-audit [--expect-head SEQ:HASH]"
	var expect *audit.Head
	switch {
	case len(args) == 1 && (args[0] == "status" || args[0] == "rotate-kek" || args[0] == "verify-audit"):
	case len(args) == 3 && args[0] == "verify-audit" && args[1] == "--expect-head":
		head, err := audit.ParseHead(args[2])
		if err != nil {
			return err
		}
		expect = &head
	default:
		return errors.New(usage)
	}

	if err := config.Load(); err != nil {
		return err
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

	if args[0] == "verify-audit" {
		return verifyAudit(ctx, pool, keyring, expect)
	}

	if args[0] == "rotate-kek" {
		result, err := keys.RotateKEK(ctx, pool, keyring)
		fmt.Printf("Re-wrapped %d vault data key(s) with master key version %d\n", result.Rewrapped, result.Current)
		if err != nil {
			return err
		}
		if result.AuditKey {
			fmt.Println("Re-wrapped the audit chain key")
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

	auditVersion, chained, err := audit.KeyVersion(ctx, pool)
	if err != nil {
		return err
	}
	if chained {
		note := ""
		switch {
		case !keyring.Has(auditVersion):
			note = "  NOT CONFIGURED: the audit log cannot be written or verified"
		case auditVersion != keyring.CurrentVersion():
			note = "  run: keys rotate-kek"
		}
		fmt.Printf("Audit chain key: version %d%s\n", auditVersion, note)
	}

	var retirable []int
	for _, v := range keyring.Versions() {
		if v != keyring.CurrentVersion() && counts[v] == 0 && (!chained || v != auditVersion) {
			retirable = append(retirable, v)
		}
	}
	if len(retirable) > 0 {
		fmt.Printf("Nothing uses version(s) %v any more; they can be removed from MASTER_KEK_PREVIOUS\n", retirable)
	}
	return keys.CheckKeyring(ctx, pool, keyring)
}

func verifyAudit(ctx context.Context, pool *pgxpool.Pool, keyring *crypto.Keyring, expect *audit.Head) error {
	report, err := audit.Verify(ctx, pool, keyring, expect)
	if err != nil {
		return err
	}
	if !report.Started.IsZero() {
		fmt.Printf("Chain started %s, sealing %d earlier entries\n", report.Started.Format(time.RFC3339), report.Sealed)
	}
	if len(report.Breaks) > 0 {
		for _, b := range report.Breaks {
			fmt.Printf("BROKEN at seq %d: %s: %s\n", b.Seq, b.Kind, b.Detail)
		}
		return errors.New("the audit log does not verify")
	}
	fmt.Printf("OK: %d chained entries verified\n", report.Entries)
	fmt.Printf("Head: %s\n", report.Head)
	fmt.Println("Note the head somewhere outside this database, and check it later with: keys verify-audit --expect-head <head>")
	return nil
}
