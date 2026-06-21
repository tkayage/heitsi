package alert

import (
	"context"
	"testing"
	"time"

	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// sweepHarness boots Postgres, migrates, and exposes an owner pool (to SEED the
// tenant-unscoped gateway liveness/status rows the sweeper scans) plus the non-owner
// heitsi_app pool the OfflineSweeper writes alerts through (FORCE RLS exercised on the
// per-device alert WRITE even though the scan is unscoped). NATS is NOT needed — the
// sweeper is timer-driven, not event-driven.
type sweepHarness struct {
	ctx       context.Context
	adminPool *pgxpool.Pool
	appPool   *pgxpool.Pool
	tenantID  uuid.UUID
	vehicleID uuid.UUID
	deviceID  uuid.UUID
}

func newSweepHarness(t *testing.T) *sweepHarness {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping container-backed offline-sweeper test in -short mode")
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
		deviceID, tenantID, vehicleID, "MC105-SWEEP-"+deviceID.String()[:8])
	require.NoError(t, err)

	return &sweepHarness{
		ctx: ctx, adminPool: adminPool, appPool: appPool,
		tenantID: tenantID, vehicleID: vehicleID, deviceID: deviceID,
	}
}

// sweeper builds an OfflineSweeper over the app pool (the RLS-policed write path).
// interval is irrelevant for the tests — they call sweepOnce directly for clock
// determinism — so a large value keeps the (unused) ticker from firing.
func (h *sweepHarness) sweeper() *OfflineSweeper {
	return NewOfflineSweeper(h.appPool, nil, time.Hour, 5*time.Minute)
}

func (h *sweepHarness) countAlerts(t *testing.T, alertType string) int {
	t.Helper()
	var n int
	err := sharedconfig.WithTenant(h.ctx, h.appPool, h.tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(h.ctx,
			"SELECT count(*) FROM read_model.alert WHERE device_id = $1 AND alert_type = $2",
			pgUUID(h.deviceID), alertType).Scan(&n)
	})
	require.NoError(t, err)
	return n
}

// TestOfflineSweep proves ALR-04: a device whose last_seen_at predates the cutoff
// produces exactly ONE device_offline alert on a tick, and a SECOND identical tick
// adds none (idempotent open-or-keep — no duplicate). The scan is tenant-unscoped on
// the pool; the alert WRITE runs under WithTenant.
func TestOfflineSweep(t *testing.T) {
	h := newSweepHarness(t)

	// Seed a stale latest-state snapshot (last_seen_at well in the past, already
	// flipped 'offline' by the device session sweep — the offline alert tracks that
	// derived liveness state).
	staleSeen := time.Now().UTC().Add(-10 * time.Minute)
	_, err := h.adminPool.Exec(h.ctx,
		`INSERT INTO gateway.device_latest_state
		   (tenant_id, device_id, vehicle_id, online_status, last_seen_at, updated_at)
		 VALUES ($1, $2, $3, 'offline', $4, now())`,
		h.tenantID, h.deviceID, h.vehicleID, staleSeen)
	require.NoError(t, err)

	sw := h.sweeper()
	cutoff := time.Now().UTC().Add(-5 * time.Minute) // staleSeen (-10m) < cutoff (-5m) ⇒ offline

	// First tick: exactly one device_offline alert.
	require.NoError(t, sw.sweepOnce(h.ctx, cutoff))
	require.Equal(t, 1, h.countAlerts(t, AlertTypeDeviceOffline), "a stale device ⇒ one device_offline alert (ALR-04)")

	// Second tick: still exactly one (idempotent — no duplicate).
	require.NoError(t, sw.sweepOnce(h.ctx, cutoff))
	require.Equal(t, 1, h.countAlerts(t, AlertTypeDeviceOffline), "a second tick adds no duplicate offline alert")
}

// TestGpsNetworkLost proves ALR-05: a device whose most-recent device_status_event
// reports a lost gps fix produces a gps_lost alert; a lost network produces a
// network_lost alert. The latest snapshot per device is the pinned source.
func TestGpsNetworkLost(t *testing.T) {
	h := newSweepHarness(t)

	// Seed two status events for the device: an older OK one and a newer LOST one, so
	// the DISTINCT ON latest-per-device picks the LOST snapshot (proving recency).
	_, err := h.adminPool.Exec(h.ctx,
		`INSERT INTO gateway.device_status_event
		   (tenant_id, device_id, vehicle_id, gps_status, network_status, received_at)
		 VALUES ($1, $2, $3, 'fixed', 'connected', $4)`,
		h.tenantID, h.deviceID, h.vehicleID, time.Now().UTC().Add(-2*time.Minute))
	require.NoError(t, err)
	_, err = h.adminPool.Exec(h.ctx,
		`INSERT INTO gateway.device_status_event
		   (tenant_id, device_id, vehicle_id, gps_status, network_status, received_at)
		 VALUES ($1, $2, $3, 'lost', 'disconnected', $4)`,
		h.tenantID, h.deviceID, h.vehicleID, time.Now().UTC())
	require.NoError(t, err)

	sw := h.sweeper()
	require.NoError(t, sw.sweepOnce(h.ctx, time.Now().UTC().Add(-5*time.Minute)))

	require.Equal(t, 1, h.countAlerts(t, AlertTypeGPSLost), "a lost-gps snapshot ⇒ one gps_lost alert (ALR-05)")
	require.Equal(t, 1, h.countAlerts(t, AlertTypeNetworkLost), "a lost-network snapshot ⇒ one network_lost alert (ALR-05)")

	// A second tick adds no duplicates (idempotent open-or-keep).
	require.NoError(t, sw.sweepOnce(h.ctx, time.Now().UTC().Add(-5*time.Minute)))
	require.Equal(t, 1, h.countAlerts(t, AlertTypeGPSLost), "second tick adds no duplicate gps_lost alert")
	require.Equal(t, 1, h.countAlerts(t, AlertTypeNetworkLost), "second tick adds no duplicate network_lost alert")
}
