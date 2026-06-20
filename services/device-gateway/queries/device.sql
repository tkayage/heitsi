-- queries/device.sql
--
-- sqlc-generated, tenant-scoped device lookups (RESEARCH Pattern 3, TEN-01).
-- Every query takes tenant_id as its FIRST parameter, so the generated Go method
-- signature *requires* a tenantID argument — a caller that omits the tenant
-- context cannot compile. tenant_id is bound as a parameter (never interpolated),
-- so it is injection-safe (threat T-00-07).

-- name: GetDeviceBySerial :one
SELECT id, tenant_id, vehicle_id, serial, created_at
FROM gateway.devices
WHERE tenant_id = $1 AND serial = $2;

-- name: GetDeviceByID :one
SELECT id, tenant_id, vehicle_id, serial, created_at
FROM gateway.devices
WHERE tenant_id = $1 AND id = $2;

-- name: CreateDevice :one
INSERT INTO gateway.devices (id, tenant_id, vehicle_id, serial)
VALUES ($1, $2, $3, $4)
RETURNING id, tenant_id, vehicle_id, serial, created_at;
