package command

import (
	"context"
	"errors"

	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// CorrelateResponse is the inbound-response correlation helper (CMD-03), called by
// ingest/service.go's inbound 0x0001 general-response branch INSIDE the same
// WithTenant tx used to persist the inbound frame. It:
//
//  1. resolves the inbound ackSerial (the platform-message serial the device is
//     answering) back to the originating command via the recorded dispatch_serial,
//     scoped to (tenant_id, device_id, dispatch_serial) AND status='dispatching'
//     (threat T-05-07 — a serial never dispatched to THIS device, or a command no
//     longer 'dispatching', resolves to no row → a logged no-op, NEVER an error and
//     NEVER a false acknowledgement);
//  2. inserts a device_command_response row with command_id == the originating
//     command's correlation_id;
//  3. flips the command 'dispatching'→'acknowledged' (idempotent — a redelivered
//     response matches 0 rows).
//
// ackSerial is the WORD parsed from the inbound 0x0001 body's first two bytes. status
// and payload are the device-reported result/raw payload (nullable / may be empty).
func CorrelateResponse(
	ctx context.Context,
	qtx *sqlc.Queries,
	tenantID, deviceID uuid.UUID,
	ackSerial uint16,
	status *string,
	payload []byte,
) error {
	serial := int32(ackSerial)
	row, err := qtx.ResolveCommandByDispatchSerial(ctx, sqlc.ResolveCommandByDispatchSerialParams{
		TenantID:       pgUUIDFrom(tenantID),
		DeviceID:       pgUUIDFrom(deviceID),
		DispatchSerial: &serial,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// No dispatched command answers this serial — a logged no-op (an unsolicited
			// or stale 0x0001), never an error that would fail the inbound frame.
			return nil
		}
		return err
	}

	correlationID := uuid.UUID(row.CorrelationID.Bytes)

	respID, err := uuid.NewV7()
	if err != nil {
		return err
	}
	if err := qtx.InsertCommandResponse(ctx, sqlc.InsertCommandResponseParams{
		ID:              pgUUIDFrom(respID),
		TenantID:        pgUUIDFrom(tenantID),
		DeviceID:        pgUUIDFrom(deviceID),
		CommandID:       pgUUIDFrom(correlationID),
		ResponseStatus:  status,
		ResponsePayload: payload,
	}); err != nil {
		return err
	}

	// Flip 'dispatching'→'acknowledged' (idempotent; a redelivery matches 0 rows).
	if _, err := qtx.MarkCommandAcknowledged(ctx, sqlc.MarkCommandAcknowledgedParams{
		TenantID:      pgUUIDFrom(tenantID),
		CorrelationID: pgUUIDFrom(correlationID),
	}); err != nil {
		return err
	}
	return nil
}
