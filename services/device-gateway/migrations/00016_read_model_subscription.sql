-- 00016_read_model_subscription.sql
--
-- The Subscription read model (SUB-01..04). Two objects:
--
--   * read_model.subscription_plan — a GLOBAL (non-tenant) catalog of the
--     available plans (Basic/Pro/Enterprise), each carrying the five feature
--     entitlements (gps_tracking, ai_alerts, notifications, video, api_access)
--     and the limit columns (max_vehicles, max_devices, retention_days,
--     notification_volume_limit + its window unit). It is DELIBERATELY NOT under
--     RLS: it is the same catalog for every tenant, and — crucially — the
--     Basic/Pro/Enterprise seed INSERT below runs as the migration owner with NO
--     app.tenant_id set, so a tenant_isolation WITH CHECK would reject the seed
--     (PATTERNS lines 79-84 caveat). Making the catalog global sidesteps the need
--     for a set_config(...) seed dance entirely. heitsi_app gets SELECT only — it
--     never mutates the catalog.
--
--   * read_model.tenant_subscription — the per-tenant assignment of a plan to a
--     tenant. This IS tenant-scoped and clones migration 00013's FORCE-RLS block
--     EXACTLY: tenant-leading PK (TEN-02), full DML grant to heitsi_app, ENABLE
--     *and* FORCE ROW LEVEL SECURITY (FORCE polices the owner too — Pitfall 4),
--     and the fail-closed two-arg current_setting('app.tenant_id', true) + NULLIF
--     tenant_isolation policy (a context-less query sees zero rows, never raises).
--
-- The entitlement read (queries/subscription.sql) joins tenant_subscription to
-- subscription_plan: FORCE RLS scopes the tenant_subscription side to the caller's
-- tenant, and the join pulls the (global) plan's features/limits. plan_code is a
-- plain text reference to subscription_plan.code (NO cross-schema FK to gateway.*,
-- mirroring the read_model decoupling convention).

-- +goose Up
CREATE TABLE read_model.subscription_plan (
    code                      text        PRIMARY KEY,            -- 'basic' | 'pro' | 'enterprise'
    display_name              text        NOT NULL,
    -- Feature entitlements (SUB-01): one boolean per gated capability. A future
    -- feature plugs in as a new column with a sensible default; Check() reads by name.
    gps_tracking              boolean     NOT NULL DEFAULT false,
    ai_alerts                 boolean     NOT NULL DEFAULT false,
    notifications             boolean     NOT NULL DEFAULT false,
    video                     boolean     NOT NULL DEFAULT false,
    api_access                boolean     NOT NULL DEFAULT false,
    -- Limits (SUB-03). A NULL limit means UNLIMITED (Enterprise caps); a non-NULL
    -- value is the inclusive ceiling the limit checks compare current usage against.
    max_vehicles              integer,
    max_devices               integer,
    retention_days            integer,
    notification_volume_limit integer,                            -- NULL ⇒ unlimited
    notification_volume_window text       NOT NULL DEFAULT 'day', -- the window unit for the volume cap
    created_at                timestamptz NOT NULL DEFAULT now()
);

-- The catalog is read-only for the application role; only migrations seed/alter it.
GRANT SELECT ON read_model.subscription_plan TO heitsi_app;

-- Seed the three default plans (mirrors 00009's seed-in-migration INSERT). This runs
-- as the migration owner against the non-RLS catalog, so no app.tenant_id / set_config
-- is needed. Basic = low caps + no video/ai/api; Pro = mid caps + ai/api; Enterprise =
-- everything + unlimited (NULL) limits.
INSERT INTO read_model.subscription_plan
    (code, display_name, gps_tracking, ai_alerts, notifications, video, api_access,
     max_vehicles, max_devices, retention_days, notification_volume_limit, notification_volume_window)
VALUES
    ('basic',      'Basic',      true, false, true,  false, false, 10,   10,   30,   100,  'day'),
    ('pro',        'Pro',        true, true,  true,  false, true,  100,  100,  90,   1000, 'day'),
    ('enterprise', 'Enterprise', true, true,  true,  true,  true,  NULL, NULL, 365,  NULL, 'day');

CREATE TABLE read_model.tenant_subscription (
    tenant_id   uuid        NOT NULL,
    id          uuid        NOT NULL,                             -- UUIDv7 minted in Go
    plan_code   text        NOT NULL,                             -- references subscription_plan.code (no cross-schema FK)
    status      text        NOT NULL DEFAULT 'active',            -- active|suspended|cancelled
    started_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, id),                                  -- tenant-leading (TEN-02)
    -- One active subscription assignment per tenant: a re-assignment upserts the
    -- existing row rather than piling up rows.
    UNIQUE (tenant_id, plan_code)
);
CREATE INDEX tenant_subscription_tenant_status_idx
    ON read_model.tenant_subscription (tenant_id, status);

GRANT SELECT, INSERT, UPDATE, DELETE ON read_model.tenant_subscription TO heitsi_app;

ALTER TABLE read_model.tenant_subscription ENABLE ROW LEVEL SECURITY;
ALTER TABLE read_model.tenant_subscription FORCE  ROW LEVEL SECURITY;

CREATE POLICY tenant_isolation ON read_model.tenant_subscription
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

-- +goose Down
DROP TABLE IF EXISTS read_model.tenant_subscription;
DROP TABLE IF EXISTS read_model.subscription_plan;
