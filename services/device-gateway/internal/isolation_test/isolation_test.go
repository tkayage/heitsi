// Package isolation_test holds the phase's gating proof (ROADMAP Success
// Criterion 1 / TEN-05): two tenants cannot read each other's read_model data.
// It exercises the full vertical slice — schema → FORCE RLS policy →
// WithTenant(set_config app.tenant_id) — end to end against the real migrated
// database. Each tenant owns its own device (serials are globally unique per
// migration 00007, so a physical device belongs to exactly one tenant); the
// isolation guarantee under test is RLS on the read_model location rows, which
// is independent of the device serial.
package isolation_test

import (
	"context"
	"testing"

	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// TestTenantIsolation provisions tenant A and tenant B, each owning its own
// device (distinct serials — global UNIQUE(serial), migration 00007) plus one
// read_model.vehicle_latest_location row, then proves neither tenant can read
// the other's row.
//
// Crucially the read path connects as the NON-OWNER heitsi_app role: FORCE ROW
// LEVEL SECURITY still lets a BYPASSRLS/superuser role through, so the proof is
// only genuine when the ordinary application role drives it (RESEARCH Pitfall 4).
// Reference data is seeded as the owner (no RLS on gateway, D-09); read_model
// rows are seeded under each tenant's WithTenant context so the policy's WITH
// CHECK admits them.
func TestTenantIsolation(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed isolation test in -short mode")
	}
	ctx := context.Background()

	adminDSN, appDSN := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)

	// Owner pool: seed gateway reference rows (gateway has no RLS, D-09).
	adminPool, err := pgxpool.New(ctx, adminDSN)
	require.NoError(t, err)
	defer adminPool.Close()

	// Non-owner app pool: ALL read_model access (seed + assert) goes through this
	// role so FORCE RLS is genuinely exercised.
	appPool, err := pgxpool.New(ctx, appDSN)
	require.NoError(t, err)
	defer appPool.Close()

	tA := uuid.Must(uuid.NewV7())
	tB := uuid.Must(uuid.NewV7())
	// Distinct serials per tenant: serial is globally unique (00007), so a single
	// physical device cannot belong to two tenants. RLS — not serial collision —
	// is what isolates the location rows below.
	const serialA = "MC105-ISOLATION-A"
	const serialB = "MC105-ISOLATION-B"

	// Two tenants, each with its own device and one location row.
	vehA := seedTenantWithDeviceAndLocation(t, ctx, adminPool, appPool, tA, serialA)
	vehB := seedTenantWithDeviceAndLocation(t, ctx, adminPool, appPool, tB, serialB)

	// Positive: tenant A sees exactly its own row, never tenant B's.
	rowsA := listAsTenant(t, ctx, appPool, tA)
	require.Len(t, rowsA, 1, "tenant A must see exactly one row (its own)")
	require.Equal(t, tA, uuid.UUID(rowsA[0].TenantID.Bytes))
	require.Equal(t, vehA, uuid.UUID(rowsA[0].VehicleID.Bytes))
	for _, r := range rowsA {
		require.NotEqual(t, tB, uuid.UUID(r.TenantID.Bytes), "tenant A leaked a tenant B row")
	}

	// Symmetric: tenant B sees exactly its own row.
	rowsB := listAsTenant(t, ctx, appPool, tB)
	require.Len(t, rowsB, 1, "tenant B must see exactly one row (its own)")
	require.Equal(t, vehB, uuid.UUID(rowsB[0].VehicleID.Bytes))
	for _, r := range rowsB {
		require.NotEqual(t, tA, uuid.UUID(r.TenantID.Bytes), "tenant B leaked a tenant A row")
	}

	// Negative (the core assertion): querying tenant A's specific vehicle id while
	// under tenant B's context returns zero rows — RLS hides the cross-tenant row.
	err = sharedconfig.WithTenant(ctx, appPool, tB, func(tx pgx.Tx) error {
		_, qerr := sqlc.New(tx).GetVehicleLocationByVehicleID(ctx, pgUUID(vehA))
		require.ErrorIs(t, qerr, pgx.ErrNoRows, "tenant B must not read tenant A's row by id")
		return nil
	})
	require.NoError(t, err)

	// Negative (CR-02): a cross-tenant UPDATE must affect ZERO rows. Tenant B,
	// connected as the non-owner heitsi_app role with app.tenant_id=B, attempts to
	// UPDATE tenant A's row by its vehicle_id WITHOUT a tenant predicate. The
	// policy's USING clause hides tenant A's row from tenant B's context, so the
	// UPDATE matches nothing — proving isolation governs writes, not just reads.
	err = sharedconfig.WithTenant(ctx, appPool, tB, func(tx pgx.Tx) error {
		tag, uerr := tx.Exec(ctx,
			"UPDATE read_model.vehicle_latest_location SET latitude = 99.9 WHERE vehicle_id = $1",
			pgUUID(vehA))
		require.NoError(t, uerr, "the UPDATE itself must not error (RLS hides rows, it does not raise)")
		require.EqualValues(t, 0, tag.RowsAffected(), "tenant B must not UPDATE tenant A's row")
		return nil
	})
	require.NoError(t, err)

	// And confirm tenant A's row is untouched by the blocked cross-tenant UPDATE.
	err = sharedconfig.WithTenant(ctx, appPool, tA, func(tx pgx.Tx) error {
		row, qerr := sqlc.New(tx).GetVehicleLocationByVehicleID(ctx, pgUUID(vehA))
		require.NoError(t, qerr, "tenant A must still read its own row")
		require.NotNil(t, row.Latitude)
		require.NotEqual(t, 99.9, *row.Latitude, "tenant A's row must be unchanged")
		return nil
	})
	require.NoError(t, err)
}

