---
phase: 05-commands-subscription-notifications-bffs
plan: 02
subsystem: subscription
tags: [subscription, entitlements, rls, sqlc, postgres, chi, multi-tenancy]

# Dependency graph
requires:
  - phase: 00-foundation
    provides: read_model FORCE-RLS pattern (00006), WithTenant tx helper, auth seam (TenantContext/RequireRole)
  - phase: 04-alert-device-health
    provides: read_model.notification_request (00013), qtx-scoped domain-lib convention (alert/notification.go), ListAlerts read-handler shape
provides:
  - "migration 00016: read_model.subscription_plan global catalog + read_model.tenant_subscription FORCE-RLS read model + Basic/Pro/Enterprise seed"
  - "subscription shared Go lib: qtx-scoped Check(feature) + OverVehicle/Device/NotificationLimit + GetEntitlements (deny-by-default, no cross-tenant cache)"
  - "queries/subscription.sql: GetTenantEntitlements (tenant_subscription JOIN subscription_plan), CountNotificationsSince, UpsertTenantSubscription"
  - "GET /entitlements thin HTTP endpoint wrapping the same lib (SUB-04)"
affects: [05-03-notifications, 05-04-bffs]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "Global (non-RLS) catalog + tenant-scoped FORCE-RLS assignment table — seeds into the catalog run context-less as migration owner, sidestepping the FORCE-RLS WITH CHECK seed problem"
    - "Stateless qtx-scoped entitlement lib read per request inside the caller's WithTenant tx (no process-wide cross-tenant cache, Pitfall 5)"
    - "Deny-by-default Check: unknown feature names and tenants with no active plan return false; NULL limit columns mean unlimited"

key-files:
  created:
    - services/device-gateway/migrations/00016_read_model_subscription.sql
    - services/device-gateway/queries/subscription.sql
    - services/device-gateway/subscription/service.go
    - services/device-gateway/subscription/service_test.go
    - services/device-gateway/api/subscription_handler.go
    - services/device-gateway/api/subscription_handler_test.go
    - services/device-gateway/internal/schema_test/subscription_test.go
    - services/device-gateway/db/sqlc/subscription.sql.go
  modified:
    - services/device-gateway/api/routes.go
    - services/device-gateway/db/sqlc/models.go

key-decisions:
  - "subscription_plan is a GLOBAL (non-RLS) catalog so the Basic/Pro/Enterprise seed runs context-less as migration owner; only tenant_subscription is tenant-scoped FORCE-RLS"
  - "NULL limit columns encode unlimited (Enterprise); overLimit treats current >= limit as over (inclusive ceiling), no-plan as over-limit"
  - "Notification volume window computed in Go from the plan's window unit (day default) so CountNotificationsSince SQL stays deterministic"
  - "Entitlement lib is the primary in-module path; GET /entitlements is a thin wrapper returning an empty-entitlements 200 (deny-by-default) rather than 404 for a tenant with no plan"

patterns-established:
  - "Global catalog + tenant-scoped FORCE-RLS assignment for shared reference data with a tenant binding"
  - "qtx-scoped, stateless entitlement Service consumable identically by consumers, BFFs, and a thin HTTP endpoint"

requirements-completed: [SUB-01, SUB-02, SUB-03, SUB-04]

# Metrics
duration: 13min
completed: 2026-06-21
status: complete
---

# Phase 5 Plan 02: Subscription Entitlements + Check API Summary

**Subscription read model (global plan catalog + FORCE-RLS tenant assignment, seeded Basic/Pro/Enterprise) with a qtx-scoped Check/limit shared Go lib and a thin GET /entitlements endpoint, all gated by FORCE RLS under WithTenant.**

## Performance

- **Duration:** 13 min
- **Started:** 2026-06-21T14:45:44Z
- **Completed:** 2026-06-21T14:58:39Z
- **Tasks:** 3
- **Files modified:** 10 (8 created, 2 modified)

## Accomplishments
- Migration 00016: a global `read_model.subscription_plan` catalog (5 feature booleans + 4 limit columns + volume window) seeded with Basic/Pro/Enterprise, plus a tenant-scoped `read_model.tenant_subscription` FORCE-RLS table cloning the 00013 pattern (tenant-leading PK, fail-closed `tenant_isolation` policy).
- `subscription` shared lib: stateless `Service` with `Check(feature)`, `OverVehicleLimit`, `OverDeviceLimit`, `OverNotificationLimit`, and `GetEntitlements` — all qtx-scoped, deny-by-default, read per request inside the caller's WithTenant tx (no cross-tenant cache).
- `GET /entitlements` thin HTTP endpoint (admin+operator gated) wrapping the same lib, returning the caller tenant's resolved entitlements from read models only.
- Full proof under FORCE RLS via the non-owner `heitsi_app` role: feature gating, limit enforcement, notification volume counting, and cross-tenant invisibility.

