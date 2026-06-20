-- 00004_event_command_session_tables.sql
--
-- The remaining gateway tables:
--   * Event tables (alarm/status/ai/video): bigint PK (D-01) from a per-table
--     explicit sequence, LEFT UNPARTITIONED in v1 (lower volume than raw/position
--     — RESEARCH OQ#2 / Assumption A7) but shaped partition-ready: tenant-leading
--     composite PK (tenant_id, received_at, id) + a received_at column, so adding
--     RANGE partitioning later is a contained migration, not a rewrite.
--   * Command/session tables: UUIDv7 PK (D-04), entity-like, cross API/service
--     boundaries; tenant-leading composite indexes.
--   * device_latest_state: an upserted latest-snapshot keyed (tenant_id,
--     device_id) (D-07), NOT an append log.
--
-- Indexes per README §9 Task 3 (tenant_id, device_id, vehicle_id, received_at,
-- created_at, alarm_type, status).

-- +goose Up

-- ---- Event tables (bigint PK, unpartitioned-but-partition-ready) ------------
CREATE SEQUENCE gateway.device_alarm_event_id_seq AS bigint;
CREATE SEQUENCE gateway.device_status_event_id_seq AS bigint;
CREATE SEQUENCE gateway.device_ai_event_id_seq AS bigint;
CREATE SEQUENCE gateway.device_video_event_id_seq AS bigint;

-- 4.3 device_alarm_event
CREATE TABLE gateway.device_alarm_event (
    id             bigint      NOT NULL DEFAULT nextval('gateway.device_alarm_event_id_seq'),
    tenant_id      uuid        NOT NULL,
    device_id      uuid        NOT NULL,
    vehicle_id     uuid,
    alarm_type     text,
    alarm_code     text,
    severity       text,
    latitude       double precision,
    longitude      double precision,
    speed          double precision,
    event_time     timestamptz,
    raw_payload    jsonb,
    raw_message_id bigint,
    received_at    timestamptz NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, received_at, id)
);
CREATE INDEX device_alarm_event_tenant_device_idx
    ON gateway.device_alarm_event (tenant_id, device_id, received_at DESC);
CREATE INDEX device_alarm_event_tenant_vehicle_idx
    ON gateway.device_alarm_event (tenant_id, vehicle_id, received_at DESC);
CREATE INDEX device_alarm_event_tenant_alarmtype_idx
    ON gateway.device_alarm_event (tenant_id, alarm_type);
CREATE INDEX device_alarm_event_tenant_created_idx
    ON gateway.device_alarm_event (tenant_id, created_at);

-- 4.4 device_status_event
CREATE TABLE gateway.device_status_event (
    id                      bigint      NOT NULL DEFAULT nextval('gateway.device_status_event_id_seq'),
    tenant_id               uuid        NOT NULL,
    device_id               uuid        NOT NULL,
    vehicle_id              uuid,
    network_type            text,
    network_status          text,
    gps_status              text,
    recording_status        text,
    storage_status          text,
    storage_capacity        bigint,
    storage_available       bigint,
    firmware_version        text,
    battery_or_power_status text,
    ignition_status         text,
    received_at             timestamptz NOT NULL,
    created_at              timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, received_at, id)
);
CREATE INDEX device_status_event_tenant_device_idx
    ON gateway.device_status_event (tenant_id, device_id, received_at DESC);
CREATE INDEX device_status_event_tenant_vehicle_idx
    ON gateway.device_status_event (tenant_id, vehicle_id, received_at DESC);
CREATE INDEX device_status_event_tenant_created_idx
    ON gateway.device_status_event (tenant_id, created_at);

-- device_ai_event — AI/ADAS events (designed from alarm/status analogues; named
-- in README §4 intro / Task 3 but not field-detailed).
CREATE TABLE gateway.device_ai_event (
    id             bigint      NOT NULL DEFAULT nextval('gateway.device_ai_event_id_seq'),
    tenant_id      uuid        NOT NULL,
    device_id      uuid        NOT NULL,
    vehicle_id     uuid,
    event_type     text,
    event_code     text,
    severity       text,
    latitude       double precision,
    longitude      double precision,
    speed          double precision,
    event_time     timestamptz,
    raw_payload    jsonb,
    raw_message_id bigint,
    received_at    timestamptz NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, received_at, id)
);
CREATE INDEX device_ai_event_tenant_device_idx
    ON gateway.device_ai_event (tenant_id, device_id, received_at DESC);
CREATE INDEX device_ai_event_tenant_vehicle_idx
    ON gateway.device_ai_event (tenant_id, vehicle_id, received_at DESC);
CREATE INDEX device_ai_event_tenant_eventtype_idx
    ON gateway.device_ai_event (tenant_id, event_type);
CREATE INDEX device_ai_event_tenant_created_idx
    ON gateway.device_ai_event (tenant_id, created_at);

