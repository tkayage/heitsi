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

// TestTrackingReadAPIs proves the three read endpoints serve read_model tables
// ONLY, under FORCE RLS, and are tenant-isolated (TRK-06 + ROADMAP criterion #1
// read side). Two tenants each seed a vehicle with a latest-location, route points,
// and a trip under their OWN WithTenant context (so the policy's WITH CHECK admits
// the rows). Then, driving the handlers via httptest with the X-Tenant-ID/X-Role
// headers:
//
//   - tenant A reads its own location/route/trips (200, its own data);
//   - tenant A requesting tenant B's vehicle id sees 404 (location) and empty
//     lists (route/trips) — RLS hides the cross-tenant rows. The handler carries
//     NO explicit tenant filter, so FORCE RLS is the sole gate (T-04-05).
//
// All read_model access goes through the NON-OWNER heitsi_app pool so FORCE ROW
// LEVEL SECURITY is genuinely exercised (RESEARCH Pitfall 4).
func TestTrackingReadAPIs(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed tracking read-API test in -short mode")
	}
	ctx := context.Background()

	adminDSN, appDSN := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)

	appPool, err := pgxpool.New(ctx, appDSN)
	require.NoError(t, err)
	t.Cleanup(appPool.Close)

	tA := uuid.Must(uuid.NewV7())
	tB := uuid.Must(uuid.NewV7())
	vehA := seedVehicleTracking(t, ctx, appPool, tA)
	vehB := seedVehicleTracking(t, ctx, appPool, tB)

	router := Handler(&HandlerConfig{Pool: appPool})

	// --- Positive: tenant A reads its own vehicle ---

	locA := doJSON(t, router, tA, "/vehicles/"+vehA.String()+"/location")
	require.Equal(t, http.StatusOK, locA.code)
	var loc sqlc.ReadModelVehicleLatestLocation
	require.NoError(t, json.Unmarshal(locA.body, &loc))
	require.Equal(t, vehA, uuid.UUID(loc.VehicleID.Bytes))

	routeA := doJSON(t, router, tA, "/vehicles/"+vehA.String()+"/route")
	require.Equal(t, http.StatusOK, routeA.code)
	var pts []sqlc.ReadModelRoutePoint
	require.NoError(t, json.Unmarshal(routeA.body, &pts))
	require.Len(t, pts, 2, "tenant A sees its two route points")

	tripsA := doJSON(t, router, tA, "/vehicles/"+vehA.String()+"/trips")
	require.Equal(t, http.StatusOK, tripsA.code)
	var trips []sqlc.ReadModelTrip
	require.NoError(t, json.Unmarshal(tripsA.body, &trips))
	require.Len(t, trips, 1, "tenant A sees its one trip")
	require.Equal(t, vehA, uuid.UUID(trips[0].VehicleID.Bytes))

	// --- Negative (the core RLS assertion): tenant A asks for tenant B's vehicle ---

	locCross := doJSON(t, router, tA, "/vehicles/"+vehB.String()+"/location")
	require.Equal(t, http.StatusNotFound, locCross.code, "cross-tenant location hidden by RLS → 404")

	routeCross := doJSON(t, router, tA, "/vehicles/"+vehB.String()+"/route")
	require.Equal(t, http.StatusOK, routeCross.code)
	var ptsCross []sqlc.ReadModelRoutePoint
	require.NoError(t, json.Unmarshal(routeCross.body, &ptsCross))
	require.Empty(t, ptsCross, "cross-tenant route hidden by RLS → empty")

	tripsCross := doJSON(t, router, tA, "/vehicles/"+vehB.String()+"/trips")
	require.Equal(t, http.StatusOK, tripsCross.code)
	var tripsCrossOut []sqlc.ReadModelTrip
	require.NoError(t, json.Unmarshal(tripsCross.body, &tripsCrossOut))
	require.Empty(t, tripsCrossOut, "cross-tenant trips hidden by RLS → empty")

	// Symmetric: tenant B sees its own row, not tenant A's.
	locB := doJSON(t, router, tB, "/vehicles/"+vehB.String()+"/location")
	require.Equal(t, http.StatusOK, locB.code)
	locACrossFromB := doJSON(t, router, tB, "/vehicles/"+vehA.String()+"/location")
	require.Equal(t, http.StatusNotFound, locACrossFromB.code)

	// A missing tenant context (no X-Tenant-ID) is forbidden.
	noTenant := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/vehicles/"+vehA.String()+"/location", nil)
	req.Header.Set("X-Role", "tenant-admin")
	router.ServeHTTP(noTenant, req)
	require.Equal(t, http.StatusForbidden, noTenant.Code, "no tenant context → forbidden")

	// A malformed vehicle id is a 400.
	badID := doJSON(t, router, tA, "/vehicles/not-a-uuid/location")
	require.Equal(t, http.StatusBadRequest, badID.code)
}

