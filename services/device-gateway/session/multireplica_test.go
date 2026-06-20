package session_test

import (
	"context"
	"testing"

	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/heitsi/heitsi/services/device-gateway/session"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// TestTwoInstanceRediscoverable is the GW-07 crit-3 proof: the owning gateway
// replica is rediscoverable from Postgres. A device opens a session via a Service
// constructed with instanceID "pod-a"; the active session row records "pod-a" and
// repo.GetActiveSession reads it back tenant-scoped. The device then reconnects
// via a Service constructed with instanceID "pod-b" (a different replica); the new
// Open supersedes the prior open row and the active session now records "pod-b".
// The live net.Conn is never persisted — only the gateway_instance_id indirection
// is durable, so a future (Phase 5) dispatcher can rediscover which pod owns the
// socket purely from the durable state.
func TestTwoInstanceRediscoverable(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed multi-replica rediscovery test in -short mode")
	}
	ctx := context.Background()

	adminDSN, _ := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)

	pool, err := pgxpool.New(ctx, adminDSN)
	require.NoError(t, err)
	defer pool.Close()

	tenantID, deviceID := seedDevice(t, ctx, pool)

	repo := session.NewRepository(pool)

	// --- pod-a opens the session -------------------------------------------
	podA := session.NewService(repo, "pod-a")
	firstID, err := podA.Open(ctx, tenantID, deviceID, "127.0.0.1")
	require.NoError(t, err)

	active, found, err := repo.GetActiveSession(ctx, tenantID, deviceID)
	require.NoError(t, err)
	require.True(t, found, "an active session exists after pod-a opens it")
	require.Equal(t, firstID, active.ID, "the active session is the one pod-a opened")
	require.Equal(t, "pod-a", active.GatewayInstanceID,
		"the owning replica is rediscoverable from Postgres (crit 3)")

	// --- device reconnects to pod-b ----------------------------------------
	podB := session.NewService(repo, "pod-b")
	secondID, err := podB.Open(ctx, tenantID, deviceID, "127.0.0.2")
	require.NoError(t, err)
	require.NotEqual(t, firstID, secondID, "reconnect mints a new session id")

	active, found, err = repo.GetActiveSession(ctx, tenantID, deviceID)
	require.NoError(t, err)
	require.True(t, found, "an active session exists after the reconnect")
	require.Equal(t, secondID, active.ID,
		"the prior pod-a row is superseded; the new pod-b row is active")
	require.Equal(t, "pod-b", active.GatewayInstanceID,
		"reconnect to a different replica records the new owning instance (crit 3)")

	// Exactly one open row survives the reconnect (at-most-one-active invariant).
	var openCount int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM gateway.device_connection_session
		 WHERE tenant_id=$1 AND device_id=$2 AND disconnected_at IS NULL`,
		tenantID, deviceID).Scan(&openCount))
	require.Equal(t, 1, openCount, "reconnect leaves exactly one open session row")
}
