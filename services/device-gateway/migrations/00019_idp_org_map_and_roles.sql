-- 00019_idp_org_map_and_roles.sql
--
-- OIDC auth foundation (AUTH-03, AUTH-05, RESEARCH Pattern 3). Three changes,
-- all in the system-internal `gateway` schema:
--
--   1. gateway.idp_org_map — the AUTHORITATIVE Zitadel-org-id -> internal
--      tenant_id binding. The org id arrives in a JWKS-verified signed claim
--      (Plan 02); this table is the ONLY source of org->tenant truth. A miss
--      (zero rows) is the fail-closed signal the OIDCAuthenticator turns into
--      ok=false / 403. The lookup is NOT tenant-scoped: the org id is the INPUT,
--      tenant_id the OUTPUT (the same audited exception class as
--      GetDeviceBySerialAny — tenant_id is resolved, not asserted).
--
--   2. Role-vocabulary reconciliation on gateway.users (AUTH-05, Open Q1): the
--      legacy 00005 CHECK (owner|admin|operator|viewer) is replaced by the
--      AUTH-05 vocabulary (operator|tenant-admin|viewer). owner/admin fold into
--      tenant-admin deterministically. The 'viewer' DEFAULT from 00005 stays
--      valid, so it is left unchanged.
--
--   3. gateway.users.idp_sub — the JIT-keying column (UNIQUE) so first-login
--      provisioning is idempotent on the IdP subject. Nullable: existing/dev
--      users have no IdP sub, and Postgres permits multiple NULLs under a UNIQUE
--      constraint, which is the intended behavior.
--
-- D-09: NO gateway-schema table gets RLS — the gateway is the single trusted
-- writer; tenant_id-scoping in queries is sufficient. FK to gateway.tenants(id)
-- mirrors the 00002/00005 conventions.

-- +goose Up

-- 1. Authoritative Zitadel-org -> tenant binding (AUTH-03). No RLS (D-09).
CREATE TABLE gateway.idp_org_map (
    idp_org_id  text PRIMARY KEY,                              -- Zitadel resource-owner org id (from signed claim)
    tenant_id   uuid        NOT NULL REFERENCES gateway.tenants(id),
    created_at  timestamptz NOT NULL DEFAULT now()
);
-- tenant-leading lookup for reverse "which orgs map to this tenant" admin views
CREATE INDEX idp_org_map_tenant_id_idx ON gateway.idp_org_map (tenant_id, idp_org_id);

-- 2. Reconcile the role vocabulary to the AUTH-05 set (operator|tenant-admin|viewer).
--    Drop the legacy 00005 CHECK, fold owner/admin -> tenant-admin, add the new CHECK.
ALTER TABLE gateway.users DROP CONSTRAINT users_role_check;
UPDATE gateway.users SET role = 'tenant-admin' WHERE role IN ('owner', 'admin');
ALTER TABLE gateway.users
    ADD CONSTRAINT users_role_check CHECK (role IN ('operator', 'tenant-admin', 'viewer'));

-- 3. JIT-keying column: one heitsi user per IdP subject (idempotent first login).
ALTER TABLE gateway.users ADD COLUMN idp_sub text;
ALTER TABLE gateway.users ADD CONSTRAINT users_idp_sub_key UNIQUE (idp_sub);

-- +goose Down

-- Reverse in inverse order. First drop the idp_sub column + its UNIQUE.
ALTER TABLE gateway.users DROP CONSTRAINT users_idp_sub_key;
ALTER TABLE gateway.users DROP COLUMN idp_sub;

-- Restore the legacy 00005 vocabulary. Before re-admitting the old CHECK, map any
-- tenant-admin rows back to 'admin' so the restored CHECK does not reject them
-- (keeps Down reversible). owner is not reconstructable (folded away on Up); admin
-- is the deterministic inverse.
ALTER TABLE gateway.users DROP CONSTRAINT users_role_check;
UPDATE gateway.users SET role = 'admin' WHERE role = 'tenant-admin';
ALTER TABLE gateway.users
    ADD CONSTRAINT users_role_check CHECK (role IN ('owner', 'admin', 'operator', 'viewer'));

-- Finally drop the org-map table.
DROP TABLE IF EXISTS gateway.idp_org_map;
