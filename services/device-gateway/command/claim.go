// Package command is the outbound-command vertical slice (CMD-01..04): the
// in-gateway dispatcher that claims a persisted device_command with a guarded
// UPDATE (no double-dispatch), writes the encoded JT808 frame to the device's live
// net.Conn via the process-local session.Registry, records the platform-message
// serial it used, and the response correlator that resolves an inbound device
// 0x0001 general-response back to the originating command.
//
// LOCALITY (CONTEXT — Dispatcher LOCALITY; RESEARCH Pitfall 1): only the gateway
// process holds the live device net.Conn (session.Registry is process-local), so
// the dispatcher runs as an IN-GATEWAY goroutine wired in main.go, NOT a detached
// cmd/ binary. Multi-replica routing via gateway_instance_id is the documented
// future path, not built here.
//
// D-09: gateway.device_command is NOT under RLS. Every query in this package carries
// tenant_id EXPLICITLY — the WithTenant SET LOCAL is used for GUC discipline, but the
// explicit predicate is the ONLY tenant gate on gateway.* rows.
package command

import (
	"context"
	"errors"

	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// ClaimedCommand is the projection of a command a claimer won the right to dispatch.
type ClaimedCommand struct {
	ID             uuid.UUID
	DeviceID       uuid.UUID
	CommandType    string
	CommandPayload []byte
	CorrelationID  uuid.UUID
}

// Claim attempts to win the right to dispatch a pending command via the guarded
// ClaimCommandForDispatch UPDATE (status 'pending'→'dispatching', expires_at>now()).
// It carries tenant_id explicitly (D-09). It returns:
//
//   - (cmd, true, nil)  → this caller won the claim; cmd is the row to dispatch.
//   - (zero, false, nil) → NOT claimed: the row was already 'dispatching'/
//     'acknowledged' (a concurrent claimer or a JetStream redelivery — the
//     no-double-dispatch proof), OR expired, OR not visible for this tenant.
//     pgx.ErrNoRows is translated to this benign "not claimed" signal, not an error.
//   - (zero, false, err) → a real DB error.
func Claim(ctx context.Context, qtx *sqlc.Queries, tenantID, id uuid.UUID) (ClaimedCommand, bool, error) {
	row, err := qtx.ClaimCommandForDispatch(ctx, sqlc.ClaimCommandForDispatchParams{
		TenantID: pgUUIDFrom(tenantID),
		ID:       pgUUIDFrom(id),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ClaimedCommand{}, false, nil
		}
		return ClaimedCommand{}, false, err
	}
	return ClaimedCommand{
		ID:             uuid.UUID(row.ID.Bytes),
		DeviceID:       uuid.UUID(row.DeviceID.Bytes),
		CommandType:    row.CommandType,
		CommandPayload: row.CommandPayload,
		CorrelationID:  uuid.UUID(row.CorrelationID.Bytes),
	}, true, nil
}

// pgUUIDFrom converts a google/uuid.UUID to a valid pgtype.UUID (house convention).
func pgUUIDFrom(id uuid.UUID) pgtype.UUID { return pgtype.UUID{Bytes: id, Valid: true} }
