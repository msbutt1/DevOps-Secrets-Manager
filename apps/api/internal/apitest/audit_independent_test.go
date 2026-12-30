package apitest_test

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	mathrand "math/rand/v2"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/apitest"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/crypto"
)

func independentBuildKeys(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "keys.exe")
	cmd := exec.CommandContext(t.Context(), "go", "build", "-o", bin, "./apps/api/cmd/keys")
	cmd.Dir = filepath.Dir(filepath.Dir(apitest.SpecPath()))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build keys: %v\n%s", err, out)
	}
	return bin
}

type independentKeys struct {
	bin      string
	server   *apitest.Server
	key      []byte
	version  int
	previous string
}

func (k independentKeys) run(t *testing.T, args ...string) (string, int) {
	t.Helper()
	db, err := url.Parse(os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal("invalid test database URL")
	}
	db.Path = "/" + k.server.Pool.Config().ConnConfig.Database
	db.RawPath = ""
	cmd := exec.CommandContext(t.Context(), k.bin, args...)
	cmd.Dir = filepath.Dir(k.bin)
	cmd.Env = append(os.Environ(),
		"DATABASE_URL="+db.String(),
		"MASTER_KEK="+hex.EncodeToString(k.key),
		fmt.Sprintf("MASTER_KEK_VERSION=%d", k.version),
		"MASTER_KEK_PREVIOUS="+k.previous,
		"APP_ENV=development",
		"APP_JWT_SECRET=temporary-key-command-integration-signing!",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if exited, ok := err.(*exec.ExitError); ok {
			return string(out), exited.ExitCode()
		}
		t.Fatalf("run keys %v: %v", args, err)
	}
	return string(out), 0
}

func (k independentKeys) mustRun(t *testing.T, args ...string) string {
	t.Helper()
	out, code := k.run(t, args...)
	if code != 0 {
		t.Fatalf("keys %v exited %d:\n%s", args, code, out)
	}
	return out
}

func (k independentKeys) head(t *testing.T, args ...string) string {
	t.Helper()
	out := k.mustRun(t, append([]string{"verify-audit"}, args...)...)
	for _, line := range strings.Split(out, "\n") {
		if head, ok := strings.CutPrefix(line, "Head:"); ok && strings.TrimSpace(head) != "" {
			return strings.TrimSpace(head)
		}
	}
	t.Fatalf("verify-audit did not report its head:\n%s", out)
	return ""
}

func independentSQL(t *testing.T, s *apitest.Server, sql string, args ...any) pgconn.CommandTag {
	t.Helper()
	tag, err := s.Pool.Exec(t.Context(), sql, args...)
	if err != nil {
		t.Fatalf("fixture SQL: %v\n%s", err, sql)
	}
	return tag
}

func independentCreateNamed(t *testing.T, s *apitest.Server, path, token, name string) string {
	t.Helper()
	var item struct{ ID string }
	s.MustDo(201, "POST", path, token, map[string]string{"name": name}).Decode(t, &item)
	if item.ID == "" {
		t.Fatalf("%s did not return an ID", path)
	}
	return item.ID
}

