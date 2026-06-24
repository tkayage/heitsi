---
phase: 08-react-next-js-admin-portal
plan: 01
subsystem: device-gateway/api
tags: [admin-read-api, tenant-isolation, sqlc, chi-bff]
requires:
  - "Phase 7 admin write handlers (resolveTargetTenant, targetTenantFromQuery, pgUUID, parseLimit, writeJSON, forbidden)"
  - "gateway.* source tables (customers/fleets/vehicles/devices/users) + migration 00021 status columns"
provides:
  - "GET list+detail admin read endpoints for customers/fleets/vehicles/devices/users on the admin BFF"
  - "mountAdminReadRoutes (admin-set-only route group)"
  - "10 sqlc List/Get query methods over gateway.* with tenant_id-leading predicate"
affects:
  - "Phase 8 portal list/table + detail screens (ADMIN-02/03/05) — now have endpoints to fetch"
tech-stack:
  added: []
  patterns:
    - "Admin READ over gateway.* SOURCE tables: tenant_id-leading SELECT predicate is the SOLE app-layer isolation (tenancy roots have no RLS), passed BOTH via WithTenant and as an explicit sqlc param"
    - "Shared readTenant/readID helpers compose the Phase-7 operator-override / tenant-admin-pin resolution into read handlers"
key-files:
  created:
    - services/device-gateway/api/admin_read_handler.go
    - services/device-gateway/api/admin_read_handler_test.go
  modified:
    - services/device-gateway/queries/admin_customer.sql
    - services/device-gateway/queries/admin_fleet.sql
    - services/device-gateway/queries/admin_vehicle.sql
    - services/device-gateway/queries/admin_device.sql
    - services/device-gateway/queries/admin_user.sql
    - services/device-gateway/db/sqlc/admin_customer.sql.go
    - services/device-gateway/db/sqlc/admin_fleet.sql.go
    - services/device-gateway/db/sqlc/admin_vehicle.sql.go
    - services/device-gateway/db/sqlc/admin_device.sql.go
    - services/device-gateway/db/sqlc/admin_user.sql.go
    - services/device-gateway/api/routes.go
decisions:
  - "List/Get SELECT columns are written in the table's PHYSICAL order (status/idp_sub last, added by later migrations) so the regenerated return type is the full sqlc.Gateway{Entity} model rather than a narrower *Row struct"
  - "A shared readTenant helper centralizes the targetTenantFromQuery + resolveTargetTenant gate so the operator-override / tenant-admin-pin policy lives in exactly one place across all ten handlers"
  - "ListUsers/GetUser select idp_sub too (full physical column set) to return the GatewayUser model; the plan's named column list omitted it but the full-model return is cleaner and matches the 'full model' instruction"
metrics:
  duration: ~25min
  completed: 2026-06-24
status: complete
---

# Phase 8 Plan 01: Admin READ (list + detail) API Summary

Added admin list+detail READ endpoints for customers, fleets, vehicles, devices, and users to the `device-gateway` `api` package, mounted on the admin BFF route set only, with the `tenant_id`-leading SELECT predicate as the sole app-layer isolation over the RLS-free `gateway.*` tenancy-root tables — proven leak-free by a two-tenant container-backed Go test.

## What Was Built

- **Task 1 — sqlc queries (commit 6271e7f):** Appended a `:many` List and a `:one` Get query to each of the five `queries/admin_*.sql` files. Every SELECT leads its WHERE with `tenant_id = @tenant_id`, binds all values as params, and lists columns in physical order so `sqlc generate` emits the full `sqlc.Gateway{Entity}` model as the return type. Regenerated `db/sqlc/*.sql.go` (no hand-edits). List param structs carry `TenantID` + `RowLimit`; Get carry `TenantID` + `ID`.
- **Task 2 — read handlers + routing (commit 714b7a0):** Created `api/admin_read_handler.go` with ten methods on `*HandlerConfig`. Each list handler resolves the tenant via a shared `readTenant` (parses `?target_tenant_id`, runs `resolveTargetTenant` → 400/403), clamps the page with `parseLimit` (`listDefaultLimit`/`listMaxLimit`), runs the sqlc List under `WithTenant` with an explicit `TenantID` param, nil-guards to an empty typed slice, and `writeJSON` 200. Each detail handler parses the id (`readID` → 400), resolves the tenant, runs the sqlc Get under `WithTenant`, maps `pgx.ErrNoRows` → 404, and 200s on success. Added `mountAdminReadRoutes` (a single `RequireRole("operator","tenant-admin")` group) and wired it into `mountAdminRoutes` only.
- **Task 3 — isolation test (commit fa8fe88):** `api/admin_read_handler_test.go`. `TestAdminRead` seeds two tenants (owner pool) and drives `RouteSetAdmin` through the full middleware stack: operator `?target_tenant_id` override sees only the targeted tenant, tenant-admin is pinned to its own, cross-tenant detail GET 404s, empty list returns `[]`. `TestAdminReadRoutesNotOnCustomerSet` proves the read routes 404 on the customer set. Container-backed test guarded by `testing.Short()`.

## Verification Results

- `sqlc generate` reproducible; `go build ./...` and `go vet ./api/` clean.
- `go test ./api/ -run TestAdminRead -count=1` passes against testcontainers Postgres (19.1s) — two-tenant isolation proven.
- `go test ./api/ -short` passes (no regressions).
- Every new SELECT contains `tenant_id = @tenant_id` (List + Get across all five files).
- `mountAdminReadRoutes` referenced only inside `mountAdminRoutes`.

## Threat Mitigations Applied (from plan threat_model)

- **T-08-01 (info disclosure):** Every List/Get leads WHERE with `tenant_id = @tenant_id`, passed both to `WithTenant` and as an explicit sqlc param; the two-tenant test proves no cross-tenant rows.
- **T-08-02 (operator override EoP):** `resolveTargetTenant` pins a tenant-admin to its own tenant; only operator may override; asserted in `TestAdminRead`.
- **T-08-03 (wrong-BFF exposure):** `mountAdminReadRoutes` called from `mountAdminRoutes` only → customer/mobile 404; asserted in `TestAdminReadRoutesNotOnCustomerSet`.
- **T-08-04 (unbounded list DoS):** `parseLimit` clamps every list to `[1, listMaxLimit]`.
- **T-08-05 (SQLi):** All values bound as sqlc params; no string concatenation.

## Deviations from Plan

None functional. One minor enrichment: `ListUsers`/`GetUser` select `idp_sub` as well (the full physical column set) so the return type is the full `sqlc.GatewayUser` model — the plan's named column list omitted `idp_sub`, but returning the full model is consistent with the plan's "full sqlc.Gateway{Entity} model" instruction for the other four entities. Documented as a decision above.

## Known Stubs

None.

## Self-Check: PASSED

- All created/modified files present on disk.
- All three task commits (6271e7f, 714b7a0, fa8fe88) present in git history.
