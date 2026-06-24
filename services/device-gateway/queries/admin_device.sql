-- queries/admin_device.sql
--
-- Admin write-path queries for gateway.devices (MGMT-04). gateway.devices is under
-- FORCE ROW LEVEL SECURITY WITH CHECK (migration 00021): a write whose tenant_id ≠
-- the WithTenant app.tenant_id is rejected by the DB. The explicit tenant_id
-- parameter is the app-layer enforcement (TEN-01 / threat T-07-08); RLS is the DB
-- backstop. Device registration is by GLOBALLY-unique serial (migration 00007's
-- devices_serial_global_unique) so register-by-serial is IDEMPOTENT via
-- ON CONFLICT (serial) DO NOTHING — a replayed register returns 0 rows rather than
-- raising 23505 (RESEARCH Pattern 2 / Pitfall 6). The composite FK
-- (vehicle_id, tenant_id) keeps a bound device's vehicle in the SAME tenant.
-- Soft-deactivate (status='inactive') never DELETEs. Every value is a bound
-- parameter (injection-safe, threat T-07-07).

-- name: RegisterDeviceBySerial :one
-- Idempotent register-by-serial: a brand-new serial inserts and RETURNs the row; a
-- replayed register (serial already exists, possibly in ANOTHER tenant) hits
-- ON CONFLICT (serial) DO NOTHING and RETURNs zero rows. The handler treats
-- pgx.ErrNoRows as the idempotent/conflict case (200/409) rather than a 500. id is
-- a Go-minted UUIDv7. NOTE the conflict target is the GLOBAL serial constraint
-- (00007), not (tenant_id, serial) — global uniqueness is what makes ingest
-- tenant-resolution unambiguous.
INSERT INTO gateway.devices (id, tenant_id, serial)
VALUES ($1, $2, $3)
ON CONFLICT (serial) DO NOTHING
RETURNING id, tenant_id, vehicle_id, serial, status, created_at;

-- name: GetAdminDeviceBySerial :one
-- Tenant-scoped device-by-serial lookup for the admin path (e.g. resolve a serial
-- to its row before bind/unbind, and to confirm the device belongs to the caller's
-- tenant). UNLIKE the ingest GetDeviceBySerialAny (the one sanctioned tenant-unscoped
-- read in device.sql), this admin lookup IS tenant-scoped: the caller already knows
-- its tenant and must only see its own devices. pgx.ErrNoRows ⇒ 404.
SELECT id, tenant_id, vehicle_id, serial, status, created_at
FROM gateway.devices
WHERE tenant_id = $1 AND serial = $2;

-- name: BindDeviceToVehicle :one
-- Bind a registered device to a vehicle (MGMT-04): set vehicle_id. The composite FK
-- (vehicle_id, tenant_id) rejects binding to a vehicle in another tenant (23503);
-- RLS WITH CHECK re-validates tenant_id. tenant_id + id scope the row. Returns the
-- updated row so the handler can confirm; pgx.ErrNoRows ⇒ 404 (unknown/other-tenant
-- device).
UPDATE gateway.devices
SET vehicle_id = $3
WHERE tenant_id = $1 AND id = $2
RETURNING id, tenant_id, vehicle_id, serial, status, created_at;

-- name: UnbindDevice :one
-- Unbind a device from its vehicle (MGMT-04): clear vehicle_id. tenant_id + id scope
-- the row. Returns the updated row; pgx.ErrNoRows ⇒ 404.
UPDATE gateway.devices
SET vehicle_id = NULL
WHERE tenant_id = $1 AND id = $2
RETURNING id, tenant_id, vehicle_id, serial, status, created_at;

-- name: DeactivateDevice :one
-- Soft-deactivate (status='inactive'); NEVER a DELETE (CONTEXT lifecycle rule).
-- tenant_id + id scope the row. Returns the updated row; pgx.ErrNoRows ⇒ 404.
UPDATE gateway.devices
SET status = 'inactive'
WHERE tenant_id = $1 AND id = $2
RETURNING id, tenant_id, vehicle_id, serial, status, created_at;

-- name: ListDevices :many
-- Admin READ (ADMIN-02/05). Leading tenant_id = @tenant_id is the app-layer scope
-- (via WithTenant AND this bound param, T-08-01), with FORCE RLS as the DB backstop.
-- Columns in physical order (status was added LAST by 00021) → full sqlc.GatewayDevice
-- model. row_limit bounds the page (T-08-04).
SELECT id, tenant_id, vehicle_id, serial, created_at, status
FROM gateway.devices
WHERE tenant_id = @tenant_id
ORDER BY created_at DESC
LIMIT @row_limit;

-- name: GetDevice :one
-- Tenant-scoped detail read; a cross-tenant id is a 0-row result ⇒ 404 (T-08-01).
SELECT id, tenant_id, vehicle_id, serial, created_at, status
FROM gateway.devices
WHERE tenant_id = @tenant_id AND id = @id;
