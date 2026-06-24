---
phase: 09-react-next-js-customer-portal-live-updates
plan: 01
subsystem: device-gateway customer BFF
tags: [bff, tracking, rls, tenant-isolation, chi-routing, sqlc]
requires:
  - read_model.vehicle_latest_location (existing table)
  - WithTenant + FORCE RLS (packages/shared-config/tenant_tx.go)
  - RouteSetCustomer / mountCustomerRoutes (api/routes.go)
provides:
  - "ListVehicleLatestLocations :many query"
  - "VehicleLocations batch handler"
  - "GET /vehicles/locations route (customer-set-only)"
affects:
  - services/device-gateway/api
tech-stack:
  added: []
  patterns:
    - "Batch read-model :many under WithTenant + FORCE RLS, no explicit WHERE tenant_id"
    - "Static route registered before {id} param route for chi static-vs-param precedence"
    - "Customer-only route group inside mountCustomerRoutes (not the shared mountTrackingRoutes)"
key-files:
  created:
    - services/device-gateway/api/vehicle_locations_test.go
  modified:
    - services/device-gateway/queries/tracking.sql
    - services/device-gateway/db/sqlc/tracking.sql.go
    - services/device-gateway/api/tracking_handler.go
    - services/device-gateway/api/routes.go
    - services/device-gateway/api/routes_test.go
decisions:
  - "Batch route mounted in a customer-ONLY RequireRole group inside mountCustomerRoutes, NOT the shared mountTrackingRoutes (which admin+gateway reuse) — prevents over-mounting (T-09-02)"
  - "Customer group registered BEFORE mountTrackingRoutes so chi resolves static /vehicles/locations ahead of /vehicles/{id}/location (T-09-03)"
  - "No explicit WHERE tenant_id on the :many query — FORCE RLS + WithTenant tx-local set_config is the sole tenant gate (T-09-01)"
metrics:
  duration: ~4min
  completed: 2026-06-24
status: complete
---

# Phase 09 Plan 01: Batch Latest-Locations Read (GET /vehicles/locations) Summary

Added the tenant-scoped batch latest-locations read to the customer BFF — a `ListVehicleLatestLocations :many` sqlc query over `read_model.vehicle_latest_location`, a `VehicleLocations` handler cloning the single-vehicle shape, and the `GET /vehicles/locations` route mounted customer-set-only and ahead of the `/vehicles/{id}/...` param routes (PORTAL-02).

## What Was Built

- **Task 1 — `ListVehicleLatestLocations :many` query + sqlc regen** (`14029ea`): New query in `queries/tracking.sql` directly after `GetVehicleLatestLocation :one`. Selects the same nine columns, `ORDER BY vehicle_id`, no params, no `WHERE tenant_id` — FORCE RLS + `WithTenant` scopes it. `sqlc generate` emitted `func (q *Queries) ListVehicleLatestLocations(ctx) ([]ReadModelVehicleLatestLocation, error)` on the concrete `*Queries` type (no `emit_interface`). `go build ./...` clean.
- **Task 2 — `VehicleLocations` batch handler + RLS isolation test** (RED `0690e3d`, GREEN `b6483cc`): Handler mirrors `VehicleLocation` but as a no-path-param batch with no 404 — `TenantFromContext` (forbidden if absent) → `WithTenant(...ListVehicleLatestLocations...)` → nil slice coalesced to `[]` → `writeJSON(200)`. `TestVehicleLocationsIsolation` clones the two-tenant testcontainers scaffold (non-owner `heitsi_app` pool) and proves tenant A's batch contains A's vehicle and never B's (symmetric check for B).
- **Task 3 — Route mount + ordering assertion** (RED `78d6901`, GREEN `c8c30ad`): `r.Get("/vehicles/locations", config.VehicleLocations)` in a new customer-only `RequireRole("tenant-admin","operator")` group inside `mountCustomerRoutes`, registered BEFORE `mountTrackingRoutes(r, config)`. `routes_test.go` asserts the route is PRESENT (403 role-gated, not 404, not a 400 `{id}` collision) on the customer set and ABSENT (404) on admin, gateway, and mobile.

## Verification

- `go build ./...` clean after sqlc regen.
- `go test ./api/ -run TestVehicleLocationsIsolation -count=1` — green (two-tenant no-leak under FORCE RLS).
- `go test ./api/ -run TestRouteSetMounts -count=1` — green (static-vs-param resolution + customer-set-only mount).
- grep guard: `ListVehicleLatestLocations` contains no `WHERE tenant_id`.

## Threat Mitigations Applied

| Threat | Disposition | How |
|--------|-------------|-----|
| T-09-01 Information Disclosure | mitigated | Tenant from `TenantFromContext`; read in `WithTenant`; no explicit tenant filter; `TestVehicleLocationsIsolation` proves no cross-tenant rows |
| T-09-02 Elevation of Privilege | mitigated | Route in customer-only group inside `mountCustomerRoutes` under `RequireRole("tenant-admin","operator")`; `routes_test` asserts ABSENT (404) on admin/gateway/mobile |
| T-09-03 Spoofing (chi resolution) | mitigated | Static `/vehicles/locations` registered before `/vehicles/{id}/location`; `routes_test` asserts no 400 `{id}` param collision |

## Deviations from Plan

None — plan executed exactly as written.

## Known Stubs

None.

## TDD Gate Compliance

Tasks 2 and 3 followed RED → GREEN: failing test committed (`0690e3d`, `78d6901`) before the implementation that turns it green (`b6483cc`, `c8c30ad`). No REFACTOR step needed.

## Self-Check: PASSED

All created/modified files present on disk; all five task commits present in git history.
