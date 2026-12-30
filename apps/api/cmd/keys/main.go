// Command keys maintains the master keys that wrap vault data keys.
//
//	keys status      show which master key version each vault's data key uses
//	keys rotate-kek  re-wrap every data key with the current master key (MASTER_KEK)
//	keys verify-data check that the configured keys decrypt every stored value
//	keys verify-audit [--expect-head SEQ:HASH]
//	                 check the audit log's hash chain; exits 1 if it is broken
//	keys accept-audit-gap [--yes N]
//	                 list the entries an overlapping deploy wrote without a number, and with
//	                 --yes N (the number listed) take them into the chain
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
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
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
	const usage = "usage: keys status | rotate-kek | verify-data | verify-audit [--expect-head SEQ:HASH] | accept-audit-gap [--yes N] | disable-mfa <email>"
	var expect *audit.Head
	var confirm int
	switch {
	case len(args) == 1 && (args[0] == "status" || args[0] == "rotate-kek" || args[0] == "verify-data" ||
		args[0] == "verify-audit" || args[0] == "accept-audit-gap"):
	case len(args) == 3 && args[0] == "verify-audit" && args[1] == "--expect-head":
		head, err := audit.ParseHead(args[2])
		if err != nil {
			return err
		}
		expect = &head
	case len(args) == 3 && args[0] == "accept-audit-gap" && args[1] == "--yes":
		n, err := strconv.Atoi(args[2])
		if err != nil || n < 1 {
			return errors.New(usage)
		}
		confirm = n
	case len(args) == 2 && args[0] == "disable-mfa":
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

	if args[0] == "disable-mfa" {
		return disableMFA(ctx, pool, keyring, args[1])
	}
	if args[0] == "verify-data" {
		return verifyData(ctx, pool, keyring)
	}
	if args[0] == "verify-audit" {
		return verifyAudit(ctx, pool, keyring, expect)
	}
	if args[0] == "accept-audit-gap" {
		return acceptAuditGap(ctx, pool, keyring, confirm)
	}

	if args[0] == "rotate-kek" {
		result, err := keys.RotateKEK(ctx, pool, keyring)
		fmt.Printf("Re-wrapped %d vault data key(s) with master key version %d\n", result.Rewrapped, result.Current)
		fmt.Printf("Re-encrypted %d two-factor secret(s)\n", result.MFASecrets)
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
		if v != keyring.CurrentVersion() && counts[v] == 0 && mfaCounts[v] == 0 && (!chained || v != auditVersion) {
			retirable = append(retirable, v)
		}
	}
	if len(retirable) > 0 {
		fmt.Printf("Nothing uses version(s) %v any more; they can be removed from MASTER_KEK_PREVIOUS\n", retirable)
	}
	return keys.CheckKeyring(ctx, pool, keyring)
}

// verifyData prints counts only; no value or key leaves the process.
func verifyData(ctx context.Context, pool *pgxpool.Pool, keyring *crypto.Keyring) error {
	result, err := keys.VerifyData(ctx, pool, keyring)
	if err != nil {
		return err
	}
	fmt.Printf("Vault data keys: %d of %d unwrapped\n", result.Vaults-result.VaultsFailed, result.Vaults)
	fmt.Printf("Secret values, current and earlier: %d of %d decrypted\n", result.Values-result.ValuesFailed, result.Values)
	fmt.Printf("Two-factor secrets: %d of %d decrypted\n", result.MFASecrets-result.MFASecretsFailed, result.MFASecrets)
	for _, failure := range result.Failures {
		fmt.Printf("  %s\n", failure)
	}
	if !result.OK() {
		return fmt.Errorf("%d vault key(s), %d value(s) and %d two-factor secret(s) cannot be decrypted with the configured master key",
			result.VaultsFailed, result.ValuesFailed, result.MFASecretsFailed)
	}
	return nil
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
	gaps, err := audit.AcceptedGaps(ctx, pool)
	if err != nil {
		return err
	}
	for _, g := range gaps {
		fmt.Printf("Accepted gap at seq %d on %s: the %d entries after it were vouched for by an operator\n",
			g.Seq, g.Timestamp.UTC().Format(time.RFC3339), g.Count)
	}
	fmt.Printf("OK: %d chained entries verified\n", report.Entries)
	fmt.Printf("Head: %s\n", report.Head)
	fmt.Println("Note the head somewhere outside this database, and check it later with: keys verify-audit --expect-head <head>")
	return nil
}

func acceptAuditGap(ctx context.Context, pool *pgxpool.Pool, keyring *crypto.Keyring, confirm int) error {
	entries, err := audit.AcceptGap(ctx, pool, keyring, confirm)
	for _, e := range entries {
		fmt.Printf("  %s  %s  %s  %s\n", e.ID, e.Timestamp.UTC().Format(time.RFC3339Nano), e.Action, e.ResourceType)
	}
	switch {
	case err != nil:
		return err
	case len(entries) == 0:
		fmt.Println("Nothing to accept: no entries without a number have appeared since the chain began")
	case confirm == 0:
		fmt.Printf("\n%d entries have no number. An old API instance writing during a deploy causes this, but so does\n", len(entries))
		fmt.Println("anyone inserting rows into the database: nothing proves who wrote them. Accepting them vouches for")
		fmt.Println("them, adds them to the chain and leaves a permanent audit.gap_accepted entry. Nothing has changed.")
		fmt.Printf("If they are what you expect, run: keys accept-audit-gap --yes %d\n", len(entries))
	default:
		fmt.Printf("Accepted %d entries. Run: keys verify-audit\n", len(entries))
	}
	return nil
}

func disableMFA(ctx context.Context, pool *pgxpool.Pool, keyring *crypto.Keyring, email string) error {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	auditService := audit.NewAuditService(audit.NewPostgresRepository(pool, keyring), logger)
	err := auth.DisableMFAByOperator(ctx, pool, auditService, email)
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
