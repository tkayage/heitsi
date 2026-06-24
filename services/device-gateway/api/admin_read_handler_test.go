package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// TestAdminRead is the two-tenant read-isolation proof for the admin list+detail API
// (ADMIN-02/03/05, threats T-08-01/02/03). It is the backend mirror of the frontend
// ADMIN-06 concurrent test. Two tenants each own one customer (+ a fleet) seeded via
// the OWNER pool (gateway.customers is RLS-free, fleets is FORCE RLS — both seeded by
// the owner). The admin Handler (RouteSetAdmin) is driven through the FULL middleware
// stack (TenantContext(HeaderAuthenticator) → RequireRole → the read handler under
// WithTenant) and asserts:
//
//   - operator with ?target_tenant_id=A sees ONLY A's rows; with =B ONLY B's (T-08-02 override)
//   - tenant-admin is PINNED to its own tenant regardless of any ?target_tenant_id (T-08-02 pin)
//   - GET /admin/customers/{A-id} under tenant B context → 404 (tenant_id predicate hides it, T-08-01)
//   - an empty tenant returns a JSON array `[]`, not null
//
// The read pool connects as the non-owner heitsi_app role, so the test is a genuine
// isolation proof: drop the tenant_id predicate from any read query and the operator
// override / cross-tenant-404 assertions FAIL (no RLS backstops the tenancy roots).
func TestAdminRead(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed admin read isolation test in -short mode")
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
	custA := seedAdminTenant(t, ctx, adminPool, tA, "Customer A")
	custB := seedAdminTenant(t, ctx, adminPool, tB, "Customer B")
	// A third tenant with NO customers proves the empty-list nil-guard returns `[]`.
	tEmpty := uuid.Must(uuid.NewV7())
	_, err = adminPool.Exec(ctx, "INSERT INTO gateway.tenants (id, name) VALUES ($1, $2)", tEmpty, "t-empty")
	require.NoError(t, err)

	router := Handler(&HandlerConfig{Pool: appPool, RouteSet: RouteSetAdmin})

	// listCustomerIDs issues GET /admin/customers as `who`/`role` (with an optional
	// ?target_tenant_id override) and returns the status + the set of customer ids.
	listCustomerIDs := func(who uuid.UUID, role, target string) (int, map[uuid.UUID]bool) {
		path := "/admin/customers"
		if target != "" {
			path += "?target_tenant_id=" + target
		}
		res := doAdmin(t, router, http.MethodGet, who, role, path, "")
		ids := map[uuid.UUID]bool{}
		if res.code == http.StatusOK {
			var rows []sqlc.GatewayCustomer
			require.NoError(t, json.Unmarshal(res.body, &rows))
			for _, row := range rows {
				ids[uuid.UUID(row.ID.Bytes)] = true
			}
		}
		return res.code, ids
	}

	// --- operator cross-tenant override (T-08-02): operator under tenant A targets A,
	// then B, and sees ONLY the targeted tenant's rows. ---
	code, ids := listCustomerIDs(tA, "operator", tA.String())
	require.Equal(t, http.StatusOK, code)
	require.True(t, ids[custA], "operator targeting A must see A's customer")
	require.False(t, ids[custB], "operator targeting A must NOT see B's customer (T-08-01)")

	code, ids = listCustomerIDs(tA, "operator", tB.String())
	require.Equal(t, http.StatusOK, code)
	require.True(t, ids[custB], "operator targeting B must see B's customer")
	require.False(t, ids[custA], "operator targeting B must NOT see A's customer (T-08-01)")

	// --- tenant-admin pin (T-08-02): a tenant-admin under A supplying ?target_tenant_id=B
	// is IGNORED — resolveTargetTenant pins it to its own tenant A. ---
	code, ids = listCustomerIDs(tA, "tenant-admin", tB.String())
	require.Equal(t, http.StatusOK, code)
	require.True(t, ids[custA], "tenant-admin is pinned to its own tenant A")
	require.False(t, ids[custB], "tenant-admin cannot override into tenant B (pinned, T-08-02)")

	// --- empty tenant returns a JSON array `[]`, not null ---
	res := doAdmin(t, router, http.MethodGet, tEmpty, "tenant-admin", "/admin/customers", "")
	require.Equal(t, http.StatusOK, res.code)
	require.Equal(t, "[]", trimJSON(res.body), "empty list must be [] not null")

	// --- cross-tenant detail GET → 404 (T-08-01): customer A requested under tenant B
	// context is hidden by the tenant_id predicate. ---
	res = doAdmin(t, router, http.MethodGet, tB, "tenant-admin", "/admin/customers/"+custA.String(), "")
	require.Equal(t, http.StatusNotFound, res.code, "tenant B must NOT read tenant A's customer (404, T-08-01)")

	// Positive control: tenant B reads its OWN customer detail.
	res = doAdmin(t, router, http.MethodGet, tB, "tenant-admin", "/admin/customers/"+custB.String(), "")
	require.Equal(t, http.StatusOK, res.code, "tenant B must read its own customer detail")
}

// TestAdminReadRoutesNotOnCustomerSet proves the /admin read routes mount ONLY on the
// admin BFF (T-08-03): the customer route set 404s GET /admin/customers — the handler is
// never reachable from a non-admin binary, mirroring TestAdminWriteRoutesNotOnCustomerSet.
func TestAdminReadRoutesNotOnCustomerSet(t *testing.T) {
	router := Handler(&HandlerConfig{RouteSet: RouteSetCustomer})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/admin/customers", http.NoBody)
	req.Header.Set("X-Tenant-ID", uuid.Must(uuid.NewV7()).String())
	req.Header.Set("X-Role", "operator")
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusNotFound, rec.Code, "admin read routes must not exist on the customer set")
}

// seedAdminTenant creates a tenant, one customer, and one fleet under that customer via
// the OWNER pool (gateway.customers is RLS-free, gateway.fleets accepts the owner's
// write). Returns the customer id so the caller can assert on it.
func seedAdminTenant(t *testing.T, ctx context.Context, adminPool *pgxpool.Pool, tenantID uuid.UUID, custName string) uuid.UUID {
	t.Helper()
	_, err := adminPool.Exec(ctx, "INSERT INTO gateway.tenants (id, name) VALUES ($1, $2)", tenantID, "t-"+tenantID.String()[:8])
	require.NoError(t, err)
	custID := uuid.Must(uuid.NewV7())
	_, err = adminPool.Exec(ctx, "INSERT INTO gateway.customers (id, tenant_id, name) VALUES ($1, $2, $3)", custID, tenantID, custName)
	require.NoError(t, err)
	fleetID := uuid.Must(uuid.NewV7())
	_, err = adminPool.Exec(ctx, "INSERT INTO gateway.fleets (id, tenant_id, customer_id, name) VALUES ($1, $2, $3, $4)", fleetID, tenantID, custID, "fleet-"+custName)
	require.NoError(t, err)
	return custID
}

// trimJSON returns the response body with surrounding whitespace (the json.Encoder's
// trailing newline) removed, so an empty list serializes to exactly "[]".
func trimJSON(b []byte) string {
	s := string(b)
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == ' ' || s[len(s)-1] == '\t' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	return s
}
