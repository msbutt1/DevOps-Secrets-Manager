package apitest_test

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/apitest"
)

type atomicVault struct {
	vault, env, secret string
}

func makeAtomicVault(t *testing.T, s *apitest.Server, owner apitest.User, name, value string) atomicVault {
	t.Helper()
	var vault atomicVault
	var id struct{ ID string }
	s.MustDo(201, "POST", "/vaults", owner.Token, map[string]string{
		"name": name, "organization_id": owner.OrgID.String(),
	}).Decode(t, &id)
	vault.vault = id.ID
	vault.env = independentCreateNamed(t, s, "/vaults/"+vault.vault+"/envs", owner.Token, name+"-env")
	vault.secret = createAtomicSecret(t, s, owner.Token, vault.env, "SHARED_KEY", value)
	return vault
}

func createAtomicSecret(t *testing.T, s *apitest.Server, token, env, key, value string) string {
	t.Helper()
	var row struct{ ID string }
	s.MustDo(201, "POST", "/envs/"+env+"/secrets", token, map[string]string{"key_name": key, "value": value}).Decode(t, &row)
	return row.ID
}

type atomicToken struct{ ID, Token string }

func createAtomicToken(t *testing.T, s *apitest.Server, userToken, env, name string) atomicToken {
	t.Helper()
	var token atomicToken
	s.MustDo(201, "POST", "/envs/"+env+"/tokens", userToken, map[string]string{"name": name}).Decode(t, &token)
	if token.ID == "" || token.Token == "" {
		t.Fatal("service token creation omitted credentials")
	}
	return token
}

func apiRequest(method, path, token string, body any) requestCase {
	return requestCase{method: method, path: path, token: token, body: body}
}

func requireValue(t *testing.T, r apitest.Response, want string) {
	t.Helper()
	requireStatus(t, r, 200)
	var body struct{ Value string }
	r.Decode(t, &body)
	if body.Value != want {
		t.Error("reveal returned an unexpected value")
	}
}

func exportedValues(t *testing.T, r apitest.Response) map[string]string {
	t.Helper()
	requireStatus(t, r, 200)
	var body struct{ Secrets []struct{ Key, Value string } }
	r.Decode(t, &body)
	values := make(map[string]string)
	for _, secret := range body.Secrets {
		if _, exists := values[secret.Key]; exists {
			t.Errorf("duplicate exported key %q", secret.Key)
		}
		values[secret.Key] = secret.Value
	}
	return values
}

var secretAtomicTables = []string{"vaults", "environments", "secrets", "secret_versions", "service_tokens"}

