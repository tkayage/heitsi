package session_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/heitsi/heitsi/services/device-gateway/session"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// TestRestartNoFalseOffline is the GW-07 crit-2 proof: a gateway restart inside
// the heartbeat-timeout window produces NO false offline and preserves the
// device→session mapping. We model the restart by opening + touching a session
// through Service A, then constructing a fresh Service B + Sweeper against the
// SAME pool (a new process attached to the same durable state). A sweep with a
// cutoff INSIDE the window (the last_seen_at is newer than the cutoff) must NOT
// flip anything — the session stays open + online and its row is intact. Only a
// sweep with a cutoff PAST the window flips it offline. No boot-time
// mass-offline is performed by either Service or the Sweeper; offline is
// produced solely by the past-window cutoff.
func TestRestartNoFalseOffline(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed restart test in -short mode")
	}
	ctx := context.Background()

	adminDSN, _ := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)

	pool, err := pgxpool.New(ctx, adminDSN)
	require.NoError(t, err)
	defer pool.Close()

	tenantID, deviceID := seedDevice(t, ctx, pool)

	// --- Process A: device connects and is touched recently. ---
	repoA := session.NewRepository(pool)
	svcA := session.NewService(repoA, "instance-A")

	sessionID, err := svcA.Open(ctx, tenantID, deviceID, "127.0.0.1")
	require.NoError(t, err)

	recentSeen := time.Now().UTC().Add(-1 * time.Minute)
	require.NoError(t, svcA.Touch(ctx, tenantID, deviceID, recentSeen))

	// --- Process B: a "restart" — a brand new Service + Sweeper over the SAME
	// pool. Construction performs no boot-time offline action. ---
	repoB := session.NewRepository(pool)
	_ = session.NewService(repoB, "instance-B")
	_ = session.NewSweeper(repoB, slog.Default(), 30*time.Second, 5*time.Minute)

	// Right after the restart the session is still open + online and its mapping
	// (one open row for the device) is intact — nothing has flipped it.
	require.Equal(t, 1, openSessionCount(t, ctx, pool, tenantID, deviceID),
		"restart leaves the open session mapping intact")
	require.Equal(t, "online", latestStatus(t, ctx, pool, tenantID, deviceID),
		"restart produces no false offline")

	// Sweep with a cutoff INSIDE the window: last_seen_at (-1m) is NEWER than the
	// cutoff (-5m), so the session is within the window and must NOT be swept.
	cutoffInside := time.Now().UTC().Add(-5 * time.Minute)
	nInside, err := repoB.SweepStale(ctx, cutoffInside)
	require.NoError(t, err)
	require.Equal(t, int64(0), nInside, "sweep inside the window flips nothing")
	require.Equal(t, 1, openSessionCount(t, ctx, pool, tenantID, deviceID),
		"session still open after an in-window sweep")
	require.Equal(t, "online", latestStatus(t, ctx, pool, tenantID, deviceID),
		"device still online after an in-window sweep")

	var stillOpenID *string
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT id::text FROM gateway.device_connection_session
		 WHERE tenant_id=$1 AND device_id=$2 AND disconnected_at IS NULL`,
		tenantID, deviceID).Scan(&stillOpenID))
	require.NotNil(t, stillOpenID, "the device→session mapping row is preserved")
	require.Equal(t, sessionID.String(), *stillOpenID,
		"the same session row from before the restart is still the open one")

	// Sweep with a cutoff PAST the window: last_seen_at (-1m) is OLDER than the
	// cutoff (now), so the session is genuinely stale and must be flipped offline.
	cutoffPast := time.Now().UTC()
	nPast, err := repoB.SweepStale(ctx, cutoffPast)
	require.NoError(t, err)
	require.GreaterOrEqual(t, nPast, int64(1), "past-window sweep flips the stale session")
	require.Equal(t, 0, openSessionCount(t, ctx, pool, tenantID, deviceID),
		"session is no longer open after the past-window sweep")
	require.Equal(t, "offline", latestStatus(t, ctx, pool, tenantID, deviceID),
		"device is offline after the past-window sweep")
}

// openSessionCount returns the number of open (disconnected_at IS NULL) session
// rows for a device.
func openSessionCount(t *testing.T, ctx context.Context, pool *pgxpool.Pool, tenantID, deviceID interface{}) int {
	t.Helper()
	var n int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM gateway.device_connection_session
		 WHERE tenant_id=$1 AND device_id=$2 AND disconnected_at IS NULL`,
		tenantID, deviceID).Scan(&n))
	return n
}
