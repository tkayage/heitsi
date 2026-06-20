---
phase: 00-foundations-tenant-partitioned-schema
plan: 03
subsystem: tenant-isolation
tags: [multi-tenant, rls, set-local, sqlc, pgx, testcontainers, tdd, tenant-isolation, ten-05]

# Dependency graph
requires:
  - "00-01: go.work workspace, testsupport.StartPostgres harness (owner + heitsi_app non-owner DSNs)"
  - "00-02: read_model.vehicle_latest_location FORCE RLS + tenant_isolation policy, gateway.devices/tenants, db.Migrate runner, sqlc.yaml"
provides:
  - "sharedconfig.WithTenant(ctx, pool, tenantID, fn) — the mandatory tenant-context tx helper (set_config app.tenant_id, true == SET LOCAL); reusable platform-wide (TEN-04 mechanism)"
  - "device domain triad: device.Device entity, device.Repository (tenant-param sqlc wrapper: GetBySerial/GetByID/Create), device.Service (sentinel errors, uuid.NewV7 minting) (TEN-01)"
  - "sqlc-generated queriers: GetDeviceBySerial/GetDeviceByID/CreateDevice + ListVehicleLocations/GetVehicleLocationByVehicleID/InsertVehicleLocation"
  - "TestTenantIsolation — the TEN-05 two-tenant cross-isolation proof (ROADMAP Success Criterion 1), green end-to-end against the real FORCE-RLS schema via the non-owner heitsi_app role"
affects:
  - "phase-1 (gateway ingest — resolves tenant via device.Repository.GetBySerial; all writes wrap in WithTenant where RLS applies)"
  - "phase-4 (consumers populate read_model.vehicle_latest_location under WithTenant)"
  - "phase-5 (BFFs read tenant-scoped data exclusively via WithTenant)"
  - "every later phase — WithTenant + tenant-param repository is now the established pattern for tenant-scoped DB access"

# Tech tracking
tech-stack:
  added:
    - "github.com/heitsi/heitsi/packages/shared-config (new workspace module)"
    - "github.com/google/uuid v1.6.0 (promoted to direct dep in device-gateway)"
    - "github.com/stretchr/testify v1.11.1 (promoted to direct dep in device-gateway)"
    - "sqlc v1.31.1 (CLI installed via go install; generated code committed)"
  patterns:
    - "WithTenant(ctx, pool, tenantID, fn): pool.Begin -> set_config('app.tenant_id',$1,true) -> fn(tx) -> Commit; defer Rollback; tx-scoped, no pooled-conn leak"
    - "sqlc-querying repository: every method takes tenantID and threads it to a tenant-parameterized query (a tenant-less query won't compile) (TEN-01)"
    - "Domain triad on sqlc: entity.go plain struct (json tags only, no GORM); repository.go thin sqlc wrapper; service.go owns validation + uuid.NewV7 minting (D-13)"
    - "read_model SELECTs carry no WHERE tenant_id — RLS policy on current_setting('app.tenant_id') does the filtering (defense-in-depth, TEN-04)"
    - "Isolation test connects as the NON-OWNER heitsi_app role so FORCE ROW LEVEL SECURITY is genuinely exercised (Pitfall 4); reference seeding as owner, read_model seeding under WithTenant"

key-files:
  created:
    - "packages/shared-config/go.mod"
    - "packages/shared-config/go.sum"
    - "packages/shared-config/tenant_tx.go"
    - "packages/shared-config/tenant_tx_test.go"
    - "services/device-gateway/queries/device.sql"
    - "services/device-gateway/queries/vehicle_location.sql"
    - "services/device-gateway/db/sqlc/db.go"
    - "services/device-gateway/db/sqlc/models.go"
    - "services/device-gateway/db/sqlc/device.sql.go"
    - "services/device-gateway/db/sqlc/vehicle_location.sql.go"
    - "services/device-gateway/device/entity.go"
    - "services/device-gateway/device/repository.go"
    - "services/device-gateway/device/service.go"
    - "services/device-gateway/device/repository_test.go"
    - "services/device-gateway/internal/isolation_test/isolation_test.go"
  modified:
    - "go.work (added ./packages/shared-config)"
    - "services/device-gateway/go.mod (promoted google/uuid + testify to direct)"
    - "services/device-gateway/go.sum"

