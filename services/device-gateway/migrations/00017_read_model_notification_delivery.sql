-- 00017_read_model_notification_delivery.sql
--
-- The Notification DELIVERY read model (NTF-01..04). It clones migration 00013's
-- FORCE-RLS block EXACTLY (tenant-leading PK, full DML grant to heitsi_app, ENABLE
-- *and* FORCE ROW LEVEL SECURITY, the fail-closed two-arg
-- current_setting('app.tenant_id', true) + NULLIF tenant_isolation policy).
--
-- read_model.notification_delivery tracks the PER-MESSAGE send status of a
-- notification (pending|sent|failed|suppressed). It is a SEPARATE table from
-- read_model.notification_request (00013):
--
--   * notification_request   — the alert service's REQUEST that a notification be
--                              sent for an alert on a channel. Its UNIQUE
--                              (tenant_id, alert_id, channel) is the *request* dedup.
--   * notification_delivery  — the Phase-5 notification consumer's record that it
--                              actually attempted/completed a send. Its UNIQUE
--                              (tenant_id, alert_id, channel) is the *delivery* dedup
--                              (deliver-twice = one send, Pitfall 2): the consumer
--                              INSERTs ON CONFLICT DO NOTHING BEFORE the Sender runs
--                              (record-before-send), so a JetStream redelivery /
--                              crash-after-commit never double-sends.
--
-- recipient stores PII (an email/phone) MINIMALLY — it is the destination the Sender
-- writes to; logs NEVER emit the full value (it is masked at the Sender, V7/V8). The
-- table is FORCE-RLS scoped so a cross-tenant delivery read is impossible
-- (T-05-14): the notification consumer connects as the non-owner heitsi_app role
-- under WithTenant(env.TenantID), so RLS genuinely polices every write.

-- +goose Up
CREATE TABLE read_model.notification_delivery (
    tenant_id  uuid        NOT NULL,
    id         uuid        NOT NULL,                       -- UUIDv7 minted in the consumer
    alert_id   uuid        NOT NULL,
    channel    text        NOT NULL,                       -- email|sms|push|...
    recipient  text,                                       -- PII destination (email/phone) — stored minimally, masked in logs
    status     text        NOT NULL DEFAULT 'pending',     -- pending|sent|failed|suppressed
    sent_at    timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, id),                            -- tenant-leading (TEN-02)
    -- Per-message delivery dedup: at most one delivery per (alert, channel) so a
    -- redelivered/retried send does NOT double-send (Pitfall 2, T-05-10). Distinct
    -- from notification_request's request dedup of the same shape.
    UNIQUE (tenant_id, alert_id, channel)
);
CREATE INDEX notification_delivery_tenant_alert_idx
    ON read_model.notification_delivery (tenant_id, alert_id);
-- Volume-window scan: count a tenant's deliveries since a cutoff most-recent-first.
CREATE INDEX notification_delivery_tenant_created_idx
    ON read_model.notification_delivery (tenant_id, created_at DESC);

GRANT SELECT, INSERT, UPDATE, DELETE ON read_model.notification_delivery TO heitsi_app;

ALTER TABLE read_model.notification_delivery ENABLE ROW LEVEL SECURITY;
ALTER TABLE read_model.notification_delivery FORCE  ROW LEVEL SECURITY;

CREATE POLICY tenant_isolation ON read_model.notification_delivery
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

-- +goose Down
DROP TABLE IF EXISTS read_model.notification_delivery;
