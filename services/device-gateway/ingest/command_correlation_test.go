package ingest_test

import (
	"bytes"
	"context"
	"testing"
	"time"

	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/command"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/heitsi/heitsi/services/device-gateway/ingest"
	"github.com/heitsi/heitsi/services/device-gateway/internal/jt808"
	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// frameInner runs a complete 0x7e-framed wire frame back through the FrameReader to
// recover its UNESCAPED inner bytes (what Service.Handle expects as its first arg).
func frameInner(t *testing.T, wire []byte) []byte {
	t.Helper()
	inner, err := jt808.NewFrameReader(bytes.NewReader(wire)).ReadFrame()
	require.NoError(t, err)
	return inner
}

// TestInboundGeneralResponseCorrelates is the CMD-03 end-to-end proof: a dispatched
// command in status='dispatching' with a recorded dispatch_serial S; an inbound device
// 0x0001 general-response whose body ackSerial==S is fed through Service.Handle (with the
// command correlator wired); afterwards a device_command_response row exists with
// command_id == the command's correlation_id AND device_command.status is 'acknowledged'.
// A 0x0001 whose ackSerial matches NO dispatched command is a recognized no-op (raw
// persisted, no correlation row, no ACK echo) — never a crash.
func TestInboundGeneralResponseCorrelates(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed command-correlation e2e in -short mode")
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

	// Seed a command already dispatched with serial S (status='dispatching',
	// dispatch_serial=S), the steady state when the device's 0x0001 arrives.
	const dispatchSerial uint16 = 0x015c
	cmdID := uuid.Must(uuid.NewV7())
	pg := func(id uuid.UUID) pgtype.UUID { return pgtype.UUID{Bytes: id, Valid: true} }
	s := int32(dispatchSerial)
	err = sharedconfig.WithTenant(ctx, pool, tenantID, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		if err := q.InsertDeviceCommand(ctx, sqlc.InsertDeviceCommandParams{
			ID:             pg(cmdID),
			TenantID:       pg(tenantID),
			DeviceID:       pg(deviceID),
			CommandType:    "engine_cut",
			CommandPayload: []byte(`{}`),
			ExpiresAt:      pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true},
			CorrelationID:  pg(cmdID),
		}); err != nil {
			return err
		}
		if _, ok, cerr := command.Claim(ctx, q, tenantID, cmdID); cerr != nil || !ok {
			return cerr
		}
		return q.RecordDispatchSerial(ctx, sqlc.RecordDispatchSerialParams{
			DispatchSerial: &s, TenantID: pg(tenantID), ID: pg(cmdID),
		})
	})
	require.NoError(t, err)

	// Ingest service with the command correlator wired (CMD-03 spine).
	codec, err := jt808.NewCodec()
	require.NoError(t, err)
	svc := ingest.NewService(ingest.NewRepository(pool), codec).
		WithCommandCorrelator(command.CorrelateResponse)

	// Inbound device 0x0001 answering platform serial S (ackMsgID 0x8300, result 0).
	wire, err := jt808.EncodeDeviceGeneralResponse(devicePhone, 0x0007, dispatchSerial, 0x8300, 0)
	require.NoError(t, err)
	reply, res, herr := svc.Handle(ctx, frameInner(t, wire), wire, time.Now().UTC(), "127.0.0.1:1")
	require.NoError(t, herr)
	require.True(t, res.Resolved)
	require.Nil(t, reply, "a device 0x0001 RESPONSE is not ACKed back (no 0x8001 echo)")

	// The command flipped to 'acknowledged' and a response row keyed on correlation_id exists.
	var status string
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT status FROM gateway.device_command WHERE tenant_id=$1 AND id=$2",
		tenantID, cmdID).Scan(&status))
	require.Equal(t, "acknowledged", status, "the originating command is acknowledged (CMD-03)")

	var respCount int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM gateway.device_command_response WHERE tenant_id=$1 AND command_id=$2",
		tenantID, cmdID).Scan(&respCount))
	require.Equal(t, 1, respCount, "exactly one response row keyed on the correlation_id")

	// The raw frame is still persisted (database-first invariant for the 0x0001 branch).
	var rawCount int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM gateway.device_raw_message WHERE tenant_id=$1 AND device_id=$2",
		tenantID, deviceID).Scan(&rawCount))
	require.GreaterOrEqual(t, rawCount, 1, "the inbound 0x0001 frame is persisted raw (database-first)")
}

// TestInboundGeneralResponseNoMatch proves the no-match 0x0001 path is a benign no-op:
// an inbound 0x0001 whose ackSerial matches no dispatched command persists raw, writes
// NO correlation row, returns no ACK, and never errors.
func TestInboundGeneralResponseNoMatch(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed command-correlation e2e in -short mode")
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
	svc := ingest.NewService(ingest.NewRepository(pool), codec).
		WithCommandCorrelator(command.CorrelateResponse)

	wire, err := jt808.EncodeDeviceGeneralResponse(devicePhone, 0x0009, 0xBEEF, 0x8300, 0)
	require.NoError(t, err)
	reply, res, herr := svc.Handle(ctx, frameInner(t, wire), wire, time.Now().UTC(), "127.0.0.1:1")
	require.NoError(t, herr, "an unmatched 0x0001 is a no-op, never an error")
	require.True(t, res.Resolved)
	require.Nil(t, reply)

	var respCount int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM gateway.device_command_response WHERE tenant_id=$1",
		tenantID).Scan(&respCount))
	require.Equal(t, 0, respCount, "no correlation row for an unmatched ackSerial")
}

// TestInboundGeneralResponseNilCorrelatorNoOp proves the optional-setter contract: with
// NO correlator wired, the inbound 0x0001 branch is a persist-only no-op (existing
// ingest behavior unchanged) — raw persisted, no ACK, no error, no correlation.
func TestInboundGeneralResponseNilCorrelatorNoOp(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed command-correlation e2e in -short mode")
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
	svc := ingest.NewService(ingest.NewRepository(pool), codec) // NO correlator wired

	wire, err := jt808.EncodeDeviceGeneralResponse(devicePhone, 0x000a, 0x0001, 0x8300, 0)
	require.NoError(t, err)
	reply, res, herr := svc.Handle(ctx, frameInner(t, wire), wire, time.Now().UTC(), "127.0.0.1:1")
	require.NoError(t, herr)
	require.True(t, res.Resolved)
	require.Nil(t, reply)

	var rawCount int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM gateway.device_raw_message WHERE tenant_id=$1 AND device_id=$2",
		tenantID, deviceID).Scan(&rawCount))
	require.Equal(t, 1, rawCount, "raw persisted even with no correlator (database-first)")
}
