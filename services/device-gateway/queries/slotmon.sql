-- queries/slotmon.sql
--
-- Replication-slot health probe for the CDC-04 WAL-safety monitor (Plan 03-02).
-- The broker.Monitor ticker runs GetReplicationSlotStatus on a fixed interval and
-- classifies the result (active + wal_status) via the pure alertFor function, then
-- emits a first-class structured-log alert when the slot is inactive (connector
-- down) or its WAL has gone unreserved/lost (approaching/over the
-- max_slot_wal_keep_size cap — slot invalidated, RESEARCH Pitfall 3).
--
-- Conventions (must hold):
--   * pg_replication_slots is CLUSTER-GLOBAL, not tenant-scoped — this read runs on
--     the pool WITHOUT WithTenant / SET LOCAL app.tenant_id (like the unscoped
--     SweepStale maintenance path). It is read-only SELECT.
--   * The slot name is a bound $1 placeholder — never string-built (T-03-INJ-MON).
--   * retained_wal is pre-formatted with pg_size_pretty so the alert log carries a
--     human-readable size without the Go side computing it.

-- name: GetReplicationSlotStatus :one
SELECT
    slot_name,
    active,
    wal_status,
    pg_size_pretty(pg_wal_lsn_diff(pg_current_wal_lsn(), restart_lsn)) AS retained_wal
FROM pg_replication_slots
WHERE slot_name = $1;
