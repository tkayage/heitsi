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

-- name: GetAlertByID :one
-- Read API (plan 04-04): fetch a single alert by id for the acknowledge handler to
-- disambiguate the :execrows 0-rows case (404 not-found-for-tenant vs 409 not-'new')
-- and to return the acknowledged row. RLS scopes it — a cross-tenant id is hidden and
-- raises pgx.ErrNoRows. NO explicit tenant filter (the FORCE-RLS policy is the gate).
SELECT tenant_id, id, vehicle_id, device_id, alert_source, alert_type, severity, status, opened_at, acknowledged_at, resolved_at, detail
FROM read_model.alert
WHERE id = @id;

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

-- ============================================================================
-- OfflineSweeper scan queries (plan 04-04, ALR-04 / ALR-05).
--
-- These TWO :many queries are the sanctioned tenant-UNSCOPED reads for the
-- absence-of-event detections, mirroring session.sql's SweepStale* exception:
-- they DELIBERATELY span all tenants because the offline / gps-lost / net-lost
-- sweep is a system-internal maintenance scan on the gateway schema (tenant_id-
-- scoping only, no RLS), and they read ONLY liveness/status columns — never any
-- tenant-private payload. They run DIRECTLY on the pooled connection (q.* on the
-- pool, NOT under WithTenant); the per-device alert WRITE the sweeper performs is
-- tenant-scoped via WithTenant(row.tenant_id) on the read_model.alert FORCE-RLS
-- table. The cutoff ($1) is computed by the caller in Go (now()-OFFLINE_CUTOFF)
-- and bound as a parameter so the SQL is deterministic under a test clock.
-- ============================================================================

-- name: ScanOfflineDevices :many
-- TENANT-UNSCOPED (sanctioned): every device whose latest-state snapshot is stale
-- past the caller-supplied cutoff ($1 = now()-OFFLINE_CUTOFF, computed in Go). The
-- source is gateway.device_latest_state — the Phase-2 last_seen_at substrate the
-- SweepStaleLatestState sweep already flips 'offline' (the offline alert tracks the
-- same liveness signal). Restricting to online_status = 'offline' means the sweeper
-- only opens an alert once the device session sweep has actually flipped it offline,
-- so the alert tracks the durable derived state rather than a transient gap; the
-- last_seen_at < cutoff predicate is the backstop if the state sweep has not run.
SELECT tenant_id, device_id, vehicle_id, last_seen_at
FROM gateway.device_latest_state
WHERE last_seen_at IS NOT NULL
  AND last_seen_at < $1;

-- name: ScanGpsNetworkLost :many
-- TENANT-UNSCOPED (sanctioned): each device whose MOST-RECENT device_status_event
-- reports gps_status or network_status not-OK. gps_status / network_status live ONLY
-- on gateway.device_status_event (NOT device_latest_state, and NOT read_model.device_
-- health which is not created until plan 04-05) — so the latest snapshot per device
-- is the concrete pinned source. DISTINCT ON (tenant_id, device_id) ORDER BY
-- received_at DESC picks the latest row per device (served by
-- device_status_event_tenant_device_idx). A row qualifies when its status string is
-- present and not one of the OK vocabulary values ('ok'/'fixed'/'connected' etc.),
-- case-insensitively; an absent (NULL) status does not qualify (no reading != lost).
SELECT DISTINCT ON (tenant_id, device_id)
       tenant_id, device_id, vehicle_id, gps_status, network_status, received_at
FROM gateway.device_status_event
WHERE (gps_status IS NOT NULL AND lower(gps_status) NOT IN ('ok', 'fixed', 'fix', 'valid', 'normal', 'good'))
   OR (network_status IS NOT NULL AND lower(network_status) NOT IN ('ok', 'connected', 'online', 'normal', 'good'))
ORDER BY tenant_id, device_id, received_at DESC;
