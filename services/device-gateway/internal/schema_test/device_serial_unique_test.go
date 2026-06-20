package schema_test

import (
	"context"
	"testing"

	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/stretchr/testify/require"
)

// TestDeviceSerialGlobalUnique proves migration 00007 (GW-02 enabler): the global
// UNIQUE (serial) constraint on gateway.devices rejects the SAME serial across two
// DIFFERENT tenants, so GetDeviceBySerialAny (the one sanctioned tenant-unscoped
// read) can never resolve a serial to more than one (device_id, tenant_id). This
// closes the cross-tenant spoofing vector T-01-05 at the DB level.
func TestDeviceSerialGlobalUnique(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed schema test in -short mode")
	}
	ctx := context.Background()
	adminDSN, _ := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)
	conn := testsupport.Connect(t, ctx, adminDSN)

	const sharedSerial = "MC105-SHARED-SERIAL"

	// Tenant A registers the serial — succeeds (seedChain inserts the device).
	tenantA := mustV7(t)
	seedChain(t, ctx, conn, tenantA, sharedSerial)

	// Tenant B builds its own reference chain, then attempts to register the SAME
	// serial. With only Phase-0's UNIQUE (tenant_id, serial) this would succeed
	// (different tenant); the global UNIQUE (serial) from 00007 must reject it.
	tenantB := mustV7(t)
	deviceB, vehicleB := mustV7(t), mustV7(t)
	custB, fleetB := mustV7(t), mustV7(t)

	_, err := conn.Exec(ctx, `INSERT INTO gateway.tenants (id, name) VALUES ($1, $2)`,
		tenantB, "tenant-B")
	require.NoError(t, err)
	_, err = conn.Exec(ctx, `INSERT INTO gateway.customers (id, tenant_id, name) VALUES ($1, $2, $3)`,
		custB, tenantB, "cust")
	require.NoError(t, err)
	_, err = conn.Exec(ctx, `INSERT INTO gateway.fleets (id, tenant_id, customer_id, name) VALUES ($1, $2, $3, $4)`,
		fleetB, tenantB, custB, "fleet")
	require.NoError(t, err)
	_, err = conn.Exec(ctx, `INSERT INTO gateway.vehicles (id, tenant_id, fleet_id, plate) VALUES ($1, $2, $3, $4)`,
		vehicleB, tenantB, fleetB, "PLATE-B")
	require.NoError(t, err)

	_, err = conn.Exec(ctx, `INSERT INTO gateway.devices (id, tenant_id, vehicle_id, serial) VALUES ($1, $2, $3, $4)`,
		deviceB, tenantB, vehicleB, sharedSerial)
	require.Error(t, err,
		"the global UNIQUE (serial) must reject the same serial in a second tenant (devices_serial_global_unique)")
	require.Contains(t, err.Error(), "devices_serial_global_unique",
		"the rejection must come from the global serial-uniqueness constraint, not some other check")
}

// TestDeviceSerialUniqueReversible proves migration 00007 is cleanly reversible:
// goose Up applies every migration (including 00007) and goose Down rolls them all
// back without error, so the new constraint's Down (DROP CONSTRAINT IF EXISTS) is
// valid. Reuses the shared MigrateAndRollback seam.
func TestDeviceSerialUniqueReversible(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed schema test in -short mode")
	}
	ctx := context.Background()
	adminDSN, _ := testsupport.StartPostgres(t)
	testsupport.MigrateAndRollback(t, ctx, adminDSN)
}
