package command

import (
	"testing"
	"time"

	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/require"
)

// seedDispatched seeds a command, claims it (→'dispatching'), and records the given
// dispatch_serial on it — the steady state a command is in when the device's inbound
// 0x0001 general-response arrives. Returns the command id (== correlation_id).
func (h *cmdHarness) seedDispatched(t *testing.T, serial int32) uuid.UUID {
	t.Helper()
	id := h.seedCommand(t, "engine_cut", time.Now().Add(time.Hour))
	s := serial
	err := sharedconfig.WithTenant(h.ctx, h.appPool, h.tenantID, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		if _, ok, cerr := Claim(h.ctx, q, h.tenantID, id); cerr != nil {
			return cerr
		} else {
			require.True(t, ok)
		}
		return q.RecordDispatchSerial(h.ctx, sqlc.RecordDispatchSerialParams{
			DispatchSerial: &s,
			TenantID:       pgUUID(h.tenantID),
			ID:             pgUUID(id),
		})
	})
	require.NoError(t, err)
	return id
}

// TestResolveCommandByDispatchSerial (CMD-03): a dispatched command whose dispatch_serial
// was recorded resolves back via ResolveCommandByDispatchSerial(tenant, device, serial)
// → its correlation_id; a serial that was never dispatched returns pgx.ErrNoRows.
func TestResolveCommandByDispatchSerial(t *testing.T) {
	h := newCmdHarness(t)
	const serial int32 = 4242
	id := h.seedDispatched(t, serial)

	err := sharedconfig.WithTenant(h.ctx, h.appPool, h.tenantID, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		s := serial
		row, qerr := q.ResolveCommandByDispatchSerial(h.ctx, sqlc.ResolveCommandByDispatchSerialParams{
			TenantID:       pgUUID(h.tenantID),
			DeviceID:       pgUUID(h.deviceID),
			DispatchSerial: &s,
		})
		require.NoError(t, qerr)
		require.Equal(t, id, uuid.UUID(row.CorrelationID.Bytes), "resolves back to the originating correlation_id")

		// A serial never dispatched → pgx.ErrNoRows.
		never := int32(9999)
		_, nerr := q.ResolveCommandByDispatchSerial(h.ctx, sqlc.ResolveCommandByDispatchSerialParams{
			TenantID:       pgUUID(h.tenantID),
			DeviceID:       pgUUID(h.deviceID),
			DispatchSerial: &never,
		})
		require.ErrorIs(t, nerr, pgx.ErrNoRows)
		return nil
	})
	require.NoError(t, err)
}

// TestResponseCorrelation (CMD-03): CorrelateResponse resolves an inbound ackSerial back
// to the originating command, inserts a device_command_response with command_id ==
// correlation_id, and flips device_command.status 'dispatching'→'acknowledged' — for the
// owning tenant only. A second (redelivered) correlate is an idempotent no-op (status
// already 'acknowledged'). An ackSerial that resolves to no dispatched command is a
// no-op, never an error.
func TestResponseCorrelation(t *testing.T) {
	h := newCmdHarness(t)
	const serial int32 = 7
	id := h.seedDispatched(t, serial)

	// 1. First inbound response correlates and acknowledges.
	err := sharedconfig.WithTenant(h.ctx, h.appPool, h.tenantID, func(tx pgx.Tx) error {
		return CorrelateResponse(h.ctx, sqlc.New(tx), h.tenantID, h.deviceID, uint16(serial), strPtr("ok"), []byte(`{"r":0}`))
	})
	require.NoError(t, err)
	require.Equal(t, "acknowledged", h.commandStatus(t, id))

	// The response row exists with command_id == correlation_id.
	var responseCount int
	err = sharedconfig.WithTenant(h.ctx, h.appPool, h.tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(h.ctx,
			"SELECT count(*) FROM gateway.device_command_response WHERE command_id = $1",
			pgUUID(id)).Scan(&responseCount)
	})
	require.NoError(t, err)
	require.Equal(t, 1, responseCount, "exactly one response row keyed on the correlation_id")

	// 2. A redelivered correlate is an idempotent no-op for the status flip (already
	//    acknowledged → MarkCommandAcknowledged matches 0 rows). It must not error.
	err = sharedconfig.WithTenant(h.ctx, h.appPool, h.tenantID, func(tx pgx.Tx) error {
		return CorrelateResponse(h.ctx, sqlc.New(tx), h.tenantID, h.deviceID, uint16(serial), strPtr("ok"), []byte(`{"r":0}`))
	})
	require.NoError(t, err)
	require.Equal(t, "acknowledged", h.commandStatus(t, id))

	// 3. An ackSerial resolving to NO dispatched command is a no-op, never an error.
	err = sharedconfig.WithTenant(h.ctx, h.appPool, h.tenantID, func(tx pgx.Tx) error {
		return CorrelateResponse(h.ctx, sqlc.New(tx), h.tenantID, h.deviceID, uint16(31337), strPtr("ok"), []byte(`{}`))
	})
	require.NoError(t, err)
}

func strPtr(s string) *string { return &s }

var _ = pgtype.UUID{}
