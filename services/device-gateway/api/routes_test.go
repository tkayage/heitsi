package api

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestRouteSetMounts is the per-BFF route-presence proof (BFF-01): building a
// Handler per RouteSet and probing the router proves admin alone exposes the
// command-write route while customer and mobile 404 it, and that mobile exposes
// its two read-model endpoints. It needs no DB (Pool=nil) — we never reach a
// handler body; we distinguish MOUNTED-but-role-gated (chi runs RequireRole →
// 403/401 since the request carries no role context) from NOT-MOUNTED (chi's
// router returns 404 before any middleware/handler). 403 ⇒ route present;
// 404 ⇒ route absent.
func TestRouteSetMounts(t *testing.T) {
	newHandler := func(rs RouteSet) http.Handler {
		return Handler(&HandlerConfig{
			Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
			Pool:     nil,
			RouteSet: rs,
		})
	}

	// probe issues a request with NO role/tenant headers and returns the status.
	// A mounted route is RequireRole-gated → 403 (never 404); an unmounted route
	// → 404 from the router itself.
	probe := func(h http.Handler, method, path string) int {
		req := httptest.NewRequest(method, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}

	const commandPath = "/devices/00000000-0000-0000-0000-000000000000/commands"
	const locationPath = "/vehicles/00000000-0000-0000-0000-000000000000/location"

	admin := newHandler(RouteSetAdmin)
	customer := newHandler(RouteSetCustomer)
	mobile := newHandler(RouteSetMobile)

	t.Run("admin exposes the command-write route", func(t *testing.T) {
		// Mounted + admin-gated: no role context ⇒ 403 (NOT 404).
		if got := probe(admin, http.MethodPost, commandPath); got == http.StatusNotFound {
			t.Fatalf("admin must mount POST %s: got 404 (route absent)", commandPath)
		} else if got != http.StatusForbidden {
			t.Fatalf("admin POST commands: got %d, want 403 (mounted, role-gated)", got)
		}
	})

	t.Run("customer 404s the command-write route", func(t *testing.T) {
		if got := probe(customer, http.MethodPost, commandPath); got != http.StatusNotFound {
			t.Fatalf("customer must NOT mount POST %s: got %d, want 404", commandPath, got)
		}
	})

	t.Run("mobile 404s the command-write route", func(t *testing.T) {
		if got := probe(mobile, http.MethodPost, commandPath); got != http.StatusNotFound {
			t.Fatalf("mobile must NOT mount POST %s: got %d, want 404", commandPath, got)
		}
	})

	t.Run("mobile exposes live location and alert feed", func(t *testing.T) {
		if got := probe(mobile, http.MethodGet, locationPath); got == http.StatusNotFound {
			t.Fatalf("mobile must mount GET %s: got 404 (route absent)", locationPath)
		} else if got != http.StatusForbidden {
			t.Fatalf("mobile GET location: got %d, want 403 (mounted, role-gated)", got)
		}
		if got := probe(mobile, http.MethodGet, "/alerts"); got == http.StatusNotFound {
			t.Fatalf("mobile must mount GET /alerts: got 404 (route absent)")
		} else if got != http.StatusForbidden {
			t.Fatalf("mobile GET /alerts: got %d, want 403 (mounted, role-gated)", got)
		}
	})

	t.Run("customer exposes tracking and alerts (read-only)", func(t *testing.T) {
		if got := probe(customer, http.MethodGet, locationPath); got == http.StatusNotFound {
			t.Fatalf("customer must mount GET %s: got 404 (route absent)", locationPath)
		} else if got != http.StatusForbidden {
			t.Fatalf("customer GET location: got %d, want 403 (mounted, role-gated)", got)
		}
	})
}
