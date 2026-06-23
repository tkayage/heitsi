package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
)

// TestRequireRole proves the thin RBAC gate (TEN-03 / threat T-00-08) under the
// AUTH-05 operator|tenant-admin|viewer vocabulary: a request whose context carries
// an allowed role passes (200); a disallowed role (operator/viewer on an admin-only
// gate, or the RETIRED "admin" string), and a missing role, are all rejected (403).
// The missing-role and retired-vocab cases are the critical elevation-of-privilege
// guards.
func TestRequireRole(t *testing.T) {
	// ok is the protected handler; it only runs if RequireRole admits the request.
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	guarded := RequireRole("tenant-admin")(ok)

	cases := []struct {
		name     string
		role     string
		hasRole  bool
		wantCode int
	}{
		{name: "tenant-admin passes", role: "tenant-admin", hasRole: true, wantCode: http.StatusOK},
		{name: "operator rejected on admin-only gate", role: "operator", hasRole: true, wantCode: http.StatusForbidden},
		{name: "viewer rejected", role: "viewer", hasRole: true, wantCode: http.StatusForbidden},
		{name: "retired admin role rejected", role: "admin", hasRole: true, wantCode: http.StatusForbidden},
		{name: "missing role rejected", hasRole: false, wantCode: http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/admin/ping", nil)
			if tc.hasRole {
				ctx := context.WithValue(req.Context(), roleKey{}, tc.role)
				req = req.WithContext(ctx)
			}
			rec := httptest.NewRecorder()
			guarded.ServeHTTP(rec, req)
			if rec.Code != tc.wantCode {
				t.Fatalf("role=%q hasRole=%v: got %d, want %d", tc.role, tc.hasRole, rec.Code, tc.wantCode)
			}
		})
	}
}

// TestTenantContext proves the tenant-context seam: a request carrying the
// X-Tenant-ID header exposes the resolved tenant_id via TenantFromContext, and a
// request lacking it leaves TenantFromContext reporting absence so a downstream
// handler can detect it.
func TestTenantContext(t *testing.T) {
	wantTenant := uuid.Must(uuid.NewV7())

	t.Run("resolves tenant from header", func(t *testing.T) {
		var gotID uuid.UUID
		var gotOK bool
		next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			gotID, gotOK = TenantFromContext(r.Context())
		})
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set(tenantHeader, wantTenant.String())
		TenantContext(HeaderAuthenticator{})(next).ServeHTTP(httptest.NewRecorder(), req)

		if !gotOK {
			t.Fatal("expected tenant context to be present")
		}
		if gotID != wantTenant {
			t.Fatalf("tenant id: got %s, want %s", gotID, wantTenant)
		}
	})

	t.Run("absent tenant is detectable", func(t *testing.T) {
		var gotOK bool
		next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			_, gotOK = TenantFromContext(r.Context())
		})
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		TenantContext(HeaderAuthenticator{})(next).ServeHTTP(httptest.NewRecorder(), req)

		if gotOK {
			t.Fatal("expected no tenant context when header absent")
		}
	})

	t.Run("role seam resolves alongside tenant", func(t *testing.T) {
		var gotRole string
		var gotOK bool
		next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			gotRole, gotOK = RoleFromContext(r.Context())
		})
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set(tenantHeader, uuid.Must(uuid.NewV7()).String())
		req.Header.Set(roleHeader, "tenant-admin")
		TenantContext(HeaderAuthenticator{})(next).ServeHTTP(httptest.NewRecorder(), req)

		if !gotOK || gotRole != "tenant-admin" {
			t.Fatalf("role from context: got %q (ok=%v), want tenant-admin", gotRole, gotOK)
		}
	})
}

// TestHeaderAuthenticator proves the Authenticator seam (BFF-02): HeaderAuthenticator
// resolves (tenantID, role, true) from well-formed X-Tenant-ID/X-Role headers and
// reports ok=false for an absent or malformed tenant header — yielding no tenant
// context downstream, exactly as the pre-refactor inline header read did.
func TestHeaderAuthenticator(t *testing.T) {
	auth := HeaderAuthenticator{}
	wantTenant := uuid.Must(uuid.NewV7())

	t.Run("valid headers resolve", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set(tenantHeader, wantTenant.String())
		req.Header.Set(roleHeader, "tenant-admin")
		id, role, ok := auth.Authenticate(req)
		if !ok {
			t.Fatal("expected ok=true for valid headers")
		}
		if id != wantTenant {
			t.Fatalf("tenant id: got %s, want %s", id, wantTenant)
		}
		if role != "tenant-admin" {
			t.Fatalf("role: got %q, want tenant-admin", role)
		}
	})

	t.Run("absent tenant header yields ok=false", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set(roleHeader, "tenant-admin")
		if _, _, ok := auth.Authenticate(req); ok {
			t.Fatal("expected ok=false when X-Tenant-ID absent")
		}
	})

	t.Run("malformed tenant header yields ok=false", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set(tenantHeader, "not-a-uuid")
		if _, _, ok := auth.Authenticate(req); ok {
			t.Fatal("expected ok=false when X-Tenant-ID is malformed")
		}
	})
}

