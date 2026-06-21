-- 00013_read_model_alert.sql
--
-- The Alert read model (ALR-01/02/03/07/08 + the ALR-06 AI seam). Two new
-- read_model tables, BOTH cloning migration 00006's FORCE-RLS pattern exactly
-- (tenant-leading PK, full DML grant to heitsi_app, ENABLE + FORCE ROW LEVEL
-- SECURITY, fail-closed two-arg tenant_isolation policy):
--
--   * alert                — the detected-alert lifecycle row (new→acknowledged→
--                            resolved). Carries an alert_source SEAM (default
--                            'telemetry') so an AI/ADAS source plugs in later by
--                            adding a subject binding + detector with NO schema
--                            change (ALR-06 deferred — only the column exists now;
--                            NO AI ingestion is built this phase).
--   * notification_request — the alert service only REQUESTS a notification per
--                            matched severity→channel rule; actual email/SMS
--                            DELIVERY is Phase 5 (NTF-*). This table is the request
--                            the Phase-5 NTF consumer drains.
--
-- Both carry ENABLE *and* FORCE RLS so the alert consumer (connecting as the
-- non-owner heitsi_app role under WithTenant(env.TenantID)) and any later
-- owner-role access are policed identically (RESEARCH Pitfall 4 / threat T-04-10).
-- The fail-closed NULLIF(current_setting('app.tenant_id', true), '') form means a
-- context-less query sees zero rows rather than raising (CR-01).
--
-- read_model rows reference vehicle_id/device_id as bare uuids (NO cross-schema FK
-- to gateway.*): the read model is decoupled from the gateway write-path.
--
-- Non-SOS dedupe: a partial unique index keeps at most one OPEN (status != 'resolved')
-- alert per (tenant_id, vehicle_id, alert_type) for the deterministic alert types,
-- so a sustained overspeed / repeated ignition flip does not pile up rows. SOS is
-- DELIBERATELY EXCLUDED from this index (alert_type <> 'sos') — an SOS uses a plain
-- INSERT so two distinct presses are two distinct rows, NEVER collapsed (ALR-03,
-- threat T-04-09).

-- +goose Up
CREATE TABLE read_model.alert (
    tenant_id       uuid        NOT NULL,
    id              uuid        NOT NULL,                       -- UUIDv7 minted in the consumer
    vehicle_id      uuid,
    device_id       uuid,
    -- The ALR-06 AI seam: a future 'ai' source plugs in here with NO schema change.
    -- Only the column exists this phase; NO AI ingestion path is built (deferred).
    alert_source    text        NOT NULL DEFAULT 'telemetry',   -- 'telemetry' | (future) 'ai'
    alert_type      text        NOT NULL,                       -- overspeed|ignition|sos|device_offline|gps_lost|network_lost|...
    severity        text        NOT NULL,                       -- critical|high|warning|info
    status          text        NOT NULL DEFAULT 'new',         -- new|acknowledged|resolved
    opened_at       timestamptz NOT NULL,
    acknowledged_at timestamptz,
    resolved_at     timestamptz,
    detail          jsonb,
    PRIMARY KEY (tenant_id, id)                                 -- tenant-leading (TEN-02)
);
-- List index: alerts for a tenant most-recent-first (the ListAlerts read).
CREATE INDEX alert_tenant_opened_idx
    ON read_model.alert (tenant_id, opened_at DESC);
-- Non-SOS open-alert dedupe: at most one open (status != 'resolved') alert per
-- (vehicle, alert_type), EXCLUDING SOS so distinct SOS presses are distinct rows.
CREATE UNIQUE INDEX alert_open_per_vehicle_type_idx
    ON read_model.alert (tenant_id, vehicle_id, alert_type)
    WHERE status <> 'resolved' AND alert_type <> 'sos';

GRANT SELECT, INSERT, UPDATE, DELETE ON read_model.alert TO heitsi_app;

ALTER TABLE read_model.alert ENABLE ROW LEVEL SECURITY;
ALTER TABLE read_model.alert FORCE  ROW LEVEL SECURITY;

CREATE POLICY tenant_isolation ON read_model.alert
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

CREATE TABLE read_model.notification_request (
    tenant_id    uuid        NOT NULL,
    id           uuid        NOT NULL,                          -- UUIDv7 minted in the consumer
    alert_id     uuid        NOT NULL,
    channel      text        NOT NULL,                          -- email|sms|push|...
    severity     text        NOT NULL,
    status       text        NOT NULL DEFAULT 'pending',        -- pending|sent|failed (Phase 5 drains it)
    requested_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, id),                                -- tenant-leading (TEN-02)
    -- One request per (alert, channel): the InsertNotificationRequest ON CONFLICT
    -- DO NOTHING dedupes a re-request for the same alert+channel.
    UNIQUE (tenant_id, alert_id, channel)
);
CREATE INDEX notification_request_tenant_alert_idx
    ON read_model.notification_request (tenant_id, alert_id);

GRANT SELECT, INSERT, UPDATE, DELETE ON read_model.notification_request TO heitsi_app;

ALTER TABLE read_model.notification_request ENABLE ROW LEVEL SECURITY;
ALTER TABLE read_model.notification_request FORCE  ROW LEVEL SECURITY;

CREATE POLICY tenant_isolation ON read_model.notification_request
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

-- +goose Down
DROP TABLE IF EXISTS read_model.notification_request;
DROP TABLE IF EXISTS read_model.alert;
