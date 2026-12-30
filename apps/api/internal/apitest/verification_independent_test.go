package apitest_test

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/apitest"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/app"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/crypto"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/errorreport"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/logging"
)

func TestIndependentVerifyData(t *testing.T) {
	t.Parallel()
	s := apitest.New(t)
	keys := independentKeys{bin: independentBuildKeys(t), server: s, key: apitest.TestKEK, version: 1}
	u := s.CreateUser("Backup Owner")
	pendingUser := s.CreateUser("Backup Colleague")
	mfa := independentEnable(t, s, u, independentSetup(t, s, u))
	pending := independentSetup(t, s, pendingUser)
	canaries := []string{mfa.Secret, pending.Secret}

	type target struct {
		label, table, column, where string
		args                        []any
	}
	var targets []target
	for i, state := range []string{"live", "deleted"} {
		vault := independentCreateNamed(t, s, "/vaults", u.Token, state+"-backup")
		env := independentCreateNamed(t, s, "/vaults/"+vault+"/envs", u.Token, "backup-env")
		var secret struct{ ID string }
		historical := fmt.Sprintf("plaintext-verify-data-history-%d-Canary", i)
		current := fmt.Sprintf("plaintext-verify-data-current-%d-Canary", i)
		canaries = append(canaries, historical, current)
		s.MustDo(201, "POST", "/envs/"+env+"/secrets", u.Token, map[string]string{
			"key_name": "VERIFY_DATA", "value": historical,
		}).Decode(t, &secret)
		s.MustDo(200, "PUT", "/secrets/"+secret.ID, u.Token, map[string]string{"value": current})
		if state == "deleted" {
			s.MustDo(204, "DELETE", "/secrets/"+secret.ID, u.Token, nil)
			s.MustDo(204, "DELETE", "/vaults/"+vault, u.Token, nil)
		}
		targets = append(targets, target{state + " vault key", "vaults", "encrypted_dek", "id = $1", []any{vault}})
		for _, column := range []string{"encrypted_value", "nonce"} {
			targets = append(targets, target{state + " current " + column, "secrets", column, "id = $1", []any{secret.ID}})
			for version := 1; version <= 2; version++ {
				targets = append(targets, target{
					fmt.Sprintf("%s history version %d %s", state, version, column),
					"secret_versions", column, "secret_id = $1 AND version = $2", []any{secret.ID, version},
				})
			}
		}
	}
	targets = append(targets,
		target{"enabled two-factor secret", "user_mfa", "encrypted_secret", "user_id = $1", []any{u.ID}},
		target{"pending two-factor secret", "user_mfa", "encrypted_secret", "user_id = $1", []any{pendingUser.ID}},
	)

	verify := func(t *testing.T, want int) string {
		t.Helper()
		out, code := keys.run(t, "verify-data")
		for i, canary := range canaries {
			if strings.Contains(out, canary) {
				t.Errorf("verify-data printed plaintext canary %d", i)
			}
		}
		if code != want {
			t.Errorf("verify-data exited %d, want %d", code, want)
		}
		return out
	}
	summary := regexp.MustCompile(`(?m)^(Vault data keys|Secret values, current and earlier|Two-factor secrets): ([0-9]+ of [0-9]+) `)
	checkCounts := func(t *testing.T, output string, expected map[string]string) {
		t.Helper()
		found := make(map[string]string)
		for _, match := range summary.FindAllStringSubmatch(output, -1) {
			found[match[1]] = match[2]
		}
		for category, want := range expected {
			if found[category] != want {
				t.Errorf("%s: verify-data counted %q, want %q", category, found[category], want)
			}
		}
	}
	const vaultKeys = "Vault data keys"
	const values = "Secret values, current and earlier"
	const mfaSecrets = "Two-factor secrets"
	healthy := map[string]string{vaultKeys: "2 of 2", values: "6 of 6", mfaSecrets: "2 of 2"}
	baseline := verify(t, 0)
	checkCounts(t, baseline, healthy)
	if t.Failed() {
		t.FailNow()
	}
	corrupt := func(t *testing.T, target target) func() {
		t.Helper()
		read := func() []byte {
			t.Helper()
			var value []byte
			query := fmt.Sprintf("SELECT %s FROM %s WHERE %s", target.column, target.table, target.where)
			if err := s.Pool.QueryRow(t.Context(), query, target.args...).Scan(&value); err != nil {
				t.Fatal(err)
			}
			return value
		}
		original := read()
		if len(original) == 0 {
			t.Fatal("fixture has empty ciphertext or nonce")
		}
		write := func(value []byte) {
			t.Helper()
			query := fmt.Sprintf("UPDATE %s SET %s = $%d WHERE %s", target.table, target.column, len(target.args)+1, target.where)
			args := append(append([]any(nil), target.args...), value)
			if n := independentSQL(t, s, query, args...).RowsAffected(); n != 1 {
				t.Fatalf("corruption affected %d rows, want one", n)
			}
		}
		damaged := append([]byte(nil), original...)
		damaged[len(damaged)-1] ^= 1
		write(damaged)
		return func() {
			t.Helper()
			defer write(original)
			if !bytes.Equal(read(), damaged) {
				t.Errorf("verify-data changed damaged %s", target.label)
			}
		}
	}
	for _, target := range targets {
		t.Run(target.label, func(t *testing.T) {
			restore := corrupt(t, target)
			defer restore()
			out := verify(t, 1)
			switch target.table {
			case "vaults":
				checkCounts(t, out, map[string]string{vaultKeys: "1 of 2", mfaSecrets: "2 of 2"})
			case "user_mfa":
				checkCounts(t, out, map[string]string{vaultKeys: "2 of 2", values: "6 of 6", mfaSecrets: "1 of 2"})
			default:
				checkCounts(t, out, map[string]string{vaultKeys: "2 of 2", values: "5 of 6", mfaSecrets: "2 of 2"})
			}
		})
	}
	t.Run("reports all damaged values and MFA secrets in one scan", func(t *testing.T) {
		for _, target := range targets {
			if target.column == "encrypted_value" || target.table == "user_mfa" {
				restore := corrupt(t, target)
				defer restore()
			}
		}
		checkCounts(t, verify(t, 1), map[string]string{vaultKeys: "2 of 2", values: "0 of 6", mfaSecrets: "0 of 2"})
	})
	t.Run("reports both damaged vault keys in one scan", func(t *testing.T) {
		for _, target := range targets {
			if target.table == "vaults" {
				restore := corrupt(t, target)
				defer restore()
			}
		}
		checkCounts(t, verify(t, 1), map[string]string{vaultKeys: "0 of 2", mfaSecrets: "2 of 2"})
	})
	checkCounts(t, verify(t, 0), healthy)
}