## Task Commits

Each task was committed atomically:

1. **Task 1: migration 00016 — subscription_plan catalog + tenant_subscription FORCE-RLS + seed** - `82a9bc9` (feat)
2. **Task 2: subscription queries + Check/limit shared lib (RED→GREEN)** - `02d2312` (feat)
3. **Task 3: GET /entitlements thin HTTP endpoint** - `a735025` (feat)

_Task 2 was a TDD task; the lib (GREEN) and its three behavior tests (RED) landed in one commit because the test depends on the generated sqlc types + the lib API — there is no compilable RED-only intermediate. RED/GREEN intent is preserved in the commit message._

## Files Created/Modified
- `services/device-gateway/migrations/00016_read_model_subscription.sql` - subscription_plan global catalog + tenant_subscription FORCE-RLS + Basic/Pro/Enterprise seed
- `services/device-gateway/queries/subscription.sql` - GetTenantEntitlements (JOIN, no explicit tenant filter), CountNotificationsSince, UpsertTenantSubscription
- `services/device-gateway/subscription/service.go` - stateless qtx-scoped Check/limit/GetEntitlements lib
- `services/device-gateway/subscription/service_test.go` - TestFeatureEntitlement, TestLimits, TestEntitlementTenantScoped (container-backed, non-owner role)
- `services/device-gateway/api/subscription_handler.go` - Entitlements handler (thin lib wrapper)
- `services/device-gateway/api/subscription_handler_test.go` - TestEntitlementCheck (container-backed)
- `services/device-gateway/internal/schema_test/subscription_test.go` - TestSubscriptionReadModel (seed + FORCE RLS + policy + PK)
- `services/device-gateway/db/sqlc/subscription.sql.go`, `db/sqlc/models.go` - sqlc-generated types/methods
- `services/device-gateway/api/routes.go` - mountSubscriptionRoutes (GET /entitlements behind RequireRole admin/operator)

## Decisions Made
- **Global catalog, tenant-scoped assignment:** `subscription_plan` carries NO RLS so the seed INSERT runs context-less as migration owner (the PATTERNS caveat); only `tenant_subscription` is FORCE-RLS. This is cleaner than a `set_config` seed dance.
- **NULL = unlimited:** Enterprise limit columns are NULL; `overLimit` returns false for a nil limit and `current >= limit` (inclusive ceiling) otherwise. A tenant with no active plan is treated as over-limit and denied every feature (deny-by-default).
- **Window math in Go:** `OverNotificationLimit` resolves the plan's window unit to a cutoff in Go and passes it to `CountNotificationsSince`, keeping the SQL deterministic.
- **Empty-200 over 404:** `GET /entitlements` returns an empty (all-false) Entitlements with 200 for a tenant with no plan, so callers always get a deny-by-default answer rather than an error.

## Deviations from Plan

None - plan executed exactly as written.

The plan's `queries/subscription.sql` allowed "a count query for limit checks if needed"; `CountNotificationsSince` was added under that allowance (not a deviation). The plan named `OverNotificationLimit` and "limit checks"; `OverVehicleLimit`/`OverDeviceLimit` were added to cover the SUB-03 max_vehicles/max_devices limits the plan/CONTEXT enumerate — within the planned scope of "limit checks".

---

**Total deviations:** 0
**Impact on plan:** None. All work was within the plan's stated scope.

## Issues Encountered
- `sqlc` was not on PATH but present in `$GOPATH/bin`; invoked directly via `$(go env GOPATH)/bin/sqlc generate`. No code impact.

## Test Execution

All container-backed tests RAN and PASSED (Docker was available):
- `go build github.com/heitsi/heitsi/...` — clean
- `go test ./subscription/ -run 'TestFeatureEntitlement|TestLimits|TestEntitlementTenantScoped'` — PASS (58s)
- `go test ./api/ -run 'TestEntitlementCheck'` — PASS (25s)
- `go test ./internal/schema_test/ -run 'TestSubscriptionReadModel|TestMigrationsReversible'` — PASS (40s); migration 00016 applies cleanly and Up/Down is fully reversible
- Full plan verification `go test ./subscription/ ./api/ ./internal/...` — all packages PASS

No tests were written-but-not-run.

## User Setup Required
None - no external service configuration required.

## Next Phase Readiness
- `subscription.Service` is ready for Notifications (05-03) to consult `OverNotificationLimit` on its request tx (the volume gate) and for the BFFs (05-04) to call `Check(feature)` for feature gating.
- `GET /entitlements` is mountable on the admin/customer BFFs via the shared `api` package.
- No blockers.

---
*Phase: 05-commands-subscription-notifications-bffs*
*Completed: 2026-06-21*

## Self-Check: PASSED

All created files verified present on disk; all three task commits (`82a9bc9`, `02d2312`, `a735025`) present in git history.