-- 4.5 device_video_event
CREATE TABLE gateway.device_video_event (
    id                   bigint      NOT NULL DEFAULT nextval('gateway.device_video_event_id_seq'),
    tenant_id            uuid        NOT NULL,
    device_id            uuid        NOT NULL,
    vehicle_id           uuid,
    event_type           text,
    camera_channel       integer,
    stream_session_id    text,
    recording_start_time timestamptz,
    recording_end_time   timestamptz,
    storage_location     text,
    download_status      text,
    raw_message_id       bigint,
    received_at          timestamptz NOT NULL,
    created_at           timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, received_at, id)
);
CREATE INDEX device_video_event_tenant_device_idx
    ON gateway.device_video_event (tenant_id, device_id, received_at DESC);
CREATE INDEX device_video_event_tenant_vehicle_idx
    ON gateway.device_video_event (tenant_id, vehicle_id, received_at DESC);
CREATE INDEX device_video_event_tenant_created_idx
    ON gateway.device_video_event (tenant_id, created_at);

-- ---- Command / session tables (UUIDv7 PK, D-04) -----------------------------

-- 4.6 device_command
CREATE TABLE gateway.device_command (
    id              uuid PRIMARY KEY,                        -- UUIDv7 (D-04)
    tenant_id       uuid        NOT NULL,
    device_id       uuid        NOT NULL,
    vehicle_id      uuid,
    command_type    text        NOT NULL,
    command_payload jsonb,
    status          text        NOT NULL DEFAULT 'pending',
    requested_by    uuid,
    requested_at    timestamptz NOT NULL DEFAULT now(),
    sent_at         timestamptz,
    expires_at      timestamptz,
    correlation_id  uuid,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX device_command_tenant_id_idx
    ON gateway.device_command (tenant_id, id);
CREATE INDEX device_command_tenant_device_idx
    ON gateway.device_command (tenant_id, device_id, created_at DESC);
CREATE INDEX device_command_tenant_status_idx
    ON gateway.device_command (tenant_id, status);
CREATE INDEX device_command_tenant_correlation_idx
    ON gateway.device_command (tenant_id, correlation_id);

-- 4.7 device_command_response
CREATE TABLE gateway.device_command_response (
    id               uuid PRIMARY KEY,                       -- UUIDv7 (D-04)
    tenant_id        uuid        NOT NULL,
    device_id        uuid        NOT NULL,
    command_id       uuid,
    response_status  text,
    response_payload jsonb,
    received_at      timestamptz NOT NULL DEFAULT now(),
    created_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX device_command_response_tenant_id_idx
    ON gateway.device_command_response (tenant_id, id);
CREATE INDEX device_command_response_tenant_command_idx
    ON gateway.device_command_response (tenant_id, command_id);
CREATE INDEX device_command_response_tenant_device_idx
    ON gateway.device_command_response (tenant_id, device_id, received_at DESC);

-- device_connection_session — one row per device TCP session (Phase 2 fills it;
-- shaped here so the table exists from the first migration).
CREATE TABLE gateway.device_connection_session (
    id              uuid PRIMARY KEY,                        -- UUIDv7 (D-04)
    tenant_id       uuid        NOT NULL,
    device_id       uuid        NOT NULL,
    source_ip       inet,
    connected_at    timestamptz NOT NULL DEFAULT now(),
    disconnected_at timestamptz,
    last_seen_at    timestamptz,
    status          text        NOT NULL DEFAULT 'online',
    created_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX device_connection_session_tenant_id_idx
    ON gateway.device_connection_session (tenant_id, id);
CREATE INDEX device_connection_session_tenant_device_idx
    ON gateway.device_connection_session (tenant_id, device_id, connected_at DESC);
CREATE INDEX device_connection_session_tenant_status_idx
    ON gateway.device_connection_session (tenant_id, status);

-- device_latest_state — upserted latest-snapshot per device (D-07), keyed
-- (tenant_id, device_id). NOT an append log; one row per device.
CREATE TABLE gateway.device_latest_state (
    tenant_id        uuid        NOT NULL,
    device_id        uuid        NOT NULL,
    vehicle_id       uuid,
    latitude         double precision,
    longitude        double precision,
    speed            double precision,
    heading          double precision,
    ignition_status  text,
    last_position_at timestamptz,
    online_status    text,
    last_seen_at     timestamptz,
    updated_at       timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, device_id)                       -- D-07 natural key
);

-- +goose Down
DROP TABLE IF EXISTS gateway.device_latest_state;
DROP TABLE IF EXISTS gateway.device_connection_session;
DROP TABLE IF EXISTS gateway.device_command_response;
DROP TABLE IF EXISTS gateway.device_command;
DROP TABLE IF EXISTS gateway.device_video_event;
DROP TABLE IF EXISTS gateway.device_ai_event;
DROP TABLE IF EXISTS gateway.device_status_event;
DROP TABLE IF EXISTS gateway.device_alarm_event;
DROP SEQUENCE IF EXISTS gateway.device_video_event_id_seq;
DROP SEQUENCE IF EXISTS gateway.device_ai_event_id_seq;
DROP SEQUENCE IF EXISTS gateway.device_status_event_id_seq;
DROP SEQUENCE IF EXISTS gateway.device_alarm_event_id_seq;
