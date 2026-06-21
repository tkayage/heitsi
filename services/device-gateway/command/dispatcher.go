package command

import (
	"context"
	"log/slog"
	"strings"
	"sync/atomic"

	events "github.com/heitsi/heitsi/packages/shared-events"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/heitsi/heitsi/services/device-gateway/internal/jt808"
	"github.com/heitsi/heitsi/services/device-gateway/session"
	"github.com/google/uuid"
)

// subjectCommandCreated is the locked outbox subject the dispatcher consumes (the
// server-side allow-list value minted by ingest/outbox.go; NEVER device-derived).
const subjectCommandCreated = "device.command.created"

// Dispatcher is the in-gateway command dispatcher's effect (consumer.ApplyFunc). Per
// device.command.created event it claims the persisted command with the guarded
// UPDATE (no double-dispatch), reaches the device's live net.Conn via the
// process-local session.Registry, encodes a JT808 platform→device frame, writes it,
// and records the platform-message serial it used so the device's inbound 0x0001
// general-response can be correlated back to correlation_id (CMD-02/CMD-03).
//
// Video command_type values (CMD-04) are a SKELETON no-op: the dispatcher claims the
// row (status→'dispatching') but writes NO media/stream frame and records NO
// dispatch_serial — the media path is deferred to a later milestone.
//
// All DB access goes through the tenant-scoped qtx the consumer's WithTenant tx
// supplies (NEVER its own tx — the claim + serial record must commit atomically with
// the processed_event ledger row in the consumer spine).
type Dispatcher struct {
	registry *session.Registry
	logger   *slog.Logger
	// serial is a monotonic platform-message serial source (wraps mod 2^16). The
	// recorded value lets the inbound 0x0001 (whose ackSerial equals it) resolve back
	// to correlation_id. A per-process counter is sufficient for single-replica v1.
	serial atomic.Uint32
}

// NewDispatcher builds a Dispatcher over the process-local registry. A nil logger
// falls back to slog.Default().
func NewDispatcher(registry *session.Registry, logger *slog.Logger) *Dispatcher {
	if logger == nil {
		logger = slog.Default()
	}
	return &Dispatcher{registry: registry, logger: logger}
}

// nextSerial returns the next platform-message serial (1..65535, never 0 so a zero
// stored dispatch_serial is unambiguously "never dispatched").
func (d *Dispatcher) nextSerial() uint16 {
	for {
		n := uint16(d.serial.Add(1))
		if n != 0 {
			return n
		}
	}
}

// isVideoCommand reports whether a command_type is a video/media command — those are
// SKELETON rows only this milestone (CMD-04): claimed, but no media path is written.
func isVideoCommand(commandType string) bool {
	return strings.HasPrefix(commandType, "video")
}

// Apply implements consumer.ApplyFunc. It routes device.command.created envelopes:
// any other event type is an acked no-op. The command id is env.SourceRecordID (the
// outbox aggregate_id the API write emits).
//
// Ordering matters:
//  1. registry.Get(deviceID) FIRST — if this replica does not own the socket, return
//     nil WITHOUT claiming so the command stays 'pending' and a future owner (instance
//     routing) can claim it on redelivery (Pitfall 1). Do not burn the claim here.
//  2. Claim — the guarded UPDATE; a lost claim (already dispatching / expired /
//     redelivery) returns claimed=false and we no-op (no double-dispatch).
//  3. Video → no-op skeleton (claimed, but no conn write, no serial).
//  4. Control → encode frame, conn.Write, RecordDispatchSerial(serial) so the inbound
//     0x0001 can correlate back.
func (d *Dispatcher) Apply(ctx context.Context, qtx *sqlc.Queries, env events.Envelope) error {
	if env.EventType != subjectCommandCreated {
		d.logger.Info("command dispatcher: unhandled event type, no effect",
			"durable", "command-dispatcher", "event_type", env.EventType, "event_id", env.EventID)
		return nil
	}

	cmdID, err := uuid.Parse(env.SourceRecordID)
	if err != nil {
		// A malformed aggregate id is a poison record for THIS consumer but never an
		// SOS-class loss; ack it as a logged no-op rather than blocking the stream.
		d.logger.Error("command dispatcher: unparseable command id, skipping",
			"durable", "command-dispatcher", "event_id", env.EventID, "source_record_id", env.SourceRecordID, "error", err)
		return nil
	}

	// 1. Socket ownership FIRST (Pitfall 1): only this process can write the conn.
	conn, ok := d.registry.Get(env.DeviceID)
	if !ok {
		d.logger.Info("command dispatcher: device not owned by this replica, leaving pending",
			"durable", "command-dispatcher", "tenant_id", env.TenantID, "device_id", env.DeviceID, "command_id", cmdID)
		return nil // not owned here → redeliver; the owning replica claims it later
	}

	// 2. Claim (guarded UPDATE; no double-dispatch).
	claimed, won, err := Claim(ctx, qtx, env.TenantID, cmdID)
	if err != nil {
		return err
	}
	if !won {
		d.logger.Info("command dispatcher: command not claimable (already dispatching/expired/acked)",
			"durable", "command-dispatcher", "tenant_id", env.TenantID, "command_id", cmdID)
		return nil
	}

	// 3. Video skeleton (CMD-04): claimed but NO media path — no conn write, no serial.
	if isVideoCommand(claimed.CommandType) {
		d.logger.Info("command dispatcher: video command claimed as skeleton (no media path)",
			"durable", "command-dispatcher", "tenant_id", env.TenantID, "command_id", cmdID, "command_type", claimed.CommandType)
		return nil
	}

	// 4. Control command: resolve the device serial (terminal phone), encode a
	//    platform→device frame, write it, and record the serial used (CMD-02/CMD-03).
	dev, err := qtx.GetDeviceByID(ctx, sqlc.GetDeviceByIDParams{
		TenantID: pgUUIDFrom(env.TenantID),
		ID:       pgUUIDFrom(claimed.DeviceID),
	})
	if err != nil {
		return err
	}

	serial := d.nextSerial()
	// The concrete per-command-type JT808 encoding (0x8300 text, 0x8105 control, …) is
	// future work; the skeleton dispatcher emits a platform general frame carrying the
	// chosen serial so the wire write + serial-record + inbound-0x0001 correlation spine
	// is proven end-to-end. The frame is fully 0x7e-framed wire bytes.
	frame, err := jt808.EncodeGeneralAck(dev.Serial, serial)
	if err != nil {
		return err
	}
	if _, err := conn.Write(frame); err != nil {
		// The wire write failed: do NOT record a serial (nothing went out). The claim
		// is rolled back with the consumer tx → the command returns to a claimable state
		// on redelivery.
		return err
	}

	s := int32(serial)
	if err := qtx.RecordDispatchSerial(ctx, sqlc.RecordDispatchSerialParams{
		DispatchSerial: &s,
		TenantID:       pgUUIDFrom(env.TenantID),
		ID:             pgUUIDFrom(cmdID),
	}); err != nil {
		return err
	}

	d.logger.Info("command dispatched",
		"durable", "command-dispatcher", "tenant_id", env.TenantID, "device_id", env.DeviceID,
		"command_id", cmdID, "command_type", claimed.CommandType, "dispatch_serial", serial)
	return nil
}
