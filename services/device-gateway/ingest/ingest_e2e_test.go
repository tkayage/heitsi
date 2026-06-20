package ingest_test

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	sharedlogger "github.com/heitsi/heitsi/packages/shared-logger"
	"github.com/heitsi/heitsi/services/device-gateway/ingest"
	"github.com/heitsi/heitsi/services/device-gateway/internal/jt808"
	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/heitsi/heitsi/services/device-gateway/session"
	"github.com/heitsi/heitsi/services/device-gateway/tcp"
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

	// source_ip is populated from the connection's remote address (IN-01): the
	// loopback dial resolves to 127.0.0.1, so the column is non-NULL.
	var sourceIP *string
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT host(source_ip) FROM gateway.device_raw_message WHERE tenant_id=$1 AND device_id=$2",
		tenantID, deviceID).Scan(&sourceIP))
	require.NotNil(t, sourceIP, "source_ip is persisted from the remote address (IN-01)")
	require.Equal(t, "127.0.0.1", *sourceIP)

	// gps_time is the BCD GMT+8 device time converted to UTC (GW-10 end-to-end).
	require.Equal(t, time.Date(2026, 5, 7, 12, 55, 13, 0, time.UTC), gpsTime.UTC())
}

// TestIngestFragmentedMessageRawPersistence proves WR-02: a multi-packet (bit-13)
// 0x0200 location split into N fragments persists ONE raw row per fragment (each
// holding that fragment's own wire bytes), and the assembled message's normalized
// position row links back to the completing fragment's raw row — so the raw anchor
// for a reassembled message is the complete fragment set, not just the final frame.
func TestIngestFragmentedMessageRawPersistence(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed fragmented-message e2e in -short mode")
	}
	ctx := context.Background()

	adminDSN, _ := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)

	pool, err := pgxpool.New(ctx, adminDSN)
	require.NoError(t, err)
	defer pool.Close()

	tenantID := uuid.Must(uuid.NewV7())
	deviceID := uuid.Must(uuid.NewV7())
	seedTenant(t, ctx, pool, tenantID)
	_, err = pool.Exec(ctx,
		"INSERT INTO gateway.devices (id, tenant_id, serial) VALUES ($1, $2, $3)",
		deviceID, tenantID, devicePhone)
	require.NoError(t, err)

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

	// Build a full 0x0200 location body, then split it across 2 fragments of a
	// bit-13 group and send both over one connection.
	loc := &jt808.Location{
		Alarm: 0, Status: 0x000c0007,
		Latitude: 6753713, Longitude: 39068296, Altitude: 100, Speed: 0, Direction: 184,
		GpsTime: time.Date(2026, 5, 7, 12, 55, 13, 0, time.UTC),
	}
	fullBody, err := jt808.EncodeLocationBody(loc, codec.Location())
	require.NoError(t, err)
	const total = 2
	mid := len(fullBody) / 2
	frags := [][]byte{fullBody[:mid], fullBody[mid:]}

	conn, err := net.DialTimeout("tcp", srv.Addr().String(), 5*time.Second)
	require.NoError(t, err)
	defer conn.Close()
	require.NoError(t, conn.SetDeadline(time.Now().Add(10*time.Second)))
	fr := jt808.NewFrameReader(conn)

	const group = 0x0700
	var gotAck bool
	for i := 0; i < total; i++ {
		wire, ferr := jt808.EncodeFragmentFrame(0x0200, devicePhone, group, total, uint16(i+1), frags[i])
		require.NoError(t, ferr)
		_, werr := conn.Write(wire)
		require.NoError(t, werr)
		if i == total-1 {
			// The completing fragment yields the 0x8001 ACK; earlier fragments do not.
			conn.SetReadDeadline(time.Now().Add(3 * time.Second))
			inner, rerr := fr.ReadFrame()
			require.NoError(t, rerr)
			msg, derr := codec.Decode(inner)
			require.NoError(t, derr)
			require.Equal(t, uint16(0x8001), msg.Header.MessageID, "completing fragment is ACKed")
			gotAck = true
		}
	}
	require.True(t, gotAck)

	// N raw rows — one per fragment — each capturing its own fragment's wire bytes.
	var rawCount int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM gateway.device_raw_message WHERE tenant_id=$1 AND device_id=$2 AND message_type=$3",
		tenantID, deviceID, "0x0200").Scan(&rawCount))
	require.Equal(t, total, rawCount, "one raw row per fragment (complete raw anchor)")

	// Exactly one normalized position row for the assembled message.
	var posCount int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM gateway.device_position_event WHERE tenant_id=$1 AND device_id=$2",
		tenantID, deviceID).Scan(&posCount))
	require.Equal(t, 1, posCount, "the assembled message yields one position row")

	// The position row links to an existing raw row (the completing fragment's).
	var linked int
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT count(*) FROM gateway.device_position_event p
		JOIN gateway.device_raw_message r ON r.id = p.raw_message_id
		WHERE p.tenant_id=$1 AND p.device_id=$2`,
		tenantID, deviceID).Scan(&linked))
	require.Equal(t, 1, linked, "position row anchors to a persisted fragment raw row")

	// The assembled gps_time round-trips (the concatenated body decoded correctly).
	var gpsTime time.Time
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT gps_time FROM gateway.device_position_event WHERE tenant_id=$1 AND device_id=$2",
		tenantID, deviceID).Scan(&gpsTime))
	require.Equal(t, time.Date(2026, 5, 7, 12, 55, 13, 0, time.UTC), gpsTime.UTC())
}

// TestResolveTenantGuards proves WR-05: ResolveTenant rejects an unregistered
// serial with ErrUnregisteredDevice and resolves a registered one to its owning
// (device, tenant). The :many lookup's explicit len(rows) > 1 -> ErrAmbiguousDevice
// branch cannot be exercised through the DB (the global UNIQUE(serial) constraint
// makes multiplicity impossible — proven by the schema_test), so this asserts the
// reachable guards; the ambiguous branch is a real, compiled defense for the
// constraint-dropped case.
func TestResolveTenantGuards(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed resolve-tenant test in -short mode")
	}
	ctx := context.Background()

	adminDSN, _ := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)

	pool, err := pgxpool.New(ctx, adminDSN)
	require.NoError(t, err)
	defer pool.Close()

	repo := ingest.NewRepository(pool)

	// Unregistered serial -> ErrUnregisteredDevice (nothing seeded yet).
	_, err = repo.ResolveTenant(ctx, devicePhone)
	require.ErrorIs(t, err, ingest.ErrUnregisteredDevice, "unknown serial must reject")

	// Seed the device, then the same serial resolves to its (device, tenant).
	tenantID := uuid.Must(uuid.NewV7())
	deviceID := uuid.Must(uuid.NewV7())
	seedTenant(t, ctx, pool, tenantID)
	_, err = pool.Exec(ctx,
		"INSERT INTO gateway.devices (id, tenant_id, serial) VALUES ($1, $2, $3)",
		deviceID, tenantID, devicePhone)
	require.NoError(t, err)

	rd, err := repo.ResolveTenant(ctx, devicePhone)
	require.NoError(t, err)
	require.Equal(t, deviceID, rd.DeviceID)
	require.Equal(t, tenantID, rd.TenantID)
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

// TestIngestSequenceEndToEnd widens criterion 1 (GW-03) to the full message
// surface over ONE real TCP connection: register(0x0100) → auth(0x0102) →
// heartbeat(0x0002) → location(0x0200) → batch(0x0704, 5 items) → alarm 0x0200 →
// status 0x0200, plus a deliberately corrupted-checksum frame. It asserts:
//   - one raw row per message (handshake + telemetry + bad frame);
//   - 1 position row for the location, 5 for the batch, plus the alarm/status
//     position rows — each telemetry message's rows share its raw_message_id;
//   - an alarm row for the alarm frame and a status row for the status frame;
//   - ZERO device_ai_event rows (the AI seam is DEFERRED);
//   - the bad-checksum frame persists a raw parse_error row with NO event row and
//     NO positive ACK (GW-04).
func TestIngestSequenceEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed ingest sequence e2e in -short mode")
	}
	ctx := context.Background()

	adminDSN, _ := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)

	pool, err := pgxpool.New(ctx, adminDSN)
	require.NoError(t, err)
	defer pool.Close()

	tenantID := uuid.Must(uuid.NewV7())
	deviceID := uuid.Must(uuid.NewV7())
	seedTenant(t, ctx, pool, tenantID)
	_, err = pool.Exec(ctx,
		"INSERT INTO gateway.devices (id, tenant_id, serial) VALUES ($1, $2, $3)",
		deviceID, tenantID, devicePhone)
	require.NoError(t, err)

	// Capture a start time before the sequence so we can assert the heartbeat
	// bumped last_seen_at to a fresh value (>= sequenceStart).
	sequenceStart := time.Now().UTC().Add(-time.Second)

	codec, err := jt808.NewCodec()
	require.NoError(t, err)
	// Wire the durable session substrate (GW-07) so the sequence leaves session +
	// latest-state rows: the ingest service Touches per frame, and the TCP server
	// Opens the session on the first resolvable frame, binds the per-pod Registry,
	// and Closes on disconnect.
	sessionRepo := session.NewRepository(pool)
	sessionSvc := session.NewService(sessionRepo, "sim-instance")
	svc := ingest.NewService(ingest.NewRepository(pool), codec).WithSession(sessionSvc)
	srv := tcp.NewServer(&tcp.ServerConfig{
		Logger:     sharedlogger.New("error"),
		Ingest:     svc,
		Addr:       "127.0.0.1:0",
		Session:    sessionSvc,
		InstanceID: "sim-instance",
		Registry:   session.NewRegistry(),
	})
	require.NoError(t, srv.Listen())

	serveCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(serveCtx) }()

	// Drive the full sequence over ONE connection, reading each reply.
	runSequence(t, srv.Addr().String(), codec.Location())

	// --- Row-count assertions ------------------------------------------------
	// Raw rows now include the handshake class: register/auth/heartbeat each
	// persist ONE raw frame BEFORE replying (WR-01, persist-raw-before-ACK), in
	// addition to the telemetry (location + batch + alarm + status) and the
	// bad-checksum parse_error raw rows. Handshake raw rows carry no normalized
	// event, so the position/alarm/status counts below are unchanged.
	var posCount int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM gateway.device_position_event WHERE tenant_id=$1 AND device_id=$2",
		tenantID, deviceID).Scan(&posCount))
	// 1 (location) + 5 (batch) + 1 (alarm frame is a 0x0200 → also a position) +
	// 1 (status frame is a 0x0200 → also a position) = 8.
	require.Equal(t, 8, posCount, "1 location + 5 batch + alarm-frame + status-frame position rows")

	var alarmCount int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM gateway.device_alarm_event WHERE tenant_id=$1 AND device_id=$2",
		tenantID, deviceID).Scan(&alarmCount))
	require.Equal(t, 1, alarmCount, "exactly one alarm row (the overspeed frame)")

	var statusCount int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM gateway.device_status_event WHERE tenant_id=$1 AND device_id=$2",
		tenantID, deviceID).Scan(&statusCount))
	require.GreaterOrEqual(t, statusCount, 1, "at least one status row (status frame)")

	// AI is DEFERRED: zero device_ai_event rows.
	var aiCount int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM gateway.device_ai_event WHERE tenant_id=$1 AND device_id=$2",
		tenantID, deviceID).Scan(&aiCount))
	require.Equal(t, 0, aiCount, "AI emission is deferred — no device_ai_event rows")

	// --- Batch raw_message_id linkage ---------------------------------------
	// The 5 batch position rows must all share ONE raw_message_id (one raw row → N
	// positions in one tx). Find the raw row for the 0x0704 message and assert 5
	// positions reference it.
	var batchRawID int64
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT id FROM gateway.device_raw_message WHERE tenant_id=$1 AND device_id=$2 AND message_type=$3",
		tenantID, deviceID, "0x0704").Scan(&batchRawID))
	var batchPosCount int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM gateway.device_position_event WHERE tenant_id=$1 AND raw_message_id=$2",
		tenantID, batchRawID).Scan(&batchPosCount))
	require.Equal(t, 5, batchPosCount, "all 5 batch positions share the one raw_message_id")

	// --- Bad-checksum parse-error path (GW-04) ------------------------------
	var parseErrCount int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM gateway.device_raw_message WHERE tenant_id=$1 AND device_id=$2 AND message_type=$3",
		tenantID, deviceID, "parse_error").Scan(&parseErrCount))
	require.Equal(t, 1, parseErrCount, "the bad-checksum frame persists ONE raw parse_error row")

	// --- Handshake raw persistence (WR-01) ----------------------------------
	// Register/auth/heartbeat each persist exactly ONE raw frame (no normalized
	// event), satisfying persist-raw-before-ACK for the handshake class.
	for _, mt := range []string{"0x0100", "0x0102", "0x0002"} {
		var hsCount int
		require.NoError(t, pool.QueryRow(ctx,
			"SELECT count(*) FROM gateway.device_raw_message WHERE tenant_id=$1 AND device_id=$2 AND message_type=$3",
			tenantID, deviceID, mt).Scan(&hsCount))
		require.Equal(t, 1, hsCount, "handshake %s persists one raw row before ACK (WR-01)", mt)
	}

	// --- Durable session + online state (GW-07) -----------------------------
	// The sequence (incl. the 0x0002 heartbeat) opened a session stamped with this
	// gateway's instance id. The connection is dropped by the trailing bad-checksum
	// frame, so the session is then Closed on disconnect — but the durable proof of
	// the device having been online survives: exactly one session row exists for the
	// device, carrying the gateway_instance_id (the rediscovery substrate).
	var sessionCount int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM gateway.device_connection_session WHERE tenant_id=$1 AND device_id=$2",
		tenantID, deviceID).Scan(&sessionCount))
	require.Equal(t, 1, sessionCount, "the sequence leaves exactly one session row for the device")

	var sessInstanceID *string
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT gateway_instance_id FROM gateway.device_connection_session WHERE tenant_id=$1 AND device_id=$2",
		tenantID, deviceID).Scan(&sessInstanceID))
	require.NotNil(t, sessInstanceID, "the session records the owning gateway_instance_id (crit 3 substrate)")
	require.Equal(t, "sim-instance", *sessInstanceID)

	// device_latest_state carries a fresh last_seen_at bumped by the heartbeat +
	// telemetry frames — the durable, derived online snapshot (crit 1). The
	// online_status is read back from Postgres; the heartbeat at minimum bumped
	// last_seen_at to a value at/after the sequence start.
	var onlineStatus *string
	var lastSeen time.Time
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT online_status, last_seen_at FROM gateway.device_latest_state WHERE tenant_id=$1 AND device_id=$2",
		tenantID, deviceID).Scan(&onlineStatus, &lastSeen))
	require.NotNil(t, onlineStatus, "device_latest_state online_status is persisted")
	require.GreaterOrEqual(t, lastSeen.UTC().Unix(), sequenceStart.Unix(),
		"the heartbeat bumped last_seen_at to a fresh value")
}

// runSequence drives the full device sequence over one TCP connection, reusing the
// jt808 encoders (no hand-rolled bytes). Handshake/telemetry frames each expect a
// reply; the trailing bad-checksum frame must NOT yield a positive ACK.
func runSequence(t *testing.T, addr string, tz *time.Location) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	require.NoError(t, err)
	defer conn.Close()
	require.NoError(t, conn.SetDeadline(time.Now().Add(10*time.Second)))
	fr := jt808.NewFrameReader(conn)

	base := func() *jt808.Location {
		return &jt808.Location{
			Alarm: 0, Status: 0x000c0007,
			Latitude: 6753713, Longitude: 39068296, Altitude: 100, Speed: 0, Direction: 184,
			GpsTime: time.Date(2026, 5, 7, 12, 55, 13, 0, time.UTC),
		}
	}

	// 1. register → expect 0x8100.
	frame, err := jt808.EncodeRegisterFrame(devicePhone, 0x015a, &jt808.Register{
		Manufacturer: "HT", Model: "MC105", TerminalID: "1702629", Plate: "0",
	})
	require.NoError(t, err)
	require.Equal(t, uint16(0x8100), sendExpectReply(t, conn, fr, frame))

	// 2. auth → expect 0x8001.
	frame, err = jt808.EncodeAuthFrame(devicePhone, 0x015b, "1147794261")
	require.NoError(t, err)
	require.Equal(t, uint16(0x8001), sendExpectReply(t, conn, fr, frame))

	// 3. heartbeat → expect 0x8001.
	frame, err = jt808.EncodeHeartbeatFrame(devicePhone, 0x015c)
	require.NoError(t, err)
	require.Equal(t, uint16(0x8001), sendExpectReply(t, conn, fr, frame))

	// 4. location → expect 0x8001.
	frame, err = jt808.EncodeLocationFrame(devicePhone, 0x015d, base(), tz)
	require.NoError(t, err)
	require.Equal(t, uint16(0x8001), sendExpectReply(t, conn, fr, frame))

	// 5. batch of 5 → expect 0x8001.
	items := make([]jt808.Location, 5)
	for i := range items {
		items[i] = *base()
	}
	frame, err = jt808.EncodeBatchFrame(devicePhone, 0x015e, &jt808.Batch{Count: 5, Type: 0, Items: items}, tz)
	require.NoError(t, err)
	require.Equal(t, uint16(0x8001), sendExpectReply(t, conn, fr, frame))

	// 6. alarm 0x0200 (overspeed bit) → expect 0x8001.
	al := base()
	al.Alarm = 1 << 1
	frame, err = jt808.EncodeLocationFrame(devicePhone, 0x015f, al, tz)
	require.NoError(t, err)
	require.Equal(t, uint16(0x8001), sendExpectReply(t, conn, fr, frame))

	// 7. status 0x0200 (ACC + positioned + TLVs) → expect 0x8001.
	st := base()
	st.Status = (1 << 0) | (1 << 1)
	st.AdditionalInfo = map[byte][]byte{0x30: {23}, 0x31: {18}}
	frame, err = jt808.EncodeLocationFrame(devicePhone, 0x0160, st, tz)
	require.NoError(t, err)
	require.Equal(t, uint16(0x8001), sendExpectReply(t, conn, fr, frame))

	// 8. bad-checksum frame: corrupt the last (checksum) inner byte. The server
	// persists a raw parse_error row and does NOT ACK — so it drops the connection
	// without a reply. We send it LAST (the conn close after is expected).
	good, err := jt808.EncodeLocationFrame(devicePhone, 0x0161, base(), tz)
	require.NoError(t, err)
	bad := corruptChecksum(good)
	_, err = conn.Write(bad)
	require.NoError(t, err)
	// No positive ACK: the server drops the connection. A read should hit EOF/close,
	// NOT a decodable 0x8001.
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if reply, rerr := fr.ReadFrame(); rerr == nil {
		// If anything came back it must NOT be a success ACK for this bad frame.
		c, _ := jt808.NewCodec()
		if msg, derr := c.Decode(reply); derr == nil {
			require.NotEqual(t, uint16(0x8001), msg.Header.MessageID, "bad-checksum frame must not be positively ACKed")
		}
	}
}

// sendExpectReply writes frame, reads the next reply frame, decodes it, and returns
// its message id. Fails the test on any I/O or decode error.
func sendExpectReply(t *testing.T, conn net.Conn, fr *jt808.FrameReader, frame []byte) uint16 {
	t.Helper()
	_, err := conn.Write(frame)
	require.NoError(t, err)
	inner, err := fr.ReadFrame()
	require.NoError(t, err)
	c, err := jt808.NewCodec()
	require.NoError(t, err)
	msg, err := c.Decode(inner)
	require.NoError(t, err)
	return msg.Header.MessageID
}

// corruptChecksum flips the checksum byte of an encoded wire frame so the gateway's
// XOR verification fails (the bad-checksum path, GW-04). The wire layout is
// 0x7e <escaped payload+checksum> 0x7e; flipping a byte just before the trailing
// flag corrupts the (escaped) checksum region without changing the framing.
func corruptChecksum(wire []byte) []byte {
	out := make([]byte, len(wire))
	copy(out, wire)
	if len(out) >= 3 {
		out[len(out)-2] ^= 0xff // byte just before the closing 0x7e flag
	}
	return out
}
