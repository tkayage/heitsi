---
phase: 07-admin-write-path-api
plan: 03
subsystem: api
tags: [chi, handlers, rls, multi-tenancy, rbac, idempotency, write-path, mvp]

# Dependency graph
requires:
  - phase: 07-admin-write-path-api
    provides: "07-02 — 18 tenant-leading sqlc admin funcs (Insert/Update/Deactivate/Delete/Register/Bind/Unbind per resource) on *Queries; GatewayDevice.Status; status columns"
  - phase: 07-admin-write-path-api
    provides: "07-01 — migration 00021 FORCE RLS WITH CHECK on gateway.fleets/vehicles/devices/users; heitsi_app DML grants; status columns; jitProvision wrapped in WithTenant"
  - phase: 06-oidc-idp-auth
    provides: "OIDCAuthenticator → tenant_id + role context (FROZEN seam); RequireRole / TenantFromContext / writeJSON / forbidden middleware"
provides:
  - "Five admin entity write handlers on *HandlerConfig (customers/fleets/vehicles/devices/users) cloning the CreateCommand template — validate → resolveTargetTenant → UUIDv7 → single WithTenant tx → mapWriteError"
  - "admin_common.go — maxAdminBodyBytes, per-resource request DTOs, resolveTargetTenant (operator override / tenant-admin pinned), mapWriteError (23505→409, 23503→400), parseOptionalTenant, allowedUserRoles"
  - "mountAdminWriteRoutes — operator-only + operator-or-tenant-admin RequireRole groups, mounted on RouteSetAdmin only"
affects: [07-04, admin-portal-phase-8]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "Every admin write clones command_handler.go::CreateCommand: TenantFromContext/resolveTargetTenant → hand-validate (stdlib json.Decoder + MaxBytesReader, no framework) → uuid.NewV7 PK → ONE sharedconfig.WithTenant tx with tenant_id as explicit sqlc param → mapWriteError"
    - "Operator cross-tenant override centralized in resolveTargetTenant: operator may pass target_tenant_id; tenant-admin (and any non-operator) is ALWAYS pinned to TenantFromContext"
    - "pg-error → HTTP mapping via mapWriteError(err) returning a status (0=no error): 23505 unique→409, 23503 FK→400, else→500; RegisterDeviceBySerial's ON CONFLICT 0-rows (pgx.ErrNoRows) → 409; 0-row PATCH/deactivate → 404"
    - "Role-gated route groups (RequireRole) are the coarse boundary; the fine-grained tenant pinning lives in resolveTargetTenant — defense in depth with the 00021 RLS WITH CHECK backstop"

key-files:
  created:
    - services/device-gateway/api/admin_common.go
    - services/device-gateway/api/admin_common_test.go
    - services/device-gateway/api/admin_customer_handler.go
    - services/device-gateway/api/admin_fleet_handler.go
    - services/device-gateway/api/admin_vehicle_handler.go
    - services/device-gateway/api/admin_device_handler.go
    - services/device-gateway/api/admin_user_handler.go
    - services/device-gateway/api/admin_handler_test.go
  modified:
    - services/device-gateway/api/routes.go

key-decisions:
  - "resolveTargetTenant takes a pre-parsed requestedTarget uuid.UUID (uuid.Nil = none) rather than reaching into the body itself — body parsing stays in each handler (per-DTO target_tenant_id field), the helper owns only the role-gating decision; keeps it unit-testable with no DB"
  - "DeleteFleet/DeleteVehicle/DeleteUser handlers were implemented (hard-delete, :execrows→404) but are NOT mounted in Plan 03's route set — they give the 07-02 Delete* sqlc funcs a caller and complete the handler surface for the Phase-8 admin portal; mounting is deferred"
  - "Used errors.Is(werr, pgx.ErrNoRows) (not ==) to match the codebase convention (tracking_handler.go, subscription/service.go) and stay robust if WithTenant ever wraps the error"
  - "Cross-tenant DB-level rejection (success criterion #5 / MGMT-07) is already proven by the 07-01 TestAdminWritePathIsolation; Plan 03's handler test proves the HTTP-level role gating + operator override + 400/409 behaviors instead of duplicating the RLS proof"

