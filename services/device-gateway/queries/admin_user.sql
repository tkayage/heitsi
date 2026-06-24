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

-- name: DeleteUser :execrows
-- Hard delete a user (users have no soft-deactivate column; CONTEXT scopes
-- soft-deactivate to customers + devices). tenant_id + id scope the row. Returns the
-- affected count so the handler can map 0 → 404.
DELETE FROM gateway.users
WHERE tenant_id = $1 AND id = $2;
