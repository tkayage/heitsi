package api

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// doAdmin drives a JSON request through the admin router with the X-Tenant-ID/X-Role
// seam headers (the default HeaderAuthenticator resolves them into the tenant+role
// context the real OIDCAuthenticator supplies in prod). Empty body sends no payload.
func doAdmin(t *testing.T, router http.Handler, method string, tenantID uuid.UUID, role, path, body string) jsonResp {
	t.Helper()
	rec := httptest.NewRecorder()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, http.NoBody)
	} else {
		req = httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("X-Tenant-ID", tenantID.String())
	req.Header.Set("X-Role", role)
	router.ServeHTTP(rec, req)
	return jsonResp{code: rec.Code, body: rec.Body.Bytes()}
}

// TestAdminWriteRoutes exercises the role-gated /admin entity-CRUD write API end to
// end through the admin Handler (RouteSetAdmin) against a real migrated Postgres:
//
//   - role gating (T-07-11): viewer is forbidden on every write; a tenant-admin is
//     403 on the operator-only POST /admin/customers but 201 on POST /admin/fleets for
//     its OWN tenant.
//   - operator cross-tenant override (T-07-10): an operator (authenticated under
//     tenant A) creates a fleet for tenant B by supplying target_tenant_id — 201, and
//     the row lands under tenant B (the RLS WITH CHECK admitted it).
//   - validation: a malformed body → 400.
//   - conflict: a duplicate user create (UNIQUE(tenant_id,email)) → 409.
//   - device register-by-serial idempotency: first register → 201, replay → 409.
func TestAdminWriteRoutes(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed admin write-route test in -short mode")
	}
	ctx := context.Background()

	adminDSN, appDSN := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)

	adminPool, err := pgxpool.New(ctx, adminDSN)
	require.NoError(t, err)
	t.Cleanup(adminPool.Close)
	appPool, err := pgxpool.New(ctx, appDSN)
	require.NoError(t, err)
	t.Cleanup(appPool.Close)

	tA := uuid.Must(uuid.NewV7())
	tB := uuid.Must(uuid.NewV7())
	// Seed both tenants + a customer per tenant (the composite-FK parent fleets need).
	// Owner path (adminPool): tenants/customers carry no RLS this phase.
	custA := uuid.Must(uuid.NewV7())
	custB := uuid.Must(uuid.NewV7())
	for _, s := range []struct {
		tenant, cust uuid.UUID
	}{{tA, custA}, {tB, custB}} {
		_, err = adminPool.Exec(ctx, "INSERT INTO gateway.tenants (id, name) VALUES ($1, $2)", s.tenant, "t-"+s.tenant.String()[:8])
		require.NoError(t, err)
		_, err = adminPool.Exec(ctx, "INSERT INTO gateway.customers (id, tenant_id, name) VALUES ($1, $2, $3)", s.cust, s.tenant, "cust")
		require.NoError(t, err)
	}

	router := Handler(&HandlerConfig{Pool: appPool, RouteSet: RouteSetAdmin})

	// --- viewer is forbidden on a write (T-07-11) ---
	res := doAdmin(t, router, http.MethodPost, tA, "viewer", "/admin/fleets",
		`{"customer_id":"`+custA.String()+`","name":"F"}`)
	require.Equal(t, http.StatusForbidden, res.code, "viewer must be forbidden on every write")

	// --- tenant-admin: 403 on operator-only customer create ---
	res = doAdmin(t, router, http.MethodPost, tA, "tenant-admin", "/admin/customers", `{"name":"C"}`)
	require.Equal(t, http.StatusForbidden, res.code, "tenant-admin cannot create a customer (operator-only)")

	// --- tenant-admin: 201 on a fleet for its OWN tenant ---
	res = doAdmin(t, router, http.MethodPost, tA, "tenant-admin", "/admin/fleets",
		`{"customer_id":"`+custA.String()+`","name":"Fleet A"}`)
	require.Equal(t, http.StatusCreated, res.code, "tenant-admin may create a fleet for its own tenant")

	// --- operator cross-tenant override (T-07-10): operator under tenant A creates a
	// fleet for tenant B via target_tenant_id; the row lands under tenant B. ---
	res = doAdmin(t, router, http.MethodPost, tA, "operator", "/admin/fleets",
		`{"target_tenant_id":"`+tB.String()+`","customer_id":"`+custB.String()+`","name":"Fleet B"}`)
	require.Equal(t, http.StatusCreated, res.code, "operator may create a fleet for a foreign tenant")
	var bCount int
	var fleetBID uuid.UUID
	require.NoError(t, adminPool.QueryRow(ctx,
		"SELECT count(*) FROM gateway.fleets WHERE tenant_id=$1 AND name='Fleet B'", tB).Scan(&bCount))
	require.Equal(t, 1, bCount, "operator's cross-tenant fleet landed under tenant B")
	require.NoError(t, adminPool.QueryRow(ctx,
		"SELECT id FROM gateway.fleets WHERE tenant_id=$1 AND name='Fleet B'", tB).Scan(&fleetBID))

	// --- WR-01: operator cross-tenant override is symmetric on the UPDATE path. The
	// operator (authenticated under tenant A) renames the foreign-tenant Fleet B by
	// supplying ?target_tenant_id=B; without the override the RLS USING clause hides the
	// row and the PATCH would spuriously 404. With it, the update lands under tenant B. ---
	res = doAdmin(t, router, http.MethodPatch, tA, "operator",
		"/admin/fleets/"+fleetBID.String()+"?target_tenant_id="+tB.String(),
		`{"name":"Fleet B Renamed"}`)
	require.Equal(t, http.StatusOK, res.code, "operator may update a foreign-tenant fleet via target_tenant_id override")
	var renamed int
	require.NoError(t, adminPool.QueryRow(ctx,
		"SELECT count(*) FROM gateway.fleets WHERE tenant_id=$1 AND id=$2 AND name='Fleet B Renamed'", tB, fleetBID).Scan(&renamed))
	require.Equal(t, 1, renamed, "the operator's cross-tenant rename landed under tenant B")

	// A tenant-admin authenticated under tenant A may NOT use the override to reach Fleet
	// B — resolveTargetTenant pins a non-operator to its own tenant, so the row stays
	// invisible (RLS) and the update is a 404. Proves the override is operator-only.
	res = doAdmin(t, router, http.MethodPatch, tA, "tenant-admin",
		"/admin/fleets/"+fleetBID.String()+"?target_tenant_id="+tB.String(),
		`{"name":"Hijack"}`)
	require.Equal(t, http.StatusNotFound, res.code, "tenant-admin cannot override into a foreign tenant — pinned to its own (404)")

	// --- malformed body → 400 ---
	res = doAdmin(t, router, http.MethodPost, tA, "tenant-admin", "/admin/fleets", `{not json`)
	require.Equal(t, http.StatusBadRequest, res.code, "malformed body → 400")

	// --- duplicate user create → 409 (UNIQUE(tenant_id,email)) ---
	res = doAdmin(t, router, http.MethodPost, tA, "tenant-admin", "/admin/users",
		`{"email":"u@example.com","role":"viewer"}`)
	require.Equal(t, http.StatusCreated, res.code, "first user create → 201")
	res = doAdmin(t, router, http.MethodPost, tA, "tenant-admin", "/admin/users",
		`{"email":"u@example.com","role":"viewer"}`)
	require.Equal(t, http.StatusConflict, res.code, "duplicate user (same tenant+email) → 409")

	// --- device register-by-serial idempotency (operator-only): first → 201, replay → 409 ---
	res = doAdmin(t, router, http.MethodPost, tA, "operator", "/admin/devices",
		`{"serial":"017026293159"}`)
	require.Equal(t, http.StatusCreated, res.code, "first register-by-serial → 201")
	res = doAdmin(t, router, http.MethodPost, tA, "operator", "/admin/devices",
		`{"serial":"017026293159"}`)
	require.Equal(t, http.StatusConflict, res.code, "replayed register of the same serial → 409 (idempotent ON CONFLICT)")
}

// TestAdminWriteRoutesNotOnCustomerSet proves the /admin write routes mount ONLY on the
// admin BFF (T-07-15): the customer route set 404s a POST /admin/fleets — the handler
// is never reachable from a non-admin binary.
func TestAdminWriteRoutesNotOnCustomerSet(t *testing.T) {
	router := Handler(&HandlerConfig{RouteSet: RouteSetCustomer})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/admin/fleets", bytes.NewBufferString(`{"name":"x"}`))
	req.Header.Set("X-Tenant-ID", uuid.Must(uuid.NewV7()).String())
	req.Header.Set("X-Role", "operator")
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusNotFound, rec.Code, "admin write routes must not exist on the customer set")
}
