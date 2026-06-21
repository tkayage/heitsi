-- queries/subscription.sql
--
-- The Subscription entitlement-check read path (SUB-01..04). Every query runs on
-- a tenant-scoped qtx (the caller's WithTenant(tenantID) tx) and the read of
-- read_model.tenant_subscription carries NO explicit `WHERE tenant_id = ...`
-- predicate — the FORCE ROW LEVEL SECURITY tenant_isolation policy is the SOLE
-- gate (the no-tenant-filter convention from alert.sql / tracking.sql). A
-- context-less query (no app.tenant_id) sees zero rows (fail-closed). The join to
-- read_model.subscription_plan pulls the GLOBAL plan catalog (no RLS) so the
-- caller's plan features/limits come back in one row. Every value is a bound
-- @-param (injection-safe).

-- name: GetTenantEntitlements :one
-- The calling tenant's active subscription joined to its plan's full feature +
-- limit set (SUB-01/02/03). FORCE RLS on tenant_subscription scopes the row to the
-- caller's tenant; subscription_plan is the global catalog. pgx.ErrNoRows ⇒ the
-- tenant has no active subscription (the caller treats that as "no entitlements").
-- Only the most-recently-started active subscription is returned if several exist.
SELECT
    ts.tenant_id,
    ts.plan_code,
    ts.status,
    sp.display_name,
    sp.gps_tracking,
    sp.ai_alerts,
    sp.notifications,
    sp.video,
    sp.api_access,
    sp.max_vehicles,
    sp.max_devices,
    sp.retention_days,
    sp.notification_volume_limit,
    sp.notification_volume_window
FROM read_model.tenant_subscription ts
JOIN read_model.subscription_plan sp ON sp.code = ts.plan_code
WHERE ts.status = 'active'
ORDER BY ts.started_at DESC
LIMIT 1;

-- name: CountNotificationsSince :one
-- The count of notification_request rows this tenant has produced since a
-- caller-supplied window start (used by OverNotificationLimit to compare against
-- the plan's notification_volume_limit, SUB-03). read_model.notification_request
-- is FORCE-RLS scoped (00013) — NO explicit tenant filter; the @since cutoff is
-- computed in Go from the plan's window unit so the SQL stays deterministic.
SELECT count(*)
FROM read_model.notification_request
WHERE requested_at >= @since;

-- name: UpsertTenantSubscription :exec
-- Assign (or re-assign) a plan to the calling tenant (used by the seed/admin path
-- and by tests). Runs under the caller's WithTenant tx so the FORCE-RLS WITH CHECK
-- admits the row. ON CONFLICT (tenant_id, plan_code) keeps a single assignment per
-- (tenant, plan) and refreshes its status/updated_at on re-assignment.
INSERT INTO read_model.tenant_subscription
    (tenant_id, id, plan_code, status)
VALUES (@tenant_id, @id, @plan_code, @status)
ON CONFLICT (tenant_id, plan_code)
DO UPDATE SET status = EXCLUDED.status, updated_at = now();
