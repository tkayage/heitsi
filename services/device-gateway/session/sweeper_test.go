package session_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/heitsi/heitsi/services/device-gateway/session"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// TestSweepIdempotent is the GW-07 crit-1 (sweep half) proof: the
// heartbeat-timeout sweep flips a session whose last_seen_at is older than the
// caller-supplied cutoff to offline (and the matching device_latest_state row to
// online_status='offline'), and running it again touches zero rows. The cutoff
// is passed explicitly as a time.Time so the test owns the clock (no time.Sleep,
// Pitfall 5). Asserts directly against the durable Postgres rows.
func TestSweepIdempotent(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed sweep test in -short mode")
	}
	ctx := context.Background()

	adminDSN, _ := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)

	pool, err := pgxpool.New(ctx, adminDSN)
	require.NoError(t, err)
	defer pool.Close()

	tenantID, deviceID := seedDevice(t, ctx, pool)

	repo := session.NewRepository(pool)
	svc := session.NewService(repo, "test-instance")

	// Open a session and touch it with a last_seen_at well in the past so it is
	// stale relative to the cutoff below.
	_, err = svc.Open(ctx, tenantID, deviceID, "127.0.0.1")
	require.NoError(t, err)

	staleSeen := time.Now().UTC().Add(-10 * time.Minute)
	require.NoError(t, svc.Touch(ctx, tenantID, deviceID, staleSeen))

	// Before the sweep the device is online.
	require.Equal(t, "online", latestStatus(t, ctx, pool, tenantID, deviceID),
		"device is online before the sweep")

	// cutoff is newer than the stale last_seen_at, so the session is past the
	// window and must be swept offline.
	cutoff := time.Now().UTC().Add(-5 * time.Minute)

	n, err := repo.SweepStale(ctx, cutoff)
	require.NoError(t, err)
	require.GreaterOrEqual(t, n, int64(1), "first sweep flips at least one stale row")

	// Session row is offline + disconnected.
	var sessStatus string
	var disconnectedAt *time.Time
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT status, disconnected_at FROM gateway.device_connection_session
		 WHERE tenant_id=$1 AND device_id=$2`,
		tenantID, deviceID).Scan(&sessStatus, &disconnectedAt))
	require.Equal(t, "offline", sessStatus, "swept session is offline")
	require.NotNil(t, disconnectedAt, "swept session has disconnected_at stamped")

	// device_latest_state online_status flipped offline (read from the DB —
	// durable row is the source of truth).
	require.Equal(t, "offline", latestStatus(t, ctx, pool, tenantID, deviceID),
		"swept device_latest_state is offline")

	// Idempotent: a second sweep with the same cutoff touches zero rows and the
	// end state is identical.
	n2, err := repo.SweepStale(ctx, cutoff)
	require.NoError(t, err)
	require.Equal(t, int64(0), n2, "second sweep touches zero rows (idempotent)")
	require.Equal(t, "offline", latestStatus(t, ctx, pool, tenantID, deviceID),
		"end state unchanged after the second sweep")
}

// latestStatus reads back the durable online_status for a device from
// gateway.device_latest_state.
func latestStatus(t *testing.T, ctx context.Context, pool *pgxpool.Pool, tenantID, deviceID uuid.UUID) string {
	t.Helper()
	var status *string
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT online_status FROM gateway.device_latest_state
		 WHERE tenant_id=$1 AND device_id=$2`,
		tenantID, deviceID).Scan(&status))
	require.NotNil(t, status, "online_status is persisted")
	return *status
}
