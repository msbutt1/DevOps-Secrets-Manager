package http

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientErrorAcceptsOnlyKnownShapes(t *testing.T) {
	frame := `{"file":"/assets/index-Ab1.js","line":1,"column":2}`
	report := func(name, page, frames string) string {
		return `{"name":"` + name + `","page":"` + page + `","frames":[` + frames + `]}`
	}
	cases := []struct {
		name, body string
		status     int
	}{
		{"a crash", report("TypeError", "/vaults/:id/access", frame), http.StatusNoContent},
		{"no frames", report("Error", "/", ""), http.StatusNoContent},
		{"a message", `{"name":"Error","page":"/","frames":[],"message":"canary"}`, http.StatusBadRequest},
		{"text as the name", report("canary value", "/", ""), http.StatusBadRequest},
		{"a real ID in the page", report("Error", "/vaults/3f2a", ""), http.StatusBadRequest},
		{"a query in the page", report("Error", "/invite?token=canary", ""), http.StatusBadRequest},
		{"another site's script", report("Error", "/", strings.Replace(frame, "/assets/index-Ab1.js", "https://canary.example/a.js", 1)), http.StatusBadRequest},
		{"a function name", report("Error", "/", strings.Replace(frame, "{", `{"function":"canary",`, 1)), http.StatusBadRequest},
		{"a made-up error type", report("Canary", "/", ""), http.StatusBadRequest},
		{"too many frames", report("Error", "/", strings.Repeat(frame+",", maxClientErrorFrames)+frame), http.StatusBadRequest},
		{"too large", report("Error", "/"+strings.Repeat("a", maxClientErrorBytes), ""), http.StatusRequestEntityTooLarge},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var logs bytes.Buffer
			rec := httptest.NewRecorder()
			handleClientError(slog.New(slog.NewJSONHandler(&logs, nil)))(rec,
				httptest.NewRequest(http.MethodPost, "/client-errors", strings.NewReader(c.body)))
			if rec.Code != c.status {
				t.Errorf("status %d, want %d", rec.Code, c.status)
			}
			if logged := logs.Len() > 0; logged != (c.status == http.StatusNoContent) {
				t.Errorf("logged %q for status %d", logs.String(), rec.Code)
			}
		})
	}
}
