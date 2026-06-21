-- queries/notification.sql
--
-- The Notification consumer's read/write path (NTF-01..04). Every query runs on a
-- tenant-scoped qtx (the consumer's WithTenant(env.TenantID) tx) and carries NO
-- explicit `WHERE tenant_id = ...` predicate on read_model tables — the FORCE ROW
-- LEVEL SECURITY tenant_isolation policy is the SOLE gate (the no-tenant-filter
-- convention from alert.sql / subscription.sql). A context-less query sees zero
-- rows (fail-closed). tenant_id is still the FIRST insert parameter so a caller
-- without tenant context cannot compile. Every value is a bound @-param
-- (injection-safe).

-- name: ListPendingNotificationRequests :many
-- The pending notification_request rows the consumer must drain (NTF-01). OQ1 option
-- (a): the notification consumer binds telemetry.alarm.created as its TRIGGER and
-- drains the tenant's pending requests the alert consumer wrote (00013) — it does NOT
-- carry an alert_id from the alarm envelope (the alert_id is minted in the alert
-- consumer, not on the bus). FORCE RLS scopes the read to the trigger event's tenant;
-- per-(alert_id, channel) delivery dedup downstream makes draining idempotent. Ordered
-- oldest-first so the volume window fills deterministically.
SELECT tenant_id, id, alert_id, channel, severity, status, requested_at
FROM read_model.notification_request
WHERE status = 'pending'
ORDER BY requested_at ASC;

-- name: InsertNotificationDelivery :execrows
-- Record-before-send (Pitfall 2 / T-05-10): INSERT the delivery row FIRST, in the
-- consumer's WithTenant tx, BEFORE the Sender runs. ON CONFLICT
-- (tenant_id, alert_id, channel) DO NOTHING dedupes a redelivered/retried send;
-- :execrows is 1 on the FIRST delivery (proceed to volume-check + send) and 0 when a
-- delivery for this (alert, channel) already exists (skip — deliver-twice = one send).
-- status defaults to 'pending'; the consumer updates it to sent|failed|suppressed.
INSERT INTO read_model.notification_delivery
    (tenant_id, id, alert_id, channel, recipient, status)
VALUES (@tenant_id, @id, @alert_id, @channel, @recipient, 'pending')
ON CONFLICT (tenant_id, alert_id, channel) DO NOTHING;

-- name: MarkDelivery :exec
-- Transition a recorded delivery's status (NTF-03): pending → sent (Sender returned
-- nil), → failed (Sender errored), or → suppressed (over the volume limit, NTF-04).
-- sent_at is stamped only on a 'sent' transition. RLS scopes the row to the tenant.
UPDATE read_model.notification_delivery
SET status     = @status,
    sent_at    = CASE WHEN @status = 'sent' THEN now() ELSE sent_at END,
    updated_at = now()
WHERE id = @id;

-- name: CountDeliveriesSince :one
-- Count the tenant's notification_delivery rows since a caller-supplied window start
-- (NTF-04 volume window). read_model.notification_delivery is FORCE-RLS scoped — NO
-- explicit tenant filter; the @since cutoff is computed in Go from the plan's window
-- unit so the SQL stays deterministic. Suppressed rows are EXCLUDED from the count so a
-- run of suppressions does not itself keep the tenant over-limit forever.
SELECT count(*)
FROM read_model.notification_delivery
WHERE created_at >= @since
  AND status <> 'suppressed';