// seedTenantWithDeviceAndLocation creates a tenant + a device on serial (owner
// pool, gateway schema) and one read_model location row under the tenant's
// WithTenant context (app pool, so the FORCE-RLS WITH CHECK admits it). Returns
// the vehicle id of the seeded location row.
func seedTenantWithDeviceAndLocation(
	t *testing.T, ctx context.Context,
	adminPool, appPool *pgxpool.Pool,
	tenantID uuid.UUID, serial string,
) uuid.UUID {
	t.Helper()

	_, err := adminPool.Exec(ctx,
		"INSERT INTO gateway.tenants (id, name) VALUES ($1, $2)",
		tenantID, "tenant-"+tenantID.String())
	require.NoError(t, err)

	deviceID := uuid.Must(uuid.NewV7())
	_, err = adminPool.Exec(ctx,
		"INSERT INTO gateway.devices (id, tenant_id, serial) VALUES ($1, $2, $3)",
		deviceID, tenantID, serial)
	require.NoError(t, err)

	vehicleID := uuid.Must(uuid.NewV7())
	lat, lon := 1.23, 4.56
	err = sharedconfig.WithTenant(ctx, appPool, tenantID, func(tx pgx.Tx) error {
		_, ierr := sqlc.New(tx).InsertVehicleLocation(ctx, sqlc.InsertVehicleLocationParams{
			TenantID:  pgUUID(tenantID),
			VehicleID: pgUUID(vehicleID),
			DeviceID:  pgUUID(deviceID),
			Latitude:  &lat,
			Longitude: &lon,
		})
		return ierr
	})
	require.NoError(t, err)
	return vehicleID
}

// listAsTenant runs ListVehicleLocations under tenantID's WithTenant context and
// returns every row RLS permits the tenant to see.
func listAsTenant(t *testing.T, ctx context.Context, appPool *pgxpool.Pool, tenantID uuid.UUID) []sqlc.ReadModelVehicleLatestLocation {
	t.Helper()
	var rows []sqlc.ReadModelVehicleLatestLocation
	err := sharedconfig.WithTenant(ctx, appPool, tenantID, func(tx pgx.Tx) error {
		var qerr error
		rows, qerr = sqlc.New(tx).ListVehicleLocations(ctx)
		return qerr
	})
	require.NoError(t, err)
	return rows
}

func pgUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}
