-- 00021_admin_writepath_rls.sql
--
-- Phase 7 (admin-write-path-api) security spine — MGMT-07 / success criterion #5.
--
-- This migration is the documented EXCEPTION to decision D-09 ("NO gateway-schema
-- table gets RLS"). As of this phase, D-09 is SCOPED to the hot ingest path only:
-- the gateway is still the single trusted writer on the high-throughput insert path
-- (raw frames, positions, alarms), and those tables remain RLS-free. But the admin
-- command-write path runs as the NON-owner heitsi_app role (cmd/admin-bff), so the
-- WRITABLE tenant-management tables must now be policed by the DATABASE, not just the
-- app layer. This mirrors the narrated gateway-grant exceptions in 00018/00020.
--
-- What this migration does (Up, in order):
--   1. Soft-deactivate columns: gateway.customers + gateway.devices gain
--      status text NOT NULL DEFAULT 'active' (lifecycle deletes are soft, never DROP).
--   2. New source-of-truth table gateway.tenant_subscription, mirroring the
--      read_model.tenant_subscription column layout (00016). CDC projects the source
--      to the read model; the read model is NEVER written directly.
--   3. heitsi_app DML grants on every writable management table.
--   4. ENABLE + FORCE ROW LEVEL SECURITY + a tenant_isolation policy (USING +
--      WITH CHECK) on the four tenant-scoped tables (fleets/vehicles/devices/users)
--      AND the new tenant_subscription. FORCE is mandatory — a bare ENABLE does NOT
--      police the table owner (the migration role), so the owner would silently
--      bypass RLS (RESEARCH Pitfall / threat T-07-03). The two-arg
--      current_setting('app.tenant_id', true) + NULLIF(...,'') form is FAIL-CLOSED
--      (threat T-07-04): an UNSET GUC yields NULL, `tenant_id = NULL` is never true,
--      so a context-less write is rejected rather than leaking or raising.
--
-- What this migration deliberately does NOT do:
--   gateway.tenants and gateway.customers are operator-managed TENANCY ROOTS. An
--   operator creating a brand-new tenant has no pre-existing tenant context that a
--   self-referential WITH CHECK could match (the WITH-CHECK paradox — RESEARCH
--   Pitfall 3 / threat T-07-05). They are gated at the app layer by
--   RequireRole("operator"); they get heitsi_app DML grants but NO RLS. The composite
--   FK from child rows to gateway.tenants is the DB backstop for child writes.
--
-- Prerequisite already landed: Plan 07-01 Task 1 wrapped the OIDC jitProvision upsert
-- in WithTenant(tenantID) so the new FORCE RLS WITH CHECK on gateway.users does not
-- break Phase-6 JIT provisioning (RESEARCH Pitfall 1 / A1).

-- +goose Up

-- (1) Soft-deactivate target columns (RESEARCH Pitfall 5). Deactivate = UPDATE status,
-- never a hard row DELETE, for customers and devices.
ALTER TABLE gateway.customers ADD COLUMN status text NOT NULL DEFAULT 'active';
ALTER TABLE gateway.devices   ADD COLUMN status text NOT NULL DEFAULT 'active';

-- (2) New SOURCE-of-truth table for subscription assignment. Column layout mirrors
-- read_model.tenant_subscription (00016); CDC propagates source → read model via the
-- outbox. tenant-leading PK (TEN-02); one assignment per (tenant, plan).
CREATE TABLE gateway.tenant_subscription (
    tenant_id   uuid        NOT NULL REFERENCES gateway.tenants(id), -- CR-01: FK matches sibling tables; an unknown tenant → 23503/400
    id          uuid        NOT NULL,                             -- UUIDv7 minted in Go
    plan_code   text        NOT NULL,                             -- references subscription_plan.code (no cross-schema FK)
    status      text        NOT NULL DEFAULT 'active',            -- active|suspended|cancelled
    started_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, id),                                  -- tenant-leading (TEN-02)
    UNIQUE (tenant_id, plan_code)
);
CREATE INDEX tenant_subscription_tenant_status_idx
    ON gateway.tenant_subscription (tenant_id, status);

-- (3) heitsi_app DML grants on every writable management table. The tenancy roots
-- (tenants/customers) are granted but stay RLS-free (operator-app-gated). The four
-- tenant-scoped tables + tenant_subscription are granted AND policed by RLS below.
GRANT SELECT, INSERT, UPDATE, DELETE ON gateway.tenants             TO heitsi_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON gateway.customers           TO heitsi_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON gateway.fleets              TO heitsi_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON gateway.vehicles            TO heitsi_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON gateway.devices            TO heitsi_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON gateway.users              TO heitsi_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON gateway.tenant_subscription TO heitsi_app;

