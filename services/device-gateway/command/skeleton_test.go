package command

import (
	"context"
	"net"
	"testing"
	"time"

	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	events "github.com/heitsi/heitsi/packages/shared-events"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/heitsi/heitsi/services/device-gateway/session"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

// recordingConn is a net.Conn whose Write records every byte slice it is asked to
// send, so the dispatch tests can assert WHETHER the dispatcher wrote a wire frame
// (telemetry/control command) vs. wrote nothing (video skeleton no-op).
type recordingConn struct {
	net.Conn
	writes [][]byte
}

func (c *recordingConn) Write(b []byte) (int, error) {
	cp := make([]byte, len(b))
	copy(cp, b)
	c.writes = append(c.writes, cp)
	return len(b), nil
}

// dispatchEnvelope builds a device.command.created envelope whose SourceRecordID is
// the command id (matching the outbox aggregate_id the API write emits).
func (h *cmdHarness) dispatchEnvelope(cmdID uuid.UUID) events.Envelope {
	return events.Envelope{
		EventID:        uuid.Must(uuid.NewV7()),
		EventType:      "device.command.created",
		TenantID:       h.tenantID,
		DeviceID:       h.deviceID,
		SourceTable:    "device_command",
		SourceRecordID: cmdID.String(),
		OccurredAt:     time.Now().UTC(),
		Payload:        []byte(`{}`),
	}
}

// runDispatch runs the dispatcher's Apply for one command inside a WithTenant tx,
// binding the supplied conn into a fresh registry first.
func (h *cmdHarness) runDispatch(t *testing.T, cmdID uuid.UUID, conn net.Conn) {
	t.Helper()
	reg := session.NewRegistry()
	if conn != nil {
		reg.Bind(h.deviceID, conn)
	}
	d := NewDispatcher(reg, nil)
	err := sharedconfig.WithTenant(h.ctx, h.appPool, h.tenantID, func(tx pgx.Tx) error {
		return d.Apply(h.ctx, sqlc.New(tx), h.dispatchEnvelope(cmdID))
	})
	require.NoError(t, err)
}

// dispatchSerial reads the recorded dispatch_serial for a command (nil if unset).
func (h *cmdHarness) dispatchSerial(t *testing.T, id uuid.UUID) *int32 {
	t.Helper()
	var serial *int32
	err := sharedconfig.WithTenant(h.ctx, h.appPool, h.tenantID, func(tx pgx.Tx) error {
		row, gerr := sqlc.New(tx).GetDeviceCommand(h.ctx, sqlc.GetDeviceCommandParams{
			TenantID: pgUUID(h.tenantID),
			ID:       pgUUID(id),
		})
		if gerr != nil {
			return gerr
		}
		serial = row.DispatchSerial
		return nil
	})
	require.NoError(t, err)
	return serial
}

// TestVideoSkeleton (CMD-04): a video command_type persists as a device_command row
// and is recognized by the dispatcher's type switch as a NO-OP media path — it claims
// the row (status→'dispatching') but writes NOTHING to the conn and records NO
// dispatch_serial (no media/stream path is built this milestone).
func TestVideoSkeleton(t *testing.T) {
	h := newCmdHarness(t)

	for _, vt := range []string{"video_start", "video_stop", "video_playback", "video_download"} {
		t.Run(vt, func(t *testing.T) {
			id := h.seedCommand(t, vt, time.Now().Add(time.Hour))
			conn := &recordingConn{}
			h.runDispatch(t, id, conn)

			require.Equal(t, "dispatching", h.commandStatus(t, id), "video command is still claimed")
			require.Empty(t, conn.writes, "video skeleton must write NO media frame to the conn")
			require.Nil(t, h.dispatchSerial(t, id), "video skeleton must record NO dispatch_serial")
		})
	}
}

// TestControlCommandWritesToConn (CMD-02): a non-video control command reaches the live
// conn via registry.Get, writes exactly one frame, and records its dispatch_serial so
// the inbound response can later correlate back (the Pitfall-1 proof: the dispatcher
// actually touches the socket).
func TestControlCommandWritesToConn(t *testing.T) {
	h := newCmdHarness(t)
	id := h.seedCommand(t, "engine_cut", time.Now().Add(time.Hour))
	conn := &recordingConn{}
	h.runDispatch(t, id, conn)

	require.Equal(t, "dispatching", h.commandStatus(t, id))
	require.Len(t, conn.writes, 1, "a control command must write exactly one wire frame")
	require.NotNil(t, h.dispatchSerial(t, id), "a dispatched control command records its serial")
}

// TestDispatchDeviceNotOwnedHere (Pitfall 1): when the device's conn is NOT bound on
// this replica (registry.Get → false), the dispatcher claims nothing and writes
// nothing — it returns nil so the message is redelivered (the future instance-routed
// owner will claim it). Status stays 'pending'.
func TestDispatchDeviceNotOwnedHere(t *testing.T) {
	h := newCmdHarness(t)
	id := h.seedCommand(t, "engine_cut", time.Now().Add(time.Hour))

	// No conn bound → registry.Get returns false.
	d := NewDispatcher(session.NewRegistry(), nil)
	err := sharedconfig.WithTenant(h.ctx, h.appPool, h.tenantID, func(tx pgx.Tx) error {
		return d.Apply(h.ctx, sqlc.New(tx), h.dispatchEnvelope(id))
	})
	require.NoError(t, err)
	require.Equal(t, "pending", h.commandStatus(t, id), "an unowned device leaves the command pending for redelivery")
	require.Nil(t, h.dispatchSerial(t, id))
}

// ensure recordingConn satisfies net.Conn for the embedded-interface compile check.
var _ net.Conn = (*recordingConn)(nil)
