-- queries/ingest.sql
--
-- The raw-then-normalized ingest write-path inserts (GW-02 / GW-03). These are
-- the typed methods Plan 01-03 composes inside a single WithTenant transaction:
-- InsertDeviceRawMessage first (RETURNING its bigint id), then the normalized
-- event insert with that id threaded into raw_message_id, so the normalized row
-- always links back to the exact raw packet it was decoded from.
--
-- Conventions (must hold for every insert here):
--   * tenant_id is the FIRST column — it is NOT NULL on every target table, so an
--     unresolved device physically cannot be persisted (tenant resolved upstream
--     via GetDeviceBySerialAny before any of these run).
--   * id and created_at are NEVER supplied — id is a bigint sequence default and
--     created_at defaults to now().
--   * received_at IS supplied — it is NOT NULL (the partition key on the
--     partitioned raw/position tables) and has no default.
--   * Every value is a bound $N placeholder — decoded (untrusted) device fields
--     are parameterized, never string-built (injection-safe, T-01-06).
--   * Each insert is :one ... RETURNING id so the caller gets the generated bigint
--     (the raw id links the event; event ids are available for downstream use).
--
-- AI/ADAS normalization is DEFERRED this phase: there is intentionally NO
-- InsertDeviceAiEvent here. gateway.device_ai_event exists (Phase 0) and stays
-- write-ready, but no AI insert path is wired yet (CONTEXT.md Deferred Ideas).

-- name: InsertDeviceRawMessage :one
-- The durability anchor: every incoming device packet is persisted raw BEFORE it
-- is normalized (database-first gateway). RETURNS id (bigint) so the normalized
-- event row can reference it via raw_message_id.
INSERT INTO gateway.device_raw_message
    (tenant_id, device_id, protocol, message_type, message_sequence,
     raw_payload, parsed_payload, received_at, source_ip)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING id;

-- name: InsertDevicePositionEvent :one
-- Normalized GPS/location event. raw_message_id links back to the raw packet.
INSERT INTO gateway.device_position_event
    (tenant_id, device_id, vehicle_id, latitude, longitude, speed, heading,
     altitude, gps_time, satellite_count, gps_fix_status, ignition_status,
     raw_message_id, received_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
RETURNING id;

-- name: InsertDeviceAlarmEvent :one
-- Normalized alarm event (unpartitioned-but-partition-ready table).
INSERT INTO gateway.device_alarm_event
    (tenant_id, device_id, vehicle_id, alarm_type, alarm_code, severity,
     latitude, longitude, speed, event_time, raw_payload, raw_message_id,
     received_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
RETURNING id;

-- name: InsertDeviceStatusEvent :one
-- Normalized device-health/status event.
INSERT INTO gateway.device_status_event
    (tenant_id, device_id, vehicle_id, network_type, network_status, gps_status,
     recording_status, storage_status, storage_capacity, storage_available,
     firmware_version, battery_or_power_status, ignition_status, received_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
RETURNING id;
