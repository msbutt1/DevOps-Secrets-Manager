package http

import (
	"log/slog"
	"net/http"
	"regexp"

	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/errorreport"
)

const (
	maxClientErrorBytes  = 16 << 10
	maxClientErrorFrames = 30
)

var (
	clientErrorName     = regexp.MustCompile(`^[A-Z][A-Za-z]{0,39}$`)
	clientErrorPage     = regexp.MustCompile(`^/[a-z-]{0,30}(/:id(/[a-z-]{1,30})?)?$`)
	clientErrorFile     = regexp.MustCompile(`^/assets/[A-Za-z0-9_.-]{1,100}\.js$`)
	clientErrorFunction = regexp.MustCompile(`^[A-Za-z0-9_$.<> ]{0,80}$`)
)

// handleClientError records a crash in the web app. Anyone can call it, signed in or not, so the
// body is held to shapes that have no room for a message, an address or a secret, and the
// router limits how often.
func handleClientError(logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxClientErrorBytes)
		var report errorreport.BrowserError
		if !decodeJSON(w, r, &report) {
			return
		}
		valid := clientErrorName.MatchString(report.Name) && clientErrorPage.MatchString(report.Page) &&
			len(report.Frames) <= maxClientErrorFrames
		for _, f := range report.Frames {
			valid = valid && clientErrorFile.MatchString(f.File) && clientErrorFunction.MatchString(f.Function) &&
				f.Line >= 0 && f.Column >= 0
		}
		if !valid {
			writeError(w, http.StatusBadRequest, "validation_failed", "Not a web app error report")
			return
		}
		logger.ErrorContext(r.Context(), "web app error", slog.Any("browser", report))
		w.WriteHeader(http.StatusNoContent)
	}
}