// TestTenantContextViaAuthenticator proves the refactor wiring: TenantContext(auth)
// populates the SAME context keys TenantFromContext/RoleFromContext read, using a
// stub Authenticator (not the header path) — confirming the middleware delegates to
// the interface rather than reading headers inline. A future OIDCAuthenticator slots
// in here unchanged.
func TestTenantContextViaAuthenticator(t *testing.T) {
	wantTenant := uuid.Must(uuid.NewV7())
	auth := stubAuthenticator{tenantID: wantTenant, role: "operator", ok: true}

	var gotID uuid.UUID
	var gotRole string
	var gotTenantOK, gotRoleOK bool
	next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		gotID, gotTenantOK = TenantFromContext(r.Context())
		gotRole, gotRoleOK = RoleFromContext(r.Context())
	})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	TenantContext(auth)(next).ServeHTTP(httptest.NewRecorder(), req)

	if !gotTenantOK || gotID != wantTenant {
		t.Fatalf("tenant from context: got %s (ok=%v), want %s", gotID, gotTenantOK, wantTenant)
	}
	if !gotRoleOK || gotRole != "operator" {
		t.Fatalf("role from context: got %q (ok=%v), want operator", gotRole, gotRoleOK)
	}
}

// stubAuthenticator is a test Authenticator that returns fixed values without
// touching request headers, proving TenantContext delegates to the interface
// (the OIDCAuthenticator drop-in contract).
type stubAuthenticator struct {
	tenantID uuid.UUID
	role     string
	ok       bool
}

func (s stubAuthenticator) Authenticate(*http.Request) (uuid.UUID, string, bool) {
	return s.tenantID, s.role, s.ok
}

// TestCorrelationHeader proves OBS-02 end-to-end through the full Handler: a
// request flowing through the router (correlation-ID mounted first) responds
// with an X-Correlation-ID header, both echoing an inbound id and minting one
// when absent.
func TestCorrelationHeader(t *testing.T) {
	srv := Handler(&HandlerConfig{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Pool:   nil,
	})

	t.Run("mints a correlation id when absent", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if got := rec.Header().Get("X-Correlation-ID"); got == "" {
			t.Fatal("expected a minted X-Correlation-ID on the response")
		}
	})

	t.Run("echoes an inbound correlation id", func(t *testing.T) {
		const want = "trace-abc-123"
		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		req.Header.Set("X-Correlation-ID", want)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if got := rec.Header().Get("X-Correlation-ID"); got != want {
			t.Fatalf("X-Correlation-ID: got %q, want %q", got, want)
		}
	})
}

// TestRequireRoleThroughRouter proves the role gate is wired into the full
// Handler: with no role context the protected /admin/ping route returns 403,
// and with a tenant-admin role (via the X-Role seam header) it returns 200 — the
// /admin/ping gate is RequireRole("tenant-admin") under the AUTH-05 vocabulary.
func TestRequireRoleThroughRouter(t *testing.T) {
	srv := Handler(&HandlerConfig{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Pool:   nil,
	})

	t.Run("no role is forbidden", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/admin/ping", nil)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("got %d, want 403", rec.Code)
		}
	})

	t.Run("tenant-admin role passes", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/admin/ping", nil)
		// The role seam is now tenant-scoped: HeaderAuthenticator resolves a role
		// only alongside a valid tenant (a role without a tenant is meaningless —
		// RequireRole's own doc). Set both X-* headers so the tenant-admin identity
		// is well-formed, as a real caller always carries both.
		req.Header.Set(tenantHeader, uuid.Must(uuid.NewV7()).String())
		req.Header.Set(roleHeader, "tenant-admin")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("got %d, want 200", rec.Code)
		}
	})
}
