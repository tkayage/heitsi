package alert

import (
	"context"

	events "github.com/heitsi/heitsi/packages/shared-events"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

// Lifecycle persists detected alerts through a new→acknowledged→resolved lifecycle.
// Every method runs on the tenant-scoped qtx the consumer's WithTenant tx supplies
// (NEVER its own tx — the alert write must commit atomically with the processed_event
// ledger row). It mints alert ids with uuid.NewV7.
//
// SOS is the one path that does NOT go through the dedupe upsert: OpenOrKeep INSERTs a
// fresh row for every SOS Detected (two distinct presses ⇒ two rows, ALR-03). All
// other (deterministic) alert types go through UpsertOpenAlert so a sustained
// overspeed / repeated ignition flip keeps a single open row.
type Lifecycle struct{}

// NewLifecycle builds a Lifecycle (stateless — all state lives in the qtx/DB).
func NewLifecycle() *Lifecycle { return &Lifecycle{} }

// OpenOrKeep opens a new alert or keeps the existing open one for the detection.
//
//   - SOS (det.AlertType == AlertTypeSOS): a PLAIN INSERT of a new row — never
//     collapsed, so two distinct SOS presses are two rows (ALR-03, threat T-04-09).
//     Returns created=true always.
//   - non-SOS: UpsertOpenAlert keyed on the partial unique index
//     (tenant_id, vehicle_id, alert_type) WHERE status <> 'resolved' — returns the
//     existing open id with created=false, or a new id with created=true.
//
// The opened_at stamp is env.OccurredAt (the detection's device/observation time).
func (l *Lifecycle) OpenOrKeep(ctx context.Context, qtx *sqlc.Queries, env events.Envelope, det Detected) (uuid.UUID, bool, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.Nil, false, err
	}

	openedAt := pgtype.Timestamptz{Time: env.OccurredAt, Valid: !env.OccurredAt.IsZero()}
	var vehicleID pgtype.UUID
	if env.VehicleID != nil {
		vehicleID = toPgUUID(*env.VehicleID)
	}
	deviceID := toPgUUID(env.DeviceID)

	// SOS: plain INSERT, never deduped (ALR-03). A distinct event_id ⇒ a distinct row;
	// the consumer's processed_event dedup still collapses a REDELIVERY of the SAME
	// event_id (that is redelivery, not a distinct alarm).
	if det.AlertType == AlertTypeSOS {
		if err := qtx.InsertAlert(ctx, sqlc.InsertAlertParams{
			TenantID:    toPgUUID(env.TenantID),
			ID:          toPgUUID(id),
			VehicleID:   vehicleID,
			DeviceID:    deviceID,
			AlertSource: det.AlertSource,
			AlertType:   det.AlertType,
			Severity:    det.Severity,
			OpenedAt:    openedAt,
			Detail:      det.Detail,
		}); err != nil {
			return uuid.Nil, false, err
		}
		return id, true, nil
	}

	// Non-SOS: open-or-keep the single open alert for (vehicle, alert_type).
	row, err := qtx.UpsertOpenAlert(ctx, sqlc.UpsertOpenAlertParams{
		TenantID:    toPgUUID(env.TenantID),
		ID:          toPgUUID(id),
		VehicleID:   vehicleID,
		DeviceID:    deviceID,
		AlertSource: det.AlertSource,
		AlertType:   det.AlertType,
		Severity:    det.Severity,
		OpenedAt:    openedAt,
		Detail:      det.Detail,
	})
	if err != nil {
		return uuid.Nil, false, err
	}
	return uuid.UUID(row.ID.Bytes), row.Created, nil
}

// Acknowledge transitions an alert new→acknowledged. It returns true when the
// transition fired (the alert was 'new'), false when it was already
// acknowledged/resolved (idempotent — the HTTP ack in plan 04-04 maps false to a
// no-op/409). Runs on the supplied tenant-scoped qtx (RLS WITH CHECK admits only the
// tenant's own alert).
func (l *Lifecycle) Acknowledge(ctx context.Context, qtx *sqlc.Queries, alertID uuid.UUID) (bool, error) {
	n, err := qtx.AcknowledgeAlert(ctx, toPgUUID(alertID))
	if err != nil {
		return false, err
	}
	return n == 1, nil
}

// Resolve transitions an open alert (new|acknowledged)→resolved. Returns true when an
// open alert was resolved, false when it was already resolved (idempotent).
func (l *Lifecycle) Resolve(ctx context.Context, qtx *sqlc.Queries, alertID uuid.UUID) (bool, error) {
	n, err := qtx.ResolveAlert(ctx, toPgUUID(alertID))
	if err != nil {
		return false, err
	}
	return n == 1, nil
}

// toPgUUID converts a google/uuid.UUID to a valid pgtype.UUID (copied verbatim per
// house convention — see tracking/handler.go, session/repository.go).
func toPgUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}