// seedVehicleTracking inserts, under tenantID's WithTenant context (so the FORCE-RLS
// WITH CHECK admits them), one latest-location, two route points, and one trip for a
// fresh vehicle. Returns the vehicle id. No gateway reference rows are needed: the
// read_model tables carry no cross-schema FK (decoupled read model, migration 00012).
func seedVehicleTracking(t *testing.T, ctx context.Context, appPool *pgxpool.Pool, tenantID uuid.UUID) uuid.UUID {
	t.Helper()
	vehicleID := uuid.Must(uuid.NewV7())
	deviceID := uuid.Must(uuid.NewV7())
	base := time.Now().UTC().Add(-time.Hour)
	lat, lon, spd, hdg := 12.34, 56.78, 40.0, 90.0

	err := sharedconfig.WithTenant(ctx, appPool, tenantID, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		if err := q.UpsertVehicleLatestLocation(ctx, sqlc.UpsertVehicleLatestLocationParams{
			TenantID:       pgUUID(tenantID),
			VehicleID:      pgUUID(vehicleID),
			DeviceID:       pgUUID(deviceID),
			Latitude:       &lat,
			Longitude:      &lon,
			Speed:          &spd,
			Heading:        &hdg,
			LastPositionAt: pgtype.Timestamptz{Time: base.Add(2 * time.Minute), Valid: true},
		}); err != nil {
			return err
		}
		for i := 0; i < 2; i++ {
			if err := q.AppendRoutePoint(ctx, sqlc.AppendRoutePointParams{
				TenantID:   pgUUID(tenantID),
				ReceivedAt: pgtype.Timestamptz{Time: base.Add(time.Duration(i) * time.Minute), Valid: true},
				ID:         pgUUID(uuid.Must(uuid.NewV7())),
				VehicleID:  pgUUID(vehicleID),
				DeviceID:   pgUUID(deviceID),
				Latitude:   &lat,
				Longitude:  &lon,
				Speed:      &spd,
				Heading:    &hdg,
			}); err != nil {
				return err
			}
		}
		return q.OpenTrip(ctx, sqlc.OpenTripParams{
			TenantID:  pgUUID(tenantID),
			ID:        pgUUID(uuid.Must(uuid.NewV7())),
			VehicleID: pgUUID(vehicleID),
			DeviceID:  pgUUID(deviceID),
			StartedAt: pgtype.Timestamptz{Time: base, Valid: true},
			DistanceM: 0,
			StartLat:  &lat,
			StartLon:  &lon,
		})
	})
	require.NoError(t, err)
	return vehicleID
}

type jsonResp struct {
	code int
	body []byte
}

// doJSON drives a GET through the router with the tenant + role seam headers and
// returns the status + raw body.
func doJSON(t *testing.T, router http.Handler, tenantID uuid.UUID, path string) jsonResp {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("X-Tenant-ID", tenantID.String())
	req.Header.Set("X-Role", "tenant-admin")
	router.ServeHTTP(rec, req)
	return jsonResp{code: rec.Code, body: rec.Body.Bytes()}
}
