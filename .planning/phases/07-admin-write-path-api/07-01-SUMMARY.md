---
phase: 07-admin-write-path-api
plan: 01
subsystem: database
tags: [postgres, rls, pgx, goose, oidc, multi-tenancy, migrations]

# Dependency graph
requires:
  - phase: 06-oidc-idp-auth
    provides: "OIDCAuthenticator + jitProvision upsert on gateway.users; gateway.idp_org_map tenant resolution"
  - phase: 00-foundation
    provides: "read-model FORCE RLS WITH CHECK template (00006); WithTenant tx helper; isolation_test harness"
provides:
  - "Migration 00021: FORCE RLS WITH CHECK + tenant_isolation policy on gateway.fleets/vehicles/devices/users + new gateway.tenant_subscription"
  - "heitsi_app DML grants on all 7 writable management tables (tenants/customers grant-only, no RLS)"
  - "gateway.tenant_subscription source-of-truth table (mirrors read_model layout; CDC projects to read model)"
  - "status column (soft-deactivate) on gateway.customers + gateway.devices"
  - "jitProvision wrapped in WithTenant so gateway.users FORCE RLS does not break Phase-6 OIDC login"
  - "TestAdminWritePathIsolation — DB-level cross-tenant write rejection proof (success criterion #5)"
affects: [07-02, 07-03, 07-04, admin-write-handlers, subscription-outbox]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "Gateway management tables get FORCE RLS WITH CHECK (D-09 now scoped to hot ingest path only)"
    - "Tenancy roots (tenants/customers) are grant-only + operator-app-gated, no self-referential WITH CHECK"
    - "JIT writes to a FORCE-RLS table must run inside WithTenant(resolvedTenant)"

key-files:
  created:
    - services/device-gateway/migrations/00021_admin_writepath_rls.sql
    - services/device-gateway/internal/isolation_test/admin_writepath_isolation_test.go
  modified:
    - services/device-gateway/api/oidc_authenticator.go

key-decisions:
  - "D-09 is now scoped to the hot ingest path only; writable gateway management tables are the documented RLS exception (mirrors 00018/00020 narrated gateway-grant exceptions)"
  - "gateway.tenants/customers receive heitsi_app DML grants but NO RLS — operator-managed tenancy roots avoid the WITH-CHECK paradox on tenant creation"
  - "jitProvision (gateway.users upsert) runs inside WithTenant(tenantID) — prerequisite that makes gateway.users FORCE RLS safe for Phase-6 JIT login"

patterns-established:
  - "Pattern: clone the read-model RLS migration (00006) for gateway write tables — ENABLE+FORCE+tenant_isolation(USING+WITH CHECK) with fail-closed two-arg current_setting + NULLIF"
  - "Pattern: cross-tenant write rejection test connects as non-owner heitsi_app (appDSN), returns the RLS error from the WithTenant fn so the tx rolls back, then asserts on the surfaced error"

requirements-completed: [MGMT-01, MGMT-02, MGMT-03, MGMT-04, MGMT-06, MGMT-07]

# Metrics
duration: ~30min
completed: 2026-06-24
status: complete
---

# Phase 7 Plan 01: Admin Write-Path RLS Foundation Summary

**FORCE RLS WITH CHECK on the writable gateway management tables + a WithTenant-wrapped OIDC JIT upsert, proven by a DB-level cross-tenant write rejection test as the non-owner heitsi_app role**

## Performance

- **Duration:** ~30 min
- **Started:** 2026-06-24T07:46Z
- **Completed:** 2026-06-24
- **Tasks:** 3
- **Files modified:** 3 (1 modified, 2 created)

