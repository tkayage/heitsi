-- queries/vehicle_location.sql
--
-- read_model.vehicle_latest_location access for the TEN-05 isolation proof.
--
-- The SELECTs deliberately carry NO `WHERE tenant_id = ...`: isolation here is
-- enforced by the FORCE ROW LEVEL SECURITY policy keyed on
-- current_setting('app.tenant_id'), which WithTenant sets per transaction. This
-- proves RLS (defense-in-depth, TEN-04) rather than a hand-written tenant filter.
--
-- The by-id SELECT exists for the negative assertion: querying tenant A's row id
-- while under tenant B's context must return zero rows because the RLS policy
-- hides it. The INSERT is the admin/seed path (run under each tenant's context so
-- the policy's WITH CHECK admits the row).

-- name: ListVehicleLocations :many
SELECT tenant_id, vehicle_id, device_id, latitude, longitude, speed, heading, last_position_at, updated_at
FROM read_model.vehicle_latest_location
ORDER BY vehicle_id;

-- name: GetVehicleLocationByVehicleID :one
SELECT tenant_id, vehicle_id, device_id, latitude, longitude, speed, heading, last_position_at, updated_at
FROM read_model.vehicle_latest_location
WHERE vehicle_id = $1;

-- name: InsertVehicleLocation :one
INSERT INTO read_model.vehicle_latest_location (tenant_id, vehicle_id, device_id, latitude, longitude)
VALUES ($1, $2, $3, $4, $5)
RETURNING tenant_id, vehicle_id, device_id, latitude, longitude, speed, heading, last_position_at, updated_at;
