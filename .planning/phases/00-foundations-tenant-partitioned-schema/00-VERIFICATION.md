---
phase: 00-foundations-tenant-partitioned-schema
verified: 2026-06-20T09:05:00Z
status: passed
score: 5/5 must-haves verified
behavior_unverified: 0
overrides_applied: 0
re_verification: null
---

# Phase 0: Foundations + Tenant/Partitioned Schema Verification Report

**Phase Goal:** The platform has a monorepo skeleton, a reusable Go service template, and a gateway/read-model schema where tenant isolation and time-partitioning are correct from the first migration — so nothing downstream has to be retrofitted.
**Verified:** 2026-06-20T09:05:00Z
**Status:** passed
**Re-verification:** No — initial verification

## Goal Achievement

### Observable Truths (ROADMAP Success Criteria)

| # | Truth (ROADMAP SC) | Status | Evidence |
| --- | --- | --- | --- |
| 1 | Automated isolation test provisions two tenants sharing the same device serial and proves neither can read the other's data (RLS + tenant-leading indexes), exercised as the non-owner role | ✓ VERIFIED | `internal/isolation_test/isolation_test.go` `TestTenantIsolation` PASS (25.92s). Connects as non-owner `heitsi_app` pool (`appDSN`); positive (each tenant sees exactly its own row), negative SELECT-by-id under other tenant → `pgx.ErrNoRows`, negative cross-tenant UPDATE → 0 rows affected, and confirms victim row untouched. |
| 2 | Migrations create reference + all raw/event/command tables with tenant_id leading PK/index and time-partitioning on raw/position; composite PKs, explicit sequences (no IDENTITY), pg_partman | ✓ VERIFIED | `TestSchemaInvariants` PASS (19.38s): PK leads tenant_id on all event tables; partitioned PKs exactly `(tenant_id, received_at, id)`. `TestPartitioning` PASS (20.17s): position insert routes into a real `device_position_event_p*` child partition, parents in `partman.part_config`, id from explicit sequence. Migrations 00003/00004 confirm `PARTITION BY RANGE`, `CREATE SEQUENCE`/`nextval` (no GENERATED IDENTITY), `partman.create_parent`. |
| 3 | device→vehicle→fleet assignment within a tenant; every persisted row carries resolved tenant_id; cross-tenant assignment impossible at DB level | ✓ VERIFIED | `TestReferenceModel` PASS (5.77s). Migration 00002 uses composite FKs `vehicles(fleet_id, tenant_id) → fleets(id, tenant_id)` and `devices(vehicle_id, tenant_id) → vehicles(id, tenant_id)` with `UNIQUE(id, tenant_id)` parents; all reference tables carry NOT NULL tenant_id. |
| 4 | Each service from the template exposes GET /health and GET /ready and emits structured logs with correlation IDs | ✓ VERIFIED | `api/health_handler.go` Health→200 alive, Ready→pings pgxpool (503/200). `TestHealth`, `TestReadyDown` PASS (short); `TestReadyUp` PASS (23.75s, live DB). `shared-logger` slog JSON handler + `CorrelationID` middleware mounted first in `routes.go`; `TestCorrelationHeader`/`TestCorrelationID` PASS. |
| 5 | Shared event envelope with all 11 fields defined once in packages/shared-events | ✓ VERIFIED | `packages/shared-events/envelope.go` defines `Envelope` with exactly the 11 README §5 fields (event_id, event_type, tenant_id, device_id, vehicle_id, source_table, source_record_id, occurred_at, published_at, schema_version, payload). `envelope_test.go` round-trip PASS (short). No `shared-proto`, no protobuf dependency. |

**Score:** 5/5 truths verified (0 present, behavior-unverified)

All four plan-level must-have truths (WithTenant tx-scoping, mandatory tenant params/TEN-01, FORCE RLS read_model, testcontainers harness, RequireRole RBAC) also map to the criteria above and are individually VERIFIED.

### Required Artifacts

