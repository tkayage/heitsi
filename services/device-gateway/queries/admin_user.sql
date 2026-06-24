-- queries/admin_user.sql
--
-- Admin write-path queries for gateway.users (MGMT-06). gateway.users is under
-- FORCE ROW LEVEL SECURITY WITH CHECK (migration 00021): a write whose tenant_id ≠
-- the WithTenant app.tenant_id is rejected by the DB. The explicit tenant_id
-- parameter is the app-layer enforcement (TEN-01 / threat T-07-08); RLS is the DB
-- backstop. The role vocabulary is the AUTH-05 set operator|tenant-admin|viewer
-- (migration 00019's users_role_check) — the schema CHECK is the authoritative
-- backstop against an escalated/invalid role (threat T-07-09); handlers additionally
-- allow-list the role before the write. UNIQUE (tenant_id, email) makes a duplicate
-- create surface 23505 → 409. Every value is a bound parameter (injection-safe,
-- threat T-07-07). tenant_id leads every query.

-- name: InsertUser :one
-- Create a user under the given tenant with an explicit role. id is a Go-minted
-- UUIDv7. idp_sub is left NULL here — admin-created users are JIT-linked to an IdP
-- subject on first OIDC login (UpsertUserBySub, idp.sql). A role outside the 00019
-- vocabulary is rejected by users_role_check (threat T-07-09).
INSERT INTO gateway.users (id, tenant_id, email, role)
VALUES ($1, $2, $3, $4)
RETURNING id, tenant_id, email, role, created_at;

-- name: UpdateUserRole :one
-- Change a user's role within the operator|tenant-admin|viewer vocabulary (MGMT-06).
-- role is a required bound parameter; the 00019 users_role_check CHECK rejects any
-- value outside the allow-list at the DB (threat T-07-09), and the handler allow-lists
-- it first. tenant_id + id scope the row; RLS WITH CHECK re-validates tenant_id.
-- pgx.ErrNoRows ⇒ 404.
UPDATE gateway.users
SET role = $3
WHERE tenant_id = $1 AND id = $2
RETURNING id, tenant_id, email, role, created_at;

-- name: ListUsers :many
-- Admin READ (ADMIN-05). Leading tenant_id = @tenant_id is the app-layer scope (via
-- WithTenant AND this bound param, T-08-01), with FORCE RLS as the DB backstop.
-- Columns in physical order (idp_sub was added LAST) → full sqlc.GatewayUser model.
-- row_limit bounds the page (T-08-04).
SELECT id, tenant_id, email, role, created_at, idp_sub
FROM gateway.users
WHERE tenant_id = @tenant_id
ORDER BY created_at DESC
LIMIT @row_limit;

-- name: GetUser :one
-- Tenant-scoped detail read; a cross-tenant id is a 0-row result ⇒ 404 (T-08-01).
SELECT id, tenant_id, email, role, created_at, idp_sub
FROM gateway.users
WHERE tenant_id = @tenant_id AND id = @id;