func TestSecretAtomicWritesAndValueRelease(t *testing.T) {
	s := apitest.New(t)
	owner := s.CreateUser("Secret Owner")
	v := makeAtomicVault(t, s, owner, "atomic-values", "previous-fixture-value")
	env, secret := "/envs/"+v.env, "/secrets/"+v.secret
	s.MustDo(200, "PUT", secret, owner.Token, map[string]string{"value": "current-fixture-value"})
	st := createAtomicToken(t, s, owner.Token, v.env, "atomic-service")
	deleted := createAtomicSecret(t, s, owner.Token, v.env, "TO_DELETE", "deletion-fixture")
	for _, c := range []struct {
		name   string
		req    requestCase
		status int
		action string
	}{
		{"create", apiRequest("POST", env+"/secrets", owner.Token, map[string]string{"key_name": "NEW", "value": "new-fixture-value"}), 201, "secret.created"},
		{"update", apiRequest("PUT", secret, owner.Token, map[string]string{"value": "updated-fixture-value"}), 200, "secret.updated"},
		{"delete", apiRequest("DELETE", "/secrets/"+deleted, owner.Token, nil), 204, "secret.deleted"},
		{"reveal", apiRequest("POST", secret+"/reveal", owner.Token, nil), 200, "secret.revealed"},
		{"history reveal", apiRequest("POST", secret+"/versions/1/reveal", owner.Token, nil), 200, "secret.revealed"},
		{"restore", apiRequest("POST", secret+"/versions/1/restore", owner.Token, nil), 200, "secret.restored"},
		{"export", apiRequest("POST", env+"/export", owner.Token, nil), 200, "env.exported"},
		{"create token", apiRequest("POST", env+"/tokens", owner.Token, map[string]string{"name": "new-service"}), 201, "token.created"},
		{"token read", apiRequest("GET", "/token/secrets", st.Token, nil), 200, "env.exported"},
		{"revoke token", apiRequest("DELETE", "/tokens/"+st.ID, owner.Token, nil), 204, "token.revoked"},
	} {
		t.Run(c.name, func(t *testing.T) {
			ok, events := checkAtomicRequest(t, s, c.req, secretAtomicTables, func() func() {
				return damageAuditHead(t, s)
			}, c.status, c.action)
			wantActor := atomicEvent{Action: c.action, User: owner.ID.String(), Org: owner.OrgID.String()}
			if c.name == "token read" {
				wantActor.User, wantActor.Token = "", st.ID
			}
			if !slices.Equal(events, []atomicEvent{wantActor}) {
				t.Errorf("events %+v, want %+v", events, wantActor)
			}
			switch c.name {
			case "reveal":
				requireValue(t, ok, "updated-fixture-value")
			case "history reveal":
				requireValue(t, ok, "previous-fixture-value")
			case "export", "token read":
				want := map[string]string{"NEW": "new-fixture-value", "SHARED_KEY": "previous-fixture-value"}
				if !maps.Equal(exportedValues(t, ok), want) {
					t.Error("committed export returned unexpected keys or values")
				}
				if c.name == "token read" {
					var used bool
					if err := s.Pool.QueryRow(t.Context(), "SELECT last_used_at IS NOT NULL FROM service_tokens WHERE id=$1", st.ID).Scan(&used); err != nil || !used {
						t.Errorf("successful token read did not record usage: %v", err)
					}
				}
			case "create token":
				var issued atomicToken
				ok.Decode(t, &issued)
				if !strings.HasPrefix(issued.Token, "dsm_st_") || issued.ID == "" {
					t.Error("successful token creation did not issue a credential")
				}
			}
		})
	}
	repair := damageAuditHead(t, s)
	before := atomicSnapshot(t, s, secretAtomicTables...)
	for _, credential := range []string{st.Token, "dsm_st_unknown_fixture"} {
		r := s.Do("GET", "/token/secrets", credential, nil)
		requireStatus(t, r, 401)
		rejectValueInBody(t, r, "previous-fixture-value", "new-fixture-value")
	}
	requireSnapshot(t, s, before, secretAtomicTables...)
	repair()
	verifyAtomicChain(t, s)
}

