package device_test

import (
	"context"
	"testing"

	"github.com/heitsi/heitsi/services/device-gateway/device"
	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// TestDeviceRepository proves the tenant-param repository contract (TEN-01):
// every method takes tenantID and returns only that tenant's rows. The fact that
// GetBySerial's signature *requires* a tenantID is a compile-time guarantee — a
// caller omitting it would not build (the test would not compile either).
//
// It runs against the real gateway schema via the shared testcontainers harness;
// the gateway schema has NO RLS (D-09), so isolation here rests purely on the
// mandatory tenant_id query parameter — exactly the property under test.
func TestDeviceRepository(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed repository test in -short mode")
	}
	ctx := context.Background()

	adminDSN, _ := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)

	pool, err := pgxpool.New(ctx, adminDSN)
	require.NoError(t, err)
	defer pool.Close()

	repo := device.NewRepository(pool)

	tenantA := uuid.Must(uuid.NewV7())
	tenantB := uuid.Must(uuid.NewV7())
	const sharedSerial = "MC105-SHARED-SERIAL"

	// Seed two tenants, each owning a device on the SAME serial. IDs are minted
	// here as UUIDv7 (the service mints them in production; the repository takes
	// an explicit id so it stays a thin, deterministic sqlc wrapper).
	seedTenant(t, ctx, pool, tenantA)
	seedTenant(t, ctx, pool, tenantB)
	devA, err := repo.Create(ctx, tenantA, uuid.Must(uuid.NewV7()), sharedSerial)
	require.NoError(t, err)
	devB, err := repo.Create(ctx, tenantB, uuid.Must(uuid.NewV7()), sharedSerial)
	require.NoError(t, err)
	require.NotEqual(t, devA.ID, devB.ID)

	t.Run("GetBySerial returns only the requesting tenant's device", func(t *testing.T) {
		got, err := repo.GetBySerial(ctx, tenantA, sharedSerial)
		require.NoError(t, err)
		require.Equal(t, devA.ID, got.ID)
		require.Equal(t, tenantA, got.TenantID)
		require.NotEqual(t, devB.ID, got.ID)
	})

	t.Run("GetByID is tenant-scoped: tenant B cannot fetch tenant A's device", func(t *testing.T) {
		got, err := repo.GetByID(ctx, tenantA, devA.ID)
		require.NoError(t, err)
		require.Equal(t, devA.ID, got.ID)

		_, err = repo.GetByID(ctx, tenantB, devA.ID)
		require.Error(t, err, "tenant B must not be able to read tenant A's device by id")
	})
}

// seedTenant inserts a bare gateway.tenants row so device FKs resolve.
func seedTenant(t *testing.T, ctx context.Context, pool *pgxpool.Pool, tenantID uuid.UUID) {
	t.Helper()
	_, err := pool.Exec(ctx, "INSERT INTO gateway.tenants (id, name) VALUES ($1, $2)", tenantID, "tenant-"+tenantID.String())
	require.NoError(t, err)
}
