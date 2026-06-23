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
--      !!! IRREVERSIBLE ROLE FOLD (WR-03) — READ BEFORE ROLLING BACK !!!
--      The Up fold `{owner, admin} -> tenant-admin` is NON-INJECTIVE: two distinct
--      legacy roles collapse to one value, so the original owner-vs-admin
--      distinction is UNRECOVERABLE from the post-migration data. The Down below is
--      therefore a DELIBERATELY LOSSY, deterministic best-effort restore, NOT a
--      faithful inverse — it maps every tenant-admin back to 'admin' (the documented
--      canonical inverse) so the restored legacy CHECK admits the rows. Any row that
--      was natively 'owner' before Up, or natively 'tenant-admin' after Up, ends up
--      as 'admin'. role is a SECURITY/AUTHORIZATION attribute: treat a 00019 Down on
--      a database with real users as a data-mutating operation and snapshot
--      gateway.users.role out-of-band first if exact restore matters. We do not add a
--      permanent backup column because it would leak into the steady-state schema
--      (sqlc reflects Up-only DDL); the irreversibility is accepted and documented
--      here rather than hidden.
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

-- Restore the legacy 00005 vocabulary. This is the DELIBERATELY LOSSY restore
-- documented in the header (WR-03): map every tenant-admin back to 'admin' so the
-- restored CHECK admits the rows. This is NOT a faithful inverse — 'owner' is not
-- reconstructable (the Up fold collapsed owner+admin), and a row that was natively
-- 'tenant-admin' after Up also becomes 'admin'. 'admin' is the documented canonical
-- inverse; this mutation of an authorization column is INTENTIONAL and acknowledged,
-- not silent. goose runs this Down in a single transaction, so the
-- DROP CONSTRAINT -> UPDATE -> ADD CONSTRAINT sequence is atomic (all-or-nothing).
ALTER TABLE gateway.users DROP CONSTRAINT users_role_check;
UPDATE gateway.users SET role = 'admin' WHERE role = 'tenant-admin';
ALTER TABLE gateway.users
    ADD CONSTRAINT users_role_check CHECK (role IN ('owner', 'admin', 'operator', 'viewer'));

-- Finally drop the org-map table.
DROP TABLE IF EXISTS gateway.idp_org_map;
