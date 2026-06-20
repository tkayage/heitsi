---
phase: 00-foundations-tenant-partitioned-schema
plan: 02
subsystem: gateway-schema
tags: [goose, postgres, partitioning, pg_partman, rls, multi-tenant, sqlc, migrations, schema]

# Dependency graph
requires:
  - "00-01: go.work workspace, testsupport.StartPostgres harness (owner + heitsi_app non-owner DSNs), RunMigrations seam"
provides:
  - "Six goose migrations authoring the gateway + read_model schema (reference hierarchy, partitioned telemetry, event/command/session tables, users+role RBAC, read_model FORCE RLS)"
  - "db.Migrate / db.MigrateDown — embedded goose runner over migrations.FS"
  - "migrations.FS — embedded *.sql migration filesystem (package migrations)"
  - "testsupport.Migrate / testsupport.MigrateAndRollback — pgx-stdlib *sql.DB goose helpers reused by every schema/isolation test"
  - "sqlc.yaml (pgx/v5 mode, schema=migrations) for later typed tenant-param query generation"
  - "Schema invariants proven green: tenant-leading PKs/indexes, (tenant_id, received_at, id) partitioned PKs, monthly pg_partman partitions, composite-FK cross-tenant guards, read_model ENABLE+FORCE RLS"
affects:
  - "00-03 (TEN-05 two-tenant isolation test — exercises read_model.vehicle_latest_location RLS via the non-owner DSN + WithTenant SET LOCAL)"
  - "phase-1 (gateway ingest write-path — inserts into device_raw_message/device_position_event, resolves tenant via devices serial lookup)"
  - "phase-3 (Debezium CDC — captures from gateway-schema event tables)"
  - "phase-4 (consumers populate read_model.vehicle_latest_location)"

# Tech tracking
tech-stack:
  added:
    - "github.com/pressly/goose/v3 v3.27.1 (embedded plain-SQL migration runner)"
    - "github.com/google/uuid v1.6.0 (UUIDv7 in tests; promoted from indirect)"
    - "github.com/stretchr/testify v1.11.1 (promoted from indirect)"
    - "pg_partman 5.x create_parent monthly RANGE maintenance (premake 4)"
  patterns:
    - "goose plain-SQL up/down migrations embedded via a sibling `migrations` package (go:embed cannot reach a sibling dir from db/)"
    - "Composite-FK (id, tenant_id) on reference parents → cross-tenant assignment impossible at the DB level (REF-02)"
    - "Explicit CREATE SEQUENCE + nextval() (NOT GENERATED AS IDENTITY) for partitioned-table bigint PKs (PG16-safe)"
    - "Composite PK (tenant_id, received_at, id) puts the partition key in the PK and leads with tenant_id (TEN-02 + Pitfall 2)"
    - "ENABLE + FORCE ROW LEVEL SECURITY + policy on current_setting('app.tenant_id') on read_model; NO RLS on gateway (D-09)"
    - "Schema-introspection tests (pg_index/pg_attribute/pg_class/pg_policy) assert structural invariants rather than behavior"

key-files:
  created:
    - "services/device-gateway/migrations/00001_schemas_and_extensions.sql"
    - "services/device-gateway/migrations/00002_reference_tables.sql"
    - "services/device-gateway/migrations/00003_telemetry_partitioned.sql"
    - "services/device-gateway/migrations/00004_event_command_session_tables.sql"
    - "services/device-gateway/migrations/00005_users_rbac.sql"
    - "services/device-gateway/migrations/00006_read_model_rls.sql"
    - "services/device-gateway/migrations/embed.go"
    - "services/device-gateway/db/migrate.go"
    - "services/device-gateway/sqlc.yaml"
    - "services/device-gateway/internal/testsupport/migrate.go"
    - "services/device-gateway/internal/schema_test/schema_test.go"
    - "services/device-gateway/internal/schema_test/reference_test.go"
    - "services/device-gateway/internal/schema_test/partition_test.go"
  modified:
    - "services/device-gateway/go.mod (added goose, promoted uuid/testify)"
    - "services/device-gateway/go.sum"
    - "services/device-gateway/internal/testsupport/postgres.go (serialize image build — race fix)"