| Artifact | Expected | Status | Details |
| --- | --- | --- | --- |
| `go.work` | Workspace listing all 4 modules | ✓ VERIFIED | Lists shared-config/shared-events/shared-logger/device-gateway; `go 1.26.0` directive. |
| `packages/shared-events/envelope.go` | 11-field Envelope | ✓ VERIFIED | All 11 fields, correct snake_case json tags, SourceRecordID is string. |
| `packages/shared-logger/{logger,middleware}.go` | slog JSON + correlation middleware | ✓ VERIFIED | JSON handler, `CorrelationID` reads/echoes X-Correlation-ID, request-scoped logger in ctx. |
| `services/device-gateway/internal/testsupport/postgres.go` | pg16+pg_partman, wal_level=logical, owner+non-owner DSNs | ✓ VERIFIED | `TestContainerBoots` PASS (25.17s); builds infrastructure/postgres image. |
| `infrastructure/postgres/Dockerfile` | pg16 + pg_partman | ✓ VERIFIED | Builds pg_partman; init creates partman schema + NOBYPASSRLS heitsi_app role. |
| migrations 00001–00006 | schemas, reference, partitioned telemetry, events/commands, users/RBAC, read_model RLS | ✓ VERIFIED | All apply (goose migrated to version 6) and roll back; introspection tests green. |
| `services/device-gateway/db/migrate.go` | embedded goose Up runner | ✓ VERIFIED | `Migrate(ctx, *sql.DB)` + `MigrateDown`; `migrations/embed.go` holds `//go:embed *.sql`. |
| `packages/shared-config/tenant_tx.go` | WithTenant tx helper | ✓ VERIFIED | `set_config('app.tenant_id', $1, true)` (tx-local), commit/rollback; `TestWithTenant` PASS. |
| `services/device-gateway/device/repository.go` | tenant-param repository | ✓ VERIFIED | Every method requires `tenantID uuid.UUID`; `TestDeviceRepository` PASS (24.20s). |
| `services/device-gateway/internal/isolation_test/isolation_test.go` | TEN-05 proof | ✓ VERIFIED | `TestTenantIsolation` PASS. |
| `services/device-gateway/api/{routes,middleware,health_handler}.go` | template router | ✓ VERIFIED | Health/Ready + CorrelationID-first + TenantContext + RequireRole wired. |
| `services/device-gateway/main.go` | composition root | ✓ VERIFIED | config→logger→pgxpool→HandlerConfig→server with timeouts + graceful shutdown. |
| `services/device-gateway/Dockerfile` | multi-stage distroless | ✓ VERIFIED | golang:1.26 builder → gcr.io/distroless/static:nonroot. |

### Key Link Verification

| From | To | Via | Status |
| --- | --- | --- | --- |
| isolation_test | tenant_tx.go (WithTenant) | reads read_model under each tenant via set_config | ✓ WIRED |
| tenant_tx.go | read_model RLS policy | set_config('app.tenant_id',…,true) drives tenant_isolation | ✓ WIRED |
| repository.go | db/sqlc | wraps GetDeviceBySerial(ctx, {TenantID, Serial}) | ✓ WIRED |
| routes.go | shared-logger/middleware.go | `r.Use(correlationMiddleware(...))` first → shared `CorrelationID` | ✓ WIRED |
| health_handler.go | db/pool.go | Ready pings `h.Pool.Ping(ctx)` | ✓ WIRED |
| main.go | routes.go | constructs HandlerConfig, serves api.Handler | ✓ WIRED |
| 00003 telemetry | partman.create_parent | both parents registered (verified in part_config) | ✓ WIRED |
| reference_test | 00002 composite FK | cross-tenant assignment rejected | ✓ WIRED |

### Behavioral Spot-Checks / Probe Execution

| Behavior | Command | Result | Status |
| --- | --- | --- | --- |
| Full module build | `go build github.com/heitsi/heitsi/...` | exit 0 | ✓ PASS |
| go vet | `go vet github.com/heitsi/heitsi/...` | exit 0 | ✓ PASS |
| Short suite (no Docker) | `go test -short github.com/heitsi/heitsi/...` | all ok | ✓ PASS |
| Container suite (Docker) | isolation/schema/partition/reference/container/repo/ready-up named tests | all PASS | ✓ PASS |

