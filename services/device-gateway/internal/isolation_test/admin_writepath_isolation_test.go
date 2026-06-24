// Package isolation_test also holds Phase 7's gating proof (MGMT-07 / success
// criterion #5): a cross-tenant WRITE to a gateway management table is rejected by
// the DATABASE, not just the app layer. Where TestTenantIsolation proves READ
// isolation on read_model rows, TestAdminWritePathIsolation proves WRITE isolation
// on the gateway source tables that migration 00021 newly put under
// FORCE ROW LEVEL SECURITY WITH CHECK (fleets/vehicles/devices/users +
// tenant_subscription). gateway.fleets is the representative table under test.
package isolation_test

import (
	"context"
	"testing"

	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// TestAdminWritePathIsolation proves migration 00021's RLS WITH CHECK on
// gateway.fleets rejects a cross-tenant write at the DATABASE layer.
//
// Every policed write connects as the NON-OWNER heitsi_app role (appDSN): FORCE ROW
// LEVEL SECURITY still lets a BYPASSRLS/owner role through, so the proof is only
// genuine when the ordinary application role drives it (RESEARCH Pitfall / threat
// T-07-03). Tenancy roots (gateway.tenants/customers) are seeded as the owner
// (adminPool) — they carry NO RLS this phase and are the parents the composite FK on
// gateway.fleets requires.
//
// Four behaviors asserted:
//  1. Own-tenant INSERT under tenant A's WithTenant(appPool) succeeds (WITH CHECK admits it).
//  2. Cross-tenant INSERT (tenant B context, carrying tenant A's tenant_id) is rejected
//     by WITH CHECK — the row never lands.
//  3. Cross-tenant UPDATE (tenant B context targeting tenant A's row) affects 0 rows —
//     the USING clause hides the row; the UPDATE itself does not error.
//  4. A context-less INSERT (no app.tenant_id) is rejected — fail-closed, NULL never matches.
func TestAdminWritePathIsolation(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed isolation test in -short mode")
	}
	ctx := context.Background()

	adminDSN, appDSN := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)

	// Owner pool: seed tenancy roots (gateway.tenants/customers — no RLS, D-09 root exception).
	adminPool, err := pgxpool.New(ctx, adminDSN)
	require.NoError(t, err)
	defer adminPool.Close()

	// Non-owner app pool: ALL policed gateway.fleets writes go through this role so
	// FORCE RLS WITH CHECK is genuinely exercised.
	appPool, err := pgxpool.New(ctx, appDSN)
	require.NoError(t, err)
	defer appPool.Close()

	tA := uuid.Must(uuid.NewV7())
	tB := uuid.Must(uuid.NewV7())

	// Seed both tenants and a customer per tenant (the composite FK parent that
	// gateway.fleets (customer_id, tenant_id) requires). Owner path, no RLS.
	custA := seedTenantWithCustomer(t, ctx, adminPool, tA)
	custB := seedTenantWithCustomer(t, ctx, adminPool, tB)
	_ = custB // tenant B's customer exists so the FK is never the reason a B-context write fails.

	// (1) Own-tenant INSERT under tenant A succeeds — WITH CHECK admits a row whose
	// tenant_id matches app.tenant_id.
	fleetA := uuid.Must(uuid.NewV7())
	err = sharedconfig.WithTenant(ctx, appPool, tA, func(tx pgx.Tx) error {
		_, ierr := tx.Exec(ctx,
			"INSERT INTO gateway.fleets (id, tenant_id, customer_id, name) VALUES ($1, $2, $3, $4)",
			pgUUID(fleetA), pgUUID(tA), pgUUID(custA), "fleet-A")
		return ierr
	})
	require.NoError(t, err, "own-tenant INSERT must be admitted by WITH CHECK")

	// (2) Cross-tenant INSERT: under tenant B's context, try to write a fleet row
	// carrying tenant A's tenant_id. WITH CHECK rejects it — the new-row image does
	// not match app.tenant_id (=B). The INSERT raises a row-level-security violation
	// (SQLSTATE 42501), which aborts the tx; we return that error so WithTenant rolls
	// back cleanly, then assert on the surfaced error outside the tx.
	foreignFleet := uuid.Must(uuid.NewV7())
	werr := sharedconfig.WithTenant(ctx, appPool, tB, func(tx pgx.Tx) error {
		_, ierr := tx.Exec(ctx,
			"INSERT INTO gateway.fleets (id, tenant_id, customer_id, name) VALUES ($1, $2, $3, $4)",
			pgUUID(foreignFleet), pgUUID(tA), pgUUID(custA), "fleet-foreign")
		return ierr
	})
	require.Error(t, werr, "cross-tenant INSERT must be rejected by RLS WITH CHECK")

	// Confirm the rejected row never landed (read tenant A's own context).
	err = sharedconfig.WithTenant(ctx, appPool, tA, func(tx pgx.Tx) error {
		var count int
		qerr := tx.QueryRow(ctx,
			"SELECT count(*) FROM gateway.fleets WHERE id = $1", pgUUID(foreignFleet)).Scan(&count)
		require.NoError(t, qerr)
		require.Equal(t, 0, count, "the cross-tenant INSERT must not have persisted")
		return nil
	})
	require.NoError(t, err)

	// (3) Cross-tenant UPDATE: tenant B tries to UPDATE tenant A's fleet by id WITHOUT
	// a tenant predicate. The USING clause hides tenant A's row from tenant B, so the
	// UPDATE matches nothing — RLS governs writes, not just reads. The UPDATE itself
	// does not error (RLS hides rows, it does not raise).
	err = sharedconfig.WithTenant(ctx, appPool, tB, func(tx pgx.Tx) error {
		tag, uerr := tx.Exec(ctx,
			"UPDATE gateway.fleets SET name = 'hijacked' WHERE id = $1", pgUUID(fleetA))
		require.NoError(t, uerr, "the cross-tenant UPDATE itself must not error (RLS hides, not raises)")
		require.EqualValues(t, 0, tag.RowsAffected(), "tenant B must not UPDATE tenant A's fleet")
		return nil
	})
	require.NoError(t, err)

	// Confirm tenant A's fleet name is untouched by the blocked cross-tenant UPDATE.
	err = sharedconfig.WithTenant(ctx, appPool, tA, func(tx pgx.Tx) error {
		var name string
		qerr := tx.QueryRow(ctx,
			"SELECT name FROM gateway.fleets WHERE id = $1", pgUUID(fleetA)).Scan(&name)
		require.NoError(t, qerr, "tenant A must still read its own fleet")
		require.Equal(t, "fleet-A", name, "tenant A's fleet must be unchanged")
		return nil
	})
	require.NoError(t, err)

	// (4) Context-less INSERT (no app.tenant_id set): fail-closed. The policy sees
	// tenant_id = NULL, which is never true, so the write is rejected. Run directly on
	// a pooled connection WITHOUT WithTenant so app.tenant_id is unset.
	conn, err := appPool.Acquire(ctx)
	require.NoError(t, err)
	defer conn.Release()
	_, err = conn.Exec(ctx,
		"INSERT INTO gateway.fleets (id, tenant_id, customer_id, name) VALUES ($1, $2, $3, $4)",
		pgUUID(uuid.Must(uuid.NewV7())), pgUUID(tA), pgUUID(custA), "fleet-no-context")
	require.Error(t, err, "a context-less write must be rejected (fail-closed, NULL tenant never matches)")
}

// seedTenantWithCustomer inserts a tenant and one customer under it as the OWNER
// (gateway.tenants/customers carry no RLS — operator-managed tenancy roots). Returns
// the customer id, the composite-FK parent that a gateway.fleets row needs.
func seedTenantWithCustomer(
	t *testing.T, ctx context.Context, adminPool *pgxpool.Pool, tenantID uuid.UUID,
) uuid.UUID {
	t.Helper()

	_, err := adminPool.Exec(ctx,
		"INSERT INTO gateway.tenants (id, name) VALUES ($1, $2)",
		tenantID, "tenant-"+tenantID.String())
	require.NoError(t, err)

	customerID := uuid.Must(uuid.NewV7())
	_, err = adminPool.Exec(ctx,
		"INSERT INTO gateway.customers (id, tenant_id, name) VALUES ($1, $2, $3)",
		customerID, tenantID, "customer-"+customerID.String())
	require.NoError(t, err)

	return customerID
}
