package http

import (
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/errorreport"
)

const (
	maxClientErrorBytes  = 16 << 10
	maxClientErrorFrames = 30
)

var (
	clientErrorName = regexp.MustCompile(`^(Error|(Aggregate|Eval|Range|Reference|Syntax|Type|URI)Error|DOMException)$`)
	clientErrorFile = regexp.MustCompile(`^/assets/[A-Za-z0-9_-]{1,40}-[A-Za-z0-9_-]{8}\.js$`)
)

// clientErrorPages are the routes of the web app, as in its report-error.ts.
var clientErrorPages = strings.Fields(`
	/ /login /register /verify-email /invite /forgot-password /reset-password /legal /privacy
	/terms /vaults /vaults/:id /vaults/:id/access /audit /organization /settings /unknown`)

// handleClientError records a crash in the web app. Anyone can call it, signed in or not, so the
// body is held to shapes that have no room for a message, an address or a secret, and the
// router limits how often. A stranger can still send made-up reports of the right shape.
func handleClientError(logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxClientErrorBytes)
		var report errorreport.BrowserError
		if !decodeJSON(w, r, &report) {
			return
		}
		valid := clientErrorName.MatchString(report.Name) && slices.Contains(clientErrorPages, report.Page) &&
			len(report.Frames) <= maxClientErrorFrames
		for _, f := range report.Frames {
			valid = valid && clientErrorFile.MatchString(f.File) &&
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
