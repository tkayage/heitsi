---
phase: 07-admin-write-path-api
plan: 02
subsystem: data-layer
tags: [sqlc, pgx, postgres, rls, outbox, cdc, multi-tenancy, idempotency]

# Dependency graph
requires:
  - phase: 07-admin-write-path-api
    provides: "Migration 00021 — gateway.tenant_subscription source table + status columns on customers/devices + FORCE RLS WITH CHECK on fleets/vehicles/devices/users/tenant_subscription"
  - phase: 03-cdc-outbox
    provides: "ingest/outbox.go envelope builders + allow-list subject consts; gateway.outbox_event + queries/outbox.sql"
provides:
  - "Six queries/admin_*.sql sets → 18 sqlc-generated tenant-leading funcs on *Queries (Insert/Update/Deactivate/Delete/Register/Bind/Unbind per resource)"
  - "RegisterDeviceBySerial — idempotent ON CONFLICT (serial) DO NOTHING register"
  - "UpsertGatewayTenantSubscription — ON CONFLICT (tenant_id, plan_code) into the gateway source table"
  - "subjectSubscriptionAssigned allow-list const + BuildSubscriptionOutboxParams builder (11-field envelope, server-side subject)"
affects: [07-03, 07-04, admin-write-handlers, subscription-outbox]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "Admin write queries are tenant-leading (tenant_id required in every generated params struct) — a tenant-less call won't compile (TEN-01)"
    - "PATCH-style partial UPDATE via COALESCE(sqlc.narg('field')::type, column) — only provided fields change"
    - "Soft-deactivate = UPDATE status='inactive' (customers/devices); fleets/vehicles/users hard-delete (:execrows → 0=404)"
    - "Outbox subject is a server-side const; the builder takes no subject argument (outbox-injection mitigation)"

key-files:
  created:
    - services/device-gateway/queries/admin_customer.sql
    - services/device-gateway/queries/admin_fleet.sql
    - services/device-gateway/queries/admin_vehicle.sql
    - services/device-gateway/queries/admin_device.sql
    - services/device-gateway/queries/admin_user.sql
    - services/device-gateway/queries/admin_subscription.sql
    - services/device-gateway/db/sqlc/admin_customer.sql.go
    - services/device-gateway/db/sqlc/admin_fleet.sql.go
    - services/device-gateway/db/sqlc/admin_vehicle.sql.go
    - services/device-gateway/db/sqlc/admin_device.sql.go
    - services/device-gateway/db/sqlc/admin_user.sql.go
    - services/device-gateway/db/sqlc/admin_subscription.sql.go
  modified:
    - services/device-gateway/queries/device.sql
    - services/device-gateway/db/sqlc/device.sql.go
    - services/device-gateway/db/sqlc/models.go
    - services/device-gateway/ingest/outbox.go
    - services/device-gateway/ingest/outbox_test.go

key-decisions:
  - "Renamed admin device-by-serial lookup to GetAdminDeviceBySerial and subscription upsert to UpsertGatewayTenantSubscription to avoid sqlc duplicate-query-name collisions with the existing GetDeviceBySerial (device.sql) and UpsertTenantSubscription (read_model, subscription.sql)"
  - "Added the new 00021 status column to the existing device.sql SELECT/RETURNING column lists so the regenerated return type stays the full sqlc.GatewayDevice model (toDomain consumes it) instead of narrowing to a *Row struct"
  - "PATCH updates use named params (@tenant_id/@id + sqlc.narg) rather than positional $N — required to mix mandatory tenant scoping with optional COALESCE fields; tenant_id is still a required field on the generated params struct"

requirements-completed: [MGMT-01, MGMT-02, MGMT-03, MGMT-04, MGMT-05, MGMT-06]

# Metrics
duration: ~20min
completed: 2026-06-24
status: complete
---

# Phase 7 Plan 02: Admin Query Layer + Subscription Outbox Seam Summary

