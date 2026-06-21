-- 00009_outbox_and_heartbeat.sql
--
-- Phase 3 (CDC + broker plumbing): the transactional-outbox source tables and the
-- least-privilege Debezium replication grant.
--
--   * gateway.outbox_event — the single shared outbox table (CONTEXT decision).
--     Insert-only, UUID-PK (the envelope's event_id, UUIDv7 minted in Go and reused
--     as the row id). The full 11-field CDC-03 envelope is assembled in Go and stored
--     verbatim as the `payload` jsonb; the exact target NATS subject is carried in the
--     `subject` column (read by the Debezium Outbox Event Router SMT, route.by.field).
--     Default replica identity suffices for Debezium INSERT capture — no REPLICA
--     IDENTITY FULL, no sequence, no partitioning (RESEARCH line 355).
--   * gateway.debezium_heartbeat — a 1-row table the Debezium heartbeat action query
--     UPDATEs every heartbeat.interval.ms so the replication slot advances during
--     low-telemetry windows (CDC-04). It MUST be captured by the publication or the
--     slot never advances (Pitfall 1), so it is included alongside outbox_event in
--     Debezium's table.include.list.
--
-- Debezium DB role (least privilege, threat T-03-EP): the role that tails the WAL is
-- granted ONLY the REPLICATION attribute plus SELECT on exactly these two tables —
-- never superuser, never a broad gateway grant (00001 grants only schema USAGE; this
-- table-level grant is net-new). The dev role used here is `heitsi` (the compose
-- POSTGRES_USER, also the Debezium source user in application.properties). In a real
-- deployment a dedicated `debezium` login role should be used; the role name is
-- parameterized via the \set-free explicit name below and documented here.

-- +goose Up

CREATE TABLE gateway.outbox_event (
    id             uuid PRIMARY KEY,                 -- UUIDv7 minted in Go (== envelope event_id)
    aggregate_type text        NOT NULL,             -- e.g. 'device_position_event'
    aggregate_id   text        NOT NULL,             -- source row PK as string (== source_record_id)
    event_type     text        NOT NULL,             -- e.g. 'telemetry.position.created'
    subject        text        NOT NULL,             -- exact NATS subject (SMT route.by.field)
    tenant_id      uuid        NOT NULL,             -- tenant isolation; also placed as a NATS header
    payload        jsonb       NOT NULL,             -- the full 11-field envelope JSON
    created_at     timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE gateway.debezium_heartbeat (
    id             integer PRIMARY KEY,
    last_heartbeat timestamptz NOT NULL DEFAULT now()
);
-- Seed the single heartbeat row the action query UPDATEs (WHERE id = 1).
INSERT INTO gateway.debezium_heartbeat (id, last_heartbeat) VALUES (1, now());

-- Least-privilege Debezium grant (threat T-03-EP). The replication role needs the
-- REPLICATION attribute (to open the logical-replication slot) and SELECT on ONLY
-- the two captured tables. The dev role is `heitsi`; ALTER ROLE is idempotent.
ALTER ROLE heitsi WITH REPLICATION;
GRANT SELECT ON gateway.outbox_event      TO heitsi;
GRANT SELECT ON gateway.debezium_heartbeat TO heitsi;

-- +goose Down
REVOKE SELECT ON gateway.debezium_heartbeat FROM heitsi;
REVOKE SELECT ON gateway.outbox_event       FROM heitsi;
-- Leave the REPLICATION attribute on the role on Down: it is a role-level attribute
-- that may be relied on by an active slot; dropping it could break replication mid-flight.
DROP TABLE IF EXISTS gateway.debezium_heartbeat;
DROP TABLE IF EXISTS gateway.outbox_event;