key-decisions:
  - "Embed migrations from a sibling `migrations` package (migrations.FS) because go:embed in db/migrate.go cannot reach ../migrations"
  - "pg_partman create_parent called with p_premake => 4 and p_interval => '1 month' (named args, 5.x signature)"
  - "Migration 00001 is idempotent (IF NOT EXISTS / DO-block role guard) so it applies whether or not the image's first-boot init already created partman + heitsi_app"
  - "goose version table left in public (goose default) so it survives DROP SCHEMA gateway CASCADE on Down"
  - "alarm/status/ai/video left unpartitioned in v1 (OQ#2/A7) but shaped partition-ready: composite PK (tenant_id, received_at, id) + received_at column"
  - "command/command_response/connection_session use UUIDv7 PK (D-04) with separate (tenant_id, ...) leading indexes for TEN-02 at the query layer"

patterns-established:
  - "Pattern: every gateway telemetry/event table — bigint id from an explicit per-table sequence, composite PK leading with tenant_id"
  - "Pattern: cross-tenant reference safety via UNIQUE (id, tenant_id) parent + composite child FK (...,tenant_id) REFERENCES parent(id, tenant_id)"
  - "Pattern: read_model tables get ENABLE+FORCE RLS + tenant_isolation policy; gateway tables never get RLS"
  - "Pattern: goose StatementBegin/End wraps any dollar-quoted PL/pgSQL block (DO $$ ... $$, PERFORM create_parent)"

requirements-completed: [TEN-01, TEN-02, TEN-03, TEN-04, REF-01, REF-02]

# Metrics
duration: 16min
completed: 2026-06-20
status: complete
---

# Phase 0 Plan 02: Gateway + Read-Model Schema (Tenant-Leading, Partitioned, RLS) Summary

**Six reversible goose migrations author the gateway + read_model schema correct from the first migration — tenant-leading composite PKs everywhere, the two hot telemetry tables RANGE-partitioned monthly under pg_partman with PG16-safe explicit-sequence bigint PKs, DB-level composite-FK cross-tenant assignment guards, a thin users+role RBAC table, and a FORCE-RLS read_model table — all proven by five green schema-introspection integration tests.**

## Performance

- **Duration:** ~16 min
- **Started:** 2026-06-20T07:48:52Z
- **Completed:** 2026-06-20
- **Tasks:** 3
- **Files created:** 13 (+3 modified)

## Accomplishments

- **Reference hierarchy (REF-01/02, TEN-02):** `tenants → customers → fleets → vehicles → devices` as UUIDv7-PK tables, every non-root carrying NOT NULL `tenant_id`. Cross-tenant `device→vehicle` / `vehicle→fleet` assignment is impossible at the DB level via `UNIQUE (id, tenant_id)` parents + composite child FKs — `TestReferenceModel` proves a cross-tenant UPDATE is rejected and a same-tenant chain succeeds.
- **Partitioned telemetry (TEN-01/02, D-01/D-02, D-08):** `device_raw_message` + `device_position_event` are monthly `PARTITION BY RANGE (received_at)` parents with composite PK `(tenant_id, received_at, id)`, `id` from an explicit `CREATE SEQUENCE … nextval()` (PG16-safe, no `GENERATED AS IDENTITY`), registered with `partman.create_parent` (premake 4). `TestPartitioning` proves an insert routes into a `device_position_event_p…` child partition and the parent is `partman.part_config`-managed.
- **Event/command/session tables:** alarm/status/ai/video (bigint PK, unpartitioned but partition-ready), command/command_response/connection_session (UUIDv7 PK), and `device_latest_state` keyed `(tenant_id, device_id)` (D-07 upsert snapshot). All tenant-leading; `TestSchemaInvariants` introspects `pg_index`/`pg_attribute` to assert it.
- **Thin RBAC (TEN-03):** `gateway.users` with a tenant-scoped `role` enum-like column (`owner|admin|operator|viewer` CHECK), `UNIQUE (tenant_id, email)` — no permission graph.
- **read_model FORCE RLS (TEN-04):** `read_model.vehicle_latest_location` with `ENABLE`+`FORCE ROW LEVEL SECURITY` and a `tenant_isolation` policy on `current_setting('app.tenant_id')`. `TestReadModelRLS` asserts `relrowsecurity` AND `relforcerowsecurity` are true, the policy keys on `app.tenant_id`, and zero gateway-schema tables have RLS (D-09).
- **Embedded goose runner + sqlc wiring:** `db.Migrate`/`db.MigrateDown` over `migrations.FS`; `testsupport.Migrate`/`MigrateAndRollback` fill the wave-1 `RunMigrations` seam; `sqlc.yaml` in pgx/v5 mode pointing `schema` at the migrations dir. `TestMigrationsReversible` proves Up + full Down leaves no gateway/read_model tables.