key-decisions:
  - "WithTenant lives in the new packages/shared-config module so every service reuses one implementation (D-14 shared-lib boundary)"
  - "Repository.Create takes an explicit id (thin, deterministic sqlc wrapper); the service mints UUIDv7 — keeps ID policy in the service layer (D-06/D-13)"
  - "shared-config consumed purely via go.work (no require directive in device-gateway go.mod): a bare require@v0.0.0 forces a network fetch of the unpublished module and breaks the workspace build; the established verification command is `go build github.com/heitsi/heitsi/...`"
  - "WithTenant unit test (tenant_tx_test.go) is gated on TEST_DATABASE_URL/-short so the shared-config module stays dependency-light; the isolation_test exercises WithTenant end-to-end against the real RLS schema"
  - "read_model seeding in the isolation test goes through WithTenant (so the FORCE-RLS WITH CHECK admits rows); gateway reference seeding uses the owner pool (gateway has no RLS, D-09)"

patterns-established:
  - "Pattern: tenant-scoped DB access = WithTenant(ctx, pool, tenantID, fn) wrapping sqlc queries; never a bare pool query on RLS tables, never a session-level SET"
  - "Pattern: repository method signature = (ctx, tenantID, ...) -> sqlc tenant-param query; omitting tenantID is a compile error"
  - "Pattern: RLS isolation tests connect as the non-owner heitsi_app role and assert both positive (own rows visible) and negative (other tenant invisible)"

requirements-completed: [TEN-05, TEN-01, TEN-04]

# Metrics
duration: 8min
completed: 2026-06-20
status: complete
---

# Phase 0 Plan 03: Tenant Isolation Enforcement Primitive + TEN-05 Proof Summary

**The phase's gating vertical proof: an automated two-tenant test (TestTenantIsolation) provisions tenant A and tenant B sharing the device serial MC105-SHARED-SERIAL, each with a read_model location row, and proves — as the non-owner heitsi_app role so FORCE ROW LEVEL SECURITY genuinely applies — that neither can read the other's rows. It is reached through the two reusable enforcement primitives this plan establishes: the WithTenant transaction helper (set_config('app.tenant_id', $1, true) == SET LOCAL, tx-scoped, no pooled-connection leak) and a sqlc-querier-wrapping device repository whose every method requires tenantID as a compile-time parameter.**

## Performance

- **Duration:** ~8 min
- **Started:** 2026-06-20T08:11:31Z
- **Completed:** 2026-06-20
- **Tasks:** 2 (each RED -> GREEN)
- **Files created:** 15 (+3 modified)

## Accomplishments

- **WithTenant tenant-context helper (TEN-04 mechanism, RESEARCH Pattern 4):** `sharedconfig.WithTenant(ctx, pool, tenantID, fn)` begins a pgx tx, runs `SELECT set_config('app.tenant_id', $1, true)` (the `true` makes it transaction-local — the SET LOCAL equivalent), invokes `fn(tx)`, commits on success / rolls back on error. `TestWithTenant` proves all three load-bearing properties against real Postgres: the setting is visible to `fn`, it is **unset on a fresh pool borrow** (no pooled-connection leak, Pitfall 3), and an `fn` error rolls back and propagates.
- **Tenant-param device repository (TEN-01, RESEARCH Pattern 3):** `queries/device.sql` -> sqlc-generated `GetDeviceBySerial(ctx, {tenantID, serial})` / `GetDeviceByID` / `CreateDevice`, each with `tenant_id` as the mandatory first parameter — a query omitting it cannot compile. The `device` domain triad (`entity.go` plain struct / `repository.go` thin sqlc wrapper / `service.go` sentinel errors + `uuid.NewV7` minting) follows D-13. `TestDeviceRepository` proves `GetBySerial`/`GetByID` return only the requesting tenant's device even when two tenants share a serial.
- **TEN-05 cross-isolation proof (ROADMAP Success Criterion 1):** `TestTenantIsolation` provisions two tenants on the shared serial, each with one `read_model.vehicle_latest_location` row, connects the **non-owner heitsi_app role**, and asserts: each tenant sees exactly its own row (positive), and querying tenant A's vehicle id under tenant B's `WithTenant` context returns `pgx.ErrNoRows` (negative core assertion). Isolation is reached through `WithTenant` (set_config app.tenant_id) + the FORCE-RLS policy, **not** a hand-written `WHERE tenant_id` on the read path.
- **Full suite green, no regressions:** `go test github.com/heitsi/heitsi/...` passes — the new tests plus all pre-existing 00-02 schema/reference/partition/RLS tests.

