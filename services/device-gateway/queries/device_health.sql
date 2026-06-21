-- queries/device_health.sql
--
-- The Device-Health consumer's read-model effect (DH-01) and the BFF read API (DH-02).
-- Both run on a tenant-scoped tx (the consumer's WithTenant(env.TenantID) tx; the BFF's
-- WithTenant(TenantFromContext) tx) and carry NO explicit `WHERE/AND tenant_id = ...`
-- predicate on the conflict/where clauses — the FORCE ROW LEVEL SECURITY tenant_isolation
-- policy scopes every row (the read_model no-tenant-filter convention, clone of
-- tracking.sql / vehicle_location.sql). tenant_id is still the FIRST insert parameter so a
-- caller without tenant context cannot compile. Every value is a bound @-param
-- (injection-safe).

-- name: UpsertDeviceHealth :exec
-- One row per device: the latest health snapshot. Clones the UpsertVehicleLatestLocation
-- ON CONFLICT shape; updated_at is stamped now() on every write (never device-supplied).
INSERT INTO read_model.device_health
    (tenant_id, device_id, vehicle_id, online, gps_status, network_status, network_type,
     recording_status, storage_status, storage_capacity, storage_available,
     firmware_version, battery_or_power_status, last_status_at)
VALUES
    (@tenant_id, @device_id, @vehicle_id, @online, @gps_status, @network_status, @network_type,
     @recording_status, @storage_status, @storage_capacity, @storage_available,
     @firmware_version, @battery_or_power_status, @last_status_at)
ON CONFLICT (tenant_id, device_id) DO UPDATE SET
    vehicle_id              = EXCLUDED.vehicle_id,
    online                  = EXCLUDED.online,
    gps_status              = EXCLUDED.gps_status,
    network_status          = EXCLUDED.network_status,
    network_type            = EXCLUDED.network_type,
    recording_status        = EXCLUDED.recording_status,
    storage_status          = EXCLUDED.storage_status,
    storage_capacity        = EXCLUDED.storage_capacity,
    storage_available       = EXCLUDED.storage_available,
    firmware_version        = EXCLUDED.firmware_version,
    battery_or_power_status = EXCLUDED.battery_or_power_status,
    last_status_at          = EXCLUDED.last_status_at,
    updated_at              = now();

-- name: GetDeviceHealth :one
-- Read API: GET /devices/:id/health. RLS scopes it (no tenant filter); pgx.ErrNoRows ⇒ 404.
SELECT tenant_id, device_id, vehicle_id, online, gps_status, network_status, network_type,
       recording_status, storage_status, storage_capacity, storage_available,
       firmware_version, battery_or_power_status, last_status_at, updated_at
FROM read_model.device_health
WHERE device_id = @device_id;
