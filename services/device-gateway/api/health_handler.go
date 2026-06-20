package api

import (
	"context"
	"net/http"
	"time"
)

// Health is the liveness probe (OBS-01). It returns 200 with {"status":"alive"}
// unconditionally and never touches the database, so an orchestrator can tell
// "the process is up" independently of downstream dependency health. A nil Pool
// is fine here.
func (h *HandlerConfig) Health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "alive"})
}

// Ready is the readiness probe (OBS-01). It pings the pgxpool under a short
// timeout and returns 503 {"db":"down"} when the database is unreachable, else
// 200 {"status":"ready"}. The error body is generic and never leaks the DSN
// (threat T-00-10). A nil Pool is treated as not-ready rather than panicking.
func (h *HandlerConfig) Ready(w http.ResponseWriter, r *http.Request) {
	if h.Pool == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"db": "down"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := h.Pool.Ping(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"db": "down"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}