func TestIndependentErrorReportsExcludeRequestData(t *testing.T) {
	t.Parallel()
	s := apitest.New(t)
	u := s.CreateUser("Report Owner")
	vaultID := independentCreateNamed(t, s, "/vaults", u.Token, "report-vault")

	var envelopes independentLog
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body io.Reader = r.Body
		if r.Header.Get("Content-Encoding") == "gzip" {
			compressed, err := gzip.NewReader(body)
			if err != nil {
				t.Errorf("read compressed report: %v", err)
				w.WriteHeader(400)
				return
			}
			defer compressed.Close()
			body = compressed
		}
		if _, err := io.Copy(&envelopes, body); err != nil {
			t.Errorf("read report: %v", err)
		}
		w.WriteHeader(200)
	}))
	defer sink.Close()

	reporter, err := errorreport.New(strings.Replace(sink.URL, "://", "://public@", 1)+"/1", "integration", "independent-test")
	if err != nil {
		t.Fatal(err)
	}
	defer reporter.Flush(3 * time.Second)
	var logs independentLog
	logger := slog.New(reporter.Handler(logging.New(&logs, slog.LevelDebug).Handler()))
	handler, err := app.New(s.Pool, app.Config{
		Keyring:           crypto.SingleKeyring(apitest.TestKEK),
		JWTSecret:         "integration-test-jwt-secret-5f8e2a9c4b7d1e3f",
		Email:             s.Email,
		Logger:            logger,
		DisableRateLimits: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Produce a real PostgreSQL error containing text that belongs in local
	// diagnostics only. The route's concrete vault ID is also a path canary.
	const errorCanary = "pg-error-canary-7fb853b"
	independentSQL(t, s, `
		CREATE FUNCTION independent_report_fixture() RETURNS trigger LANGUAGE plpgsql AS $test$
		BEGIN
			RAISE EXCEPTION 'pg-error-canary-7fb853b';
		END;
		$test$`)
	independentSQL(t, s, `CREATE TRIGGER independent_report_fixture BEFORE INSERT ON environments
		FOR EACH ROW EXECUTE FUNCTION independent_report_fixture()`)

	const queryCanary = "query-canary-951fea1"
	const headerCanary = "header-canary-61cefa8"
	const bodyCanary = "body-canary-0d2e741"
	const clientMessageCanary = "client-message-canary-ffe1410"
	const clientPageCanary = "client-page-canary-f12e918"
	const clientFrameCanary = "client-frame-canary-c4b42dc"
	post := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", path+"?private="+queryCanary, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+u.Token)
		req.Header.Set("X-Private-Header", headerCanary)
		req.AddCookie(&http.Cookie{Name: "private", Value: headerCanary + "-cookie"})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	if rec := post("/vaults/"+vaultID+"/envs", `{"name":"staging","description":"`+bodyCanary+`"}`); rec.Code != 500 {
		t.Fatalf("fixture did not generate an API error, got HTTP %d", rec.Code)
	}
	const good = `{"name":"TypeError","page":"/vaults/:id","frames":[{"file":"/assets/index-Ab12xyz9.js","line":17,"column":23}]}`
	if rec := post("/client-errors", good); rec.Code != 204 {
		t.Errorf("valid browser report got HTTP %d, want 204", rec.Code)
	}
	withMessage := strings.TrimSuffix(good, "}") + `,"message":"` + clientMessageCanary + `"}`
	if rec := post("/client-errors", withMessage); rec.Code != 400 {
		t.Errorf("browser report with extra error message got HTTP %d, want 400", rec.Code)
	}
	for _, body := range []string{
		strings.Replace(good, "/vaults/:id", "/vaults/"+clientPageCanary, 1),
		strings.Replace(good, "/assets/index-Ab12xyz9.js", "/home/"+clientFrameCanary+"/index.js", 1),
	} {
		if rec := post("/client-errors", body); rec.Code != 400 && rec.Code != 204 {
			t.Errorf("browser report containing raw path got unexpected HTTP %d", rec.Code)
		}
	}

	reporter.Flush(3 * time.Second)
	payload := envelopes.String()
	for _, safe := range []string{"P0001", "/vaults/{vault_id}/envs", "TypeError", "/assets/*-Ab12xyz9.js"} {
		if !strings.Contains(payload, safe) {
			t.Errorf("reports did not include expected safe field %q", safe)
		}
	}
	if !strings.Contains(logs.String(), "web app error") {
		t.Error("valid browser report did not produce its local log")
	}
	for label, canary := range map[string]string{
		"PostgreSQL error text": errorCanary, "concrete route": vaultID, "query": queryCanary,
		"header or cookie": headerCanary, "body": bodyCanary, "authorization": u.Token,
		"browser error message": clientMessageCanary, "browser page": clientPageCanary, "browser frame path": clientFrameCanary,
	} {
		if strings.Contains(payload, canary) {
			t.Errorf("external error report leaked %s", label)
		}
	}
}
