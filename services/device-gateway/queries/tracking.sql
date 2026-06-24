-- queries/tracking.sql
--
-- The Tracking consumer's read-model effect (TRK-01/TRK-02). Both writes run on a
-- tenant-scoped qtx (the consumer's WithTenant(env.TenantID) tx); they carry NO
-- explicit `WHERE/AND tenant_id = ...` predicate on the conflict/where clauses —
-- the FORCE ROW LEVEL SECURITY tenant_isolation policy scopes every row (clone of
-- the vehicle_location.sql no-tenant-filter convention). tenant_id is still the
-- FIRST insert parameter so a caller without tenant context cannot compile.
-- Every value is a bound @-param (injection-safe).

-- name: UpsertVehicleLatestLocation :exec
-- One row per vehicle: the latest accepted position. Clones the
-- UpsertLatestStateSeen ON CONFLICT shape; updated_at is stamped now() on every
-- write (never device-supplied).
INSERT INTO read_model.vehicle_latest_location
    (tenant_id, vehicle_id, device_id, latitude, longitude, speed, heading, last_position_at)
VALUES (@tenant_id, @vehicle_id, @device_id, @latitude, @longitude, @speed, @heading, @last_position_at)
ON CONFLICT (tenant_id, vehicle_id) DO UPDATE SET
    device_id        = EXCLUDED.device_id,
    latitude         = EXCLUDED.latitude,
    longitude        = EXCLUDED.longitude,
    speed            = EXCLUDED.speed,
    heading          = EXCLUDED.heading,
    last_position_at = EXCLUDED.last_position_at,
    updated_at       = now();

-- name: AppendRoutePoint :exec
-- Append-only position history. id is a UUIDv7 minted in the consumer; received_at
-- is the server observation time (the ordering key).
INSERT INTO read_model.route_point
    (tenant_id, received_at, id, vehicle_id, device_id, latitude, longitude, speed, heading, gps_time)
VALUES (@tenant_id, @received_at, @id, @vehicle_id, @device_id, @latitude, @longitude, @speed, @heading, @gps_time);

-- ===========================================================================
-- Plan 04-02: tracking state machine persistence + read APIs.
--
-- All of these run on the consumer's / BFF's WithTenant(tenant) tx and carry NO
-- explicit `WHERE/AND tenant_id = ...` predicate — the FORCE ROW LEVEL SECURITY
-- tenant_isolation policy scopes every row (the no-tenant-filter convention).
-- tenant_id is still the FIRST insert/conflict parameter so a caller without
-- tenant context cannot compile. Every value is a bound @-param (injection-safe).
-- ===========================================================================

-- name: GetVehicleTrackState :one
-- The per-vehicle running trip/stop/idle/distance state the consumer loads before
-- running State.Advance. pgx.ErrNoRows ⇒ no point seen yet (caller uses a
-- zero-value State).
SELECT tenant_id, vehicle_id, open_trip_id, distance_m, last_received_at,
       last_lat, last_lon, stopped_since, moving, ignition_on, updated_at
FROM read_model.vehicle_track_state
WHERE vehicle_id = @vehicle_id;

-- name: UpsertVehicleTrackState :exec
-- Persist the running state after each accepted point. ON CONFLICT updates the
-- running columns; updated_at is stamped now() (never device-supplied).
INSERT INTO read_model.vehicle_track_state
    (tenant_id, vehicle_id, open_trip_id, distance_m, last_received_at, last_lat, last_lon, stopped_since, moving, ignition_on)
VALUES (@tenant_id, @vehicle_id, @open_trip_id, @distance_m, @last_received_at, @last_lat, @last_lon, @stopped_since, @moving, @ignition_on)
ON CONFLICT (tenant_id, vehicle_id) DO UPDATE SET
    open_trip_id     = EXCLUDED.open_trip_id,
    distance_m       = EXCLUDED.distance_m,
    last_received_at = EXCLUDED.last_received_at,
    last_lat         = EXCLUDED.last_lat,
    last_lon         = EXCLUDED.last_lon,
    stopped_since    = EXCLUDED.stopped_since,
    moving           = EXCLUDED.moving,
    ignition_on      = EXCLUDED.ignition_on,
    updated_at       = now();

-- name: OpenTrip :exec
-- Open a new trip on motion-after-stop. id is a UUIDv7 minted in the consumer;
-- started_at is the opening point's received_at; status defaults to 'open'.
INSERT INTO read_model.trip
    (tenant_id, id, vehicle_id, device_id, started_at, distance_m, status, start_lat, start_lon)
VALUES (@tenant_id, @id, @vehicle_id, @device_id, @started_at, @distance_m, 'open', @start_lat, @start_lon);

-- name: CloseTrip :exec
-- Close the open trip on a confirmed stop: stamp ended_at, the final distance, the
-- end fix, and flip status to 'closed'.
UPDATE read_model.trip
SET ended_at = @ended_at, distance_m = @distance_m, status = 'closed',
    end_lat = @end_lat, end_lon = @end_lon
WHERE id = @id;

-- name: GetVehicleLatestLocation :one
-- Read API: GET /vehicles/:id/location. RLS scopes it; pgx.ErrNoRows ⇒ 404.
SELECT tenant_id, vehicle_id, device_id, latitude, longitude, speed, heading, last_position_at, updated_at
FROM read_model.vehicle_latest_location
WHERE vehicle_id = @vehicle_id;

-- name: ListVehicleLatestLocations :many
-- Read API: GET /vehicles/locations. The batch latest-position read — every
-- vehicle's latest accepted position for the caller's tenant, in one call. Backs
-- the customer portal's initial live-map render and the polling fallback (PORTAL-02).
-- Carries NO explicit `WHERE/AND tenant_id = ...` predicate — FORCE ROW LEVEL
-- SECURITY plus the BFF's WithTenant(tenant) tx-local set_config is the sole gate
-- (the no-tenant-filter convention; the vehicle_latest_location tenant index serves
-- the scan). No params: the tenant is the tx context, not a query argument.
SELECT tenant_id, vehicle_id, device_id, latitude, longitude, speed, heading, last_position_at, updated_at
FROM read_model.vehicle_latest_location
ORDER BY vehicle_id;

-- name: ListRoutePointsAfter :many
-- Read API: GET /vehicles/:id/route?after=<cursor>. Cursor pagination by
-- received_at (the ordering key), bounded by a limit. RLS scopes it (no tenant
-- filter); the route_point_tenant_vehicle_received_idx serves the ordering.
SELECT tenant_id, received_at, id, vehicle_id, device_id, latitude, longitude, speed, heading, gps_time
FROM read_model.route_point
WHERE vehicle_id = @vehicle_id AND received_at > @after
ORDER BY received_at
LIMIT @row_limit;

-- name: ListTripsForVehicle :many
-- Read API: GET /vehicles/:id/trips. Most-recent-first, bounded by a limit. RLS
-- scopes it; trip_tenant_vehicle_started_idx serves the ordering.
SELECT tenant_id, id, vehicle_id, device_id, started_at, ended_at, distance_m, status, start_lat, start_lon, end_lat, end_lon
FROM read_model.trip
WHERE vehicle_id = @vehicle_id
ORDER BY started_at DESC
LIMIT @row_limit;