-- (4) FORCE RLS WITH CHECK on the tenant-scoped writable tables only. Clone of the
-- read-model RLS pattern (00006/00016): fail-closed two-arg current_setting + NULLIF,
-- both USING (read/visibility) and WITH CHECK (the written-row image).

ALTER TABLE gateway.fleets ENABLE ROW LEVEL SECURITY;
ALTER TABLE gateway.fleets FORCE  ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON gateway.fleets
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

ALTER TABLE gateway.vehicles ENABLE ROW LEVEL SECURITY;
ALTER TABLE gateway.vehicles FORCE  ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON gateway.vehicles
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

ALTER TABLE gateway.devices ENABLE ROW LEVEL SECURITY;
ALTER TABLE gateway.devices FORCE  ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON gateway.devices
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

ALTER TABLE gateway.users ENABLE ROW LEVEL SECURITY;
ALTER TABLE gateway.users FORCE  ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON gateway.users
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

ALTER TABLE gateway.tenant_subscription ENABLE ROW LEVEL SECURITY;
ALTER TABLE gateway.tenant_subscription FORCE  ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON gateway.tenant_subscription
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

-- +goose Down
-- Exact reverse order: drop policies + disable RLS, drop the source table, revoke
-- grants, drop the status columns.

DROP POLICY IF EXISTS tenant_isolation ON gateway.tenant_subscription;
ALTER TABLE gateway.tenant_subscription NO FORCE ROW LEVEL SECURITY;
ALTER TABLE gateway.tenant_subscription DISABLE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS tenant_isolation ON gateway.users;
ALTER TABLE gateway.users NO FORCE ROW LEVEL SECURITY;
ALTER TABLE gateway.users DISABLE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS tenant_isolation ON gateway.devices;
ALTER TABLE gateway.devices NO FORCE ROW LEVEL SECURITY;
ALTER TABLE gateway.devices DISABLE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS tenant_isolation ON gateway.vehicles;
ALTER TABLE gateway.vehicles NO FORCE ROW LEVEL SECURITY;
ALTER TABLE gateway.vehicles DISABLE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS tenant_isolation ON gateway.fleets;
ALTER TABLE gateway.fleets NO FORCE ROW LEVEL SECURITY;
ALTER TABLE gateway.fleets DISABLE ROW LEVEL SECURITY;

REVOKE SELECT, INSERT, UPDATE, DELETE ON gateway.tenant_subscription FROM heitsi_app;
REVOKE SELECT, INSERT, UPDATE, DELETE ON gateway.users              FROM heitsi_app;
REVOKE SELECT, INSERT, UPDATE, DELETE ON gateway.devices            FROM heitsi_app;
REVOKE SELECT, INSERT, UPDATE, DELETE ON gateway.vehicles            FROM heitsi_app;
REVOKE SELECT, INSERT, UPDATE, DELETE ON gateway.fleets              FROM heitsi_app;
REVOKE SELECT, INSERT, UPDATE, DELETE ON gateway.customers           FROM heitsi_app;
REVOKE SELECT, INSERT, UPDATE, DELETE ON gateway.tenants             FROM heitsi_app;

DROP TABLE IF EXISTS gateway.tenant_subscription;

-- WR-02 — DELIBERATELY LOSSY / NON-FAITHFUL DOWN (00019 precedent, commit 2714af7).
-- Dropping the status columns DISCARDS all soft-deactivation state: any customer or
-- device set to status='inactive' via the Phase-7 soft-delete handlers is erased, and
-- a subsequent Up re-adds the column with DEFAULT 'active', silently RESURRECTING every
-- previously-deactivated row to 'active'. In an emergency rollback this can bring a
-- deactivated/abusive device back online. This data loss is INTENTIONAL and acknowledged
-- (the column is owned by this migration; there is nowhere to preserve the value once the
-- feature is reverted), not a silent oversight.
--
-- Version-coupling caveat: the in-tree queries (queries/device.sql GetDeviceBySerial/
-- GetDeviceByID/CreateDevice and queries/admin_device.sql) SELECT the status column, so
-- the CURRENT binary will fail ('column "status" does not exist') against a rolled-back
-- schema. Run this Down ONLY in lockstep with deploying a binary built before 00021.
ALTER TABLE gateway.devices   DROP COLUMN IF EXISTS status;
ALTER TABLE gateway.customers DROP COLUMN IF EXISTS status;
