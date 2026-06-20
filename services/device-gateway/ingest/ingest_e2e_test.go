package ingest_test

import (
	"context"
	"net"
	"testing"
	"time"

	sharedlogger "github.com/heitsi/heitsi/packages/shared-logger"
	"github.com/heitsi/heitsi/services/device-gateway/ingest"
	"github.com/heitsi/heitsi/services/device-gateway/internal/jt808"
	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/heitsi/heitsi/services/device-gateway/tcp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// devicePhone is the terminal phone the codec decodes from the captured MC105
// frame (6-byte BCD 01 70 26 29 31 59). The seeded device serial MUST equal this
// exact value (Assumption A1) or every frame is rejected as unregistered.
const devicePhone = "017026293159"

// TestIngestEndToEnd is the criterion-1 walking-slice proof: the simulator opens a
// real TCP connection to the gateway and sends a single 0x0200 location frame; the
// gateway decodes it, resolves the tenant by phone, persists ONE device_raw_message
// row plus ONE device_position_event row in ONE transaction sharing the same
// raw_message_id, then sends a 0x8001 ACK — all proven against a real testcontainers
// Postgres. gps_time is the BCD GMT+8 device time converted to UTC (GW-10).
func TestIngestEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed ingest e2e in -short mode")
	}
	ctx := context.Background()

	adminDSN, _ := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)

	pool, err := pgxpool.New(ctx, adminDSN)
	require.NoError(t, err)
	defer pool.Close()

	// Seed one tenant + one device whose serial == the decoder's phone output.
	tenantID := uuid.Must(uuid.NewV7())
	deviceID := uuid.Must(uuid.NewV7())
	seedTenant(t, ctx, pool, tenantID)
	_, err = pool.Exec(ctx,
		"INSERT INTO gateway.devices (id, tenant_id, serial) VALUES ($1, $2, $3)",
		deviceID, tenantID, devicePhone)
	require.NoError(t, err)

	// Wire the real ingest service + TCP server on an ephemeral port.
	codec, err := jt808.NewCodec()
	require.NoError(t, err)
	svc := ingest.NewService(ingest.NewRepository(pool), codec)
	srv := tcp.NewServer(&tcp.ServerConfig{
		Logger: sharedlogger.New("error"),
		Ingest: svc,
		Addr:   "127.0.0.1:0",
	})
	require.NoError(t, srv.Listen())

	serveCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(serveCtx) }()

	// Drive the gateway over real TCP with the golden 0x0200 frame.
	ack := sendGoldenLocation(t, srv.Addr().String(), codec.Location())
	require.NotEmpty(t, ack, "gateway must return a 0x8001 ACK after commit")

	// The ACK must be a decodable 0x8001 general response addressed to the device.
	ackMsg, err := codec.Decode(ack)
	require.NoError(t, err)
	require.Equal(t, uint16(0x8001), ackMsg.Header.MessageID)
	require.Equal(t, devicePhone, ackMsg.Header.Phone)

	// Exactly one raw row and one position row for this device, sharing raw_message_id.
	var rawCount, posCount int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM gateway.device_raw_message WHERE tenant_id=$1 AND device_id=$2",
		tenantID, deviceID).Scan(&rawCount))
	require.Equal(t, 1, rawCount, "exactly one raw row")

	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM gateway.device_position_event WHERE tenant_id=$1 AND device_id=$2",
		tenantID, deviceID).Scan(&posCount))
	require.Equal(t, 1, posCount, "exactly one position row")

	var rawID, posRawID int64
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT id FROM gateway.device_raw_message WHERE tenant_id=$1 AND device_id=$2",
		tenantID, deviceID).Scan(&rawID))

	var gpsTime time.Time
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT raw_message_id, gps_time FROM gateway.device_position_event WHERE tenant_id=$1 AND device_id=$2",
		tenantID, deviceID).Scan(&posRawID, &gpsTime))

	// The position row links back to the exact raw packet it was decoded from.
	require.Equal(t, rawID, posRawID, "position.raw_message_id == raw.id (one tx linkage)")

	// gps_time is the BCD GMT+8 device time converted to UTC (GW-10 end-to-end).
	require.Equal(t, time.Date(2026, 5, 7, 12, 55, 13, 0, time.UTC), gpsTime.UTC())
}

// sendGoldenLocation dials the gateway, sends the captured-MC105 0x0200 location
// frame (reusing the jt808 encode path — no hand-rolled bytes), and returns the
// gateway's reply (the 0x8001 ACK inner bytes).
func sendGoldenLocation(t *testing.T, addr string, tz *time.Location) []byte {
	t.Helper()
	loc := &jt808.Location{
		Alarm:     0x00000000,
		Status:    0x000c0007,
		Latitude:  6753713,
		Longitude: 39068296,
		Altitude:  100,
		Speed:     0,
		Direction: 184,
		GpsTime:   time.Date(2026, 5, 7, 12, 55, 13, 0, time.UTC),
	}
	frame, err := jt808.EncodeLocationFrame(devicePhone, 0x015c, loc, tz)
	require.NoError(t, err)

	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	require.NoError(t, err)
	defer conn.Close()
	require.NoError(t, conn.SetDeadline(time.Now().Add(5*time.Second)))

	_, err = conn.Write(frame)
	require.NoError(t, err)

	inner, err := jt808.NewFrameReader(conn).ReadFrame()
	require.NoError(t, err)
	return inner
}

// seedTenant inserts a bare gateway.tenants row so the device FK resolves.
func seedTenant(t *testing.T, ctx context.Context, pool *pgxpool.Pool, tenantID uuid.UUID) {
	t.Helper()
	_, err := pool.Exec(ctx, "INSERT INTO gateway.tenants (id, name) VALUES ($1, $2)", tenantID, "tenant-"+tenantID.String())
	require.NoError(t, err)
}
