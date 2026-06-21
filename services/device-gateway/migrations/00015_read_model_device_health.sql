-- 00015_read_model_device_health.sql
--
-- Plan 04-05 (DH-01): the Device-Health latest per-device snapshot read model. The
-- device-health consumer (durable "device-health" on telemetry.status.created) upserts
-- exactly one row per (tenant_id, device_id) carrying the device's current
-- online/gps/network/recording/storage/firmware state. The BFF read API
-- (GET /devices/:id/health, DH-02) reads this table ONLY (never the gateway
-- device_status_event write-path, BFF-01).
--
-- This clones migration 00006 verbatim (the read_model FORCE-RLS pattern): both ENABLE
-- and FORCE ROW LEVEL SECURITY are applied — FORCE is mandatory so even the table owner
-- (the migration role) is policed (RESEARCH Pitfall 4 / threat T-04-20); a bare ENABLE
-- would let the owner silently bypass RLS. The tenant_isolation policy keys on the
-- transaction-local app.tenant_id set via WithTenant(env.TenantID) / set_config(...,true)
-- — the snapshot upsert and the read both cross this gate (no explicit tenant filter in
-- the query; FORCE RLS is the sole gate, threat T-04-17).
--
-- tenant_id leads the PRIMARY KEY (TEN-02) so the table is tenant-shardable and the
-- per-device upsert conflict target is (tenant_id, device_id).

-- +goose Up
CREATE TABLE read_model.device_health (
    tenant_id                uuid        NOT NULL,
    device_id                uuid        NOT NULL,
    vehicle_id               uuid,
    online                   boolean     NOT NULL DEFAULT false,
    gps_status               text,
    network_status           text,
    network_type             text,
    recording_status         text,
    storage_status           text,
    storage_capacity         bigint,
    storage_available        bigint,
    firmware_version         text,
    battery_or_power_status  text,
    last_status_at           timestamptz NOT NULL,
    updated_at               timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, device_id)                       -- tenant-leading (TEN-02)
);
CREATE INDEX device_health_tenant_idx
    ON read_model.device_health (tenant_id, device_id);

-- The non-owner application role reads/writes via RLS; grant the full DML set so the
-- single FOR-ALL tenant_isolation policy governs every command uniformly (CR-02). The
-- device-health consumer and the BFF both connect as heitsi_app.
GRANT SELECT, INSERT, UPDATE, DELETE ON read_model.device_health TO heitsi_app;

ALTER TABLE read_model.device_health ENABLE ROW LEVEL SECURITY;
ALTER TABLE read_model.device_health FORCE  ROW LEVEL SECURITY;

-- Fail-closed (CR-01): the two-arg current_setting('app.tenant_id', true) returns NULL
-- for an unset GUC instead of raising; NULLIF(..., '') maps the empty-string case to NULL
-- too. With a NULL right-hand side, `tenant_id = NULL` is NULL (never true), so a
-- context-less query sees ZERO rows — silent, safe isolation rather than a leaking 500.
CREATE POLICY tenant_isolation ON read_model.device_health
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

-- +goose Down
DROP TABLE IF EXISTS read_model.device_health;
