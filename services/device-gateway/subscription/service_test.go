package subscription

import (
	"context"
	"testing"

	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// TestFeatureEntitlement proves SUB-01/02: a tenant on Basic (no video) gets
// Check(video)=false while Check(gps_tracking)=true; a tenant on Enterprise gets
// Check(video)=true. Every read runs under the tenant's own WithTenant tx so FORCE
// RLS scopes the tenant_subscription row.
func TestFeatureEntitlement(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed subscription test in -short mode")
	}
	ctx := context.Background()
	appPool := migratedAppPool(t, ctx)

	svc := NewService()

	basicTenant := uuid.Must(uuid.NewV7())
	entTenant := uuid.Must(uuid.NewV7())
	assignPlan(t, ctx, appPool, basicTenant, "basic")
	assignPlan(t, ctx, appPool, entTenant, "enterprise")

	// Basic: gps yes, video no.
	require.True(t, checkAs(t, ctx, appPool, svc, basicTenant, FeatureGPSTracking),
		"Basic grants gps_tracking")
	require.False(t, checkAs(t, ctx, appPool, svc, basicTenant, FeatureVideo),
		"Basic does NOT grant video")

	// Enterprise: video yes.
	require.True(t, checkAs(t, ctx, appPool, svc, entTenant, FeatureVideo),
		"Enterprise grants video")

	// An unknown feature is deny-by-default even on Enterprise.
	require.False(t, checkAs(t, ctx, appPool, svc, entTenant, "telepathy"),
		"unknown feature is denied by default")

	// A tenant with no subscription is denied every feature.
	noSub := uuid.Must(uuid.NewV7())
	require.False(t, checkAs(t, ctx, appPool, svc, noSub, FeatureGPSTracking),
		"a tenant with no active plan is denied")
}

// TestLimits proves SUB-03: a usage count at/over the plan limit returns over-limit,
// under returns allowed; a NULL (unlimited) Enterprise limit is never over; and the
// notification volume limit counts the tenant's notification_request rows in-window.
func TestLimits(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed subscription test in -short mode")
	}
	ctx := context.Background()
	appPool := migratedAppPool(t, ctx)
	svc := NewService()

	basicTenant := uuid.Must(uuid.NewV7()) // max_vehicles=10, notif volume=100/day
	entTenant := uuid.Must(uuid.NewV7())   // max_vehicles=NULL (unlimited)
	assignPlan(t, ctx, appPool, basicTenant, "basic")
	assignPlan(t, ctx, appPool, entTenant, "enterprise")

	// Vehicle cap: under (9 < 10) allowed; at (10 >= 10) over; over (11) over.
	require.False(t, overVehicleAs(t, ctx, appPool, svc, basicTenant, 9), "9 < 10 is under the Basic cap")
	require.True(t, overVehicleAs(t, ctx, appPool, svc, basicTenant, 10), "10 >= 10 is at/over the Basic cap")
	require.True(t, overVehicleAs(t, ctx, appPool, svc, basicTenant, 11), "11 > 10 is over the Basic cap")

	// Enterprise unlimited vehicles: never over.
	require.False(t, overVehicleAs(t, ctx, appPool, svc, entTenant, 100000),
		"Enterprise has an unlimited (NULL) vehicle cap")

	// Notification volume: seed 100 requests in-window for basicTenant → at the cap.
	seedNotificationRequests(t, ctx, appPool, basicTenant, 100)
	require.True(t, overNotificationAs(t, ctx, appPool, svc, basicTenant),
		"100 requests reaches the Basic notification cap of 100")

	// A tenant under the cap is allowed.
	underTenant := uuid.Must(uuid.NewV7())
	assignPlan(t, ctx, appPool, underTenant, "basic")
	seedNotificationRequests(t, ctx, appPool, underTenant, 5)
	require.False(t, overNotificationAs(t, ctx, appPool, svc, underTenant),
		"5 requests is under the Basic notification cap")

	// Enterprise unlimited notifications: never over.
	seedNotificationRequests(t, ctx, appPool, entTenant, 5000)
	require.False(t, overNotificationAs(t, ctx, appPool, svc, entTenant),
		"Enterprise notification volume is unlimited (NULL)")
}

