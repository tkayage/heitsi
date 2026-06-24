package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
)

// reqWithTenantRole builds a request whose context carries the given tenant + role,
// mirroring what the TenantContext middleware populates from a verified claim.
func reqWithTenantRole(t *testing.T, tenantID uuid.UUID, role, body string) *http.Request {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/admin/fleets", http.NoBody)
	if body != "" {
		r = httptest.NewRequest(http.MethodPost, "/admin/fleets", strings.NewReader(body))
	}
	ctx := context.WithValue(r.Context(), tenantKey{}, tenantID)
	if role != "" {
		ctx = context.WithValue(ctx, roleKey{}, role)
	}
	return r.WithContext(ctx)
}

// TestResolveTargetTenant_TenantAdminPinned proves a tenant-admin is ALWAYS pinned to
// its own TenantFromContext — a target_tenant_id in the body is ignored (T-07-10).
func TestResolveTargetTenant_TenantAdminPinned(t *testing.T) {
	own := uuid.Must(uuid.NewV7())
	foreign := uuid.Must(uuid.NewV7())
	r := reqWithTenantRole(t, own, "tenant-admin", "")
	got, ok := resolveTargetTenant(r, foreign)
	require.True(t, ok)
	require.Equal(t, own, got, "tenant-admin must be pinned to own tenant, never the foreign target")
}

// TestResolveTargetTenant_OperatorOverride proves an operator may target a foreign tenant.
func TestResolveTargetTenant_OperatorOverride(t *testing.T) {
	own := uuid.Must(uuid.NewV7())
	foreign := uuid.Must(uuid.NewV7())
	r := reqWithTenantRole(t, own, "operator", "")
	got, ok := resolveTargetTenant(r, foreign)
	require.True(t, ok)
	require.Equal(t, foreign, got, "operator may override the target tenant")
}

// TestResolveTargetTenant_OperatorNoOverride proves an operator with no target falls back
// to its own tenant (uuid.Nil target = "not supplied").
func TestResolveTargetTenant_OperatorNoOverride(t *testing.T) {
	own := uuid.Must(uuid.NewV7())
	r := reqWithTenantRole(t, own, "operator", "")
	got, ok := resolveTargetTenant(r, uuid.Nil)
	require.True(t, ok)
	require.Equal(t, own, got)
}

// TestResolveTargetTenant_NoContext proves a missing tenant context yields not-ok.
func TestResolveTargetTenant_NoContext(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/admin/fleets", http.NoBody)
	_, ok := resolveTargetTenant(r, uuid.Nil)
	require.False(t, ok, "no tenant context → not ok (handler returns forbidden)")
}

// TestMapWriteError proves the pg-error → HTTP status mapping (T-07: 23505→409, 23503→400).
func TestMapWriteError(t *testing.T) {
	require.Equal(t, 0, mapWriteError(nil), "nil → no error status")
	require.Equal(t, http.StatusConflict, mapWriteError(&pgconn.PgError{Code: "23505"}))
	require.Equal(t, http.StatusBadRequest, mapWriteError(&pgconn.PgError{Code: "23503"}))
	require.Equal(t, http.StatusInternalServerError, mapWriteError(pgx.ErrTxClosed))
}
