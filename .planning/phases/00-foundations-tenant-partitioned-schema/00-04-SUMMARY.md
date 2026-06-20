---
phase: 00-foundations-tenant-partitioned-schema
plan: 04
subsystem: device-gateway (service template)
tags: [http, chi, health, readiness, observability, middleware, rbac, composition-root]
requires:
  - "00-01: packages/shared-logger (New, CorrelationID, LoggerFromContext); device-gateway config.go (MustLoadConfig)"
  - "00-02: device-gateway migrations + db.Migrate (embedded goose) + pgxpool"
provides:
  - "db.MustPool(ctx, dsn) *pgxpool.Pool — Ping-verified pool factory from a single DATABASE_URL DSN"
  - "api.HandlerConfig{Logger, Pool} — the single wiring seam (D-12) every later service extends"
  - "api.Handler(*HandlerConfig) http.Handler — Chi v5 router with global middleware + health/ready"
  - "(*api.HandlerConfig).Health / .Ready — liveness/readiness probes (OBS-01)"
  - "api.RequireRole(roles ...string) — thin tenant-scoped RBAC gate (TEN-03)"
  - "api.TenantContext middleware + api.TenantFromContext / api.RoleFromContext typed getters"
  - "device-gateway composition-root main.go (config→logger→pgxpool→HandlerConfig→serve) — the canonical service template"
  - "multi-stage distroless/static Dockerfile + service README"
affects:
  - "Phases 1-5: every new service is cloned from this main.go/api/ template shape"
tech-stack:
  added:
    - "github.com/go-chi/chi/v5 v5.3.0 (locked HTTP router)"
  patterns:
    - "composition-root main.go: explicit top-to-bottom wiring, no DI framework, no global config side-effects (D-11/D-12)"
    - "HandlerConfig dependency struct as the one assembly seam"
    - "health (liveness, unconditional 200) vs ready (readiness, pgxpool Ping, 503/200) split (OBS-01)"
    - "correlation-ID middleware mounted FIRST so every log/response carries the trace token (OBS-02)"
    - "unexported context-key struct types + typed getters (TenantFromContext/RoleFromContext)"
    - "thin RBAC: RequireRole(roles...) reading a tenant-scoped role from ctx, 403 on absent/disallowed (TEN-03)"
    - "explicit -migrate flag runs embedded goose via a pgx-stdlib *sql.DB (no silent boot migration)"
key-files:
  created:
    - "services/device-gateway/db/pool.go"
    - "services/device-gateway/api/routes.go"
    - "services/device-gateway/api/health_handler.go"
    - "services/device-gateway/api/middleware.go"
    - "services/device-gateway/api/health_test.go"
    - "services/device-gateway/api/middleware_test.go"
    - "services/device-gateway/Dockerfile"
    - "services/device-gateway/README.md"
  modified:
    - "services/device-gateway/main.go (skeleton → composition root)"
    - "services/device-gateway/go.mod / go.sum (add Chi v5.3.0)"
decisions:
  - "Phase-0 tenant/role context is a header seam (X-Tenant-ID / X-Role), NOT authenticated — real OIDC claim→tenant validation deferred to Phase 5 (threat T-00-09 accepted)"
  - "nil pgxpool is treated as not-ready (503) by /ready rather than panicking, so the probe is safe before the pool is wired"
  - "goose migrations run via a pgx-stdlib *sql.DB opened with sql.Open(\"pgx\", dsn) behind a -migrate flag; pgxpool stays the runtime DB handle"
  - "Docker build context is the repository root because device-gateway depends on local go.work sibling modules (packages/shared-*)"
metrics:
  duration: "~7 min"
  completed: "2026-06-20"
  tasks: 3
  commits: 4
  files_created: 8
  files_modified: 3
status: complete
---

# Phase 0 Plan 04: Service Template (health/ready, correlation-ID, RBAC, composition root) Summary

Completed the reusable Go service template on `device-gateway`: split `/health`
(liveness, unconditional 200) from `/ready` (readiness, pings the pgxpool → 503
`{"db":"down"}` / 200 `{"status":"ready"}`) for OBS-01; wired the shared
correlation-ID middleware first so every request emits an `X-Correlation-ID` and
structured logs carrying `correlation_id` for OBS-02; added a thin tenant-scoped
`RequireRole(roles...)` gate plus a `TenantContext` seam and typed
`TenantFromContext`/`RoleFromContext` getters for TEN-03; and assembled it all in
a composition-root `main.go` using the pakacha `HandlerConfig` wiring (D-11/D-12)
on heitsi's locked slog/pgx/Chi/caarlos0-env stack — shipped with a multi-stage
distroless/static `Dockerfile` and a service README. This is now the canonical
shape every later service is cloned from.

## What Was Built

### Task 1 — pgxpool + health/ready on HandlerConfig (OBS-01) — `3a1dab7`
- `db/pool.go`: `MustPool(ctx, dsn) *pgxpool.Pool` — `pgxpool.New` + `Ping`, panics (and closes) on failure; single `DATABASE_URL` DSN (no `host=...` bag), returns `*pgxpool.Pool` (no GORM).
- `api/routes.go`: `HandlerConfig{Logger *slog.Logger, Pool *pgxpool.Pool}` as the single wiring seam (D-12); `Handler(config)` builds a `chi.NewRouter()`, mounts global middleware + `/health` + `/ready` + the protected route group; local `writeJSON` helper; `healthRouter` helper for isolated probe testing.
- `api/health_handler.go`: `(*HandlerConfig).Health` (200 `alive`, never touches DB, nil-pool-safe) and `.Ready` (2s-timeout `Pool.Ping`, 503 generic `{"db":"down"}` — no DSN leak (T-00-10), nil pool → 503).
- `api/health_test.go`: `TestHealth`, `TestReadyDown` (nil pool → 503, asserts no `dsn` field leaked), `TestReadyUp` (live pool via testcontainers, short-gated).

