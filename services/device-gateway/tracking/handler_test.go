package tracking

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	events "github.com/heitsi/heitsi/packages/shared-events"
	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// TestLatestLocation proves the position effect upserts exactly one
// read_model.vehicle_latest_location row reflecting the delivered position
// (TRK-01). The effect runs on a tenant-scoped qtx exactly like the consumer
// drives it; FORCE RLS is exercised because the write goes through the non-owner
// heitsi_app pool.
func TestLatestLocation(t *testing.T) {
	h := newHarness(t)

	lat, lon, spd, hdg := 12.34, 56.78, 42.0, 90.0
	env := h.positionEnvelope(positionFields{lat: &lat, lon: &lon, speed: &spd, heading: &hdg, vehicleID: &h.vehicleID})
	h.apply(t, env)

	err := sharedconfig.WithTenant(h.ctx, h.appPool, h.tenantID, func(tx pgx.Tx) error {
		row, qerr := sqlc.New(tx).GetVehicleLocationByVehicleID(h.ctx, pgUUID(h.vehicleID))
		require.NoError(t, qerr)
		require.NotNil(t, row.Latitude)
		require.InDelta(t, lat, *row.Latitude, 1e-9)
		require.NotNil(t, row.Longitude)
		require.InDelta(t, lon, *row.Longitude, 1e-9)
		require.NotNil(t, row.Speed)
		require.InDelta(t, spd, *row.Speed, 1e-9)
		require.Equal(t, h.deviceID, uuid.UUID(row.DeviceID.Bytes))
		return nil
	})
	require.NoError(t, err)

	require.Equal(t, 1, h.countLocations(t), "exactly one latest-location row")
}

// TestRouteAppend proves the position effect appends exactly one
// read_model.route_point row (TRK-02).
func TestRouteAppend(t *testing.T) {
	h := newHarness(t)

	lat, lon := 1.0, 2.0
	env := h.positionEnvelope(positionFields{lat: &lat, lon: &lon, vehicleID: &h.vehicleID})
	h.apply(t, env)

	require.Equal(t, 1, h.countRoutePoints(t), "exactly one route_point row appended")
}

// TestApplyUnassignedDeviceSkips proves a position for a device with no vehicle
// (env.VehicleID nil) is acked with NO read-model write (no orphan rows).
func TestApplyUnassignedDeviceSkips(t *testing.T) {
	h := newHarness(t)

	lat, lon := 1.0, 2.0
	env := h.positionEnvelope(positionFields{lat: &lat, lon: &lon, vehicleID: nil})
	h.apply(t, env)

	require.Equal(t, 0, h.countRoutePoints(t), "unassigned device must append no route_point")
	require.Equal(t, 0, h.countLocations(t), "unassigned device must upsert no latest-location")
}

// --- harness ---

type harness struct {
	ctx       context.Context
	appPool   *pgxpool.Pool
	tenantID  uuid.UUID
	vehicleID uuid.UUID
	deviceID  uuid.UUID
}

// newHarness boots Postgres, migrates, seeds a tenant/vehicle/device, and returns
// a harness over the non-owner heitsi_app pool (FORCE RLS exercised).
func newHarness(t *testing.T) *harness {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping container-backed tracking test in -short mode")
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

	tenantID := uuid.Must(uuid.NewV7())
	vehicleID := uuid.Must(uuid.NewV7())
	deviceID := uuid.Must(uuid.NewV7())

	_, err = adminPool.Exec(ctx, "INSERT INTO gateway.tenants (id, name) VALUES ($1, $2)", tenantID, "t")
	require.NoError(t, err)
	_, err = adminPool.Exec(ctx, "INSERT INTO gateway.vehicles (id, tenant_id) VALUES ($1, $2)", vehicleID, tenantID)
	require.NoError(t, err)
	_, err = adminPool.Exec(ctx, "INSERT INTO gateway.devices (id, tenant_id, vehicle_id, serial) VALUES ($1, $2, $3, $4)",
		deviceID, tenantID, vehicleID, "MC105-TRK-"+deviceID.String()[:8])
	require.NoError(t, err)

	return &harness{ctx: ctx, appPool: appPool, tenantID: tenantID, vehicleID: vehicleID, deviceID: deviceID}
}

type positionFields struct {
	lat, lon, speed, heading *float64
	vehicleID                *uuid.UUID
}

func (h *harness) positionEnvelope(f positionFields) events.Envelope {
	payload, _ := json.Marshal(map[string]any{
		"latitude":    f.lat,
		"longitude":   f.lon,
		"speed":       f.speed,
		"heading":     f.heading,
		"received_at": time.Now().UTC().Format(time.RFC3339Nano),
	})
	return events.Envelope{
		EventID:        uuid.Must(uuid.NewV7()),
		EventType:      "telemetry.position.created",
		TenantID:       h.tenantID,
		DeviceID:       h.deviceID,
		VehicleID:      f.vehicleID,
		SourceTable:    "device_position_event",
		SourceRecordID: "1",
		OccurredAt:     time.Now().UTC(),
		PublishedAt:    time.Now().UTC(),
		SchemaVersion:  1,
		Payload:        payload,
	}
}

// apply runs Handler.Apply inside a tenant-scoped tx exactly like the consumer
// spine drives it (the handler must never open its own tx).
func (h *harness) apply(t *testing.T, env events.Envelope) {
	t.Helper()
	handler := NewHandler(nil)
	err := sharedconfig.WithTenant(h.ctx, h.appPool, env.TenantID, func(tx pgx.Tx) error {
		return handler.Apply(h.ctx, sqlc.New(tx), env)
	})
	require.NoError(t, err)
}

func (h *harness) countRoutePoints(t *testing.T) int {
	t.Helper()
	var n int
	err := sharedconfig.WithTenant(h.ctx, h.appPool, h.tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(h.ctx, "SELECT count(*) FROM read_model.route_point WHERE vehicle_id = $1", pgUUID(h.vehicleID)).Scan(&n)
	})
	require.NoError(t, err)
	return n
}

func (h *harness) countLocations(t *testing.T) int {
	t.Helper()
	var n int
	err := sharedconfig.WithTenant(h.ctx, h.appPool, h.tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(h.ctx, "SELECT count(*) FROM read_model.vehicle_latest_location WHERE vehicle_id = $1", pgUUID(h.vehicleID)).Scan(&n)
	})
	require.NoError(t, err)
	return n
}

func pgUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}
