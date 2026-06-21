-- queries/outbox.sql
--
-- The transactional-outbox INSERT (Phase 3, CDC-01/02/03). This runs inside the
-- SAME WithTenant transaction as the raw + normalized event inserts (ingest.sql),
-- so the outbox row commits atomically with the event it mirrors — Debezium then
-- captures the INSERT off the WAL and publishes the envelope to NATS. There is NO
-- post-commit Go publish; Debezium is the only publisher.
--
-- Convention deviation from ingest.sql: `id` IS supplied explicitly here. Unlike the
-- bigint event tables (id is a sequence default, never supplied), the outbox id is
-- the Go-minted UUIDv7 that is ALSO the envelope's event_id — one uuid reused for
-- both so the bus event and its outbox row share identity. tenant_id stays first by
-- house convention; every value is a bound $N placeholder (injection-safe). created_at
-- is NOT supplied (defaults to now()).

-- name: InsertOutboxEvent :exec
INSERT INTO gateway.outbox_event
    (id, aggregate_type, aggregate_id, event_type, subject, tenant_id, payload)
VALUES ($1, $2, $3, $4, $5, $6, $7);