### Task 2 — correlation-ID + tenant-context + RequireRole middleware (OBS-02, TEN-03) — `b833f65`
- `api/middleware.go`: unexported `tenantKey`/`roleKey` context types + `TenantFromContext`/`RoleFromContext` typed getters; `correlationMiddleware` wrapping `sharedlogger.CorrelationID`; `TenantContext` resolving `X-Tenant-ID`/`X-Role` headers into ctx (Phase-0 seam, no auth); `RequireRole(roles...)` denying 403 on absent/disallowed role.
- `api/middleware_test.go`: `TestRequireRole` (admin 200; viewer + missing 403 — the elevation guard, T-00-08), `TestTenantContext` (header→ctx, absence detectable, role seam), `TestCorrelationHeader` (X-Correlation-ID minted + echoed through the full `Handler`), `TestRequireRoleThroughRouter` (403 without role, 200 with admin via header).

### Task 3 — composition-root main.go + Dockerfile + README — `323d0db`
- `main.go`: explicit composition root — `MustLoadConfig` → `sharedlogger.New` (+ `slog.SetDefault`) → `db.MustPool` (`defer pool.Close()`) → `api.Handler(&api.HandlerConfig{...})` → `http.ListenAndServe`; `-migrate` flag applies embedded goose migrations via a pgx-stdlib `*sql.DB` then exits; no DI framework, no global side-effects.
- `Dockerfile`: multi-stage `golang:1.26` builder → `gcr.io/distroless/static:nonroot`, `CGO_ENABLED=0` static binary, workspace-root build context with cached go.mod layer copies (T-00-SC: minimal base-image surface).
- `README.md`: env vars (`DATABASE_URL`/`PORT`/`LOG_LEVEL`/`NATS_URL`), endpoint table, migration + run + Docker instructions, and an explicit Phase-0 "tenant/role seam is NOT authenticated" security note.

### Follow-up — `af60d9a`
- `style(00-04)`: gofmt import ordering in `middleware.go` + `main.go` (DoD gate).

## Verification

- `go test ./services/device-gateway/api/... -short` → PASS (TestHealth, TestReadyDown, TestRequireRole x3, TestTenantContext x3, TestCorrelationHeader x2, TestRequireRoleThroughRouter x2).
- `go build ./services/device-gateway/...` and `go vet ./services/device-gateway/...` → clean.
- `go build github.com/heitsi/heitsi/...` (whole workspace) → clean; full short suite (api, device, isolation_test, schema_test, testsupport) → PASS.
- `gofmt -l` on all plan files → clean.
- `TestReadyUp` (live pgxpool 200) is implemented and short-gated; it exercises against Docker in the full suite (not run here — `-short`).

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 3 - Blocking] pgx stdlib API for the goose `*sql.DB`**
- **Found during:** Task 3 (build failed: `undefined: stdlib.ParseConfig`).
- **Issue:** The initial `main.go` used a non-existent `stdlib.ParseConfig` to derive a `*sql.DB` for goose.
- **Fix:** Switched to the standard pattern — blank-import `_ "github.com/jackc/pgx/v5/stdlib"` to register the `"pgx"` driver and open via `sql.Open("pgx", dsn)`.
- **Files modified:** `services/device-gateway/main.go`
- **Commit:** `323d0db`

**2. [Rule 1 - Style/DoD] gofmt import ordering**
- **Found during:** Final verification (`gofmt -l` flagged `middleware.go`, `main.go`).
- **Issue:** Import groups not in gofmt canonical order.
- **Fix:** `gofmt -w` (alphabetised the third-party import group).
- **Commit:** `af60d9a`

### Structural note (not a deviation)
`api/middleware.go` was created during Task 1 (it is a hard compile-time dependency
of `routes.go`'s `Handler`, which mounts the middleware), but its dedicated tests
(`middleware_test.go`) landed in Task 2 per the plan's task split. The Task 1
commit therefore includes `middleware.go`; the Task 2 commit adds its tests.

## Notes for Later Phases

- **HandlerConfig is the extension point:** add `DeviceService *device.Service` (etc.) fields and mount real routes in `Handler` / a `mountProtectedRoutes` analog. The wiring shape does not change.
- **Tenant/role auth (Phase 5):** replace the `X-Tenant-ID`/`X-Role` header seam in `TenantContext` with validated OIDC/JWT claim extraction. `RequireRole` and the typed getters stay as-is; only the source of truth changes. Until then these headers are NOT a trust boundary (T-00-09).
- **NATS (Phase 3):** `cfg.NATSURL` is already present as a seam; wire the JetStream client in `main.go` alongside the pool and pass it through `HandlerConfig`.
- **Migrations:** run `device-gateway -migrate` (or the goose CLI) as an explicit deploy step; do not migrate silently at boot in a multi-instance deploy.

## Threat Flags

None — all HTTP surface introduced (`/health`, `/ready`, `/admin/ping`) is covered
by the plan's threat register (T-00-08 RequireRole, T-00-09 tenant seam, T-00-10
no-DSN-leak, T-00-SC distroless). No new trust-boundary surface beyond the plan.

## Self-Check: PASSED

All 9 created/modified source files present on disk; all 4 commits
(`3a1dab7`, `b833f65`, `323d0db`, `af60d9a`) present in git history.
