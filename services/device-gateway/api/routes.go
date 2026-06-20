// Package api is the device-gateway HTTP transport layer. It follows the pakacha
// structural analog (D-11/D-12/D-13) on heitsi's locked stack: a HandlerConfig
// dependency struct is the single wiring seam, Handler(config) builds a Chi v5
// router and mounts handlers (methods on *HandlerConfig), and global middleware
// (correlation-ID first, then tenant-context) is mounted via r.Use.
//
// This is THE template every later service is cloned from: health/ready
// (OBS-01), correlation-ID logging (OBS-02), and thin role gating (TEN-03).
package api

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// HandlerConfig carries every dependency the API handlers need. It is the single
// assembly seam (D-12): main.go constructs one and passes it to Handler. Phase 0
// needs only the base logger + the pgxpool; later phases extend it with domain
// services (e.g. DeviceService *device.Service) without changing the wiring shape.
type HandlerConfig struct {
	// Logger is the base structured logger; the correlation-ID middleware derives
	// a request-scoped child logger from slog.Default(), so this field carries the
	// service-wide base used both for middleware setup and ad-hoc logging.
	Logger *slog.Logger
	// Pool is the pgxpool the /ready probe pings (OBS-01) and domain repositories
	// will share. It may be nil for handlers that never touch the DB (e.g. /health).
	Pool *pgxpool.Pool
}

// Handler builds the device-gateway HTTP handler: a Chi router with the health
// and ready routes mounted (OBS-01). The global middleware chain (correlation-ID
// first, then tenant-context) and the role-gated route group are layered on in
// the middleware wiring (api/middleware.go), keeping this the single mount seam.
func Handler(config *HandlerConfig) http.Handler {
	r := chi.NewRouter()
	mountGlobalMiddleware(r, config)

	r.Get("/health", config.Health)
	r.Get("/ready", config.Ready)

	mountProtectedRoutes(r)
	return r
}

// healthRouter builds a minimal Chi router exposing only /health and /ready.
// It exists so the health/ready contract (OBS-01) can be exercised in isolation
// without the correlation-ID / tenant-context / role middleware chain that the
// full Handler wires. Used by health_test.go.
func healthRouter(config *HandlerConfig) http.Handler {
	r := chi.NewRouter()
	r.Get("/health", config.Health)
	r.Get("/ready", config.Ready)
	return r
}

// mountGlobalMiddleware mounts the service-wide middleware chain in order. Phase
// 0 wires correlation-ID (OBS-02) first, then tenant-context; see api/middleware.go.
func mountGlobalMiddleware(r chi.Router, config *HandlerConfig) {
	r.Use(correlationMiddleware(config.Logger))
	r.Use(TenantContext)
}

// mountProtectedRoutes wires the role-gated route group. It establishes the
// RequireRole wiring (TEN-03) plus a probe route so the gate is exercised by
// tests; real business routes arrive in later phases following this shape.
func mountProtectedRoutes(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(RequireRole("admin"))
		r.Get("/admin/ping", func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, map[string]string{"status": "admin-ok"})
		})
	})
}

// writeJSON writes status + a JSON-encoded body with the correct content type.
// It is the local response helper for Phase 0; a shared-http envelope helper
// (StandardResponse) arrives when domain handlers do.
func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
