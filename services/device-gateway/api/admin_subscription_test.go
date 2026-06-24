package api

import (
	"context"
	"net/http"
	"testing"

	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// TestAdminSubscriptionOutbox proves the MGMT-05 subscription-assignment round trip end
// to end through the admin Handler (RouteSetAdmin) against a real migrated Postgres:
//
//   - operator POSTs a subscription assignment for a target tenant → 200; afterwards a
//     gateway.tenant_subscription SOURCE row exists with the assigned plan_code (under
//     that tenant's WithTenant, FORCE RLS admits only its own rows).
//   - a gateway.outbox_event row with subject telemetry.subscription.assigned and the
//     matching tenant_id was emitted in the SAME tx (threat T-07-19 atomicity proof; the
//     subject is the server-side const, T-07-17).
//   - read_model.tenant_subscription has NO row written by the handler — the projector
//     is not running in the test, so a non-zero count could only come from a direct
//     read-model write. Zero rows is the success-criterion-#3 guard (T-07-16).
//   - a tenant-admin is forbidden (403) on this operator-only route (T-07-18).
func TestAdminSubscriptionOutbox(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed admin subscription test in -short mode")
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
	// Seed the target tenant (tenants carry no RLS this phase; FK from tenant_subscription
	// is the DB backstop, so the tenant row must exist or the assign would FK-violate).
	_, err = adminPool.Exec(ctx, "INSERT INTO gateway.tenants (id, name) VALUES ($1, $2)", tA, "t-"+tA.String()[:8])
	require.NoError(t, err)

	router := Handler(&HandlerConfig{Pool: appPool, RouteSet: RouteSetAdmin})

	// --- tenant-admin is forbidden on the operator-only route (T-07-18) ---
	res := doAdmin(t, router, http.MethodPost, tA, "tenant-admin", "/admin/subscriptions",
		`{"plan_code":"pro"}`)
	require.Equal(t, http.StatusForbidden, res.code, "tenant-admin must be forbidden on operator-only subscription assignment")

	// --- operator assigns a subscription for tenant A → 200 ---
	res = doAdmin(t, router, http.MethodPost, tA, "operator", "/admin/subscriptions",
		`{"plan_code":"pro"}`)
	require.Equal(t, http.StatusOK, res.code, "operator may assign a subscription plan")

	// The SOURCE-table and read-model assertions run under tenant A's WithTenant on the
	// app pool so FORCE RLS scopes reads to tenant A — exactly the tenant the handler
	// wrote under. (The outbox is read via the owner pool below: heitsi_app has INSERT
	// but NOT SELECT on gateway.outbox_event — only Debezium reads it, 00009.)
	werr := sharedconfig.WithTenant(ctx, appPool, tA, func(tx pgx.Tx) error {
		// (1) gateway.tenant_subscription SOURCE row exists with the assigned plan_code.
		var srcCount int
		if e := tx.QueryRow(ctx,
			"SELECT count(*) FROM gateway.tenant_subscription WHERE tenant_id=$1 AND plan_code='pro' AND status='active'", tA).Scan(&srcCount); e != nil {
			return e
		}
		require.Equal(t, 1, srcCount, "gateway.tenant_subscription source row exists for the target tenant")

		// (3) read_model.tenant_subscription was NOT written by the handler. The projector
		// is not running in this test, so any row here would be a direct read-model write
		// — success criterion #3 / T-07-16 guard.
		var rmCount int
		if e := tx.QueryRow(ctx,
			"SELECT count(*) FROM read_model.tenant_subscription WHERE tenant_id=$1", tA).Scan(&rmCount); e != nil {
			return e
		}
		require.Equal(t, 0, rmCount, "the handler must NOT write read_model.tenant_subscription directly (CDC-only)")
		return nil
	})
	require.NoError(t, werr, "post-assignment assertions under WithTenant must succeed")

	// (2) gateway.outbox_event row with the allow-listed subject + matching tenant_id was
	// emitted in the SAME tx as the source write — atomicity proof (T-07-19) and
	// server-side-subject proof (T-07-17). Read via the owner pool because heitsi_app has
	// no SELECT on outbox_event (mirrors the command outbox test).
	var outboxCount int
	require.NoError(t, adminPool.QueryRow(ctx,
		"SELECT count(*) FROM gateway.outbox_event WHERE tenant_id=$1 AND subject='telemetry.subscription.assigned'", tA).Scan(&outboxCount))
	require.Equal(t, 1, outboxCount, "a telemetry.subscription.assigned outbox row was emitted in the same tx as the source write")

	// --- CR-01: an operator assignment to an UNKNOWN (unseeded) tenant is rejected by
	// the gateway.tenant_subscription → gateway.tenants FK (23503 → 400), NOT silently
	// persisted as an orphan subscription. This exercises the handler's documented
	// "unknown target tenant → FK violation → 400" contract that the missing FK broke. ---
	unknown := uuid.Must(uuid.NewV7())
	res = doAdmin(t, router, http.MethodPost, tA, "operator", "/admin/subscriptions",
		`{"target_tenant_id":"`+unknown.String()+`","plan_code":"pro"}`)
	require.Equal(t, http.StatusBadRequest, res.code, "assigning to a non-existent tenant must be rejected (FK violation → 400), not 200")

	// No source row and no outbox row may exist for the phantom tenant — the failed
	// assign tx rolled back atomically (source write + outbox emit are one tx).
	var orphanOutbox int
	require.NoError(t, adminPool.QueryRow(ctx,
		"SELECT count(*) FROM gateway.outbox_event WHERE tenant_id=$1 AND subject='telemetry.subscription.assigned'", unknown).Scan(&orphanOutbox))
	require.Equal(t, 0, orphanOutbox, "no outbox row may be emitted for an unknown-tenant assignment")
	var orphanSrc int
	require.NoError(t, adminPool.QueryRow(ctx,
		"SELECT count(*) FROM gateway.tenant_subscription WHERE tenant_id=$1", unknown).Scan(&orphanSrc))
	require.Equal(t, 0, orphanSrc, "no source subscription row may be persisted for an unknown tenant")
}