requirements-completed: [MGMT-01, MGMT-02, MGMT-03, MGMT-04, MGMT-06, MGMT-07]

# Metrics
duration: ~11min
completed: 2026-06-24
status: complete
---

# Phase 7 Plan 03: Admin Entity Write Handlers + Role-Gated Routes Summary

**Five entity CRUD write handlers (customers/fleets/vehicles/devices/users) cloning the `CreateCommand` template — each a single `WithTenant` tx with `tenant_id` as an explicit sqlc param — plus `admin_common.go` (operator target-tenant resolution + pg-error→HTTP mapping + body cap) and `mountAdminWriteRoutes` wiring them onto the admin BFF behind `RequireRole` gates. Delivers MGMT-01/02/03/04/06 and the handler side of MGMT-07.**

## Performance

- **Duration:** ~11 min
- **Tasks:** 3
- **Files:** 9 (8 created, 1 modified)

## Accomplishments

- **admin_common.go (Task 1):** `maxAdminBodyBytes` (16 KiB DoS cap, T-07-13), per-resource request DTOs matching the 07-02 sqlc params, and the two correctness-spine helpers:
  - `resolveTargetTenant(r, requestedTarget)` — a tenant-admin (or any non-operator) is ALWAYS pinned to `TenantFromContext`; only an operator may override to a foreign tenant (T-07-10). Missing tenant context → not-ok (handler returns `forbidden`).
  - `mapWriteError(err)` — `*pgconn.PgError` 23505→409, 23503→400, nil→0, else→500. An RLS WITH CHECK rejection surfaces as a generic error → 500, never a silent 201.
  Unit-tested with no DB (`admin_common_test.go`, TDD RED→GREEN).
- **Five handlers (Task 2)** as methods on `*HandlerConfig`, each a verbatim clone of `command_handler.go::CreateCommand`: bound body → hand-validate (stdlib, structured 400 `{error, fields}`) → `resolveTargetTenant` → `uuid.NewV7()` PK → one `sharedconfig.WithTenant(ctx, h.Pool, tenantID, ...)` tx calling the 07-02 sqlc func with `tenant_id` explicit → `mapWriteError`. Customers operator-only (tenancy root, RLS-free, FK backstop); fleets/vehicles/devices/users tenant-scoped under FORCE RLS WITH CHECK. `RegisterDevice` idempotent by global serial (ON CONFLICT 0 rows → 409, T-07-14); bind/unbind set/clear vehicle_id (the serial→tenant resolution link); soft-deactivate customers/devices (`status='inactive'`, never DELETE); PATCH-partial updates; 0-row → 404.
- **mountAdminWriteRoutes (Task 3):** an operator-only group (`POST /admin/customers`, `PATCH /admin/customers/{id}`, `POST .../deactivate`, `POST /admin/devices`, `POST /admin/devices/{id}/deactivate`) and an operator-or-tenant-admin group (`POST/PATCH /admin/fleets`, `/admin/vehicles`, `POST /admin/devices/{id}/bind|unbind`, `POST /admin/users`, `PATCH /admin/users/{id}`), wired into `mountAdminRoutes` (RouteSetAdmin only — customer/mobile 404 every write, T-07-15). `POST /admin/subscriptions` reserved for Plan 04.

## Task Commits

1. **Task 1 (TDD): admin_common — DTOs, target-tenant resolution, pg-error mapping, body cap** — `63f717b` (feat)
2. **Task 2: entity write handlers — customers, fleets, vehicles, devices, users** — `b88a486` (feat)
3. **Task 3: mount mountAdminWriteRoutes with RequireRole gating + handler tests** — `a1cd385` (feat)

