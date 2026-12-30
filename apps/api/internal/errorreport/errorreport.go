// Package errorreport sends error-level log records to Sentry, when the operator gives a DSN.
//
// This service holds other people's secrets, so a report is built from a short list of fields
// that cannot carry one, instead of being cleaned up afterwards. Error texts are never sent: a
// database error can quote a row, email address included. What is sent is the log message
// (always a constant in the source), the types in the error chain, a Postgres error code, the
// method, route pattern and status, a random request ID, the release and the stack's function
// names. A crash in the web app sends its type, route and script positions.
package errorreport

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/logging"
)

// maxPerMinute bounds what one process sends, so an outage does not use up a month's quota. Web
// app crashes, which anyone can report, have their own share and cannot crowd out the API's.
const (
	maxPerMinute    = 30
	maxWebPerMinute = 10
)

// randomID is the form of an ID made by a program. The API keeps a caller's request ID for its own
// logs, but that can be any word, so only these are sent.
var randomID = regexp.MustCompile(`^[0-9a-f]{24}$|^[0-9a-f]{32}$|^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// webServer marks reports that came from the web app.
const webServer = "web"

// Reporter sends reports. A nil Reporter does nothing.
type Reporter struct {
	client *sentry.Client

	mu      sync.Mutex
	window  time.Time
	sent    int
	webSent int
	now     func() time.Time
}

// New returns a Reporter for the DSN, or nil when it is empty. environment and release name the
// deployment in Sentry.
func New(dsn, environment, release string) (*Reporter, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, nil
	}
	return newReporter(sentry.ClientOptions{Dsn: strings.TrimSpace(dsn), Environment: environment, Release: release})
}

func newReporter(options sentry.ClientOptions) (*Reporter, error) {
	options.ServerName = "api" // otherwise the host's name
	options.Integrations = func([]sentry.Integration) []sentry.Integration { return nil }
	options.MaxBreadcrumbs = -1
	options.DisableClientReports = true
	options.BeforeSend = func(event *sentry.Event, _ *sentry.EventHint) *sentry.Event { return allowed(event) }
	client, err := sentry.NewClient(options)
	if err != nil {
		// The SDK's error quotes the DSN
		return nil, errors.New("SENTRY_DSN is not a valid Sentry DSN")
	}
	return &Reporter{client: client, now: time.Now}, nil
}

// allowed copies the fields this package sets into a new event, dropping whatever the SDK added.
func allowed(event *sentry.Event) *sentry.Event {
	clean := &sentry.Event{
		EventID:     event.EventID,
		Timestamp:   event.Timestamp,
		Level:       event.Level,
		Platform:    event.Platform,
		Sdk:         event.Sdk,
		ServerName:  event.ServerName,
		Release:     event.Release,
		Environment: event.Environment,
		Transaction: event.Transaction,
		Tags:        event.Tags,
		Fingerprint: event.Fingerprint,
	}
	if event.ServerName == webServer {
		clean.Platform = "javascript" // the SDK sets "go" on everything
	}
	for _, e := range event.Exception {
		exception := sentry.Exception{Type: e.Type, Value: e.Value}
		if e.Stacktrace != nil {
			exception.Stacktrace = &sentry.Stacktrace{}
			for _, f := range e.Stacktrace.Frames {
				exception.Stacktrace.Frames = append(exception.Stacktrace.Frames, sentry.Frame{
					Function: f.Function, Module: f.Module, Filename: f.Filename,
					Lineno: f.Lineno, Colno: f.Colno, InApp: f.InApp,
				})
			}
		}
		clean.Exception = append(clean.Exception, exception)
	}
	return clean
}

// Flush waits for queued reports; call it before the process exits.
func (r *Reporter) Flush(timeout time.Duration) {
	if r != nil {
		r.client.Flush(timeout)
	}
}

// Handler passes every record to next and also reports those at error level.
func (r *Reporter) Handler(next slog.Handler) slog.Handler {
	if r == nil {
		return next
	}
	return handler{Handler: next, reporter: r}
}

type handler struct {
	slog.Handler
	reporter *Reporter
}

func (h handler) Handle(ctx context.Context, record slog.Record) error {
	if record.Level >= slog.LevelError {
		h.reporter.report(ctx, record)
	}
	return h.Handler.Handle(ctx, record)
}

func (h handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return handler{h.Handler.WithAttrs(attrs), h.reporter}
}

func (h handler) WithGroup(name string) slog.Handler {
	return handler{h.Handler.WithGroup(name), h.reporter}
}

func (r *Reporter) report(ctx context.Context, record slog.Record) {
	// A failed request logs its cause and then its access line: one report is enough
	if !logging.FirstError(ctx) || !r.allow(fromWeb(record)) {
		return
	}

	event := sentry.NewEvent()
	event.Level = sentry.LevelError
	event.Tags = map[string]string{}
	if id := logging.RequestID(ctx); randomID.MatchString(id) {
		event.Tags["request_id"] = id
	}
	if rc := chi.RouteContext(ctx); rc != nil && rc.RoutePattern() != "" {
		event.Transaction = rc.RouteMethod + " " + rc.RoutePattern()
	}

	exception := sentry.Exception{Type: record.Message, Stacktrace: stack()}
	record.Attrs(func(attr slog.Attr) bool {
		switch value := attr.Value.Any().(type) {
		case BrowserError:
			value.fill(event, &exception)
		case error:
			exception.Value = describe(value)
		default:
			switch attr.Key {
			case "panic":
				exception.Value = fmt.Sprintf("panic: %T", value)
			case "status":
				event.Tags["status"] = attr.Value.String()
			}
		}
		return true
	})
	event.Exception = []sentry.Exception{exception}
	r.client.CaptureEvent(event, nil, nil)
}

func fromWeb(record slog.Record) (web bool) {
	record.Attrs(func(attr slog.Attr) bool {
		_, web = attr.Value.Any().(BrowserError)
		return !web
	})
	return web
}

func (r *Reporter) allow(web bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if now := r.now(); now.Sub(r.window) >= time.Minute {
		r.window, r.sent, r.webSent = now, 0, 0
	}
	if web {
		r.webSent++
		return r.webSent <= maxWebPerMinute
	}
	r.sent++
	return r.sent <= maxPerMinute
}

// describe names the types in an error chain, and the code of a Postgres error, but never the
// text. The runtime's own errors (a nil dereference, an index out of range) say only that, so
// they are the exception.
func describe(err error) string {
	var runtimeErr runtime.Error
	if errors.As(err, &runtimeErr) {
		return runtimeErr.Error()
	}
	var types []string
	for e := err; e != nil && len(types) < 10; e = errors.Unwrap(e) {
		types = append(types, fmt.Sprintf("%T", e))
	}
	text := strings.Join(types, " > ")
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		text += " (SQLSTATE " + pgErr.Code + ")"
	}
	return text
}

// stack returns the callers of the logger, without the logging machinery itself.
func stack() *sentry.Stacktrace {
	trace := sentry.NewStacktrace()
	if trace == nil {
		return nil
	}
	frames := trace.Frames
	for len(frames) > 0 {
		last := frames[len(frames)-1]
		ours := last.Function == "stack" || last.Function == "(*Reporter).report" || last.Function == "handler.Handle"
		if last.Module != "log/slog" && !(ours && strings.HasSuffix(last.Module, "/internal/errorreport")) {
			break
		}
		frames = frames[:len(frames)-1]
	}
	trace.Frames = frames
	return trace
}

// BrowserError is a crash in the web app, already validated by the endpoint that received it.
// Log it as an attribute to have it reported as JavaScript.
type BrowserError struct {
	Name   string         `json:"name"`
	Page   string         `json:"page"`
	Frames []BrowserFrame `json:"frames"`
}

// BrowserFrame is one line of a browser's stack trace, innermost first.
type BrowserFrame struct {
	File   string `json:"file"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
}

// assetHash is the part of a built file's name that the build made up.
var assetHash = regexp.MustCompile(`-([A-Za-z0-9_-]{8})\.js$`)

// place names a script by its hash alone, which is enough to find it in a build. The rest of the
// name could be anything, because anyone can send a report.
func place(file string) string {
	if m := assetHash.FindStringSubmatch(file); m != nil {
		return "/assets/*-" + m[1] + ".js"
	}
	return "unknown"
}

func (b BrowserError) fill(event *sentry.Event, exception *sentry.Exception) {
	event.ServerName = webServer
	event.Transaction = b.Page
	exception.Type = b.Name
	exception.Value = "in the web app"
	exception.Stacktrace = &sentry.Stacktrace{}
	for i := len(b.Frames) - 1; i >= 0; i-- {
		f := b.Frames[i]
		exception.Stacktrace.Frames = append(exception.Stacktrace.Frames, sentry.Frame{
			Filename: place(f.File), Lineno: f.Line, Colno: f.Column, InApp: true,
		})
	}
	if len(b.Frames) > 0 {
		event.Fingerprint = []string{"web", b.Name, place(b.Frames[0].File), strconv.Itoa(b.Frames[0].Line), strconv.Itoa(b.Frames[0].Column)}
	}
}