Migrations applied cleanly through `00006` (goose → version 6) inside the test harness.

### Requirements Coverage

| Requirement | Source Plan | Description | Status | Evidence |
| --- | --- | --- | --- | --- |
| TEN-01 | 00-02, 00-03 | Every record/query scoped by tenant_id | ✓ SATISFIED | sqlc tenant-first params; repository requires tenantID (compile-time). |
| TEN-02 | 00-02 | tenant_id leads PK/first index | ✓ SATISFIED | TestSchemaInvariants. |
| TEN-03 | 00-02, 00-04 | RBAC foundation gates actions by role within tenant | ✓ SATISFIED | users.role column; RequireRole middleware + TestRequireRole. |
| TEN-04 | 00-02, 00-03 | RLS on read-model schemas | ✓ SATISFIED | FORCE RLS + tenant_isolation policy; TestReadModelRLS. |
| TEN-05 | 00-03 | Two-tenant isolation test | ✓ SATISFIED | TestTenantIsolation. |
| REF-01 | 00-02 | tenants/customers/fleets/vehicles/devices reference tables | ✓ SATISFIED | Migration 00002. |
| REF-02 | 00-02 | device→vehicle, vehicle→fleet within a tenant | ✓ SATISFIED | Composite FKs; TestReferenceModel. |
| OBS-01 | 00-04 | GET /health + GET /ready | ✓ SATISFIED | health_handler.go; TestHealth/TestReadyDown/Up. |
| OBS-02 | 00-01, 00-04 | structured logs with correlation IDs | ✓ SATISFIED | shared-logger; CorrelationID mounted first. |

All 9 phase requirement IDs are declared in plan frontmatter and mapped to Phase 0 in REQUIREMENTS.md (status Complete). No orphaned requirements.

### Anti-Patterns Found

None. No TBD/FIXME/XXX/TODO/HACK/PLACEHOLDER markers in source. No empty-return stubs. No prohibited imports (zerolog/GORM/viper/httprouter/protobuf) — only doc-comment references explaining what was replaced. No `shared-proto` directory.

### Code-Review Resolution Confirmation

| Finding | Resolution in code | Status |
| --- | --- | --- |
| CR-01 (RLS not fail-closed) | 00006 policy uses `NULLIF(current_setting('app.tenant_id', true), '')::uuid` | ✓ Confirmed |
| CR-02 (DELETE grant + cross-tenant UPDATE proof) | Full DML grant incl. DELETE; isolation_test asserts cross-tenant UPDATE affects 0 rows | ✓ Confirmed |
| WR-02 (no timeouts/shutdown) | main.go explicit *http.Server with timeouts + signal.NotifyContext graceful Shutdown | ✓ Confirmed |
| WR-03 (pool lifecycle) | db/pool.go ParseConfig + MaxConns/Lifetime/IdleTime/HealthCheckPeriod | ✓ Confirmed |
| WR-06 (`go mod download all || true`) | Dockerfile now `RUN go mod download all` | ✓ Confirmed |
| WR-04 (WithTenant vs repo path) | Accepted in REVIEW — gateway repo uses explicit tenant params (D-09), correct by design | ✓ Accepted |

Note (Info, non-blocking): IN-02 — migration 00001 creates `heitsi_app` with a fixed dev password; documented as dev-only and idempotent. Not a Phase-0 goal blocker; flag for production hardening (carry into Phase 5 auth work).

### Human Verification Required

None.

### Gaps Summary

No gaps. The phase goal is achieved: the monorepo `go.work` skeleton, the reusable device-gateway service template (health/ready, correlation-ID logging, RequireRole RBAC, composition-root wiring), and a gateway/read-model schema with tenant-leading composite PKs, composite cross-tenant FK guards, time-partitioned raw/position tables, and FORCE-RLS read models are all present, substantive, wired, and proven by passing container-backed behavioral tests. Both code-review critical defects (CR-01, CR-02) and the environment-noted hardening fixes are confirmed resolved in the actual code. All 5 ROADMAP success criteria and all 9 requirement IDs are satisfied.

---

_Verified: 2026-06-20T09:05:00Z_
_Verifier: Claude (gsd-verifier)_
