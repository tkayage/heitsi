---
phase: 00-foundations-tenant-partitioned-schema
plan: 01
subsystem: infra
tags: [go, go-workspace, slog, pgx, testcontainers, pg_partman, postgres, event-envelope, monorepo]

# Dependency graph
requires: []
provides:
  - "go.work multi-module workspace (D-14) over packages/shared-events, packages/shared-logger, services/device-gateway"
  - "events.Envelope — the single 11-field shared event contract (README §5, D-10)"
  - "sharedlogger.New / NewWithWriter / CorrelationID / LoggerFromContext — slog JSON logging + correlation-ID middleware (OBS-02)"
  - "device-gateway module skeleton: caarlos0/env Config + MustLoadConfig + composition-root main.go"
  - "testsupport.StartPostgres(t) — pg16+pg_partman, wal_level=logical testcontainers harness with owner + non-owner DSNs"
  - "infrastructure/postgres image (pg_partman 5.x) + docker-compose + heitsi_app non-owner role + partman schema"
affects:
  - "00-02 (gateway schema/migrations — uses the harness + RunMigrations seam)"
  - "00-03 (TEN-05 tenant-isolation test — connects via the non-owner heitsi_app DSN)"
  - "phase-3 (Debezium CDC — wal_level=logical already enabled)"
  - "phase-4 (consumers — deserialize events.Envelope)"

# Tech tracking
tech-stack:
  added:
    - "github.com/google/uuid v1.6.0"
    - "github.com/caarlos0/env/v11 v11.4.1"
    - "github.com/jackc/pgx/v5 v5.9.2"
    - "github.com/testcontainers/testcontainers-go v0.43.0 (+ modules/postgres)"
    - "log/slog (stdlib)"
    - "Go workspace (go.work), Go 1.26.4 toolchain"
    - "Postgres 16 + pg_partman 5.x (Docker image)"
  patterns:
    - "go.work workspace with per-service/per-package go.mod under github.com/heitsi/heitsi/... prefix"
    - "Shared event envelope defined once in packages/shared-events, JSON-only (no protobuf)"
    - "slog JSON handler + Chi-compatible correlation-ID middleware in packages/shared-logger"
    - "caarlos0/env typed Config struct + MustLoadConfig (replaces viper string-bag)"
    - "testcontainers harness gated behind testing.Short(); owner + non-owner DSNs for RLS testing"

key-files:
  created:
    - "go.work"
    - ".gitignore"
    - "packages/shared-events/{go.mod,envelope.go,envelope_test.go}"
    - "packages/shared-logger/{go.mod,logger.go,middleware.go,correlation_test.go}"
    - "services/device-gateway/{go.mod,go.sum,config.go,main.go}"
    - "services/device-gateway/internal/testsupport/{postgres.go,container_test.go}"
    - "infrastructure/postgres/Dockerfile"
    - "infrastructure/postgres/init/00-extensions.sql"
    - "infrastructure/docker/docker-compose.yml"
  modified: []

key-decisions:
  - "Module prefix github.com/heitsi/heitsi/... used consistently across all three modules"
  - "Verification command is `go build github.com/heitsi/heitsi/...` (not `./...`) because the workspace root is not a module under Go 1.26"
  - "Accepted pgx v5.9.2 (transitively required by testcontainers postgres module) over the RESEARCH-noted v5.7.6"
  - "device-gateway gets a minimal main.go so `go build` has a real entrypoint and the module compiles"

patterns-established:
  - "Pattern: shared cross-service libraries live in top-level packages/* consumed via go.work (D-14)"
  - "Pattern: integration tests build the infrastructure/postgres image via testcontainers and skip under -short"
  - "Pattern: non-owner heitsi_app role is the trust level RLS tests must use (NOSUPERUSER/NOBYPASSRLS)"

requirements-completed: [OBS-02]

# Metrics
duration: 9min
completed: 2026-06-20
status: complete
---

# Phase 0 Plan 01: Foundations Monorepo + Envelope + Logger + PG Harness Summary

**A go.work monorepo with the single 11-field events.Envelope contract, a slog JSON + correlation-ID logging primitive (OBS-02), and a testcontainers pg16+pg_partman (wal_level=logical) harness exposing owner + non-owner RLS-ready DSNs.**

## Performance

- **Duration:** ~9 min
- **Started:** 2026-06-20T07:36:22Z
- **Completed:** 2026-06-20T07:45:00Z
- **Tasks:** 3
- **Files created:** 23

## Accomplishments
- `go.work` workspace (Go 1.26.0 / toolchain go1.26.4) ties `packages/shared-events`, `packages/shared-logger`, and `services/device-gateway` into one buildable monorepo; `go.work.sum` gitignored, `go.work` committed (D-14).
- `events.Envelope` defined exactly once with all 11 README §5 fields; `source_record_id` is a string (holds bigint telemetry or uuid command PKs, D-10); JSON-only, no protobuf.
- `sharedlogger` provides a slog JSON handler plus a Chi-compatible `CorrelationID` middleware that propagates `X-Correlation-ID` (generating one when absent) into every log line (OBS-02).
- `testsupport.StartPostgres(t)` boots pg16 + pg_partman with `wal_level=logical`, returning distinct owner and non-owner (`heitsi_app`, NOSUPERUSER/NOBYPASSRLS) DSNs — the proven foundation every later integration test depends on.

## Task Commits

Each task was committed atomically (TDD: test+impl folded per task):

1. **Task 1: go.work workspace + monorepo skeleton + shared-events envelope** — `30703a9` (feat)
2. **Task 2: shared-logger slog JSON handler + correlation-ID middleware (OBS-02)** — `8d6d2c6` (feat)
3. **Task 3: testcontainers pg16+pg_partman (wal_level=logical) harness** — `05ec0d1` (feat)

