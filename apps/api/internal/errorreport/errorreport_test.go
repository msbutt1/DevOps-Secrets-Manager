package errorreport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/logging"
)

func testLogger(t *testing.T) (*slog.Logger, *Reporter, *sentry.MockTransport) {
	t.Helper()
	transport := &sentry.MockTransport{}
	r, err := newReporter(sentry.ClientOptions{Transport: transport, Environment: "test", Release: "v9"})
	if err != nil {
		t.Fatal(err)
	}
	return slog.New(r.Handler(slog.NewJSONHandler(io.Discard, nil))), r, transport
}

// The bytes that would leave the process are searched, not the fields this package knows about.
func TestNothingSensitiveIsSent(t *testing.T) {
	bodies := make(chan string, 20)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies <- string(body)
	}))
	defer server.Close()
	r, err := New(strings.Replace(server.URL, "http://", "http://key@", 1)+"/1", "production", "v1.2.0")
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(r.Handler(slog.NewJSONHandler(io.Discard, nil)))

	const canary = "CANARY"
	pg := &pgconn.PgError{Code: "23505", Message: canary, Detail: "Key (email)=(" + canary + "@example.com) already exists", Where: canary}
	router := chi.NewRouter()
	router.Post("/vaults/{id}", func(_ http.ResponseWriter, req *http.Request) {
		logger.With(slog.String("with", canary)).ErrorContext(req.Context(), "Failed to save",
			slog.Any("error", fmt.Errorf("save %s: %w", canary, pg)), slog.String("email", canary),
			slog.Group("group", slog.String("inner", canary)), slog.String("path", "/"+canary))
	})
	req := httptest.NewRequest(http.MethodPost, "/vaults/"+canary+"?q="+canary, strings.NewReader(canary))
	req.Header.Set("Authorization", "Bearer "+canary)
	req.Header.Set("Cookie", canary)
	req = req.WithContext(logging.WithRequest(req.Context(), "0123456789abcdef01234567"))
	router.ServeHTTP(httptest.NewRecorder(), req)
	// A request ID chosen by the caller
	logger.ErrorContext(logging.WithRequest(context.Background(), canary+"-12345"), "Failed to load")
	logger.Error("panic while handling request", slog.Any("panic", canary))
	logger.Error("panic while handling request", slog.Any("panic", errors.New(canary)))
	r.Flush(5 * time.Second)

	close(bodies)
	var all strings.Builder
	for body := range bodies {
		all.WriteString(body)
	}
	sent := all.String()
	if strings.Contains(sent, canary) {
		t.Errorf("sensitive text was sent:\n%s", sent)
	}
	for _, want := range []string{"Failed to save", "SQLSTATE 23505", "POST /vaults/{id}", "0123456789abcdef01234567", "v1.2.0", "*pgconn.PgError", "panic: string"} {
		if !strings.Contains(sent, want) {
			t.Errorf("%q is missing from what was sent", want)
		}
	}
}

func TestEventKeepsOnlyAllowedFields(t *testing.T) {
	event := sentry.NewEvent()
	event.Message = "x"
	event.User = sentry.User{Email: "x"}
	event.Request = &sentry.Request{URL: "x"}
	event.Contexts = map[string]sentry.Context{"device": {"name": "x"}}
	event.Modules = map[string]string{"x": "x"}
	event.Breadcrumbs = []*sentry.Breadcrumb{{Message: "x"}}
	event.Exception = []sentry.Exception{{Type: "T", Stacktrace: &sentry.Stacktrace{Frames: []sentry.Frame{{
		Function: "f", ContextLine: "x", AbsPath: "x", Vars: map[string]any{"v": "x"},
	}}}}}
	raw, err := json.Marshal(allowed(event))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(`"x"`)) {
		t.Errorf("a field that is not allowed got through: %s", raw)
	}
}