**Six tenant-leading `admin_*.sql` query sets (18 sqlc funcs, ON CONFLICT idempotency, PATCH-style partial updates, soft-deactivate) plus the allow-listed `subjectSubscriptionAssigned` const and `BuildSubscriptionOutboxParams` builder — the compile-checked data layer and outbox seam every Wave-3 admin handler depends on.**

## Performance

- **Duration:** ~20 min
- **Tasks:** 2
- **Files:** 17 (12 created, 5 modified)

## Accomplishments
- Authored the six `queries/admin_*.sql` files; `sqlc generate` emits 18 typed funcs on `*Queries`, every tenant-scoped one carrying `tenant_id` as a mandatory params field so a tenant-less call cannot compile (TEN-01 / threat T-07-08).
- `RegisterDeviceBySerial` is idempotent via `ON CONFLICT (serial) DO NOTHING ... RETURNING` against the globally-unique serial constraint (00007) — a replayed register returns 0 rows for the handler to treat as the conflict case, not a 500.
- `UpdateCustomer/Fleet/Vehicle` are PATCH-style partial updates (`COALESCE(sqlc.narg(...), column)`); `DeactivateCustomer/DeactivateDevice` soft-deactivate (`status='inactive'`, never DELETE); `UpdateUserRole` writes within the 00019 operator/tenant-admin/viewer vocabulary (DB CHECK backstop, threat T-07-09).
- `UpsertGatewayTenantSubscription` targets the net-new `gateway.tenant_subscription` SOURCE table with `ON CONFLICT (tenant_id, plan_code) DO UPDATE` — never the read model (success criterion #3).
- Added `subjectSubscriptionAssigned = "telemetry.subscription.assigned"` to the locked allow-list + `allLockedSubjects()`, and `BuildSubscriptionOutboxParams` that marshals an 11-field `events.Envelope` into the outbox payload with the subject chosen ONLY from the server-side const (no subject argument) — closing outbox-injection threat T-07-06. The subject falls under the broker's `telemetry.>` stream, so no `EnsureStream` change (A2 resolved).

## Task Commits

1. **Task 1: Six admin_*.sql query sets + sqlc regen** — `e33fc93` (feat)
2. **Task 2 (TDD): subscription outbox subject const + BuildSubscriptionOutboxParams** — `718e895` (feat)

_Task 2 is the TDD task. RED was a compile failure (`undefined: BuildSubscriptionOutboxParams`) observed before adding the implementation; GREEN added the const + builder and the test passed. Because the test and the new symbol are interdependent, they landed in a single `feat(...)` commit per house convention rather than separate RED/GREEN commits._

## Files Created/Modified
- `queries/admin_customer.sql` — InsertCustomer, UpdateCustomer (PATCH), DeactivateCustomer (status='inactive'); customers are operator-managed/RLS-free (FK backstop).
- `queries/admin_fleet.sql` — InsertFleet, UpdateFleet (PATCH), DeleteFleet (:execrows).
- `queries/admin_vehicle.sql` — InsertVehicle, UpdateVehicle (PATCH, plate+fleet_id optional), DeleteVehicle.
- `queries/admin_device.sql` — RegisterDeviceBySerial (ON CONFLICT idempotent), GetAdminDeviceBySerial (tenant-scoped), BindDeviceToVehicle, UnbindDevice, DeactivateDevice.
- `queries/admin_user.sql` — InsertUser, UpdateUserRole (role allow-list), DeleteUser.
- `queries/admin_subscription.sql` — UpsertGatewayTenantSubscription (ON CONFLICT (tenant_id, plan_code) into gateway.tenant_subscription).
- `queries/device.sql` — added `status` to GetDeviceBySerial/GetDeviceByID/CreateDevice column lists (keeps full GatewayDevice return type).
- `db/sqlc/*.sql.go` + `models.go` — regenerated (house convention; GatewayDevice gained Status, new GatewayTenantSubscription model + 18 admin funcs).
- `ingest/outbox.go` — subjectSubscriptionAssigned const + allLockedSubjects() entry + BuildSubscriptionOutboxParams.
- `ingest/outbox_test.go` — TestSubscriptionSubjectAllowListed + TestBuildSubscriptionOutboxParams.

## Decisions Made
- **Query-name collisions resolved by distinct admin names:** `GetAdminDeviceBySerial` and `UpsertGatewayTenantSubscription` avoid sqlc `duplicate query name` errors against the pre-existing `GetDeviceBySerial` (device.sql) and `UpsertTenantSubscription` (read_model, subscription.sql). The two `tenant_subscription` queries are intentionally distinct: one writes the read-model seed path, the new one writes the gateway source-of-truth.
- **Existing device queries select the new status column:** migration 00021 (Wave 1) added `status` to `gateway.devices`, which made sqlc narrow `GetDeviceBySerial`/`GetDeviceByID`/`CreateDevice` to bespoke `*Row` structs (breaking `toDomain(sqlc.GatewayDevice)`). Adding `status` to those queries' column lists restores the full-model return type. (See Deviations — Rule 3.)
- **Named params for PATCH updates:** partial-update queries use `@tenant_id`/`@id` + `sqlc.narg('field')` rather than positional `$N`, the established `alert.sql` nullable-filter pattern, so optional COALESCE fields coexist with mandatory tenant scoping.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 3 - Blocking] Existing device.sql queries broke the build after the 00021 status column**
- **Found during:** Task 1 (`go build ./...` after the first `sqlc generate`).
- **Issue:** Wave-1 migration 00021 added `status` to `gateway.devices`. On regen, sqlc emitted narrower `GetDeviceBySerialRow`/`GetDeviceByIDRow`/`CreateDeviceRow` types (their SELECT/RETURNING lists no longer matched the now-wider `GatewayDevice` model), so `device/repository.go`'s `toDomain(sqlc.GatewayDevice)` calls no longer compiled.
- **Fix:** added `status` to the three existing device.sql column lists so they re-emit the full `sqlc.GatewayDevice` model. `toDomain` is unchanged (it ignores `status`).
- **Files modified:** `queries/device.sql`, `db/sqlc/device.sql.go`, `db/sqlc/models.go`.
- **Commit:** `e33fc93`.
- **Scope note:** directly caused by this plan's `sqlc generate` step interacting with the Wave-1 schema change — in scope.

