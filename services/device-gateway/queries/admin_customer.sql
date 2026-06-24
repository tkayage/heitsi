-- queries/admin_customer.sql
--
-- Admin write-path queries for gateway.customers (MGMT-01). Customers are a
-- tenancy-root child of gateway.tenants and are operator-managed: there is NO RLS
-- on gateway.customers (migration 00021 grants heitsi_app DML but leaves the table
-- RLS-free — the WITH-CHECK paradox on tenancy roots, RESEARCH Pitfall 3). The
-- app layer gates these behind RequireRole("operator"); the explicit tenant_id
-- predicate / column is the app-layer enforcement and the FK to gateway.tenants is
-- the DB backstop. Every value is a bound parameter (never interpolated) so these
-- stay injection-safe (threat T-07-07). tenant_id leads every query so the
-- generated Go signature requires it (TEN-01 / threat T-07-08). Deactivate is a
-- soft-deactivate (status='inactive'), NEVER a row DELETE (CONTEXT lifecycle rule).

-- name: InsertCustomer :one
-- Create a customer under the given tenant. id is a Go-minted UUIDv7 (D-03), never
-- client-supplied. A duplicate (id, tenant_id) surfaces as 23505 → the handler maps
-- it to 409.
INSERT INTO gateway.customers (id, tenant_id, name)
VALUES ($1, $2, $3)
RETURNING id, tenant_id, name, status, created_at;

-- name: UpdateCustomer :one
-- PATCH-style partial update (CONTEXT: only provided fields change, not PUT
-- full-replace). Each optional field is a nullable sqlc.narg; COALESCE keeps the
-- existing column value when the arg is NULL. tenant_id + id scope the row.
UPDATE gateway.customers
SET name = COALESCE(sqlc.narg('name')::text, name)
WHERE tenant_id = @tenant_id AND id = @id
RETURNING id, tenant_id, name, status, created_at;

-- name: DeactivateCustomer :one
-- Soft-deactivate (status='inactive'); NEVER a DELETE (CONTEXT lifecycle rule). The
-- RETURNING row lets the handler confirm the affected tenant-scoped customer.
UPDATE gateway.customers
SET status = 'inactive'
WHERE tenant_id = $1 AND id = $2
RETURNING id, tenant_id, name, status, created_at;

-- name: ListCustomers :many
-- Admin READ (Phase 8 portal list screens, ADMIN-02). gateway.customers has NO RLS
-- (tenancy roots are RLS-free, Pitfall 3), so the leading tenant_id = @tenant_id
-- predicate is the SOLE app-layer isolation — it is passed BOTH via WithTenant and
-- as this explicit bound param (never interpolated, T-08-05). Columns are listed in
-- the table's physical order so the regenerated return type is the full
-- sqlc.GatewayCustomer model. row_limit clamps the page size (parseLimit, T-08-04).
SELECT id, tenant_id, name, created_at, status
FROM gateway.customers
WHERE tenant_id = @tenant_id
ORDER BY created_at DESC
LIMIT @row_limit;

-- name: GetCustomer :one
-- Tenant-scoped detail read. The tenant_id predicate makes a cross-tenant id a 0-row
-- result (pgx.ErrNoRows ⇒ the handler 404s, T-08-01). Columns in physical order →
-- full sqlc.GatewayCustomer model.
SELECT id, tenant_id, name, created_at, status
FROM gateway.customers
WHERE tenant_id = @tenant_id AND id = @id;
