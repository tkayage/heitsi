package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/heitsi/heitsi/services/device-gateway/subscription"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// TestEntitlementCheck proves GET /entitlements is the tenant-scoped thin wrapper of
// the subscription lib (SUB-04, threat T-05-07). Tenant A is on Enterprise (video=true),
// tenant B on Basic (video=false). Driving the handler via httptest with
// X-Tenant-ID/X-Role: A sees its Enterprise entitlements (video true), B sees its Basic
// entitlements (video false) — A's plan is RLS-invisible to B. A tenant with no plan
// gets an empty-entitlements 200; no tenant context is forbidden. All access is via the
// NON-OWNER heitsi_app pool so FORCE RLS is genuinely exercised.
func TestEntitlementCheck(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed entitlement API test in -short mode")
	}
	ctx := context.Background()

	adminDSN, appDSN := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)

	appPool, err := pgxpool.New(ctx, appDSN)
	require.NoError(t, err)
	t.Cleanup(appPool.Close)

	tA := uuid.Must(uuid.NewV7())
	tB := uuid.Must(uuid.NewV7())
	seedSubscription(t, ctx, appPool, tA, "enterprise")
	seedSubscription(t, ctx, appPool, tB, "basic")

	router := Handler(&HandlerConfig{Pool: appPool})

	// Tenant A: Enterprise → video granted.
	respA := doJSON(t, router, tA, "/entitlements")
	require.Equal(t, http.StatusOK, respA.code)
	var entA subscription.Entitlements
	require.NoError(t, json.Unmarshal(respA.body, &entA))
	require.Equal(t, "enterprise", entA.PlanCode, "A resolves its own Enterprise plan")
	require.True(t, entA.Video, "Enterprise grants video")

	// Tenant B: Basic → video denied; A's Enterprise plan is RLS-invisible to B.
	respB := doJSON(t, router, tB, "/entitlements")
	require.Equal(t, http.StatusOK, respB.code)
	var entB subscription.Entitlements
	require.NoError(t, json.Unmarshal(respB.body, &entB))
	require.Equal(t, "basic", entB.PlanCode, "B resolves its OWN Basic plan, never A's")
	require.False(t, entB.Video, "Basic does NOT grant video")

	// A tenant with no subscription gets an empty-entitlements 200 (deny-by-default).
	noSub := uuid.Must(uuid.NewV7())
	respNone := doJSON(t, router, noSub, "/entitlements")
	require.Equal(t, http.StatusOK, respNone.code)
	var entNone subscription.Entitlements
	require.NoError(t, json.Unmarshal(respNone.body, &entNone))
	require.Empty(t, entNone.PlanCode, "no plan ⇒ empty plan code")
	require.False(t, entNone.Video, "no plan ⇒ no features")

	// No tenant context → forbidden.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/entitlements", nil)
	req.Header.Set("X-Role", "tenant-admin")
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusForbidden, rec.Code, "no tenant context → forbidden")
}

// seedSubscription upserts an active tenant_subscription for tenantID under its OWN
// WithTenant context (so the FORCE-RLS WITH CHECK admits it). plan_code references the
// seeded global subscription_plan catalog (migration 00016).
func seedSubscription(t *testing.T, ctx context.Context, appPool *pgxpool.Pool, tenantID uuid.UUID, planCode string) {
	t.Helper()
	err := sharedconfig.WithTenant(ctx, appPool, tenantID, func(tx pgx.Tx) error {
		return sqlc.New(tx).UpsertTenantSubscription(ctx, sqlc.UpsertTenantSubscriptionParams{
			TenantID: pgtype.UUID{Bytes: tenantID, Valid: true},
			ID:       pgtype.UUID{Bytes: uuid.Must(uuid.NewV7()), Valid: true},
			PlanCode: planCode,
			Status:   "active",
		})
	})
	require.NoError(t, err)
}
