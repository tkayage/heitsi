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

	// The batch latest-locations route (PORTAL-02 / threats T-09-02, T-09-03): it
	// must be PRESENT on the customer set, ABSENT (404) on admin/gateway/mobile, and
	// resolve to VehicleLocations — NOT collide with /vehicles/{id}/location (a 400
	// from the {id} param parser would mean "locations" was parsed as an id).
	const batchLocationsPath = "/vehicles/locations"
	gateway := newHandler(RouteSetGateway)

	t.Run("customer exposes the batch locations route", func(t *testing.T) {
		got := probe(customer, http.MethodGet, batchLocationsPath)
		// 403 ⇒ mounted + role-gated and the static segment resolved (not the {id}
		// param route, which would 400). 404 ⇒ route absent; 400 ⇒ param collision.
		if got == http.StatusNotFound {
			t.Fatalf("customer must mount GET %s: got 404 (route absent)", batchLocationsPath)
		}
		if got == http.StatusBadRequest {
			t.Fatalf("GET %s resolved to the {id} param route (400): static route must be registered first", batchLocationsPath)
		}
		if got != http.StatusForbidden {
			t.Fatalf("customer GET %s: got %d, want 403 (mounted, role-gated, static-resolved)", batchLocationsPath, got)
		}
	})

	t.Run("admin/gateway/mobile 404 the batch locations route", func(t *testing.T) {
		for name, h := range map[string]http.Handler{"admin": admin, "gateway": gateway, "mobile": mobile} {
			if got := probe(h, http.MethodGet, batchLocationsPath); got != http.StatusNotFound {
				t.Fatalf("%s must NOT mount GET %s: got %d, want 404 (customer-set-only)", name, batchLocationsPath, got)
			}
		}
	})

	// The live-update SSE route (SSE-01 / threat T-09-08): it must be PRESENT on the
	// customer set (role-gated ⇒ 403 with no role context) and ABSENT (404) on
	// admin/gateway/mobile. A nil Hub is fine here — RequireRole runs before the
	// handler body, so a mounted route returns 403 before Events ever dereferences
	// the Hub.
	const eventsPath = "/events"

	t.Run("customer exposes the SSE events route", func(t *testing.T) {
		got := probe(customer, http.MethodGet, eventsPath)
		if got == http.StatusNotFound {
			t.Fatalf("customer must mount GET %s: got 404 (route absent)", eventsPath)
		}
		if got != http.StatusForbidden {
			t.Fatalf("customer GET %s: got %d, want 403 (mounted, role-gated)", eventsPath, got)
		}
	})

	t.Run("admin/gateway/mobile 404 the SSE events route", func(t *testing.T) {
		for name, h := range map[string]http.Handler{"admin": admin, "gateway": gateway, "mobile": mobile} {
			if got := probe(h, http.MethodGet, eventsPath); got != http.StatusNotFound {
				t.Fatalf("%s must NOT mount GET %s: got %d, want 404 (customer-set-only)", name, eventsPath, got)
			}
		}
	})
}
