package tracking

import (
	"context"
	"log/slog"

	events "github.com/heitsi/heitsi/packages/shared-events"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

// Handler is the Tracking position effect. It holds only a logger; all DB access
// goes through the tenant-scoped qtx the consumer passes into Apply (the handler
// NEVER opens its own transaction — the effect must commit atomically with the
// processed_event ledger row in the consumer's WithTenant tx).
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

// Apply implements consumer.ApplyFunc: it upserts read_model.vehicle_latest_location
// (one row per vehicle) and appends one read_model.route_point row for the
// position carried by env (TRK-01/TRK-02). Both writes run on the supplied
// tenant-scoped qtx — RLS scopes them; the handler does not open a second tx.
//
// When env.VehicleID is nil (device not yet assigned to a vehicle) it logs and
// returns nil: the message is acked with NO read-model write, so an unassigned
// device's positions never create orphan rows. The route_point/location are keyed
// by vehicle, so there is nothing to write without a vehicle.
func (h *Handler) Apply(ctx context.Context, qtx *sqlc.Queries, env events.Envelope) error {
	if env.VehicleID == nil {
		h.logger.Info("position for unassigned device, skipping",
			"event_id", env.EventID, "tenant_id", env.TenantID, "device_id", env.DeviceID)
		return nil
	}

	body, err := decodePositionBody(env)
	if err != nil {
		return err
	}

	// received_at is the ordering key. Prefer the device-facing received_at carried
	// in the body; fall back to the envelope OccurredAt (the gateway already falls
	// the device clock back to received_at when the GPS time is absent, BL-01).
	receivedAt := env.OccurredAt
	if rt, ok := parseTime(body.ReceivedAt); ok {
		receivedAt = rt
	}

	// gps_time may be absent (NULL column) when the device reported no/zero clock.
	var gpsTime pgtype.Timestamptz
	if gt, ok := parseTime(body.GpsTime); ok {
		gpsTime = pgtype.Timestamptz{Time: gt, Valid: true}
	}

	lastPositionAt := pgtype.Timestamptz{Time: receivedAt, Valid: true}

	if err := qtx.UpsertVehicleLatestLocation(ctx, sqlc.UpsertVehicleLatestLocationParams{
		TenantID:       toPgUUID(env.TenantID),
		VehicleID:      toPgUUID(*env.VehicleID),
		DeviceID:       toPgUUID(env.DeviceID),
		Latitude:       body.Latitude,
		Longitude:      body.Longitude,
		Speed:          body.Speed,
		Heading:        body.Heading,
		LastPositionAt: lastPositionAt,
	}); err != nil {
		return err
	}

	routePointID, err := uuid.NewV7()
	if err != nil {
		return err
	}
	return qtx.AppendRoutePoint(ctx, sqlc.AppendRoutePointParams{
		TenantID:   toPgUUID(env.TenantID),
		ReceivedAt: pgtype.Timestamptz{Time: receivedAt, Valid: true},
		ID:         toPgUUID(routePointID),
		VehicleID:  toPgUUID(*env.VehicleID),
		DeviceID:   toPgUUID(env.DeviceID),
		Latitude:   body.Latitude,
		Longitude:  body.Longitude,
		Speed:      body.Speed,
		Heading:    body.Heading,
		GpsTime:    gpsTime,
	})
}

// toPgUUID converts a google/uuid.UUID to a valid pgtype.UUID (copied verbatim
// per house convention — see ingest/repository.go, session/repository.go).
func toPgUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}
