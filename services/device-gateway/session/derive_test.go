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

// devicePhone mirrors the ingest e2e harness: the seeded device serial. The
// session layer never resolves tenant from the wire — the test supplies the
// device-resolved (tenant_id, device_id) directly, exactly as the ingest path
// would after ResolveTenant.
const devicePhone = "017026293159"

// TestOnlineDerivedFromLastSeen is the GW-07 crit-1 proof: after opening a
// session and touching it, the durable Postgres rows — NOT any in-memory Go
// structure — carry the device's online state. It asserts directly against
// gateway.device_connection_session (exactly one open row) and
// gateway.device_latest_state (online_status='online', last_seen_at == touched
// time). The online_status it checks is read back from the DB, proving the
// stored copy is the source of truth.
func TestOnlineDerivedFromLastSeen(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed session derive test in -short mode")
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

	// Open a session for the device, then touch it with a known time.
	sessionID, err := svc.Open(ctx, tenantID, deviceID, "127.0.0.1")
	require.NoError(t, err)
	require.NotEqual(t, uuid.Nil, sessionID, "Open returns the new session id")

	touchedAt := time.Now().UTC().Truncate(time.Millisecond)
	require.NoError(t, svc.Touch(ctx, tenantID, deviceID, touchedAt))

	// Exactly one OPEN session row for this device (disconnected_at IS NULL),
	// carrying the gateway_instance_id stamped by the service.
	var openCount int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM gateway.device_connection_session
		 WHERE tenant_id=$1 AND device_id=$2 AND disconnected_at IS NULL`,
		tenantID, deviceID).Scan(&openCount))
	require.Equal(t, 1, openCount, "exactly one open session row")

	var instanceID *string
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT gateway_instance_id FROM gateway.device_connection_session
		 WHERE tenant_id=$1 AND device_id=$2 AND disconnected_at IS NULL`,
		tenantID, deviceID).Scan(&instanceID))
	require.NotNil(t, instanceID, "gateway_instance_id is stamped from config")
	require.Equal(t, "test-instance", *instanceID)

	// device_latest_state online_status is read back from the DB — the durable
	// row is the source of truth (crit 1), never an in-memory map.
	var onlineStatus *string
	var lastSeen time.Time
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT online_status, last_seen_at FROM gateway.device_latest_state
		 WHERE tenant_id=$1 AND device_id=$2`,
		tenantID, deviceID).Scan(&onlineStatus, &lastSeen))
	require.NotNil(t, onlineStatus, "online_status is persisted")
	require.Equal(t, "online", *onlineStatus, "online derived from last_seen, stored in Postgres")
	require.WithinDuration(t, touchedAt, lastSeen.UTC(), time.Second,
		"last_seen_at reflects the touched time")
}

// TestReconnectSupersedes proves the at-most-one-active-row invariant: a second
// Open for the same device supersedes the prior still-open row (status
// 'superseded', disconnected_at set), leaving exactly one row with
// disconnected_at IS NULL.
func TestReconnectSupersedes(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed reconnect-supersede test in -short mode")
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

	firstID, err := svc.Open(ctx, tenantID, deviceID, "127.0.0.1")
	require.NoError(t, err)
	secondID, err := svc.Open(ctx, tenantID, deviceID, "127.0.0.2")
	require.NoError(t, err)
	require.NotEqual(t, firstID, secondID, "reconnect mints a new session id")

	// At most one open row.
	var openCount int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT count(*) FROM gateway.device_connection_session
		 WHERE tenant_id=$1 AND device_id=$2 AND disconnected_at IS NULL`,
		tenantID, deviceID).Scan(&openCount))
	require.Equal(t, 1, openCount, "reconnect leaves exactly one open session row")

	// The new row is the open one.
	var openID uuid.UUID
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT id FROM gateway.device_connection_session
		 WHERE tenant_id=$1 AND device_id=$2 AND disconnected_at IS NULL`,
		tenantID, deviceID).Scan(&openID))
	require.Equal(t, secondID, openID, "the latest session is the open one")

	// The prior row is superseded + disconnected.
	var priorStatus string
	var priorDisconnected *time.Time
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT status, disconnected_at FROM gateway.device_connection_session
		 WHERE id=$1`, firstID).Scan(&priorStatus, &priorDisconnected))
	require.Equal(t, "superseded", priorStatus, "prior session is superseded")
	require.NotNil(t, priorDisconnected, "prior session has disconnected_at set")
}

// seedDevice inserts a tenant + device (serial == devicePhone) mirroring the
// ingest e2e seed, returning the device-resolved (tenant_id, device_id) the
// session layer operates under.
func seedDevice(t *testing.T, ctx context.Context, pool *pgxpool.Pool) (tenantID, deviceID uuid.UUID) {
	t.Helper()
	tenantID = uuid.Must(uuid.NewV7())
	deviceID = uuid.Must(uuid.NewV7())
	_, err := pool.Exec(ctx,
		"INSERT INTO gateway.tenants (id, name) VALUES ($1, $2)",
		tenantID, "tenant-"+tenantID.String())
	require.NoError(t, err)
	_, err = pool.Exec(ctx,
		"INSERT INTO gateway.devices (id, tenant_id, serial) VALUES ($1, $2, $3)",
		deviceID, tenantID, devicePhone)
	require.NoError(t, err)
	return tenantID, deviceID
}
