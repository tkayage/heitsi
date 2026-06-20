package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestHealth proves the liveness probe (OBS-01): GET /health returns 200 with
// {"status":"alive"} regardless of DB state. The Pool is left nil to show Health
// never touches the database.
func TestHealth(t *testing.T) {
	srv := healthRouter(&HandlerConfig{Pool: nil})

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /health: got status %d, want %d", rec.Code, http.StatusOK)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode /health body: %v", err)
	}
	if body["status"] != "alive" {
		t.Fatalf("GET /health: got status=%q, want %q", body["status"], "alive")
	}
}

// TestReadyDown proves the readiness-down path (OBS-01): GET /ready returns 503
// {"db":"down"} when the pool cannot ping. A nil pool models an unconfigured /
// unreachable database deterministically without Docker, so this case runs in
// -short mode.
func TestReadyDown(t *testing.T) {
	srv := healthRouter(&HandlerConfig{Pool: nil})

	req := httptest.NewRequest(http.MethodGet, "/ready", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET /ready (down): got status %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode /ready body: %v", err)
	}
	if body["db"] != "down" {
		t.Fatalf("GET /ready (down): got db=%q, want %q", body["db"], "down")
	}
	// The generic body must never leak the DSN (threat T-00-10).
	if _, leaked := body["dsn"]; leaked {
		t.Fatalf("GET /ready (down) leaked a dsn field")
	}
}

// TestReadyUp proves the readiness-up path (OBS-01): GET /ready returns 200
// {"status":"ready"} when a live pgxpool pings OK. It is gated behind the short
// flag via the testcontainers harness, so the quick suite needs no Docker.
func TestReadyUp(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed /ready up test in -short mode")
	}
	ctx := context.Background()
	adminDSN, _ := testsupport.StartPostgres(t)

	pool, err := pgxpool.New(ctx, adminDSN)
	if err != nil {
		t.Fatalf("create pool: %v", err)
	}
	defer pool.Close()

	srv := healthRouter(&HandlerConfig{Pool: pool})

	req := httptest.NewRequest(http.MethodGet, "/ready", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /ready (up): got status %d, want %d", rec.Code, http.StatusOK)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode /ready body: %v", err)
	}
	if body["status"] != "ready" {
		t.Fatalf("GET /ready (up): got status=%q, want %q", body["status"], "ready")
	}
}
