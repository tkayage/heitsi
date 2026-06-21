-- 00010_processed_event.sql
--
-- The consumer-side idempotency ledger (CDC-05, RESEARCH Pattern 2). Every
-- durable pull consumer inserts one row here in the SAME WithTenant transaction
-- as its effect; ON CONFLICT DO NOTHING + :execrows makes a redelivered event a
-- commit no-op (0 rows) while the first delivery does the work (1 row). Acking
-- only after that tx commits turns JetStream's at-least-once delivery into an
-- exactly-once effect.
--
-- The `consumer` column is MANDATORY and part of the PK (CONTEXT D-decision): the
-- SAME event_id is delivered to all three consumers (tracking, alert,
-- device-health) and each must dedup against ITS OWN processing, not collide with
-- a sibling consumer's row. A shared (tenant_id, event_id) key without `consumer`
-- would let the first consumer to process an event suppress the effect in the
-- other two.
--
-- This clones migration 00006's FORCE-RLS read-model pattern exactly: tenant-
-- leading PK (TEN-02), the full DML grant to heitsi_app so the single FOR-ALL
-- tenant_isolation policy governs every command, ENABLE *and* FORCE ROW LEVEL
-- SECURITY (FORCE polices even the table owner — RESEARCH Pitfall 4 / threat
-- T-04-01), and the fail-closed two-arg current_setting form (CR-01).

-- +goose Up
CREATE TABLE read_model.processed_event (
    tenant_id    uuid        NOT NULL,
    event_id     uuid        NOT NULL,
    consumer     text        NOT NULL,             -- "tracking" | "alert" | "device-health"
    processed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, consumer, event_id)     -- tenant-leading (TEN-02); consumer mandatory
);

GRANT SELECT, INSERT, UPDATE, DELETE ON read_model.processed_event TO heitsi_app;

ALTER TABLE read_model.processed_event ENABLE ROW LEVEL SECURITY;
ALTER TABLE read_model.processed_event FORCE  ROW LEVEL SECURITY;

CREATE POLICY tenant_isolation ON read_model.processed_event
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

-- +goose Down
DROP TABLE IF EXISTS read_model.processed_event;
