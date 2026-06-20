-- 00003_telemetry_partitioned.sql
--
-- The two highest-volume telemetry tables (device_raw_message,
-- device_position_event) as monthly RANGE-partitioned parents on received_at
-- (D-08), with composite PK (tenant_id, received_at, id) — tenant_id leads
-- (TEN-02) and the partition key (received_at) is in the PK as Postgres requires
-- (RESEARCH Pitfall 2). `id` comes from an explicit CREATE SEQUENCE + nextval
-- default, NOT GENERATED ALWAYS AS IDENTITY, because full identity-on-partitioned
-- support is a PG17 feature and this targets PG16 (RESEARCH Pitfall 1 / OQ#1).
--
-- Both parents are registered with pg_partman (partman.create_parent) for
-- ahead-of-time monthly partition maintenance; premake = 4 (the BGW keeps four
-- future months provisioned so inserts never hit a missing partition).

-- +goose Up
CREATE SEQUENCE gateway.device_raw_message_id_seq AS bigint;
CREATE SEQUENCE gateway.device_position_event_id_seq AS bigint;

-- 4.1 device_raw_message — every incoming device packet.
CREATE TABLE gateway.device_raw_message (
    id                bigint      NOT NULL DEFAULT nextval('gateway.device_raw_message_id_seq'),
    tenant_id         uuid        NOT NULL,
    device_id         uuid        NOT NULL,
    protocol          text,
    message_type      text,
    message_sequence  bigint,
    raw_payload       bytea,
    parsed_payload    jsonb,
    received_at       timestamptz NOT NULL,                 -- partition key
    source_ip         inet,
    processing_status text        NOT NULL DEFAULT 'received',
    created_at        timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, received_at, id)                -- TEN-02 + partition key in PK
) PARTITION BY RANGE (received_at);
-- tenant-leading query indexes (TEN-02 / README §9 Task 3)
CREATE INDEX device_raw_message_tenant_device_idx
    ON gateway.device_raw_message (tenant_id, device_id, received_at DESC);
CREATE INDEX device_raw_message_tenant_msgtype_idx
    ON gateway.device_raw_message (tenant_id, message_type);
CREATE INDEX device_raw_message_tenant_created_idx
    ON gateway.device_raw_message (tenant_id, created_at);

-- 4.2 device_position_event — GPS/location events.
CREATE TABLE gateway.device_position_event (
    id              bigint      NOT NULL DEFAULT nextval('gateway.device_position_event_id_seq'),
    tenant_id       uuid        NOT NULL,
    device_id       uuid        NOT NULL,
    vehicle_id      uuid,
    latitude        double precision,
    longitude       double precision,
    speed           double precision,
    heading         double precision,
    altitude        double precision,
    gps_time        timestamptz,
    satellite_count integer,
    gps_fix_status  text,
    ignition_status text,
    raw_message_id  bigint,
    received_at     timestamptz NOT NULL,                   -- partition key
    created_at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, received_at, id)
) PARTITION BY RANGE (received_at);
CREATE INDEX device_position_event_tenant_device_idx
    ON gateway.device_position_event (tenant_id, device_id, received_at DESC);
CREATE INDEX device_position_event_tenant_vehicle_idx
    ON gateway.device_position_event (tenant_id, vehicle_id, received_at DESC);
CREATE INDEX device_position_event_tenant_created_idx
    ON gateway.device_position_event (tenant_id, created_at);

-- Register both parents with pg_partman for monthly RANGE maintenance. In
-- pg_partman 5.x create_parent always builds RANGE partitions; p_interval
-- '1 month' = monthly, p_premake => 4 keeps four future months provisioned by
-- the background worker so an insert never lands without a partition.
-- +goose StatementBegin
DO $$
BEGIN
    PERFORM partman.create_parent(
        p_parent_table => 'gateway.device_raw_message',
        p_control      => 'received_at',
        p_interval     => '1 month',
        p_premake      => 4
    );
    PERFORM partman.create_parent(
        p_parent_table => 'gateway.device_position_event',
        p_control      => 'received_at',
        p_interval     => '1 month',
        p_premake      => 4
    );
END
$$;
-- +goose StatementEnd

-- +goose Down
-- Drop partman config first so it stops maintaining the (about-to-be-dropped)
-- parents, then drop the parents (CASCADE removes child partitions) + sequences.
DELETE FROM partman.part_config
    WHERE parent_table IN ('gateway.device_raw_message', 'gateway.device_position_event');
DROP TABLE IF EXISTS gateway.device_position_event CASCADE;
DROP TABLE IF EXISTS gateway.device_raw_message CASCADE;
DROP SEQUENCE IF EXISTS gateway.device_position_event_id_seq;
DROP SEQUENCE IF EXISTS gateway.device_raw_message_id_seq;