func TestOneReportPerRequest(t *testing.T) {
	logger, _, transport := testLogger(t)
	ctx := logging.WithRequest(context.Background(), "request-1")
	logger.InfoContext(ctx, "fine")
	logger.WarnContext(ctx, "still fine")
	logger.ErrorContext(ctx, "the cause", slog.Any("error", errors.New("no")))
	logger.ErrorContext(ctx, "request", slog.Int("status", 500))
	logger.ErrorContext(logging.WithRequest(context.Background(), "request-2"), "request", slog.Int("status", 503))

	events := transport.Events()
	if len(events) != 2 {
		t.Fatalf("got %d reports, want 2", len(events))
	}
	if events[0].Exception[0].Type != "the cause" || events[1].Tags["status"] != "503" {
		t.Errorf("unexpected reports: %+v, %+v", events[0].Exception[0], events[1].Tags)
	}
	frames := events[0].Exception[0].Stacktrace.Frames
	if last := frames[len(frames)-1]; last.Function != "TestOneReportPerRequest" {
		t.Errorf("the innermost frame is %s, want the caller of the logger", last.Function)
	}
}

func TestPanicKeepsItsStackAndRuntimeMessage(t *testing.T) {
	logger, _, transport := testLogger(t)
	func() {
		defer func() { logger.Error("panic while handling request", slog.Any("panic", recover())) }()
		indexOutOfRange([]int{}, 5)
	}()
	exception := transport.Events()[0].Exception[0]
	if !strings.Contains(exception.Value, "index out of range [5]") {
		t.Errorf("value %q", exception.Value)
	}
	found := false
	for _, f := range exception.Stacktrace.Frames {
		found = found || f.Function == "indexOutOfRange"
	}
	if !found {
		t.Errorf("the panicking function is not in the stack: %+v", exception.Stacktrace.Frames)
	}
}

//go:noinline
func indexOutOfRange(s []int, i int) int { return s[i] }

func TestReportsAreLimitedPerMinute(t *testing.T) {
	logger, r, transport := testLogger(t)
	now := time.Now()
	r.now = func() time.Time { return now }
	for range maxPerMinute + 20 {
		logger.Error("outage")
	}
	if n := len(transport.Events()); n != maxPerMinute {
		t.Errorf("sent %d, want %d", n, maxPerMinute)
	}
	for range maxWebPerMinute + 5 {
		logger.Error("web app error", slog.Any("browser", BrowserError{Name: "Error", Page: "/"}))
	}
	if n := len(transport.Events()); n != maxPerMinute+maxWebPerMinute {
		t.Errorf("sent %d with web app crashes, want %d", n, maxPerMinute+maxWebPerMinute)
	}
	before := len(transport.Events())
	now = now.Add(time.Minute)
	for range maxWebPerMinute + 5 {
		logger.Error("web app error", slog.Any("browser", BrowserError{Name: "Error", Page: "/"}))
	}
	logger.Error("outage")
	if n := len(transport.Events()) - before; n != maxWebPerMinute+1 {
		t.Errorf("a flood of web app crashes left %d reports, want %d", n, maxWebPerMinute+1)
	}
}

func TestBrowserErrorIsReportedAsJavaScript(t *testing.T) {
	logger, _, transport := testLogger(t)
	logger.Error("web app error", slog.Any("browser", BrowserError{Name: "TypeError", Page: "/vaults/:id",
		Frames: []BrowserFrame{{File: "/assets/a.js", Line: 1, Column: 20}, {File: "/assets/a.js", Line: 1, Column: 5}}}))
	logger.Error("api error")
	if platform := transport.Events()[1].Platform; platform != "go" {
		t.Errorf("an API error has platform %q", platform)
	}
	event := transport.Events()[0]
	frames := event.Exception[0].Stacktrace.Frames
	if event.Platform != "javascript" || event.Exception[0].Type != "TypeError" || event.Transaction != "/vaults/:id" ||
		len(frames) != 2 || frames[1].Colno != 20 {
		t.Errorf("unexpected report: %+v", event)
	}
}

func TestOffWithoutDSNAndBadDSNIsNotQuoted(t *testing.T) {
	r, err := New("  ", "production", "v1")
	if r != nil || err != nil {
		t.Fatalf("got %v, %v; want no reporter", r, err)
	}
	next := slog.NewJSONHandler(io.Discard, nil)
	if r.Handler(next) != slog.Handler(next) {
		t.Error("a nil reporter should leave the handler alone")
	}
	r.Flush(time.Second)

	if _, err = New("https://secretkey@", "production", "v1"); err == nil || strings.Contains(err.Error(), "secretkey") {
		t.Errorf("bad DSN: %v", err)
	}
}