**Plan metadata:** see final `docs(00-01)` commit.

## Files Created/Modified
- `go.work` — workspace pinning Go 1.26.0 + toolchain go1.26.4 over the three modules.
- `.gitignore` — ignores `go.work.sum`, build/test artifacts.
- `packages/shared-events/envelope.go` — `events.Envelope` 11-field struct + tests.
- `packages/shared-logger/logger.go` — `New`/`NewWithWriter` slog JSON logger.
- `packages/shared-logger/middleware.go` — `CorrelationID` middleware + `LoggerFromContext`.
- `services/device-gateway/config.go` — caarlos0/env `Config` + `MustLoadConfig`.
- `services/device-gateway/main.go` — minimal composition-root skeleton.
- `services/device-gateway/internal/testsupport/postgres.go` — `StartPostgres`, `Connect`, `RunMigrations` seam.
- `services/device-gateway/internal/testsupport/container_test.go` — boot + non-owner-role integration tests.
- `infrastructure/postgres/Dockerfile` — postgres:16 + pg_partman 5.x.
- `infrastructure/postgres/init/00-extensions.sql` — partman schema + `heitsi_app` non-owner role.
- `infrastructure/docker/docker-compose.yml` — brings the image up with `wal_level=logical`.

## Decisions Made
- **Module prefix `github.com/heitsi/heitsi/...`** chosen and applied uniformly so a single `go build github.com/heitsi/heitsi/...` covers the whole workspace.
- **Accepted pgx v5.9.2** instead of the RESEARCH-listed v5.7.6 because `testcontainers-go/modules/postgres@v0.43.0` transitively requires it; the minimum-version-selection graph forced it and it is the same locked pgx v5 line.
- **Added a minimal `main.go`** to device-gateway so the module has a real entrypoint and `go build` succeeds (config.go alone is `package main` without an entrypoint).

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 3 - Blocking] Workspace build pattern: `go build ./...` → `go build github.com/heitsi/heitsi/...`**
- **Found during:** Task 1 (workspace build verification)
- **Issue:** Under Go 1.26.4, `go build ./...` from the workspace root fails with `directory prefix . does not contain modules listed in go.work` because the repo root is not itself a Go module. The plan's `<verify>` block used `go build ./...`.
- **Fix:** Used the module-prefix pattern `go build github.com/heitsi/heitsi/...` (and the equivalent for `go test`), which covers all three workspace modules because they share one consistent module prefix. No source change required; this is a command-invocation correction.
- **Files modified:** none (verification command only)
- **Verification:** `go build github.com/heitsi/heitsi/...` exits 0; `go test github.com/heitsi/heitsi/... -short` passes.
- **Committed in:** n/a (no code change; documented here)

**2. [Rule 1 - Bug] testcontainers Postgres Cmd: dropped leading `postgres` arg**
- **Found during:** Task 3 (first container boot)
- **Issue:** Passing `Cmd: ["postgres", "-c", "wal_level=logical", ...]` made the container exit with `postgres: invalid argument: "postgres"` — the testcontainers postgres module's entrypoint already invokes `postgres`, so the literal `postgres` was parsed as a bogus positional argument.
- **Fix:** Removed the leading `"postgres"` from the testcontainers `Cmd`, passing only the `-c` flags. (docker-compose.yml keeps the leading `postgres` because there `command:` replaces the full CMD under the `docker-entrypoint.sh` ENTRYPOINT, which is correct.)
- **Files modified:** services/device-gateway/internal/testsupport/postgres.go
- **Verification:** `TestContainerBoots` and `TestNonOwnerAppRole` both PASS — wal_level=logical, pg_partman present, app role non-super/non-BYPASSRLS confirmed.
- **Committed in:** 05ec0d1 (Task 3 commit)

---

**Total deviations:** 2 (1 blocking command-correction, 1 bug fix)
**Impact on plan:** Both necessary for a green build/test; no scope creep. The envelope, logger, and harness shapes match the plan and RESEARCH patterns exactly.

## Issues Encountered
- `go work sync` prunes unused `require` lines from a module's go.mod, so the testcontainers/pgx requires (added speculatively in Task 1's device-gateway go.mod) were dropped until Task 3 actually imported them; resolved by `go get`-ing them in the device-gateway module once the imports existed.

## Threat Surface Notes
- T-00-01 (no secrets logged): the logger only attaches `correlation_id` + `path`; DSNs/passwords are read from env, never logged. ✅
- T-00-03 (RLS-genuine app role): `heitsi_app` created NOSUPERUSER NOBYPASSRLS and asserted as such by `TestNonOwnerAppRole`. ✅
- No new threat surface beyond the plan's `<threat_model>`.

## Known Stubs
- `testsupport.RunMigrations` is an intentional seam (applies a passed migration func; no-op when nil). Plans 00-02/00-03 fill it with the goose migration FS. Documented as intentional in the plan's Task 3 action.

## User Setup Required
**Docker daemon must be running** for the integration tests (`go test github.com/heitsi/heitsi/services/device-gateway/internal/testsupport/...` without `-short`). The quick suite (`-short`) needs no Docker. No env vars or dashboard config required for this plan.

## Next Phase Readiness
- Workspace, envelope contract, logging convention, and container harness are all in place and green — ready for 00-02 (gateway schema/migrations) and 00-03 (TEN-05 isolation test).
- `wal_level=logical` is already enabled for Phase-3 Debezium, avoiding a later restart.
- No blockers.

## Self-Check: PASSED

All 15 created files present on disk; all 3 task commits (`30703a9`, `8d6d2c6`, `05ec0d1`) present in git history.

---
*Phase: 00-foundations-tenant-partitioned-schema*
*Completed: 2026-06-20*
