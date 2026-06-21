package tracking

import (
	"context"
	"errors"
	"log/slog"
	"time"

	events "github.com/heitsi/heitsi/packages/shared-events"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// Handler is the Tracking position effect. It holds a logger and the tracking
// Thresholds (GPS-jump ceiling / stop debounce, from the consumer's env config);
// all DB access goes through the tenant-scoped qtx the consumer passes into Apply
// (the handler NEVER opens its own transaction — the effect must commit atomically
// with the processed_event ledger row in the consumer's WithTenant tx).
type Handler struct {
	logger     *slog.Logger
	thresholds Thresholds
}

// NewHandler builds a Handler with default thresholds. A nil logger falls back to
// slog.Default(). Use WithThresholds to override the GPS-jump/debounce defaults.
func NewHandler(logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Handler{logger: logger}
}

// WithThresholds returns the handler with the given tracking thresholds applied
// (operator-configured GPS_JUMP_MAX_KMH / STOP_DEBOUNCE_SECONDS). Zero fields fall
// back to sensible defaults inside the state machine.
func (h *Handler) WithThresholds(th Thresholds) *Handler {
	h.thresholds = th
	return h
}

// Apply implements consumer.ApplyFunc. For each position event it loads the
// per-vehicle running state, runs the pure tracking state machine (State.Advance),
// and ONLY when the point is accepted persists the effects in the supplied
// tenant-scoped qtx (RLS scopes them; the handler does not open a second tx):
//
//   - upserts read_model.vehicle_latest_location (one row per vehicle, TRK-01)
//   - appends one read_model.route_point row (TRK-02)
//   - upserts read_model.vehicle_track_state with the new running columns
//   - opens / closes a read_model.trip row per the state-machine decision
//     (TRK-03/04/05)
//
// A GPS-jump / failed-fix point (Decision.Accepted == false) persists NOTHING:
// no route point, no distance advance, no trip change — the message is acked with
// no effect (TRK-05 reject-before-effect).
//
// When env.VehicleID is nil (device not yet assigned to a vehicle) it logs and
// returns nil with no write, so an unassigned device never creates orphan rows.
func (h *Handler) Apply(ctx context.Context, qtx *sqlc.Queries, env events.Envelope) error {
	if env.VehicleID == nil {
		h.logger.Info("position for unassigned device, skipping",
			"event_id", env.EventID, "tenant_id", env.TenantID, "device_id", env.DeviceID)
		return nil
	}
	vehicleID := *env.VehicleID

	body, err := decodePositionBody(env)
	if err != nil {
		return err
	}

	// received_at is the ordering key (Pitfall 5). Prefer the body's received_at;
	// fall back to the envelope OccurredAt (the gateway already falls the device
	// clock back to received_at when GPS time is absent, BL-01).
	receivedAt := env.OccurredAt
	if rt, ok := parseTime(body.ReceivedAt); ok {
		receivedAt = rt
	}

	// Build the state-machine Point from the body. A position with no lat/lon or no
	// fix cannot be tracked: treat missing coordinates as a failed fix so the
	// reject path runs (no orphan route point, no distance).
	point := buildPoint(body, receivedAt)

	// Load the running state for this vehicle (zero-value State when none exists).
	st, err := loadState(ctx, qtx, vehicleID)
	if err != nil {
		return err
	}

	dec := st.Advance(point, h.thresholds)
	if !dec.Accepted {
		// GPS-jump / failed-fix: ack with NO write (TRK-05). State is unchanged, so
		// there is nothing to persist.
		h.logger.Info("position rejected by tracking filter, no effect",
			"event_id", env.EventID, "tenant_id", env.TenantID, "vehicle_id", vehicleID)
		return nil
	}

	// gps_time may be absent (NULL column) when the device reported no/zero clock.
	var gpsTime pgtype.Timestamptz
	if gt, ok := parseTime(body.GpsTime); ok {
		gpsTime = pgtype.Timestamptz{Time: gt, Valid: true}
	}
	lastPositionAt := pgtype.Timestamptz{Time: receivedAt, Valid: true}

	if err := qtx.UpsertVehicleLatestLocation(ctx, sqlc.UpsertVehicleLatestLocationParams{
		TenantID:       toPgUUID(env.TenantID),
		VehicleID:      toPgUUID(vehicleID),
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
	if err := qtx.AppendRoutePoint(ctx, sqlc.AppendRoutePointParams{
		TenantID:   toPgUUID(env.TenantID),
		ReceivedAt: lastPositionAt,
		ID:         toPgUUID(routePointID),
		VehicleID:  toPgUUID(vehicleID),
		DeviceID:   toPgUUID(env.DeviceID),
		Latitude:   body.Latitude,
		Longitude:  body.Longitude,
		Speed:      body.Speed,
		Heading:    body.Heading,
		GpsTime:    gpsTime,
	}); err != nil {
		return err
	}

	// Trip boundary: open before persisting state so the new open_trip_id is
	// recorded; close after, stamping the final distance/end-fix.
	openTripID := st.openTripID // carried across Advance via the loaded state's prior id
	if dec.TripOpened {
		tripID, terr := uuid.NewV7()
		if terr != nil {
			return terr
		}
		if terr := qtx.OpenTrip(ctx, sqlc.OpenTripParams{
			TenantID:  toPgUUID(env.TenantID),
			ID:        toPgUUID(tripID),
			VehicleID: toPgUUID(vehicleID),
			DeviceID:  toPgUUID(env.DeviceID),
			StartedAt: lastPositionAt,
			DistanceM: st.DistanceM,
			StartLat:  body.Latitude,
			StartLon:  body.Longitude,
		}); terr != nil {
			return terr
		}
		openTripID = tripID
	}

	var openTripPg pgtype.UUID
	if openTripID != uuid.Nil && st.TripOpen {
		openTripPg = toPgUUID(openTripID)
	}

	if err := qtx.UpsertVehicleTrackState(ctx, sqlc.UpsertVehicleTrackStateParams{
		TenantID:       toPgUUID(env.TenantID),
		VehicleID:      toPgUUID(vehicleID),
		OpenTripID:     openTripPg,
		DistanceM:      st.DistanceM,
		LastReceivedAt: pgtype.Timestamptz{Time: st.LastReceived, Valid: !st.LastReceived.IsZero()},
		LastLat:        f64ptr(st.LastLat),
		LastLon:        f64ptr(st.LastLon),
		StoppedSince:   pgtype.Timestamptz{Time: st.StoppedSince, Valid: !st.StoppedSince.IsZero()},
		Moving:         st.Moving,
		IgnitionOn:     st.IgnitionOn,
	}); err != nil {
		return err
	}

	if dec.TripClosed && openTripID != uuid.Nil {
		if err := qtx.CloseTrip(ctx, sqlc.CloseTripParams{
			ID:        toPgUUID(openTripID),
			EndedAt:   lastPositionAt,
			DistanceM: st.DistanceM,
			EndLat:    body.Latitude,
			EndLon:    body.Longitude,
		}); err != nil {
			return err
		}
	}

	return nil
}

// stateWithTrip extends the pure State with the persisted open_trip_id so the
// handler can re-find the trip to close it. The pure State (state.go) is kept
// I/O-free and trip-id-free for unit testing; the handler tracks the id here.
type stateWithTrip struct {
	State
	openTripID uuid.UUID
}

// loadState reads the persisted vehicle_track_state and reconstructs a
// stateWithTrip (zero-value when no row exists — pgx.ErrNoRows).
func loadState(ctx context.Context, qtx *sqlc.Queries, vehicleID uuid.UUID) (stateWithTrip, error) {
	row, err := qtx.GetVehicleTrackState(ctx, toPgUUID(vehicleID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return stateWithTrip{}, nil
		}
		return stateWithTrip{}, err
	}
	s := stateWithTrip{
		State: State{
			HasLast:      row.LastReceivedAt.Valid,
			LastReceived: row.LastReceivedAt.Time,
			DistanceM:    row.DistanceM,
			Moving:       row.Moving,
			StoppedSince: row.StoppedSince.Time,
			IgnitionOn:   row.IgnitionOn,
			TripOpen:     row.OpenTripID.Valid,
		},
	}
	if row.LastLat != nil {
		s.LastLat = *row.LastLat
	}
	if row.LastLon != nil {
		s.LastLon = *row.LastLon
	}
	if !row.StoppedSince.Valid {
		s.StoppedSince = time.Time{}
	}
	if row.OpenTripID.Valid {
		s.openTripID = uuid.UUID(row.OpenTripID.Bytes)
	}
	return s, nil
}

// buildPoint maps a decoded PositionBody onto the state-machine Point. Missing
// coordinates or an explicit non-"valid" fix status mark the fix invalid so the
// state machine's reject path runs (no orphan route point / distance).
func buildPoint(body PositionBody, receivedAt time.Time) Point {
	p := Point{ReceivedAt: receivedAt, GpsFixValid: true}
	if body.Latitude != nil {
		p.Lat = *body.Latitude
	} else {
		p.GpsFixValid = false
	}
	if body.Longitude != nil {
		p.Lon = *body.Longitude
	} else {
		p.GpsFixValid = false
	}
	if body.Speed != nil {
		p.Speed = *body.Speed
	}
	if body.SatelliteCount != nil {
		p.SatelliteCount = *body.SatelliteCount
	}
	if body.GpsFixStatus != nil && *body.GpsFixStatus != "" && *body.GpsFixStatus != "valid" {
		p.GpsFixValid = false
	}
	if body.IgnitionStatus != nil {
		p.IgnitionOn = *body.IgnitionStatus == "on" || *body.IgnitionStatus == "true" || *body.IgnitionStatus == "1"
	}
	return p
}

// f64ptr returns a pointer to v (the nullable read-model columns are *float64).
func f64ptr(v float64) *float64 { return &v }

// toPgUUID converts a google/uuid.UUID to a valid pgtype.UUID (copied verbatim
// per house convention — see ingest/repository.go, session/repository.go).
func toPgUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}
