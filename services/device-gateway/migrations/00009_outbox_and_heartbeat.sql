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
-- a DEDICATED, non-owner login role `debezium` granted ONLY the REPLICATION attribute
-- (to open the logical-replication slot), USAGE on the gateway schema, SELECT on
-- exactly the two captured tables, and UPDATE on debezium_heartbeat (the
-- heartbeat.action.query UPDATEs that row every interval so the slot advances during
-- quiet windows — Pitfall 1). It is explicitly NOSUPERUSER/NOCREATEDB/NOCREATEROLE and
-- is NOT the table owner, so it cannot read or mutate any other gateway table. This is
-- the real least-privilege role the threat model assumes — the connector connects as
-- `debezium` (application.properties / docker-compose), never as the `heitsi` owner.
--
-- The role is created idempotently (mirrors the heitsi_app provisioning in 00001) with
-- a NON-SECRET local-dev password; it MUST be replaced by a secret-managed credential
-- before any non-dev deployment (threat T-03-INFO-SECRET, see IN-04).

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

-- Dedicated least-privilege Debezium role (threat T-03-EP). Created idempotently so
-- this migration applies cleanly whether or not the role already exists (mirrors the
-- heitsi_app block in 00001). goose needs StatementBegin/End around the dollar-quoted
-- PL/pgSQL block (it otherwise splits on the inner semicolons).
-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'debezium') THEN
        CREATE ROLE debezium LOGIN REPLICATION PASSWORD 'debezium_dev'
            NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS;
    ELSE
        -- Role pre-exists (e.g. provisioned out-of-band): ensure it can open the slot.
        ALTER ROLE debezium WITH LOGIN REPLICATION;
    END IF;
END
$$;
-- +goose StatementEnd

-- The connector needs schema USAGE + SELECT on the two captured tables, plus UPDATE on
-- the heartbeat row (WR-05 / Pitfall 1: the heartbeat.action.query UPDATEs
-- debezium_heartbeat — without UPDATE the slot stops advancing in quiet windows).
GRANT USAGE ON SCHEMA gateway TO debezium;
GRANT SELECT ON gateway.outbox_event       TO debezium;
GRANT SELECT ON gateway.debezium_heartbeat TO debezium;
GRANT UPDATE ON gateway.debezium_heartbeat TO debezium;

-- Pre-create the pgoutput publication as the OWNER (this migration runs as `heitsi`).
-- Only a table owner/superuser may CREATE PUBLICATION, so the non-owner `debezium` role
-- cannot use publication.autocreate.mode=filtered — the publication must exist before
-- the connector starts, and application.properties sets autocreate.mode=disabled to
-- match. CREATE PUBLICATION has no IF NOT EXISTS, so guard it idempotently.
-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_publication WHERE pubname = 'heitsi_outbox_pub') THEN
        CREATE PUBLICATION heitsi_outbox_pub
            FOR TABLE gateway.outbox_event, gateway.debezium_heartbeat;
    END IF;
END
$$;
-- +goose StatementEnd

-- +goose Down
DROP PUBLICATION IF EXISTS heitsi_outbox_pub;
REVOKE UPDATE ON gateway.debezium_heartbeat FROM debezium;
REVOKE SELECT ON gateway.debezium_heartbeat FROM debezium;
REVOKE SELECT ON gateway.outbox_event       FROM debezium;
REVOKE USAGE  ON SCHEMA gateway             FROM debezium;
-- Leave the `debezium` role itself in place on Down: it is a cluster-level login role
-- that may be relied on by an active replication slot, and DROP ROLE fails while the
-- role still owns grants/objects elsewhere. Dropping the tables removes their grants.
DROP TABLE IF EXISTS gateway.debezium_heartbeat;
DROP TABLE IF EXISTS gateway.outbox_event;