// TestEntitlementTenantScoped proves the core isolation guarantee (T-05-07): Check
// reads ONLY the calling tenant's plan. Tenant A is on Enterprise (video=true); tenant
// B is on Basic (video=false). Checking video under B's context returns false even
// though A's Enterprise plan grants it — A's tenant_subscription row is RLS-invisible
// to B. The read path runs as the NON-OWNER heitsi_app role so FORCE RLS is genuinely
// exercised.
func TestEntitlementTenantScoped(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed subscription test in -short mode")
	}
	ctx := context.Background()
	appPool := migratedAppPool(t, ctx)
	svc := NewService()

	tA := uuid.Must(uuid.NewV7())
	tB := uuid.Must(uuid.NewV7())
	assignPlan(t, ctx, appPool, tA, "enterprise") // video true
	assignPlan(t, ctx, appPool, tB, "basic")      // video false

	require.True(t, checkAs(t, ctx, appPool, svc, tA, FeatureVideo), "A on Enterprise sees video")
	require.False(t, checkAs(t, ctx, appPool, svc, tB, FeatureVideo),
		"B on Basic sees video=false — A's Enterprise plan is RLS-invisible to B")

	// And the resolved entitlements under B's context never expose A's plan code.
	var ent Entitlements
	var ok bool
	err := sharedconfig.WithTenant(ctx, appPool, tB, func(tx pgx.Tx) error {
		var gerr error
		ent, ok, gerr = svc.GetEntitlements(ctx, sqlc.New(tx), tB)
		return gerr
	})
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "basic", ent.PlanCode, "B resolves its OWN plan, never A's")
}

// --- helpers ---

// migratedAppPool boots a throwaway Postgres, migrates it, and returns a non-owner
// heitsi_app pool (so FORCE RLS is genuinely policed on every read_model access).
func migratedAppPool(t *testing.T, ctx context.Context) *pgxpool.Pool {
	t.Helper()
	adminDSN, appDSN := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)
	appPool, err := pgxpool.New(ctx, appDSN)
	require.NoError(t, err)
	t.Cleanup(appPool.Close)
	return appPool
}

// assignPlan upserts an active tenant_subscription for tenantID under its OWN
// WithTenant context (so the FORCE-RLS WITH CHECK admits it). plan_code references the
// seeded global subscription_plan catalog (migration 00016).
func assignPlan(t *testing.T, ctx context.Context, appPool *pgxpool.Pool, tenantID uuid.UUID, planCode string) {
	t.Helper()
	err := sharedconfig.WithTenant(ctx, appPool, tenantID, func(tx pgx.Tx) error {
		return sqlc.New(tx).UpsertTenantSubscription(ctx, sqlc.UpsertTenantSubscriptionParams{
			TenantID: pgUUID(tenantID),
			ID:       pgUUID(uuid.Must(uuid.NewV7())),
			PlanCode: planCode,
			Status:   "active",
		})
	})
	require.NoError(t, err)
}

// seedNotificationRequests inserts n notification_request rows for tenantID under its
// own WithTenant context (each a distinct alert id so the (tenant, alert, channel)
// unique index never collapses them). They count toward the notification volume limit.
func seedNotificationRequests(t *testing.T, ctx context.Context, appPool *pgxpool.Pool, tenantID uuid.UUID, n int) {
	t.Helper()
	err := sharedconfig.WithTenant(ctx, appPool, tenantID, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		for i := 0; i < n; i++ {
			rows, ierr := q.InsertNotificationRequest(ctx, sqlc.InsertNotificationRequestParams{
				TenantID: pgUUID(tenantID),
				ID:       pgUUID(uuid.Must(uuid.NewV7())),
				AlertID:  pgUUID(uuid.Must(uuid.NewV7())),
				Channel:  "email",
				Severity: "warning",
			})
			if ierr != nil {
				return ierr
			}
			require.EqualValues(t, 1, rows)
		}
		return nil
	})
	require.NoError(t, err)
}

func checkAs(t *testing.T, ctx context.Context, appPool *pgxpool.Pool, svc *Service, tenantID uuid.UUID, feature string) bool {
	t.Helper()
	var granted bool
	err := sharedconfig.WithTenant(ctx, appPool, tenantID, func(tx pgx.Tx) error {
		var cerr error
		granted, cerr = svc.Check(ctx, sqlc.New(tx), tenantID, feature)
		return cerr
	})
	require.NoError(t, err)
	return granted
}

func overVehicleAs(t *testing.T, ctx context.Context, appPool *pgxpool.Pool, svc *Service, tenantID uuid.UUID, count int64) bool {
	t.Helper()
	var over bool
	err := sharedconfig.WithTenant(ctx, appPool, tenantID, func(tx pgx.Tx) error {
		var oerr error
		over, oerr = svc.OverVehicleLimit(ctx, sqlc.New(tx), tenantID, count)
		return oerr
	})
	require.NoError(t, err)
	return over
}

func overNotificationAs(t *testing.T, ctx context.Context, appPool *pgxpool.Pool, svc *Service, tenantID uuid.UUID) bool {
	t.Helper()
	var over bool
	err := sharedconfig.WithTenant(ctx, appPool, tenantID, func(tx pgx.Tx) error {
		var oerr error
		over, oerr = svc.OverNotificationLimit(ctx, sqlc.New(tx), tenantID)
		return oerr
	})
	require.NoError(t, err)
	return over
}

func pgUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}
