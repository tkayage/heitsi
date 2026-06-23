package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// TestHealthReadAPI proves GET /devices/:id/health is tenant-isolated under FORCE RLS
// (DH-02, ROADMAP criterion #5 read side). Two tenants each seed their own device_health
// snapshot under their OWN WithTenant context; driving the handler via httptest with
// X-Tenant-ID/X-Role, tenant A reads its OWN snapshot (200) but tenant B's device id under
// tenant A returns 404 (RLS hides the cross-tenant row). The handler carries no explicit
// tenant filter — FORCE RLS is the sole gate. All access is via the NON-OWNER heitsi_app
// pool so RLS is genuinely exercised.
func TestHealthReadAPI(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed device-health read-API test in -short mode")
	}
	ctx := context.Background()

	adminDSN, appDSN := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)

	appPool, err := pgxpool.New(ctx, appDSN)
	require.NoError(t, err)
	t.Cleanup(appPool.Close)

	tA := uuid.Must(uuid.NewV7())
	tB := uuid.Must(uuid.NewV7())
	deviceA := seedHealth(t, ctx, appPool, tA, "fixed", "connected", "MC105-vA")
	deviceB := seedHealth(t, ctx, appPool, tB, "no-fix", "offline", "MC105-vB")

	router := Handler(&HandlerConfig{Pool: appPool})

	// Tenant A reads its OWN device snapshot → 200 with the reported fields.
	respA := doJSON(t, router, tA, "/devices/"+deviceA.String()+"/health")
	require.Equal(t, http.StatusOK, respA.code, "tenant A reads its own device health → 200")
	var snapA sqlc.ReadModelDeviceHealth
	require.NoError(t, json.Unmarshal(respA.body, &snapA))
	require.Equal(t, deviceA, uuid.UUID(snapA.DeviceID.Bytes))
	require.Equal(t, tA, uuid.UUID(snapA.TenantID.Bytes), "no cross-tenant snapshot leaks to A")
	require.True(t, snapA.Online)
	require.NotNil(t, snapA.GpsStatus)
	require.Equal(t, "fixed", *snapA.GpsStatus)
	require.NotNil(t, snapA.FirmwareVersion)
	require.Equal(t, "MC105-vA", *snapA.FirmwareVersion)

	// The CORE cross-tenant assertion: tenant A reads tenant B's device id → 404 (RLS
	// hides it), even though the row exists for tenant B.
	cross := doJSON(t, router, tA, "/devices/"+deviceB.String()+"/health")
	require.Equal(t, http.StatusNotFound, cross.code, "cross-tenant device id hidden by RLS → 404")

	// Tenant B reads its OWN device snapshot → 200 (proves the row really exists; the
	// 404 above is isolation, not absence).
	respB := doJSON(t, router, tB, "/devices/"+deviceB.String()+"/health")
	require.Equal(t, http.StatusOK, respB.code, "tenant B reads its own device health → 200")
	var snapB sqlc.ReadModelDeviceHealth
	require.NoError(t, json.Unmarshal(respB.body, &snapB))
	require.Equal(t, "MC105-vB", *snapB.FirmwareVersion)

	// An unknown device id under a valid tenant → 404 (no snapshot).
	missing := doJSON(t, router, tA, "/devices/"+uuid.Must(uuid.NewV7()).String()+"/health")
	require.Equal(t, http.StatusNotFound, missing.code, "unknown device id → 404")

	// A malformed device id → 400.
	bad := doJSON(t, router, tA, "/devices/not-a-uuid/health")
	require.Equal(t, http.StatusBadRequest, bad.code, "malformed device id → 400")

	// No tenant context → forbidden.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/devices/"+deviceA.String()+"/health", nil)
	req.Header.Set("X-Role", "tenant-admin")
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusForbidden, rec.Code, "no tenant context → forbidden")
}

// seedHealth upserts one device_health snapshot for tenantID under its OWN WithTenant
// context (so the FORCE-RLS WITH CHECK admits it). Returns the device id. read_model has
// no cross-schema FK, so no gateway reference rows are needed.
func seedHealth(t *testing.T, ctx context.Context, appPool *pgxpool.Pool, tenantID uuid.UUID, gps, network, firmware string) uuid.UUID {
	t.Helper()
	deviceID := uuid.Must(uuid.NewV7())
	g, n, f := gps, network, firmware
	err := sharedconfig.WithTenant(ctx, appPool, tenantID, func(tx pgx.Tx) error {
		return sqlc.New(tx).UpsertDeviceHealth(ctx, sqlc.UpsertDeviceHealthParams{
			TenantID:        pgUUID(tenantID),
			DeviceID:        pgUUID(deviceID),
			Online:          true,
			GpsStatus:       &g,
			NetworkStatus:   &n,
			FirmwareVersion: &f,
			LastStatusAt:    pgtype.Timestamptz{Time: time.Now().UTC(), Valid: true},
		})
	})
	require.NoError(t, err)
	return deviceID
}