## Task Commits

1. **Task 1: reference hierarchy + RBAC + goose runner** — `a52fedf` (feat)
2. **Task 2: partitioned telemetry + event/command/session tables + sqlc** — `64da5ec` (feat)
3. **Task 3: read_model FORCE RLS + tenant_isolation policy + reversibility** — `c39045f` (feat)

## Files Created/Modified

- `migrations/00001_schemas_and_extensions.sql` — gateway/read_model/partman schemas, pg_partman, heitsi_app role+grants (idempotent).
- `migrations/00002_reference_tables.sql` — tenants/customers/fleets/vehicles/devices, composite-FK tenant guards, tenant-leading indexes.
- `migrations/00003_telemetry_partitioned.sql` — RANGE-partitioned raw/position parents, explicit sequences, create_parent.
- `migrations/00004_event_command_session_tables.sql` — alarm/status/ai/video + command/response/session + device_latest_state.
- `migrations/00005_users_rbac.sql` — users + tenant-scoped role enum.
- `migrations/00006_read_model_rls.sql` — read_model.vehicle_latest_location + ENABLE/FORCE RLS + tenant_isolation policy.
- `migrations/embed.go` — `migrations.FS` go:embed of `*.sql`.
- `db/migrate.go` — `Migrate`/`MigrateDown` embedded goose runner.
- `sqlc.yaml` — pgx/v5 mode, schema=migrations, out db/sqlc.
- `internal/testsupport/migrate.go` — `Migrate`/`MigrateAndRollback` (pgx stdlib *sql.DB → goose).
- `internal/schema_test/{schema_test,reference_test,partition_test}.go` — five integration tests.
- `internal/testsupport/postgres.go` — added `buildMu` to serialize the FromDockerfile image build.

## Decisions Made

- **Sibling `migrations` package for go:embed.** RESEARCH showed `//go:embed migrations/*.sql` in `db/migrate.go`, but go:embed cannot reach a sibling directory; the build failed `pattern migrations/*.sql: no matching files found`. Resolved by putting the embed directive in `migrations/embed.go` (package `migrations`, exporting `FS`) and consuming `migrations.FS` from `db/`. This is the idiomatic Go pattern and keeps the .sql files exactly where the plan's `files_modified` list specifies.
- **Idempotent 00001.** The testcontainers image's first-boot init already creates the `partman` schema/extension and the `heitsi_app` role, so 00001 uses `CREATE … IF NOT EXISTS` and a `DO`-block role guard — it applies cleanly both on the image and on a plain postgres database.
- **pg_partman 5.x named-arg `create_parent`.** Called with `p_parent_table/p_control/p_interval => '1 month'/p_premake => 4`; 5.x always builds RANGE partitions (no partition-type arg).

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 3 - Blocking] go:embed cannot reach sibling `migrations/` from `db/migrate.go`**
- **Found during:** Task 1 (first workspace build)
- **Issue:** `//go:embed migrations/*.sql` in `db/migrate.go` failed to build — `pattern migrations/*.sql: no matching files found`, because go:embed only embeds files at or below the embedding source file's own directory and `migrations/` is a sibling of `db/`.
- **Fix:** Added `migrations/embed.go` (package `migrations`) exporting `var FS embed.FS` via `//go:embed *.sql`; `db/migrate.go` now imports the `migrations` package and calls `goose.SetBaseFS(migrations.FS)` with dir `"."`.
- **Files modified:** services/device-gateway/migrations/embed.go (new), services/device-gateway/db/migrate.go
- **Verification:** `go build github.com/heitsi/heitsi/...` exits 0; all migrations apply.
- **Committed in:** a52fedf (Task 1)

