package sharedlogger

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/google/uuid"
)

// correlationHeader is the canonical HTTP header carrying the trace token.
const correlationHeader = "X-Correlation-ID"

// loggerKey is an unexported context key type, avoiding collisions with other
// packages' context values (per RESEARCH Pattern 7 / PATTERNS context-key typing).
type loggerKey struct{}

// CorrelationID returns Chi-compatible middleware (func(http.Handler) http.Handler)
// that, for each request, reads the inbound X-Correlation-ID header (generating a
// fresh UUID when absent), echoes it back on the response header, and stores a
// request-scoped logger — base.With("correlation_id", cid, "path", r.URL.Path) —
// in the request context for handlers to retrieve via LoggerFromContext.
//
// The correlation ID is treated as an opaque, non-secret trace token: no trust
// decision is made on it (threat T-00-02). The base logger never receives the
// DSN, tokens, or other secrets (threat T-00-01).
func CorrelationID(base *slog.Logger) func(http.Handler) http.Handler {
	if base == nil {
		base = slog.Default()
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cid := r.Header.Get(correlationHeader)
			if cid == "" {
				cid = uuid.NewString()
			}
			w.Header().Set(correlationHeader, cid)

			l := base.With("correlation_id", cid, "path", r.URL.Path)
			ctx := context.WithValue(r.Context(), loggerKey{}, l)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// LoggerFromContext returns the request-scoped logger stored by CorrelationID,
// or slog.Default() when none is present (including for a nil context). It never
// returns nil.
func LoggerFromContext(ctx context.Context) *slog.Logger {
	if ctx != nil {
		if l, ok := ctx.Value(loggerKey{}).(*slog.Logger); ok && l != nil {
			return l
		}
	}
	return slog.Default()
}
