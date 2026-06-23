-- 00020_oidc_auth_grants.sql
--
-- Plan 06-02 (AUTH-02/03): the OIDCAuthenticator runs on each BFF's shared pool,
-- which connects as the non-owner heitsi_app role. To resolve a verified token to a
-- tenant and JIT-provision the user it needs two scoped grants that migration 00019
-- (Plan 01) created the objects for but did not grant:
--
--   * SELECT on gateway.idp_org_map  — lookupTenant() resolves the signed
--     resource-owner org id to tenant_id (the audited non-tenant-scoped exception;
--     org id is the INPUT, tenant_id the OUTPUT). Without SELECT the lookup errors
--     and the authenticator fails closed (ok=false → 403) for EVERY valid token —
--     the feature cannot work in production (the BFF pool is heitsi_app).
--   * INSERT, UPDATE on gateway.users — jitProvision() does an idempotent
--     ON CONFLICT (idp_sub) upsert keyed on the IdP sub (UpsertUserBySub). SELECT is
--     also granted so the conflict path and future reads work.
--
-- This mirrors migration 00009/00014/00018's scoped gateway grants: table-scoped,
-- least-privilege, gateway schema (no RLS — system-internal, D-09). heitsi_app gets
-- NO access to any other gateway table beyond what those migrations already granted.

-- +goose Up
GRANT SELECT                 ON gateway.idp_org_map TO heitsi_app;
GRANT SELECT, INSERT, UPDATE ON gateway.users       TO heitsi_app;

-- +goose Down
REVOKE SELECT                 ON gateway.idp_org_map FROM heitsi_app;
REVOKE SELECT, INSERT, UPDATE ON gateway.users       FROM heitsi_app;
