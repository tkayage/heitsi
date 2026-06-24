package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// TestVehicleLocationsIsolation is the batch-read no-leak proof for
// GET /vehicles/locations (PORTAL-02 / threat T-09-01): the :many batch read of
// read_model.vehicle_latest_location returns ONLY the caller tenant's rows. Two
// tenants A and B each own one latest-location row; a request carrying tenant A's
// X-Tenant-ID/X-Role headers, driven through the FULL customer route stack
// (TenantContext(HeaderAuthenticator) → RequireRole → VehicleLocations under
// WithTenant), sees A's vehicle and NEVER B's. The read pool connects as the
// non-owner heitsi_app role, so the test FAILS if FORCE RLS is not policing — a
// pass without WithTenant is exactly the false-green this guards against (Pitfall 4).
func TestVehicleLocationsIsolation(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed BFF isolation test in -short mode")
	}
	ctx := context.Background()

	adminDSN, appDSN := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)

	// Owner pool seeds gateway reference rows (gateway has no RLS, D-09).
	adminPool, err := pgxpool.New(ctx, adminDSN)
	require.NoError(t, err)
	defer adminPool.Close()

	// Non-owner app pool drives the BFF Handler — FORCE RLS is genuinely exercised.
	appPool, err := pgxpool.New(ctx, appDSN)
	require.NoError(t, err)
	defer appPool.Close()

	tA := uuid.Must(uuid.NewV7())
	tB := uuid.Must(uuid.NewV7())
	vehA := seedBFFLocation(t, ctx, adminPool, appPool, tA, "MC105-VL-ISO-A")
	vehB := seedBFFLocation(t, ctx, adminPool, appPool, tB, "MC105-VL-ISO-B")

	// Build the customer BFF Handler (it mounts GET /vehicles/locations); the full
	// middleware chain (TenantContext → RequireRole) runs on every request.
	h := Handler(&HandlerConfig{
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Pool:     appPool,
		RouteSet: RouteSetCustomer,
	})

	// get issues GET /vehicles/locations as tenant `who` (admin role) and returns
	// the status + the set of vehicle ids in the decoded batch body (when 200).
	get := func(who uuid.UUID) (int, map[uuid.UUID]uuid.UUID) {
		req := httptest.NewRequest(http.MethodGet, "/vehicles/locations", nil)
		req.Header.Set(tenantHeader, who.String())
		req.Header.Set(roleHeader, "tenant-admin")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			return rec.Code, nil
		}
		var rows []sqlc.ReadModelVehicleLatestLocation
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &rows))
		byVehicle := make(map[uuid.UUID]uuid.UUID, len(rows))
		for _, row := range rows {
			byVehicle[uuid.UUID(row.VehicleID.Bytes)] = uuid.UUID(row.TenantID.Bytes)
		}
		return rec.Code, byVehicle
	}

	// Positive: tenant A reads its own vehicle, and only its own.
	codeA, rowsA := get(tA)
	require.Equal(t, http.StatusOK, codeA, "tenant A must read its own locations")
	require.Contains(t, rowsA, vehA, "tenant A's batch must include A's vehicle")
	require.Equal(t, tA, rowsA[vehA], "the returned row must belong to tenant A")

	// Negative (the core assertion): tenant B's vehicle is NEVER present in A's batch.
	// A leak here would mean FORCE RLS is not policing the batch read.
	require.NotContains(t, rowsA, vehB, "tenant B's vehicle must NOT appear in tenant A's batch (FORCE RLS)")
	require.Len(t, rowsA, 1, "tenant A must see exactly its one vehicle, no cross-tenant rows")

	// Symmetric check: tenant B sees only B's vehicle.
	codeB, rowsB := get(tB)
	require.Equal(t, http.StatusOK, codeB)
	require.Contains(t, rowsB, vehB)
	require.NotContains(t, rowsB, vehA, "tenant A's vehicle must NOT appear in tenant B's batch")
}
