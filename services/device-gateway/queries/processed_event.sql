-- queries/processed_event.sql
--
-- The consumer idempotency ledger insert (CDC-05, RESEARCH Pattern 2). Runs in the
-- SAME WithTenant tx as the consumer's effect. :execrows returns rows-affected:
--   0 = duplicate (this (tenant_id, consumer, event_id) was already processed) →
--       the consumer SKIPS the effect but the tx still commits, so the caller acks.
--   1 = first delivery → the consumer runs its effect in the same tx.
-- tenant_id is the FIRST parameter (house convention); every value a bound @-param
-- (injection-safe). consumer distinguishes tracking/alert/device-health so each
-- dedups independently against the SAME event_id.

-- name: InsertProcessedEvent :execrows
INSERT INTO read_model.processed_event (tenant_id, event_id, consumer)
VALUES (@tenant_id, @event_id, @consumer)
ON CONFLICT (tenant_id, consumer, event_id) DO NOTHING;
