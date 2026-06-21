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