## Task Commits

Each task was committed RED-then-GREEN (TDD gate):

1. **Task 1 RED: WithTenant failing test** — `14ed792` (test)
2. **Task 1 RED: device repository failing test** — `00fdb5e` (test)
3. **Task 1 GREEN: WithTenant + sqlc device repository** — `0187e22` (feat)
4. **Task 2 GREEN: TEN-05 two-tenant isolation proof** — `5cf5717` (feat)

(Task 2's RED state was the pre-existing absence of `WithTenant` + the read_model queries — the isolation test could not compile or pass until Task 1's helper and Task 2's queries existed; the test was committed together with its query dependencies as the Task 2 GREEN feature, consistent with this plan's folded RED->GREEN task structure and the 00-01/00-02 precedent.)

## TDD Gate Compliance

- **RED gates present:** two `test(00-03)` commits (`14ed792`, `00fdb5e`) precede any implementation.
- **GREEN gates present:** `feat(00-03)` commits (`0187e22`, `5cf5717`) follow the RED commits.
- **No vacuous passes:** RED was verified concretely — `go vet` on `packages/shared-config` reported "no non-test Go files" and on `device` reported "no non-test Go files in .../device" before implementation (the tests referenced symbols that did not yet exist). The isolation test's assertions are non-vacuous: with two rows total (one per tenant), each tenant seeing exactly 1 row and `ErrNoRows` on a cross-tenant by-id read would both fail if RLS were bypassed.

## Files Created/Modified

- `packages/shared-config/tenant_tx.go` — `WithTenant` helper (the platform tenant-context primitive).
- `packages/shared-config/tenant_tx_test.go` — `TestWithTenant` (tx-scope + no-leak + rollback), gated on `TEST_DATABASE_URL`/`-short`.
- `packages/shared-config/{go.mod,go.sum}` — new workspace module.
- `services/device-gateway/queries/device.sql` — tenant-param device queries.
- `services/device-gateway/queries/vehicle_location.sql` — read_model queries (no WHERE tenant_id; RLS filters).
- `services/device-gateway/db/sqlc/*` — generated queriers + models (committed so non-dev builds need no sqlc CLI).
- `services/device-gateway/device/{entity,repository,service}.go` — the device domain triad.
- `services/device-gateway/device/repository_test.go` — `TestDeviceRepository`.
- `services/device-gateway/internal/isolation_test/isolation_test.go` — `TestTenantIsolation` (TEN-05).
- `go.work` — added `./packages/shared-config`.
- `services/device-gateway/{go.mod,go.sum}` — promoted `google/uuid` + `testify` to direct deps.

## Decisions Made

- **WithTenant in `packages/shared-config`** so every tenant-aware service reuses one implementation (D-14). The module is intentionally dependency-light (uuid + pgx + testify only).
- **Repository.Create takes an explicit id; the Service mints UUIDv7.** This keeps the repository a thin, deterministic sqlc wrapper and keeps ID policy in the service layer (D-06/D-13). The repository test mints UUIDv7 ids inline to test the repository in isolation.
- **shared-config consumed purely via go.work, no require directive.** Adding `require .../shared-config v0.0.0` forces Go to fetch that exact version from the (non-existent) remote and breaks the workspace build. The workspace resolves the local module correctly, and the established phase verification command is `go build github.com/heitsi/heitsi/...` (per 00-01). Per-service CI building outside the workspace will need a published version or a replace directive — a phase-wide infra concern tracked below, not this plan's scope.
- **read_model seeding through WithTenant.** The FORCE-RLS policy has a `WITH CHECK` on `app.tenant_id`, so inserts must run under the tenant's context; reference (gateway) seeding uses the owner pool because the gateway schema has no RLS (D-09).

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 3 - Blocking] sqlc CLI not on PATH**
- **Found during:** Task 1 (sqlc generate)
- **Issue:** `sqlc` was not installed on the host, so `sqlc generate` could not produce `db/sqlc/`.
- **Fix:** Installed the locked version via `go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1` (the RESEARCH-approved tool + version) and added `$(go env GOPATH)/bin` to PATH for generation. Generated code is committed so downstream/non-dev builds never need the CLI (RESEARCH Environment Availability fallback).
- **Files modified:** none (tooling only); generated `db/sqlc/*` committed.
- **Verification:** `sqlc version` -> v1.31.1; `sqlc generate` exits 0.
- **Committed in:** generated output in `0187e22` / `5cf5717`.

