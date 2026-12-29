package http_test

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

const healthMapSecretValue = "health-map-private-value-927b6d"

type healthMapEntry struct {
	SecretID        string          `json:"secret_id"`
	KeyName         string          `json:"key_name"`
	VaultID         string          `json:"vault_id"`
	VaultName       string          `json:"vault_name"`
	EnvironmentID   string          `json:"environment_id"`
	EnvironmentName string          `json:"environment_name"`
	State           string          `json:"state"`
	ExpiresAt       json.RawMessage `json:"expires_at"`
	RotationDueAt   json.RawMessage `json:"rotation_due_at"`
}

func readHealthMap(t *testing.T, f *fixture, token, query string, wantTotal int) ([]healthMapEntry, []byte) {
	t.Helper()
	body := f.api.MustDo(http.StatusOK, http.MethodGet, "/health-map"+query, token, nil).Body
	for _, value := range []string{"postgres://fixture", healthMapSecretValue} {
		if bytes.Contains(body, []byte(value)) {
			t.Error("health map contains a plaintext secret")
		}
	}
	var result struct {
		Secrets []healthMapEntry `json:"secrets"`
		Total   *int             `json:"total"`
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil {
		t.Fatalf("decode health map: %v", err)
	}
	if result.Total == nil {
		t.Fatal("health map is missing its total")
	}
	if result.Secrets == nil || len(result.Secrets) != wantTotal || *result.Total != wantTotal {
		t.Fatalf("health map: got %d secrets (nil=%t) and total %d, want an array of %d secrets and matching total",
			len(result.Secrets), result.Secrets == nil, *result.Total, wantTotal)
	}
	return result.Secrets, body
}

func checkHealthMapTime(t *testing.T, field string, raw json.RawMessage, want *time.Time) {
	t.Helper()
	var got *time.Time
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Errorf("decode %s: %v", field, err)
		return
	}
	if (got == nil) != (want == nil) || (got != nil && !got.Equal(*want)) {
		t.Errorf("%s = %s, want %v", field, raw, want)
	}
}

func TestHealthMapStates(t *testing.T) {
	f := newFixture(t)
	const day = 24 * time.Hour
	now := time.Now().UTC().Truncate(time.Second)
	date := func(offset time.Duration) *time.Time {
		stamp := now.Add(offset)
		return &stamp
	}
	interval := 30
	created := date(-31 * day)
	tests := []struct {
		key         string
		expires     *time.Time
		interval    *int
		lastRotated *time.Time
		wantDue     *time.Time
		wantState   string
	}{
		{"EXPIRY_BEATS_OVERDUE", date(-day), &interval, nil, date(-day), "expired"},
		{"OVERDUE_BEATS_SOON", date(day), &interval, nil, date(-day), "overdue"},
		{"EXPIRY_INSIDE_WINDOW", date(14*day - time.Hour), nil, nil, nil, "soon"},
		{"EXPIRY_OUTSIDE_WINDOW", date(14*day + time.Hour), nil, nil, nil, "ok"},
		{"ROTATION_INSIDE_WINDOW", nil, &interval, date(-23*day - time.Hour), date(7*day - time.Hour), "soon"},
		{"ROTATION_OUTSIDE_WINDOW", nil, &interval, date(-23*day + time.Hour), date(7*day + time.Hour), "ok"},
		{"DATABASE_URL", nil, nil, nil, nil, "none"},
	}
	ids := make(map[string]string, len(tests))
	for _, tt := range tests {
		id := f.secretID
		if tt.key != "DATABASE_URL" {
			id = f.createSecret(t, f.envID, tt.key, healthMapSecretValue)
		}
		ids[tt.key] = id
		if _, err := f.api.Pool.Exec(t.Context(), `
			UPDATE secrets SET expires_at = $2, rotation_interval_days = $3,
				created_at = $4, last_rotated_at = $5 WHERE id = $1`,
			id, tt.expires, tt.interval, created, tt.lastRotated); err != nil {
			t.Fatalf("set health dates for %s: %v", tt.key, err)
		}
	}
	entries, body := readHealthMap(t, f, f.owner.Token, "", len(tests))
	byKey := make(map[string]healthMapEntry, len(entries))
	for _, entry := range entries {
		byKey[entry.KeyName] = entry
	}
	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			got, ok := byKey[tt.key]
			if !ok {
				t.Fatal("secret is missing from the health map")
			}
			if got.SecretID != ids[tt.key] || got.State != tt.wantState {
				t.Errorf("got secret %s with state %q, want %s with state %q", got.SecretID, got.State, ids[tt.key], tt.wantState)
			}
			checkHealthMapTime(t, "expires_at", got.ExpiresAt, tt.expires)
			checkHealthMapTime(t, "rotation_due_at", got.RotationDueAt, tt.wantDue)
		})
	}
	for id, ciphertext := range storedCiphertexts(t, f) {
		if len(ciphertext) == 0 {
			t.Fatalf("no stored ciphertext for %s", id)
		}
		for _, encoded := range [][]byte{ciphertext, []byte(base64.StdEncoding.EncodeToString(ciphertext)), []byte(hex.EncodeToString(ciphertext))} {
			if bytes.Contains(body, encoded) {
				t.Errorf("health map contains ciphertext for %s", id)
			}
		}
	}
}

