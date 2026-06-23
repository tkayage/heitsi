-- queries/idp.sql
--
-- OIDC auth queries (AUTH-03, AUTH-05). Two sqlc queries the OIDCAuthenticator
-- (Plan 02) calls. sqlc type-checks these against migration 00019's DDL at
-- generate time.

-- name: GetTenantByIdpOrg :one
-- THE org->tenant resolution lookup. Like GetDeviceBySerialAny, this is the
-- audited NON-tenant-scoped exception: the IdP-minted org id is the INPUT and
-- tenant_id is the OUTPUT, so there is intentionally NO tenant_id predicate.
-- gateway.idp_org_map is the ONLY source of org->tenant truth; there is no
-- fallback/default tenant. A zero-row result (pgx.ErrNoRows) is the fail-closed
-- signal Plan 02 converts to ok=false / 403 (threat T-06-01). idp_org_id is a
-- bound parameter ($1), never interpolated, so it stays injection-safe. The BFF
-- read-model static guards and reviewers should treat this as a sanctioned
-- exception — NEVER add a tenant_id predicate here.
SELECT tenant_id
FROM gateway.idp_org_map
WHERE idp_org_id = $1;

-- name: UpsertUserBySub :exec
-- JIT user provisioning keyed on the IdP `sub` (threat T-06-03). The id is a
-- Go-minted UUIDv7 (D-06) passed by the caller; email is NOT NULL in 00005 so
-- the caller must pass a non-empty value (Plan 02 supplies a claim-derived email
-- or the sub as a fallback). ON CONFLICT (idp_sub) makes a replayed first-login
-- idempotent — the users_idp_sub_key UNIQUE constraint guarantees one heitsi
-- user per IdP subject, and a conflict refreshes the role to the latest claim.
INSERT INTO gateway.users (id, tenant_id, email, role, idp_sub)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (idp_sub) DO UPDATE SET role = EXCLUDED.role;