**2. [Rule 1 - Naming] Duplicate sqlc query names**
- **Found during:** Task 1 (`sqlc generate` error: duplicate query name GetDeviceBySerial / UpsertTenantSubscription).
- **Issue:** the plan's named queries collided with pre-existing queries of the same name.
- **Fix:** renamed to `GetAdminDeviceBySerial` and `UpsertGatewayTenantSubscription` (semantically clearer — the admin/source variants). The plan's `GetDeviceBySerial` (tenant-resolution check) intent is preserved by the renamed admin query.
- **Commit:** `e33fc93`.

## Issues Encountered
None beyond the two auto-fixed deviations above.

## User Setup Required
None — no external service config. `gateway.tenant_subscription` and the status columns already exist (00021, applied on boot via embedded goose).

## Next Phase Readiness
- The compile-checked query funcs (18) and the subscription outbox builder are in place, so Plan 07-03 (handlers) and 07-04 (routes/tests) can call `sqlc.New(tx).Insert*/Update*/Register*` and `ingest.BuildSubscriptionOutboxParams` inside `WithTenant`.
- No broker/stream change needed for the subscription subject (under `telemetry.>`).
- `go build ./...` clean; `go test ./ingest/` (full, container-backed) green.
- No blockers.

## Self-Check: PASSED

All six query files, six generated `db/sqlc/admin_*.sql.go` files, and the modified `ingest/outbox.go` exist on disk; both task commits (`e33fc93`, `718e895`) are present in git history; `go build ./...` and `go test ./ingest/` pass.

---
*Phase: 07-admin-write-path-api*
*Completed: 2026-06-24*