func TestIndependentAuditIntegrity(t *testing.T) {
	t.Parallel()
	s := apitest.New(t)
	keys := independentKeys{bin: independentBuildKeys(t), server: s, key: apitest.TestKEK, version: 1}
	u := s.CreateUser("Audit Writer")
	other := s.CreateUser("Audit Colleague")
	vault := independentCreateNamed(t, s, "/vaults", u.Token, "audit-fixture")
	env := independentCreateNamed(t, s, "/vaults/"+vault+"/envs", u.Token, "audit-env")
	serviceToken := independentCreateNamed(t, s, "/envs/"+env+"/tokens", u.Token, "audit-reader")

	t.Run("parallel writers survive key rotation", func(t *testing.T) {
		before := keys.head(t)
		const writers = 8
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range writers {
			wg.Go(func() {
				<-start
				s.MustDo(201, "POST", "/vaults", u.Token, map[string]string{"name": fmt.Sprintf("parallel-writer-%02d", i)})
			})
		}
		close(start)
		wg.Wait()
		var written int
		err := s.Pool.QueryRow(t.Context(), `
			SELECT count(DISTINCT resource_id) FROM audit_logs
			WHERE action = 'vault.created' AND target_name LIKE 'parallel-writer-%' AND seq IS NOT NULL`).Scan(&written)
		if err != nil || written != writers {
			t.Fatalf("audited %d out of %d parallel writes: %v", written, writers, err)
		}
		pinned := keys.head(t, "--expect-head", before)
		newKey := make([]byte, 32)
		if _, err := rand.Read(newKey); err != nil {
			t.Fatal(err)
		}
		both, err := crypto.NewKeyring(2, newKey, map[int][]byte{1: apitest.TestKEK})
		if err != nil {
			t.Fatal(err)
		}
		s = s.Restart(apitest.Options{Keyring: both})
		keys.server, keys.key, keys.version = s, newKey, 2
		keys.previous = "1:" + hex.EncodeToString(apitest.TestKEK)
		keys.mustRun(t, "rotate-kek")
		keys.previous = ""
		if got := keys.head(t, "--expect-head", pinned); got != pinned {
			t.Errorf("rotation changed existing audit head: got %q, want %q", got, pinned)
		}
		newOnly, err := crypto.NewKeyring(2, newKey, nil)
		if err != nil {
			t.Fatal(err)
		}
		s = s.Restart(apitest.Options{Keyring: newOnly})
		keys.server = s
		independentCreateNamed(t, s, "/vaults", u.Token, "after-rotation")
		if got := keys.head(t, "--expect-head", pinned); got == pinned {
			t.Error("new audit entry did not extend the chain after rotation")
		}
	})

	t.Run("every stored column and structural edit", func(t *testing.T) {
		cleanHead := keys.head(t)
		independentSQL(t, s, "CREATE TABLE independent_audit_fixture AS TABLE audit_logs")
		seqs, err := s.Pool.Query(t.Context(), "SELECT seq FROM audit_logs ORDER BY seq")
		if err != nil {
			t.Fatal(err)
		}
		var positions []int64
		for seqs.Next() {
			var seq int64
			if err := seqs.Scan(&seq); err != nil {
				seqs.Close()
				t.Fatal(err)
			}
			positions = append(positions, seq)
		}
		if err := seqs.Err(); err != nil || len(positions) < 4 {
			t.Fatalf("need at least four chained audit entries, got %d: %v", len(positions), err)
		}

		// Fixed seed for reproducibility. Every column gets edits at multiple
		// randomly chosen positions, including nullable fields and chain fields.
		rng := mathrand.New(mathrand.NewPCG(104729, 130363))
		type mutation struct {
			column     string
			expression string
			args       []any
		}
		columns := []mutation{
			{"id", "gen_random_uuid()", nil},
			{"timestamp", "timestamp + interval '17 microseconds'", nil},
			{"user_id", "CASE WHEN user_id = $2::uuid THEN $3::uuid ELSE $2::uuid END", []any{u.ID, other.ID}},
			{"organization_id", "CASE WHEN organization_id = $2::uuid THEN NULL ELSE $2::uuid END", []any{other.OrgID}},
			{"vault_id", "CASE WHEN vault_id = $2::uuid THEN NULL ELSE $2::uuid END", []any{vault}},
			{"action", "action || '.edited'", nil},
			{"resource_type", "resource_type || '_edited'", nil},
			{"resource_id", "gen_random_uuid()", nil},
			{"ip_address", "CASE WHEN ip_address = '192.0.2.77'::inet THEN NULL ELSE '192.0.2.77'::inet END", nil},
			{"user_agent", "COALESCE(user_agent, '') || ' edit'", nil},
			{"metadata", `jsonb_build_object('audit_edit', $2::integer, 'original', metadata)`, nil},
			{"environment_id", "CASE WHEN environment_id = $2::uuid THEN NULL ELSE $2::uuid END", []any{env}},
			{"target_name", "COALESCE(target_name, '') || ' edit'", nil},
			{"service_token_id", "CASE WHEN service_token_id = $2::uuid THEN NULL ELSE $2::uuid END", []any{serviceToken}},
			{"seq", "-seq", nil},
			{"prev_hash", "set_byte(prev_hash, 0, get_byte(prev_hash, 0) # 1)", nil},
			{"hash", "set_byte(hash, 0, get_byte(hash, 0) # 1)", nil},
		}
		check := func(t *testing.T) {
			t.Helper()
			out, exit := keys.run(t, "verify-audit")
			if exit != 1 || !strings.Contains(out, "BROKEN at seq ") {
				t.Errorf("verify-audit did not diagnose the edit (exit %d):\n%s", exit, out)
			}
		}
		restore := func() {
			independentSQL(t, s, "DELETE FROM audit_logs")
			independentSQL(t, s, "INSERT INTO audit_logs SELECT * FROM independent_audit_fixture")
		}
		for _, column := range columns {
			choices := rng.Perm(len(positions))[:2]
			for _, pick := range choices {
				seq := positions[pick]
				t.Run(fmt.Sprintf("%s/seq_%d", column.column, seq), func(t *testing.T) {
					defer restore()
					args := append([]any{seq}, column.args...)
					if column.column == "metadata" {
						args = append(args, rng.IntN(1000000))
					}
					sql := fmt.Sprintf("UPDATE audit_logs SET %s = %s WHERE seq = $1", column.column, column.expression)
					if n := independentSQL(t, s, sql, args...).RowsAffected(); n != 1 {
						t.Fatalf("edit affected %d rows, want one", n)
					}
					check(t)
				})
			}
		}
		for _, edit := range []string{"delete", "truncate", "reorder", "swap", "duplicate", "insert"} {
			for trial := 0; trial < 2; trial++ {
				t.Run(fmt.Sprintf("%s/%d", edit, trial), func(t *testing.T) {
					defer restore()
					p := rng.Perm(len(positions))
					a, b, c := positions[p[0]], positions[p[1]], positions[p[2]]
					switch edit {
					case "delete":
						a = positions[rng.IntN(len(positions)-2)+1]
						independentSQL(t, s, "DELETE FROM audit_logs WHERE seq = $1", a)
					case "truncate":
						independentSQL(t, s, "DELETE FROM audit_logs WHERE seq >= $1", positions[len(positions)-1-trial])
					case "reorder":
						independentSQL(t, s, "UPDATE audit_logs SET seq = -seq WHERE seq IN ($1,$2,$3)", a, b, c)
						independentSQL(t, s, "UPDATE audit_logs SET seq = CASE seq WHEN -($1::bigint) THEN $2 WHEN -($2::bigint) THEN $3 ELSE $1 END WHERE seq < 0", a, b, c)
					case "swap":
						independentSQL(t, s, `
							UPDATE audit_logs dst SET (action, resource_type, resource_id, target_name, metadata, timestamp)
								= (src.action, src.resource_type, src.resource_id, src.target_name, src.metadata, src.timestamp)
							FROM independent_audit_fixture src
							WHERE (dst.seq = $1 AND src.seq = $2) OR (dst.seq = $2 AND src.seq = $1)`, a, b)
					case "duplicate":
						independentSQL(t, s, `
							INSERT INTO audit_logs (timestamp,user_id,organization_id,vault_id,action,resource_type,resource_id,ip_address,user_agent,metadata,environment_id,target_name,service_token_id)
							SELECT timestamp,user_id,organization_id,vault_id,action,resource_type,resource_id,ip_address,user_agent,metadata,environment_id,target_name,service_token_id
							FROM independent_audit_fixture WHERE seq = $1`, a)
					case "insert":
						independentSQL(t, s, `
							INSERT INTO audit_logs (user_id,action,resource_type,seq,prev_hash,hash)
							SELECT $1, 'vault.created', 'vault', seq+1, hash, hash FROM audit_logs WHERE seq = $2`, u.ID, positions[len(positions)-1])
					}
					check(t)
				})
			}
		}
		if got := keys.head(t); got != cleanHead {
			t.Errorf("restored log head = %q, want %q", got, cleanHead)
		}
	})
}