## Accomplishments
- Migration 00021 puts `gateway.fleets/vehicles/devices/users` + the net-new `gateway.tenant_subscription` under `FORCE ROW LEVEL SECURITY` with a `tenant_isolation` policy (`USING` + `WITH CHECK`), the security spine for the entire admin write-path (MGMT-07, success criterion #5).
- Resolved the highest-risk landmine FIRST: `jitProvision` now runs `UpsertUserBySub` inside `WithTenant(tenantID)`, so the FORCE RLS on `gateway.users` admits the JIT row instead of rejecting every OIDC login (Phase-6 OIDC suite verified green afterward).
- New `gateway.tenant_subscription` source-of-truth table (mirrors the read-model layout; CDC will project source → read model), plus soft-deactivate `status` columns on `gateway.customers` + `gateway.devices`.
- `heitsi_app` DML grants on all 7 writable management tables; tenancy roots (`tenants`/`customers`) granted but deliberately RLS-free.
- `TestAdminWritePathIsolation` proves, as the non-owner `heitsi_app` role, that a cross-tenant INSERT is rejected (SQLSTATE 42501), a cross-tenant UPDATE affects 0 rows, and a context-less write is rejected (fail-closed).

## Task Commits

Each task was committed atomically:

1. **Task 1: Wrap JIT provisioning in WithTenant** - `ac924d2` (fix)
2. **Task 2: Migration 00021 — FORCE RLS WITH CHECK + grants + tenant_subscription source** - `7607d57` (feat)
3. **Task 3: Cross-tenant write rejection isolation test** - `15f739a` (test)

_Note: Task 3 is the TDD task; the implementation (migration 00021) landed in Task 2, so Task 3 is a single `test(...)` commit that proves the already-landed policy. The RED gate was satisfied via a throwaway probe that observed the same SQLSTATE 42501 rejection before the final test was committed._

## Files Created/Modified
- `services/device-gateway/migrations/00021_admin_writepath_rls.sql` - RLS WITH CHECK + FORCE + tenant_isolation on 5 tables; heitsi_app DML grants on 7 tables; status columns; gateway.tenant_subscription source table; fully reversible Down.
- `services/device-gateway/api/oidc_authenticator.go` - `jitProvision` upsert moved inside `sharedconfig.WithTenant(ctx, a.pool, tenantID, ...)`; doc comment updated to narrate the new tenant-tx requirement.
- `services/device-gateway/internal/isolation_test/admin_writepath_isolation_test.go` - `TestAdminWritePathIsolation` (success criterion #5 proof, as non-owner heitsi_app).

## Decisions Made
- **D-09 re-scoped:** RLS-free remains true for the hot ingest path, but writable management tables are now the documented RLS exception (narrated in the 00021 header, mirroring 00018/00020).
- **Tenancy roots stay RLS-free:** `gateway.tenants`/`customers` get DML grants only; a self-referential `WITH CHECK` on tenant creation is a paradox, so they are operator-role + app-layer gated (the FK to `gateway.tenants` is the DB backstop for child writes).
- **TDD ordering:** because the GREEN implementation (migration) was authored in Task 2, the Task-3 test was authored to prove it directly; a throwaway probe confirmed the RLS rejection (RED-equivalent) before the assertion shape was finalized.

## Deviations from Plan

None - plan executed exactly as written. (The plan's Task-2 verify grep counts 10 `FORCE ... ROW LEVEL SECURITY` matches because it also matches the 5 `NO FORCE` lines in the Down section; the Up section contains exactly the 5 intended `FORCE ROW LEVEL SECURITY` statements, confirmed separately.)

## Issues Encountered
- **Aborted-tx commit surfaced an error at the WithTenant boundary, not inside `fn`.** The first version of Task 3 asserted `require.Error` on the inner INSERT and returned `nil` from the `WithTenant` fn; the RLS violation (SQLSTATE 42501) aborts the Postgres transaction, so `WithTenant`'s subsequent `Commit` returned the error and the *outer* `require.NoError` failed. Fixed by returning the INSERT error from `fn` (so `WithTenant` rolls back cleanly) and asserting `require.Error` on the surfaced `WithTenant` return value. This is now captured as an established pattern.

## User Setup Required

None - no external service configuration required. (Migration 00021 applies on boot via the embedded goose FS; the new grants are DDL, not credentials.)

## Next Phase Readiness
- The RLS spine and `heitsi_app` grants are in place, so Plan 07-02+ can add `queries/admin_*.sql` + handlers that write through these policed tables.
- `gateway.tenant_subscription` source table exists for the subscription-assignment outbox path (Plan 07-02).
- Phase-6 OIDC login is verified unbroken under the new `gateway.users` FORCE RLS.
- No blockers.

## Self-Check: PASSED

All created/modified files exist on disk and all task commits (`ac924d2`, `7607d57`, `15f739a`) are present in git history.

---
*Phase: 07-admin-write-path-api*
*Completed: 2026-06-24*