_Task 1 is the TDD task. RED was a compile failure (`undefined: resolveTargetTenant` / `mapWriteError`) observed before the implementation; GREEN added `admin_common.go` and the unit tests passed. Because the unit tests reference the new symbols, test + implementation landed in one `feat(...)` commit per house convention (mirrors 07-02)._

## Files Created/Modified

- `api/admin_common.go` — body cap, DTOs, `resolveTargetTenant`, `mapWriteError`, `parseOptionalTenant`, `allowedUserRoles`.
- `api/admin_common_test.go` — operator-override / tenant-admin-pinned / no-context cases + the pg-error→status mapping.
- `api/admin_customer_handler.go` — `CreateCustomer`/`UpdateCustomer`/`DeactivateCustomer` (operator-only) + `writeErrorMessage` helper.
- `api/admin_fleet_handler.go` — `CreateFleet`/`UpdateFleet`/`DeleteFleet`.
- `api/admin_vehicle_handler.go` — `CreateVehicle`/`UpdateVehicle`/`DeleteVehicle` + `optionalUUID` helper.
- `api/admin_device_handler.go` — `RegisterDevice` (idempotent)/`BindDevice`/`UnbindDevice`/`DeactivateDevice`.
- `api/admin_user_handler.go` — `CreateUser`/`UpdateUserRole`/`DeleteUser`.
- `api/admin_handler_test.go` — role gating (viewer 403; tenant-admin 403 on customer / 201 own-tenant fleet), operator cross-tenant fleet (201, row lands under tenant B), 400 malformed, 409 duplicate user, register-by-serial 201→409, and admin routes absent on the customer set.
- `api/routes.go` — added `mountAdminWriteRoutes` and wired it into `mountAdminRoutes`.

## Decisions Made

- **resolveTargetTenant signature:** takes a pre-parsed `requestedTarget uuid.UUID` (`uuid.Nil` = none supplied) instead of reaching into the request body, so body decoding stays per-handler (each DTO carries its own optional `target_tenant_id`) and the helper is a pure, DB-free, role-gating decision — unit-testable in isolation.
- **Delete handlers implemented but unmounted:** `DeleteFleet/Vehicle/User` give the 07-02 `Delete*` sqlc funcs a caller and complete the handler surface the Phase-8 portal will need; Plan 03 deliberately mounts only create/update/deactivate/bind per the plan's route list.
- **`errors.Is` for ErrNoRows:** matches the codebase convention and is robust to any future error wrapping by `WithTenant`.
- **No duplicate RLS proof:** the cross-tenant DB-rejection spine (success #5 / MGMT-07 DB side) is already proven by 07-01's `TestAdminWritePathIsolation`; this plan's handler test covers the HTTP role-gating + operator-override + validation/conflict surface instead.

## Deviations from Plan

None — plan executed exactly as written. No bugs, missing functionality, or blocking issues encountered; all threat-model mitigations (T-07-10..15) were already specified in the plan and implemented as planned.

## Issues Encountered

None.

## User Setup Required

None — no external service config. All routes mount on the existing admin BFF; the 00021 schema and 07-02 sqlc funcs already exist.

## Next Phase Readiness

- Plan 07-04 (subscription assignment) can now add `POST /admin/subscriptions` to `mountAdminWriteRoutes`'s operator-only group, cloning these handlers and calling `UpsertGatewayTenantSubscription` + `BuildSubscriptionOutboxParams` inside one `WithTenant` tx.
- The Phase-8 admin portal has the full operator/tenant-admin write surface (incl. the unmounted Delete handlers ready to wire).
- `go build ./...` clean; `go test ./api/ ./internal/isolation_test/` green (container-backed, incl. Phase-6 OIDC regression).
- No blockers.

## Self-Check: PASSED

All eight created files and the modified `routes.go` exist on disk; all three task commits (`63f717b`, `b88a486`, `a1cd385`) are present in git history; `go build ./...`, `go vet ./api/`, and the full `go test ./api/ ./internal/isolation_test/` suite pass.

---
*Phase: 07-admin-write-path-api*
*Completed: 2026-06-24*