func TestIndependentAuditGapPreservesSealedEntries(t *testing.T) {
	t.Parallel()
	s := apitest.New(t)
	keys := independentKeys{bin: independentBuildKeys(t), server: s, key: apitest.TestKEK, version: 1}
	u := s.CreateUser("Legacy Writer")
	independentCreateNamed(t, s, "/vaults", u.Token, "sealed-a")
	independentCreateNamed(t, s, "/vaults", u.Token, "sealed-b")

	// Put the throwaway database in the state of the first chain upgrade:
	// the old API's entries exist and no head or per-entry chain fields do.
	s.Close()
	independentSQL(t, s, "UPDATE audit_logs SET seq = NULL, hash = NULL, prev_hash = NULL, timestamp = timestamp - interval '1 day'")
	independentSQL(t, s, "DELETE FROM audit_chain")
	s = s.Restart(apitest.Options{})
	keys.server = s
	independentCreateNamed(t, s, "/vaults", u.Token, "signed-after-upgrade")
	pinned := keys.head(t)

	var sealedID string
	if err := s.Pool.QueryRow(t.Context(), "SELECT id FROM audit_logs WHERE seq IS NULL ORDER BY timestamp, id LIMIT 1").Scan(&sealedID); err != nil {
		t.Fatal(err)
	}
	var lateID string
	if err := s.Pool.QueryRow(t.Context(), `
		INSERT INTO audit_logs (user_id,action,resource_type,target_name)
		VALUES ($1,'vault.created','vault','overlap-write') RETURNING id`, u.ID).Scan(&lateID); err != nil {
		t.Fatal(err)
	}
	out, status := keys.run(t, "verify-audit")
	if status != 1 || !strings.Contains(out, "BROKEN at seq 0: inserted") {
		t.Fatalf("unsigned deploy-window entry was not diagnosed (exit %d):\n%s", status, out)
	}
	snapshot := func(t *testing.T) string {
		t.Helper()
		var state string
		err := s.Pool.QueryRow(t.Context(), `SELECT jsonb_build_array(
			(SELECT jsonb_agg(to_jsonb(a) ORDER BY id) FROM audit_logs a),
			(SELECT to_jsonb(c) FROM audit_chain c))::text`).Scan(&state)
		if err != nil {
			t.Fatal(err)
		}
		return state
	}
	before := snapshot(t)
	preview := keys.mustRun(t, "accept-audit-gap")
	if !strings.Contains(preview, lateID) || strings.Contains(preview, sealedID) || snapshot(t) != before {
		t.Fatalf("preview should list only the unsigned deploy-window entry and leave the log untouched:\n%s", preview)
	}
	// The code confirms exactly the rows that were listed
	_, code, found := strings.Cut(preview, "accept-audit-gap --yes ")
	code = strings.TrimSpace(code)
	if !found || code == "" {
		t.Fatalf("the preview gives no code to confirm with:\n%s", preview)
	}
	if out, status := keys.run(t, "accept-audit-gap", "--yes", "1"); status != 1 || snapshot(t) != before {
		t.Fatalf("gap confirmation without its code did not refuse without writing (exit %d):\n%s", status, out)
	}

	independentSQL(t, s, "CREATE TABLE independent_gap_fixture AS TABLE audit_logs")
	independentSQL(t, s, "CREATE TABLE independent_gap_head AS TABLE audit_chain")
	for _, edit := range []struct {
		name, sql string
		args      []any
	}{
		{"edited sealed entry", "UPDATE audit_logs SET target_name = 'changed' WHERE id = $1", []any{sealedID}},
		{"deleted sealed entry", "DELETE FROM audit_logs WHERE id = $1", []any{sealedID}},
		{"inserted old entry", `INSERT INTO audit_logs (timestamp,user_id,action,resource_type)
			SELECT timestamp - interval '1 second', $1, 'vault.created', 'vault' FROM audit_logs WHERE id = $2`, []any{u.ID, sealedID}},
		{"deleted signed entry", "DELETE FROM audit_logs WHERE seq = (SELECT max(seq) FROM audit_logs)", nil},
		{"edited signed entry", "UPDATE audit_logs SET target_name = 'changed' WHERE seq = (SELECT max(seq) FROM audit_logs)", nil},
	} {
		t.Run(edit.name, func(t *testing.T) {
			defer func() {
				independentSQL(t, s, "DELETE FROM audit_logs")
				independentSQL(t, s, "INSERT INTO audit_logs SELECT * FROM independent_gap_fixture")
				independentSQL(t, s, "DELETE FROM audit_chain")
				independentSQL(t, s, "INSERT INTO audit_chain SELECT * FROM independent_gap_head")
			}()
			independentSQL(t, s, edit.sql, edit.args...)
			damaged := snapshot(t)
			// Use the original valid code. Refusal must not silently seal
			// old tampering or move the chain head.
			out, status := keys.run(t, "accept-audit-gap", "--yes", code)
			if status != 1 {
				t.Errorf("did not report refusal for %s (exit %d):\n%s", edit.name, status, out)
			}
			if snapshot(t) != damaged {
				t.Error("acceptance modified the damaged log or its chain record")
				if verified, code := keys.run(t, "verify-audit"); code != 1 {
					t.Errorf("verification did not report the original damage after acceptance (exit %d):\n%s", code, verified)
				}
			}
		})
		if snapshot(t) != before {
			t.Fatal("failed to restore audit fixture after corruption")
		}
	}

	keys.mustRun(t, "accept-audit-gap", "--yes", code)
	out = keys.mustRun(t, "verify-audit", "--expect-head", pinned)
	var marker, accepted int
	if err := s.Pool.QueryRow(t.Context(), `SELECT
		count(*) FILTER (WHERE action = 'audit.gap_accepted'),
		count(*) FILTER (WHERE id = $1 AND seq IS NOT NULL)
		FROM audit_logs`, lateID).Scan(&marker, &accepted); err != nil {
		t.Fatal(err)
	}
	if marker != 1 || accepted != 1 || !strings.Contains(strings.ToLower(out), "gap") {
		t.Errorf("accepted gap did not produce a marker, chain the late row and report the gap:\n%s", out)
	}
}
