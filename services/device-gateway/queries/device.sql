-- queries/device.sql
--
-- sqlc-generated, tenant-scoped device lookups (RESEARCH Pattern 3, TEN-01).
-- Every query takes tenant_id as its FIRST parameter, so the generated Go method
-- signature *requires* a tenantID argument — a caller that omits the tenant
-- context cannot compile. tenant_id is bound as a parameter (never interpolated),
-- so it is injection-safe (threat T-00-07).

-- name: GetDeviceBySerial :one
-- status (migration 00021 soft-deactivate column) is included so this query's
-- generated return type stays the full sqlc.GatewayDevice model (toDomain consumes
-- it) rather than a narrower *Row struct once the column was added to the table.
SELECT id, tenant_id, vehicle_id, serial, created_at, status
FROM gateway.devices
WHERE tenant_id = $1 AND serial = $2;

-- name: GetDeviceByID :one
SELECT id, tenant_id, vehicle_id, serial, created_at, status
FROM gateway.devices
WHERE tenant_id = $1 AND id = $2;

-- name: CreateDevice :one
INSERT INTO gateway.devices (id, tenant_id, vehicle_id, serial)
VALUES ($1, $2, $3, $4)
RETURNING id, tenant_id, vehicle_id, serial, created_at, status;

-- name: GetDeviceBySerialAny :many
-- THE single sanctioned NON-tenant-scoped read (the audited V4 isolation
-- exception). Unlike every other query in this file, it deliberately OMITS the
-- tenant_id predicate: at ingest bootstrap the gateway does NOT yet know the
-- tenant, so tenant_id is the OUTPUT of this lookup, not an input. Resolves a
-- JT/T 808 device serial to its owning (device_id, tenant_id) so the caller can
-- then enter WithTenant. Migration 00007's global UNIQUE (serial) guarantees at
-- most one row, but this is intentionally :many so the resolver can EXPLICITLY
-- reject len(rows) > 1 with ErrAmbiguousDevice (WR-05) rather than silently
-- returning the first arbitrary row if that constraint were ever dropped — a
-- real defense, not one relying solely on the DB constraint. 0 rows ->
-- ErrUnregisteredDevice (reject + close). serial is a bound parameter ($1),
-- never interpolated, so it remains injection-safe (T-01-06). NEVER add a
-- tenant_id predicate here — that would defeat the bootstrap resolution.
SELECT id, tenant_id, vehicle_id, serial, created_at
FROM gateway.devices
WHERE serial = $1;
