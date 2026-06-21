-- queries/alert.sql
--
-- The Alert consumer's read-model write/read path (ALR-01/02/03/07/08). Every
-- query runs on a tenant-scoped qtx (the consumer's / BFF's WithTenant(env.TenantID)
-- tx) and carries NO explicit `WHERE/AND tenant_id = ...` predicate — the FORCE ROW
-- LEVEL SECURITY tenant_isolation policy scopes every row (the no-tenant-filter
-- convention from vehicle_location.sql / tracking.sql). tenant_id is still the FIRST
-- insert parameter so a caller without tenant context cannot compile. Every value is
-- a bound @-param (injection-safe).
--
-- SOS NEVER uses the dedupe upsert: InsertAlert is a plain INSERT so two distinct SOS
-- presses are two distinct rows (ALR-03, threat T-04-09). Only the deterministic
-- non-SOS types go through UpsertOpenAlert, which keys on the partial unique index
-- (tenant_id, vehicle_id, alert_type) WHERE status <> 'resolved' AND alert_type <> 'sos'.

-- name: InsertAlert :exec
-- Plain INSERT of a new alert row. Used for SOS (never collapsed) and as the create
-- path generally. id is a UUIDv7 minted in the consumer; status defaults handled by
-- the explicit value; opened_at is the detection time.
INSERT INTO read_model.alert
    (tenant_id, id, vehicle_id, device_id, alert_source, alert_type, severity, status, opened_at, detail)
VALUES (@tenant_id, @id, @vehicle_id, @device_id, @alert_source, @alert_type, @severity, 'new', @opened_at, @detail);

-- name: UpsertOpenAlert :one
-- Open-or-keep an alert for a NON-SOS deterministic type: if an open (status !=
-- 'resolved') alert already exists for (vehicle, alert_type) the conflict updates its
-- severity/detail and returns the EXISTING id with created=false; otherwise it inserts
-- a new row and returns created=true. Keyed on the partial unique index
-- alert_open_per_vehicle_type_idx (which excludes SOS — never call this for SOS).
INSERT INTO read_model.alert
    (tenant_id, id, vehicle_id, device_id, alert_source, alert_type, severity, status, opened_at, detail)
VALUES (@tenant_id, @id, @vehicle_id, @device_id, @alert_source, @alert_type, @severity, 'new', @opened_at, @detail)
ON CONFLICT (tenant_id, vehicle_id, alert_type) WHERE status <> 'resolved' AND alert_type <> 'sos'
DO UPDATE SET severity = EXCLUDED.severity, detail = EXCLUDED.detail
RETURNING id, (xmax = 0) AS created;

-- name: GetOpenAlert :one
-- The current open (status != 'resolved') alert for a (vehicle, alert_type), if any.
-- pgx.ErrNoRows ⇒ none open.
SELECT tenant_id, id, vehicle_id, device_id, alert_source, alert_type, severity, status, opened_at, acknowledged_at, resolved_at, detail
FROM read_model.alert
WHERE vehicle_id = @vehicle_id AND alert_type = @alert_type AND status <> 'resolved'
ORDER BY opened_at DESC
LIMIT 1;

-- name: AcknowledgeAlert :execrows
-- Lifecycle new→acknowledged. :execrows returns 1 when the alert was 'new' (the
-- transition fired), 0 otherwise (already acknowledged/resolved — idempotent, the
-- HTTP ack in plan 04-04 maps 0 to a 409/no-op).
UPDATE read_model.alert
SET status = 'acknowledged', acknowledged_at = now()
WHERE id = @id AND status = 'new';

-- name: ResolveAlert :execrows
-- Lifecycle (new|acknowledged)→resolved. :execrows returns 1 when an open alert was
-- resolved, 0 when it was already resolved (idempotent).
UPDATE read_model.alert
SET status = 'resolved', resolved_at = now()
WHERE id = @id AND status <> 'resolved';

-- name: ListAlerts :many
-- Read API (plan 04-04): list alerts for the tenant most-recent-first, optionally
-- filtered by status. A NULL @status (sqlc.narg) returns every status. RLS scopes it;
-- alert_tenant_opened_idx serves the ordering.
SELECT tenant_id, id, vehicle_id, device_id, alert_source, alert_type, severity, status, opened_at, acknowledged_at, resolved_at, detail
FROM read_model.alert
WHERE (sqlc.narg('status')::text IS NULL OR status = sqlc.narg('status'))
ORDER BY opened_at DESC
LIMIT @row_limit;

-- name: InsertNotificationRequest :execrows
-- Request a notification for an alert on a channel (ALR-08). ON CONFLICT
-- (tenant_id, alert_id, channel) DO NOTHING dedupes a re-request for the same
-- alert+channel; :execrows is 1 on a fresh request, 0 when already requested.
-- DELIVERY is Phase 5 — this only writes the request the NTF consumer drains.
INSERT INTO read_model.notification_request
    (tenant_id, id, alert_id, channel, severity, status)
VALUES (@tenant_id, @id, @alert_id, @channel, @severity, 'pending')
ON CONFLICT (tenant_id, alert_id, channel) DO NOTHING;