**2. [Rule 3 - Blocking] cross-module require breaks the workspace build**
- **Found during:** Task 2 (wiring shared-config into device-gateway)
- **Issue:** `go get` / `go mod edit -require .../shared-config@v0.0.0` made Go attempt a network fetch of the unpublished module (`Repository not found`), breaking `go build` for the whole device-gateway module.
- **Fix:** Removed the require directive; rely on go.work to resolve the local module (build/vet/test all green). Documented the per-service-CI implication for a later infra pass.
- **Files modified:** services/device-gateway/go.mod (no shared-config require)
- **Verification:** `go build github.com/heitsi/heitsi/...` exits 0; `go test github.com/heitsi/heitsi/...` green.
- **Committed in:** clean state captured in `5cf5717`.

---

**Total deviations:** 2 auto-fixed (both Rule 3 blocking tooling/build issues). No architectural changes. The helper, repository, and isolation-test shapes match the plan and RESEARCH patterns exactly.

## Threat Surface Notes

- **T-00-01 (cross-tenant read_model read):** mitigated and PROVEN — `TestTenantIsolation` shows two tenants on a shared serial cannot read each other's rows (the phase's gating proof). ✅
- **T-00-06 (tenant context leak across pooled connections):** mitigated — `WithTenant` uses `set_config(...,true)` (tx-scoped) only; `TestWithTenant` asserts `app.tenant_id` is unset on a fresh pool borrow. No session-level SET anywhere. ✅
- **T-00-04 (RLS bypass via owner/superuser):** mitigated — the isolation test connects as the non-owner `heitsi_app` role; FORCE ROW LEVEL SECURITY polices it. ✅
- **T-00-07 (SQL injection of tenant_id):** mitigated — `tenant_id` is bound as a query parameter (sqlc + pgx) and via `set_config`'s `$1` bind; never string-interpolated. ✅
- **T-00-SC (Go module installs):** sqlc v1.31.1 is the CLAUDE.md/RESEARCH-locked, audited tool; no npm/pip/cargo installs. ✅
- No new threat surface beyond the plan's `<threat_model>`.

## Known Stubs

None. `WithTenant`, the device repository, and the TEN-05 proof are fully wired and exercised against the real schema. The `device.Service` exposes `Register`/`GetBySerial` (consumed by Phase 1's ingest path); this is a complete primitive, not a stub.

## Issues Encountered

- `go mod tidy` on `packages/shared-config` pruned `golang.org/x/crypto` from the indirect list (the test path doesn't open a live pool); the non-test `tenant_tx.go` still builds because pgxpool's transitive requirements are satisfied through the module graph. Verified with a clean `go build`.

## Next Phase Readiness

- The two reusable enforcement primitives are in place and proven: `sharedconfig.WithTenant` (tenant-context tx) and the tenant-param `device.Repository`/`device.Service`. Every later phase's tenant-scoped DB access has its mandatory shape.
- ROADMAP Success Criterion 1 / TEN-05 is demonstrably met end-to-end.
- **Infra follow-up (not blocking this plan):** per-service CI builds (outside go.work) will need either published module versions or `replace` directives for the cross-module `shared-config` import. Flagged for a workspace/CI pass.
- No blockers.

## Self-Check: PASSED

All 15 created files present on disk; all 4 task commits (`14ed792`, `00fdb5e`, `0187e22`, `5cf5717`) present in git history; full integration suite green (`go test github.com/heitsi/heitsi/...` -> ok, including TestTenantIsolation, TestDeviceRepository, TestWithTenant, and all pre-existing schema tests).

---
*Phase: 00-foundations-tenant-partitioned-schema*
*Completed: 2026-06-20*