**2. [Rule 1 - Bug] goose split the dollar-quoted DO block on inner semicolons**
- **Found during:** Task 1 (first migration apply in container)
- **Issue:** goose Up failed `unterminated dollar-quoted string` on the `DO $$ … $$;` role-guard block in 00001 — goose splits statements on `;` and broke the PL/pgSQL body apart.
- **Fix:** Wrapped the block (and later the `create_parent` `DO` block in 00003) with `-- +goose StatementBegin` / `-- +goose StatementEnd`.
- **Files modified:** services/device-gateway/migrations/00001_schemas_and_extensions.sql (and 00003 authored with the annotation from the start)
- **Verification:** `TestReferenceModel` migrations apply cleanly.
- **Committed in:** a52fedf (Task 1)

**3. [Rule 1 - Bug] testcontainers concurrent image-build cache race**
- **Found during:** Task 3 (full workspace `go test ./...`)
- **Issue:** Running multiple schema tests in parallel, each building the same `FromDockerfile` image, intermittently failed one test with `build image: content digest sha256:… not found` — a Docker build-cache race, not a schema bug (the same tests pass with `-p 1`).
- **Fix:** Added a package-level `sync.Mutex` (`buildMu`) in `testsupport.StartPostgres`, held across build+container-creation, so the first build populates the layer cache before others proceed.
- **Files modified:** services/device-gateway/internal/testsupport/postgres.go
- **Verification:** Full `go test github.com/heitsi/heitsi/...` (default parallelism) green.
- **Committed in:** c39045f (Task 3)

### Added beyond the literal task list

- **`TestMigrationsReversible`** added to `reference_test.go` to satisfy the explicit acceptance criterion "goose Down reverses cleanly" (Up + full Down + assert no gateway/read_model tables remain). Uses the planned `testsupport.MigrateAndRollback` helper. Not scope creep — it covers a stated acceptance criterion.

---

**Total deviations:** 3 auto-fixed (1 blocking build, 2 bugs) + 1 acceptance-criterion test added.
**Impact on plan:** All necessary for a green build/test; schema shapes match the plan, RESEARCH patterns, and locked decisions exactly. No architectural changes.

## Threat Surface Notes

- **T-00-05 (cross-tenant reference assignment):** mitigated by composite FK `(id, tenant_id)` on reference parents; `TestReferenceModel` asserts the cross-tenant UPDATE is rejected. ✅
- **T-00-01 / T-00-04 (read_model cross-tenant read / RLS owner-bypass):** `read_model.vehicle_latest_location` has ENABLE+FORCE RLS + `tenant_isolation` policy; `TestReadModelRLS` asserts `relforcerowsecurity=true`. Behavioral two-tenant proof is plan 03's TEN-05. ✅
- **T-00-06 (pooled-conn tenant leak):** migrations never set a session-scope `app.tenant_id`; the policy reads `current_setting('app.tenant_id')` which plan 03's `WithTenant` sets via `SET LOCAL` only. Documented in 00006 comments. ✅
- **T-00-SC (pg_partman):** installed only via the pinned infrastructure image / migration `CREATE EXTENSION` — no npm/pip/cargo. ✅
- No new threat surface beyond the plan's `<threat_model>`.

## Known Stubs

None. All migrations create real, populated-by-later-phase tables; `read_model.vehicle_latest_location` is intentionally empty in Phase 0 (Phase 4 populates it) but the RLS mechanism is fully exercised. `sqlc.yaml` points at a `queries/` dir that later plans fill — this is the documented sqlc seam, not a stub.

## Issues Encountered

- pg_partman 5.x `create_parent` signature differs from older docs (no partition-type arg; named params); resolved by using the 5.x named-argument form. The image already ships pg_partman 5.x (from plan 01's infrastructure/postgres image), so no install was needed.

## Next Phase Readiness

- Schema, embedded migration runner, and the `testsupport.Migrate` seam are all in place and green — plan 03's TEN-05 two-tenant isolation test can connect as the non-owner `heitsi_app` DSN, apply migrations, and exercise `read_model.vehicle_latest_location` RLS end-to-end.
- `sqlc.yaml` is ready for later plans to add `queries/*.sql` and generate typed tenant-param repositories.
- No blockers.

## Self-Check: PASSED

All 13 created files present on disk; all 3 task commits (`a52fedf`, `64da5ec`, `c39045f`) present in git history; full integration suite green (`go test github.com/heitsi/heitsi/...` → ok).

---
*Phase: 00-foundations-tenant-partitioned-schema*
*Completed: 2026-06-20*