func TestSecretAtomicBatchesAndLateAppend(t *testing.T) {
	for _, operation := range []string{"import", "copy-from"} {
		t.Run(operation, func(t *testing.T) {
			s := apitest.New(t)
			owner := s.CreateUser("Batch Owner")
			target := makeAtomicVault(t, s, owner, "batch-target", "target-before")
			path := "/envs/" + target.env + "/" + operation
			body := map[string]any{"overwrite": true}
			actions := []string{"secret.created", "secret.updated", "env.imported"}
			if operation == "import" {
				body["secrets"] = []map[string]string{{"key": "ADDED", "value": "batch-new"}, {"key": "SHARED_KEY", "value": "batch-overwrite"}}
			} else {
				sourceEnv := independentCreateNamed(t, s, "/vaults/"+target.vault+"/envs", owner.Token, "batch-source")
				createAtomicSecret(t, s, owner.Token, sourceEnv, "ADDED", "batch-new")
				createAtomicSecret(t, s, owner.Token, sourceEnv, "SHARED_KEY", "batch-overwrite")
				body["source_environment_id"], body["keys"] = sourceEnv, []string{"ADDED", "SHARED_KEY"}
				actions = []string{"env.exported", "secret.created", "secret.updated", "env.imported"}
			}
			req := apiRequest("POST", path, owner.Token, body)
			repair := damageAuditHead(t, s)
			before := atomicSnapshot(t, s, secretAtomicTables...)
			body["dry_run"] = true
			preview := req.send(s)
			requireStatus(t, preview, 200)
			rejectValueInBody(t, preview, "batch-new", "batch-overwrite")
			var result struct{ Created, Updated []string }
			preview.Decode(t, &result)
			if !slices.Equal(result.Created, []string{"ADDED"}) || !slices.Equal(result.Updated, []string{"SHARED_KEY"}) {
				t.Errorf("unexpected batch preview: %+v", result)
			}
			requireSnapshot(t, s, before, secretAtomicTables...)
			body["dry_run"] = false
			requireAuditUnavailable(t, req.send(s))
			requireSnapshot(t, s, before, secretAtomicTables...)
			repair()

			_, events := checkAtomicRequest(t, s, req, secretAtomicTables, func() func() {
				return rejectAuditAction(t, s, "env.imported", false)
			}, 200)
			// The summary must follow the per-key entries and the source export.
			if len(events) == len(actions) {
				got := actionsOf(events)
				slices.Sort(got[:len(got)-1])
				if !slices.Equal(got, actions) {
					t.Errorf("batch events %v, want %v", got, actions)
				}
			} else {
				t.Errorf("batch wrote %d events, want %d", len(events), len(actions))
			}
			for _, event := range events {
				if event.User != owner.ID.String() || event.Org != owner.OrgID.String() || event.Token != "" {
					t.Errorf("wrong batch actor or team: %+v", event)
				}
			}
			got := exportedValues(t, s.Do("POST", "/envs/"+target.env+"/export", owner.Token, nil))
			if !maps.Equal(got, map[string]string{"ADDED": "batch-new", "SHARED_KEY": "batch-overwrite"}) {
				t.Error("committed batch did not write both values")
			}
			requireValue(t, s.Do("POST", "/secrets/"+target.secret+"/versions/1/reveal", owner.Token, nil), "target-before")
			verifyAtomicChain(t, s)
		})
	}
}

func actionsOf(events []atomicEvent) []string {
	out := make([]string, 0, len(events))
	for _, event := range events {
		out = append(out, event.Action)
	}
	return out
}

func TestSecretAtomicImportLimitAndDeferredCommit(t *testing.T) {
	s := apitest.New(t)
	owner := s.CreateUser("Bulk Owner")
	v := makeAtomicVault(t, s, owner, "bulk-limit", "original")
	input := make([]map[string]string, 500)
	want := map[string]string{"SHARED_KEY": "original"}
	for i := range input {
		key, value := fmt.Sprintf("BULK_%03d", i), fmt.Sprintf("fixture-%03d", i)
		input[i] = map[string]string{"key": key, "value": value}
		want[key] = value
	}
	actions := make([]string, 501)
	for i := range input {
		actions[i] = "secret.created"
	}
	actions[500] = "env.imported"
	path := "/envs/" + v.env + "/import"
	before := atomicSnapshot(t, s, secretAtomicTables...)
	tooMany := append(slices.Clone(input), map[string]string{"key": "OVER_LIMIT", "value": "extra"})
	requireStatus(t, s.Do("POST", path, owner.Token, map[string]any{"secrets": tooMany}), 400)
	requireSnapshot(t, s, before, secretAtomicTables...)
	checkAtomicRequest(t, s, apiRequest("POST", path, owner.Token, map[string]any{"secrets": input}), secretAtomicTables, func() func() {
		return rejectAuditAction(t, s, "env.imported", true)
	}, 200, actions...)
	if got := exportedValues(t, s.Do("POST", "/envs/"+v.env+"/export", owner.Token, nil)); !maps.Equal(got, want) {
		t.Error("500-key import did not preserve the complete input")
	}
	verifyAtomicChain(t, s)
}
