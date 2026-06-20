package schema_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

// TestMigrationsReversible proves the acceptance criterion that goose Up applies
// all migrations and goose Down reverses them cleanly on the pg16+pg_partman
// container (no leftover gateway/read_model objects, no errors).
func TestMigrationsReversible(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed schema test in -short mode")
	}
	ctx := context.Background()
	adminDSN, _ := testsupport.StartPostgres(t)
	// Up then full Down must both succeed without error.
	testsupport.MigrateAndRollback(t, ctx, adminDSN)

	// After Down, the gateway reference tables must be gone.
	conn := testsupport.Connect(t, ctx, adminDSN)
	var n int
	require.NoError(t, conn.QueryRow(ctx, `
		SELECT count(*) FROM pg_tables
		WHERE schemaname IN ('gateway', 'read_model')`).Scan(&n))
	require.Equal(t, 0, n, "goose Down must drop all gateway/read_model tables")
}

// mustV7 returns a fresh UUIDv7 (D-06: time-ordered, generated in Go).
func mustV7(t *testing.T) uuid.UUID {
	t.Helper()
	id, err := uuid.NewV7()
	require.NoError(t, err)
	return id
}

// seedChain inserts a tenants->customers->fleets->vehicles->devices chain all in
// one tenant and returns the device + vehicle + fleet ids.
func seedChain(t *testing.T, ctx context.Context, conn *pgx.Conn, tenant uuid.UUID, serial string) (deviceID, vehicleID, fleetID uuid.UUID) {
	t.Helper()
	custID, fleetID, vehicleID, deviceID := mustV7(t), mustV7(t), mustV7(t), mustV7(t)

	_, err := conn.Exec(ctx, `INSERT INTO gateway.tenants (id, name) VALUES ($1, $2)`,
		tenant, "tenant-"+tenant.String()[:8])
	require.NoError(t, err)
	_, err = conn.Exec(ctx, `INSERT INTO gateway.customers (id, tenant_id, name) VALUES ($1, $2, $3)`,
		custID, tenant, "cust")
	require.NoError(t, err)
	_, err = conn.Exec(ctx, `INSERT INTO gateway.fleets (id, tenant_id, customer_id, name) VALUES ($1, $2, $3, $4)`,
		fleetID, tenant, custID, "fleet")
	require.NoError(t, err)
	_, err = conn.Exec(ctx, `INSERT INTO gateway.vehicles (id, tenant_id, fleet_id, plate) VALUES ($1, $2, $3, $4)`,
		vehicleID, tenant, fleetID, "PLATE-1")
	require.NoError(t, err)
	_, err = conn.Exec(ctx, `INSERT INTO gateway.devices (id, tenant_id, vehicle_id, serial) VALUES ($1, $2, $3, $4)`,
		deviceID, tenant, vehicleID, serial)
	require.NoError(t, err)
	return deviceID, vehicleID, fleetID
}

// TestReferenceModel proves REF-01/REF-02: a same-tenant
// customer->fleet->vehicle->device chain seeds successfully and the device's
// vehicle and the vehicle's fleet both belong to the device's tenant; and a
// cross-tenant device->vehicle assignment is rejected by the composite FK.
func TestReferenceModel(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed schema test in -short mode")
	}
	ctx := context.Background()
	adminDSN, _ := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)
	conn := testsupport.Connect(t, ctx, adminDSN)

	tenantA := mustV7(t)
	deviceA, vehicleA, fleetA := seedChain(t, ctx, conn, tenantA, "MC105-A")

	// The device's vehicle and the vehicle's fleet belong to tenant A; every row
	// carries tenant_id.
	var gotTenant uuid.UUID
	require.NoError(t, conn.QueryRow(ctx,
		`SELECT v.tenant_id FROM gateway.devices d JOIN gateway.vehicles v ON v.id = d.vehicle_id WHERE d.id = $1`,
		deviceA).Scan(&gotTenant))
	require.Equal(t, tenantA, gotTenant, "device's vehicle must belong to the device's tenant")

	require.NoError(t, conn.QueryRow(ctx,
		`SELECT f.tenant_id FROM gateway.vehicles v JOIN gateway.fleets f ON f.id = v.fleet_id WHERE v.id = $1`,
		vehicleA).Scan(&gotTenant))
	require.Equal(t, tenantA, gotTenant, "vehicle's fleet must belong to the same tenant")
	_ = fleetA

	// REF-02: cross-tenant assignment must be impossible at the DB level.
	tenantB := mustV7(t)
	_, vehicleB, _ := seedChain(t, ctx, conn, tenantB, "MC105-B")

	// Attempt to assign tenant A's device to tenant B's vehicle.
	_, err := conn.Exec(ctx,
		`UPDATE gateway.devices SET vehicle_id = $1 WHERE id = $2`, vehicleB, deviceA)
	require.Error(t, err, "cross-tenant device->vehicle assignment must be rejected by the composite FK")
}
