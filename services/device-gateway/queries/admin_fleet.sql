-- queries/admin_fleet.sql
--
-- Admin write-path queries for gateway.fleets (MGMT-02). gateway.fleets is under
-- FORCE ROW LEVEL SECURITY WITH CHECK (migration 00021): the DB rejects any write
-- whose tenant_id ≠ the WithTenant app.tenant_id. The explicit tenant_id parameter
-- here is belt-and-suspenders with that policy — it is the app-layer enforcement
-- (a tenant-less call won't compile, TEN-01 / threat T-07-08), RLS is the DB
-- backstop (success criterion #5). The composite FK (customer_id, tenant_id) keeps
-- a fleet's customer in the SAME tenant. Every value is a bound parameter
-- (injection-safe, threat T-07-07). tenant_id leads every query.

-- name: InsertFleet :one
-- Create a fleet for the given tenant + customer. id is a Go-minted UUIDv7. A
-- duplicate surfaces 23505 → handler maps to 409; a cross-tenant customer_id is
-- rejected by the composite FK (23503).
INSERT INTO gateway.fleets (id, tenant_id, customer_id, name)
VALUES ($1, $2, $3, $4)
RETURNING id, tenant_id, customer_id, name, created_at;

-- name: UpdateFleet :one
-- PATCH-style partial update: only the provided (non-NULL) fields change. tenant_id
-- + id scope the row; RLS WITH CHECK re-validates the resulting tenant_id.
UPDATE gateway.fleets
SET name = COALESCE(sqlc.narg('name')::text, name)
WHERE tenant_id = @tenant_id AND id = @id
RETURNING id, tenant_id, customer_id, name, created_at;

-- name: ListFleets :many
-- Admin READ (ADMIN-02/03). The leading tenant_id = @tenant_id predicate is the
-- app-layer isolation (passed via WithTenant AND as this bound param, T-08-01),
-- belt-and-suspenders with FORCE RLS on gateway.fleets. Columns in physical order →
-- full sqlc.GatewayFleet model. row_limit bounds the page (T-08-04).
SELECT id, tenant_id, customer_id, name, created_at
FROM gateway.fleets
WHERE tenant_id = @tenant_id
ORDER BY created_at DESC
LIMIT @row_limit;

-- name: GetFleet :one
-- Tenant-scoped detail read; a cross-tenant id is a 0-row result ⇒ 404 (T-08-01).
SELECT id, tenant_id, customer_id, name, created_at
FROM gateway.fleets
WHERE tenant_id = @tenant_id AND id = @id;
