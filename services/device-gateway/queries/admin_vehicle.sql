-- queries/admin_vehicle.sql
--
-- Admin write-path queries for gateway.vehicles (MGMT-03). gateway.vehicles is
-- under FORCE ROW LEVEL SECURITY WITH CHECK (migration 00021). The explicit
-- tenant_id parameter is the app-layer enforcement (TEN-01 / threat T-07-08); RLS
-- is the DB backstop. The composite FK (fleet_id, tenant_id) keeps a vehicle's
-- fleet in the SAME tenant (fleet_id is nullable — an unassigned vehicle). Every
-- value is a bound parameter (injection-safe, threat T-07-07). tenant_id leads
-- every query.

-- name: InsertVehicle :one
-- Create a vehicle for the given tenant, optionally assigned to a fleet. id is a
-- Go-minted UUIDv7. fleet_id may be NULL (unassigned). A cross-tenant fleet_id is
-- rejected by the composite FK (23503).
INSERT INTO gateway.vehicles (id, tenant_id, fleet_id, plate)
VALUES ($1, $2, $3, $4)
RETURNING id, tenant_id, fleet_id, plate, created_at;

-- name: UpdateVehicle :one
-- PATCH-style partial update: only the provided (non-NULL) fields change. Both
-- plate and fleet_id are independently optional (a NULL arg leaves the column
-- untouched — to clear an assignment, callers re-insert/replace per CONTEXT, not
-- via NULL-as-clear). tenant_id + id scope the row.
UPDATE gateway.vehicles
SET plate    = COALESCE(sqlc.narg('plate')::text, plate),
    fleet_id = COALESCE(sqlc.narg('fleet_id')::uuid, fleet_id)
WHERE tenant_id = @tenant_id AND id = @id
RETURNING id, tenant_id, fleet_id, plate, created_at;

-- name: ListVehicles :many
-- Admin READ (ADMIN-02/03). Leading tenant_id = @tenant_id is the app-layer scope
-- (via WithTenant AND this bound param, T-08-01), with FORCE RLS as the DB backstop.
-- Columns in physical order → full sqlc.GatewayVehicle model. row_limit bounds the
-- page (T-08-04).
SELECT id, tenant_id, fleet_id, plate, created_at
FROM gateway.vehicles
WHERE tenant_id = @tenant_id
ORDER BY created_at DESC
LIMIT @row_limit;

-- name: GetVehicle :one
-- Tenant-scoped detail read; a cross-tenant id is a 0-row result ⇒ 404 (T-08-01).
SELECT id, tenant_id, fleet_id, plate, created_at
FROM gateway.vehicles
WHERE tenant_id = @tenant_id AND id = @id;
