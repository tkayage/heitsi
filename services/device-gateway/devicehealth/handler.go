// Package devicehealth is the Device-Health consumer's read-model effect: it turns a
// telemetry.status.created envelope into a single read_model.device_health upsert per
// device (DH-01) — the latest snapshot of the device's online/gps/network/recording/
// storage/firmware state. It runs on the tenant-scoped qtx the shared consumer spine
// supplies (consumer.ApplyFunc); the handler NEVER opens its own transaction — the
// upsert must commit atomically with the processed_event ledger row in the consumer's
// WithTenant tx (so a redelivered status event_id produces exactly one snapshot effect,
// deduped by consumer "device-health"). This clones tracking.Handler / session.Touch.
package devicehealth

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	events "github.com/heitsi/heitsi/packages/shared-events"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

// StatusBody mirrors the gateway's ingest statusBody (ingest/outbox.go) — the
// device-facing projection carried verbatim in the envelope Payload. Pointer fields are
// nil when the device omitted them. ReceivedAt is an RFC3339 string (or time.Time) as
// marshalled by the gateway, decoded via parseTime.
type StatusBody struct {
	NetworkType          *string `json:"network_type"`
	NetworkStatus        *string `json:"network_status"`
	GpsStatus            *string `json:"gps_status"`
	RecordingStatus      *string `json:"recording_status"`
	StorageStatus        *string `json:"storage_status"`
	StorageCapacity      *int64  `json:"storage_capacity"`
	StorageAvailable     *int64  `json:"storage_available"`
	FirmwareVersion      *string `json:"firmware_version"`
	BatteryOrPowerStatus *string `json:"battery_or_power_status"`
	IgnitionStatus       *string `json:"ignition_status"`
	ReceivedAt           any     `json:"received_at"`
}

// Handler is the Device-Health snapshot effect. It holds a logger; all DB access goes
// through the tenant-scoped qtx the consumer passes into Apply (the handler NEVER opens
// its own transaction — the upsert must commit atomically with the processed_event
// ledger row in the consumer's WithTenant tx).
type Handler struct {
	logger *slog.Logger
}

// NewHandler builds a Handler. A nil logger falls back to slog.Default().
func NewHandler(logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Handler{logger: logger}
}

// Apply implements consumer.ApplyFunc. It decodes the status payload and upserts exactly
// one read_model.device_health row per device (one snapshot per (tenant_id, device_id),
// DH-01) on the supplied tenant-scoped qtx (RLS scopes it; the handler does not open a
// second tx). `online` is derived true: a fresh status event means the device reported
// in (the absence-of-event offline sweep is the alert consumer's job, plan 04-04). The
// snapshot's last_status_at is the event's received_at (falling back to env.OccurredAt).
func (h *Handler) Apply(ctx context.Context, qtx *sqlc.Queries, env events.Envelope) error {
	body, err := decodeStatusBody(env)
	if err != nil {
		return err
	}

	// last_status_at is the device-report observation time. Prefer the body's
	// received_at; fall back to the envelope OccurredAt (the gateway falls the device
	// clock back to received_at when the device clock is absent, BL-01).
	lastStatusAt := env.OccurredAt
	if rt, ok := parseTime(body.ReceivedAt); ok {
		lastStatusAt = rt
	}

	// vehicle_id is nullable: a device may report health before assignment to a vehicle.
	var vehicleID pgtype.UUID
	if env.VehicleID != nil {
		vehicleID = toPgUUID(*env.VehicleID)
	}

	if err := qtx.UpsertDeviceHealth(ctx, sqlc.UpsertDeviceHealthParams{
		TenantID:             toPgUUID(env.TenantID),
		DeviceID:             toPgUUID(env.DeviceID),
		VehicleID:            vehicleID,
		Online:               true, // a fresh status event ⇒ the device reported in
		GpsStatus:            body.GpsStatus,
		NetworkStatus:        body.NetworkStatus,
		NetworkType:          body.NetworkType,
		RecordingStatus:      body.RecordingStatus,
		StorageStatus:        body.StorageStatus,
		StorageCapacity:      body.StorageCapacity,
		StorageAvailable:     body.StorageAvailable,
		FirmwareVersion:      body.FirmwareVersion,
		BatteryOrPowerStatus: body.BatteryOrPowerStatus,
		LastStatusAt:         pgtype.Timestamptz{Time: lastStatusAt, Valid: true},
	}); err != nil {
		return err
	}

	h.logger.Info("device-health snapshot upserted",
		"durable", "device-health", "event_id", env.EventID, "tenant_id", env.TenantID,
		"device_id", env.DeviceID)
	return nil
}

// decodeStatusBody unmarshals env.Payload into a StatusBody.
func decodeStatusBody(env events.Envelope) (StatusBody, error) {
	var body StatusBody
	if err := json.Unmarshal(env.Payload, &body); err != nil {
		return StatusBody{}, fmt.Errorf("devicehealth: decode status payload: %w", err)
	}
	return body, nil
}

// parseTime best-effort parses a value that may be an RFC3339 string, a time.Time, or nil
// into a (time.Time, ok). It tolerates the several JSON shapes pgtype.Timestamptz /
// time.Time marshal into (copied verbatim from tracking/body.go per house convention).
func parseTime(v any) (time.Time, bool) {
	switch t := v.(type) {
	case nil:
		return time.Time{}, false
	case time.Time:
		if t.IsZero() {
			return time.Time{}, false
		}
		return t, true
	case string:
		if t == "" {
			return time.Time{}, false
		}
		parsed, err := time.Parse(time.RFC3339Nano, t)
		if err != nil {
			if parsed, err = time.Parse(time.RFC3339, t); err != nil {
				return time.Time{}, false
			}
		}
		if parsed.IsZero() {
			return time.Time{}, false
		}
		return parsed, true
	default:
		return time.Time{}, false
	}
}

// toPgUUID converts a google/uuid.UUID to a valid pgtype.UUID (copied verbatim per house
// convention — see ingest/repository.go, session/repository.go, tracking/handler.go).
func toPgUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}