func TestHealthMapAccessAndOrdering(t *testing.T) {
	f := newFixture(t)
	secondKey := f.createSecret(t, f.envID, "API_TOKEN", healthMapSecretValue)
	devEnv := f.createEnv(t, f.vaultID, "development")
	devKey := f.createSecret(t, devEnv, "Z_DEV_KEY", healthMapSecretValue)
	privateVault := f.createVault(t, "analytics")
	privateEnv := f.createEnv(t, privateVault, "staging")
	privateKey := f.createSecret(t, privateEnv, "Z_PRIVATE_KEY", healthMapSecretValue)

	viewer := f.member(t, "Val Viewer", "developer", f.vaultID, "viewer")
	admin := f.member(t, "Ada Admin", "admin", "", "")
	stranger := f.api.CreateUser("Stranger")
	personal := fixture{api: f.api, owner: viewer}
	var personalVault idResponse
	f.api.MustDo(http.StatusCreated, http.MethodPost, "/vaults", viewer.Token,
		map[string]any{"name": "personal", "organization_id": viewer.OrgID.String()}).Decode(t, &personalVault)
	personalEnv := personal.createEnv(t, personalVault.ID, "production")
	personalKey := personal.createSecret(t, personalEnv, "PERSONAL_KEY", healthMapSecretValue)

	for _, target := range []struct {
		table string
		id    string
	}{
		{"secrets", f.createSecret(t, f.envID, "DELETED_SECRET", healthMapSecretValue)},
		{"environments", f.createEnv(t, f.vaultID, "deleted-env")},
		{"vaults", f.createVault(t, "deleted-vault")},
	} {
		// Leave descendants live so each ancestor's deletion is tested independently.
		switch target.table {
		case "environments":
			f.createSecret(t, target.id, "UNDER_DELETED_ENV", healthMapSecretValue)
		case "vaults":
			env := f.createEnv(t, target.id, "production")
			f.createSecret(t, env, "UNDER_DELETED_VAULT", healthMapSecretValue)
		}
		if _, err := f.api.Pool.Exec(t.Context(), `UPDATE `+target.table+` SET deleted_at = now() WHERE id = $1`, target.id); err != nil {
			t.Fatalf("mark %s row deleted: %v", target.table, err)
		}
	}

	type identity struct {
		secretID, keyName, vaultID, vaultName, envID, envName string
	}
	shared := []identity{
		{devKey, "Z_DEV_KEY", f.vaultID, "payments-api", devEnv, "development"},
		{secondKey, "API_TOKEN", f.vaultID, "payments-api", f.envID, "production"},
		{f.secretID, "DATABASE_URL", f.vaultID, "payments-api", f.envID, "production"},
	}
	team := append([]identity{{privateKey, "Z_PRIVATE_KEY", privateVault, "analytics", privateEnv, "staging"}}, shared...)
	personalEntry := identity{personalKey, "PERSONAL_KEY", personalVault.ID, "personal", personalEnv, "production"}
	viewerEntries := append(append([]identity(nil), shared...), personalEntry)
	for _, tt := range []struct {
		name, token, query string
		want               []identity
	}{
		{"owner sees all team vaults", f.owner.Token, "", team},
		{"admin sees vaults without membership", admin.Token, "", team},
		{"viewer sees both organizations and only the shared team vault", viewer.Token, "", viewerEntries},
		{"filter selects the team organization", viewer.Token, "?organizationId=" + f.owner.OrgID.String(), shared},
		{"filter selects the personal organization", viewer.Token, "?organizationId=" + viewer.OrgID.String(), []identity{personalEntry}},
		{"stranger sees an empty array", stranger.Token, "", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			entries, _ := readHealthMap(t, f, tt.token, tt.query, len(tt.want))
			for i, got := range entries {
				gotID := identity{got.SecretID, got.KeyName, got.VaultID, got.VaultName, got.EnvironmentID, got.EnvironmentName}
				if gotID != tt.want[i] {
					t.Errorf("entry %d: got %+v, want %+v", i, gotID, tt.want[i])
				}
			}
		})
	}
}

func TestHealthMapRejectsInvalidRequests(t *testing.T) {
	f := newFixture(t)
	for _, tt := range []struct {
		name, query, token string
		status             int
	}{
		{"anonymous", "", "", http.StatusUnauthorized},
		{"malformed organizationId", "?organizationId=not-a-uuid", f.owner.Token, http.StatusBadRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f.api.MustDo(tt.status, http.MethodGet, "/health-map"+tt.query, tt.token, nil)
		})
	}
}
