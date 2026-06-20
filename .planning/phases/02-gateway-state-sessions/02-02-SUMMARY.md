---
phase: 02-gateway-state-sessions
plan: 02
subsystem: gateway-session-state
tags: [postgres, pgx, sqlc, session-state, sweeper, ticker, multi-tenant, idempotent, restart-safety]

# Dependency graph
requires:
  - phase: 02-gateway-state-sessions
    plan: 01
    provides: session package (Repository WithTenant Open/Touch/Close, Service UUIDv7 mint), queries/session.sql, migration 00008 last_seen_at partial index, config SweepInterval/HeartbeatTimeout, main.go shutdownCtx seam
  - phase: 01-device-ingestion
    provides: ResolveTenant (the tenant-unscoped pooled-querier precedent), testcontainers harness (StartPostgres/Migrate)
  - phase: 00-foundation
    provides: sqlc pgx/v5 codegen, WithTenant tenant-context tx helper
provides:
  - "SweepStaleSessions/SweepStaleLatestState :execrows queries (the one sanctioned tenant-UNSCOPED maintenance write) with a Go-computed $1 cutoff"
  - "session.Repository.SweepStale(ctx, cutoff) — unscoped on the pool, returns total rows affected"
  - "session.Sweeper: time.Ticker-driven Run(ctx) that flips stale sessions offline only on ticks (never on boot)"
  - "sweeper goroutine wired into main.go under shutdownCtx; sweepDone gates pool.Close"
  - "GW-07 crit 2 (restart no-false-offline) + crit 1 sweep half proven by testcontainers"
affects: [02-03-registry-rediscovery, 04-command-routing, 05-alerting]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "Idempotent set-UPDATE sweep runnable from every replica with no leader election / advisory lock / SKIP LOCKED"
    - "Restart-safety = do nothing on boot; online/offline derives purely from last_seen_at + timeout (Pattern 3)"
    - "Go-computed cutoff passed as $1 for deterministic sweeps under the test clock (Pitfall 5)"

key-files:
  created:
    - services/device-gateway/session/sweeper.go
    - services/device-gateway/session/sweeper_test.go
    - services/device-gateway/session/restart_test.go
  modified:
    - services/device-gateway/queries/session.sql
    - services/device-gateway/db/sqlc/session.sql.go
    - services/device-gateway/session/repository.go
    - services/device-gateway/main.go

key-decisions:
  - "SweepStale returns the SUM of rows affected across both UPDATEs (sessions + latest_state); a count > 0 means at least one table changed, so the first sweep returns >= 1 and a re-run returns 0 — sufficient for the swept log line and the idempotency assertion"
  - "Repository.SweepStale takes a Go time.Time cutoff and converts to pgtype.Timestamptz internally, so the Sweeper and tests pass a plain time.Time (the clock seam lives at the call site, Pitfall 5)"
  - "pool.Close is gated on a new sweepDone channel (mirroring tcpDone) so an in-flight sweep UPDATE at shutdown is not aborted under the deferred pool.Close"

patterns-established:
  - "Pattern: the one sanctioned tenant-UNSCOPED maintenance write — SweepStale calls r.q.* directly on the pool outside WithTenant, exactly as ResolveTenant is the one unscoped read"
  - "Pattern: ticker + select{ctx.Done | t.C} sweep loop with Warn-and-continue on error, no boot-time action"

requirements-completed: [GW-07]

# Metrics
duration: 5min
completed: 2026-06-20
status: complete
---

# Phase 2 Plan 2: Restart-Safety + Heartbeat-Timeout Sweep Summary

**A connected device whose gateway restarts inside the heartbeat window stays online with its session mapping intact (zero false offline), while a genuinely-silent device past the timeout is flipped offline by an idempotent ticker-driven sweep that does nothing at boot — proving the durable online/offline state is self-healing across restarts and replicas with no coordination (GW-07 crit 2).**

## Performance

- **Duration:** 5 min (execution; excludes container test wall-time)
- **Started:** 2026-06-20T19:28:11Z
- **Completed:** 2026-06-20T19:33:34Z
- **Tasks:** 4
- **Files modified:** 7 (3 created, 4 modified)

## Accomplishments
- Two `:execrows` sweep queries (`SweepStaleSessions`, `SweepStaleLatestState`) added to `queries/session.sql`, each filtering on `last_seen_at < $1` with a caller-supplied Go-computed cutoff — the one sanctioned tenant-UNSCOPED maintenance write, documented inline as such.
- `repo.SweepStale(ctx, cutoff)` runs the two UPDATEs directly on the pooled querier (mirroring `ResolveTenant`), NOT wrapped in `WithTenant`, and returns the total rows affected.
- `session.Sweeper` drives a `time.Ticker` loop that computes `cutoff = now()-timeout` in Go each tick and calls `SweepStale`; it does nothing at construction/boot — offline is produced only by ticks.
- The sweeper is started in `main.go` as `go sweeper.Run(shutdownCtx)` alongside the TCP/HTTP listeners; a new `sweepDone` channel gates the deferred `pool.Close` so an in-flight sweep UPDATE is not aborted at shutdown.
- GW-07 crit 2 + the crit-1 sweep half proven by `TestRestartNoFalseOffline` and `TestSweepIdempotent` (testcontainers, both PASS): a fresh Service/Sweeper on the same pool inside the window preserves online + mapping; past the window flips offline; a second sweep touches zero rows.

## Task Commits

1. **Task 1: Wave-0 failing tests (RED)** - `c956e47` (test)
2. **Task 2: SweepStale* queries + unscoped repo.SweepStale** - `9f2aa1e` (feat)
3. **Task 3: session.Sweeper ticker loop (GREEN)** - `66ff981` (feat)
4. **Task 4: start sweeper in main.go under shutdownCtx** - `b266c3c` (feat)

## Files Created/Modified
- `services/device-gateway/session/sweeper.go` - `Sweeper{repo, log, interval, timeout}`, `NewSweeper`, `Run(ctx)` ticker loop (Go-computed cutoff, swept-count log, Warn-and-continue, no boot-time action).
- `services/device-gateway/session/sweeper_test.go` - `TestSweepIdempotent` (stale flip once, re-run no-op, injectable cutoff) + `latestStatus` helper.
- `services/device-gateway/session/restart_test.go` - `TestRestartNoFalseOffline` (fresh Service/Sweeper on same pool; in-window cutoff preserves online + mapping, past-window cutoff flips offline) + `openSessionCount` helper.
- `services/device-gateway/queries/session.sql` - two `:execrows` sweep queries + an EXCEPTION doc block marking them the one sanctioned tenant-unscoped write.
- `services/device-gateway/db/sqlc/session.sql.go` - regenerated (`SweepStaleSessions`/`SweepStaleLatestState`).
- `services/device-gateway/session/repository.go` - `SweepStale(ctx, cutoff)` unscoped on the pool, total rows affected, full doc-comment on the sanctioned-unscoped rationale.
- `services/device-gateway/main.go` - construct `session.NewSweeper`, `go sweeper.Run(shutdownCtx)`, `sweepDone` channel gating `pool.Close`.

## Decisions Made
- **SweepStale returns the summed rows-affected across both UPDATEs** — a single non-zero count is enough for the swept log line and the idempotency assertion; no need to split session vs latest-state counts.
- **Cutoff seam at the call site (Go `time.Time` → `pgtype.Timestamptz` inside SweepStale)** — the Sweeper computes `now()-timeout` and tests pass an explicit `time.Time`, so the clock is fully controllable without `time.Sleep` (Pitfall 5).
- **`pool.Close` gated on `sweepDone`** — mirrors the existing `tcpDone` drain gate so a sweep UPDATE mid-flight at shutdown completes before the pool closes under it.

## Deviations from Plan

None - plan executed exactly as written.

The plan's Task-3 verify ran the two container tests (both PASS); Task-4's `-short -race` suite is green across the whole `device-gateway` module. The `grep -Eq 'undefined|...'` RED check in Task 1 matched on `undefined` for the not-yet-existing `SweepStale`/`NewSweeper`, exactly as intended.

## Critical Constraints Honored
- **The offline sweep is the ONE intentional tenant-unscoped query** — `repo.SweepStale` calls `r.q.SweepStaleSessions`/`SweepStaleLatestState` directly on the pool, never inside `WithTenant`, documented in both the SQL header and the repo doc-comment (mirrors `ResolveTenant` / `GetDeviceBySerialAny`).
- **No mass-offline on boot/construction** — `NewSweeper` and the `Run` loop do nothing before the first tick; `main.go` has no boot-time offline call. Online status derives purely from `last_seen_at` + timeout (verified by grep + `TestRestartNoFalseOffline`).
- **No SKIP LOCKED / advisory lock / leader election** — the sweep is an idempotent set-UPDATE; grep confirms these appear only in doc-comments stating their absence.
- **Cutoff computed in Go and passed as a query parameter** — `$1` in both queries; the Sweeper and tests supply the cutoff explicitly.

## Issues Encountered
None.

## Threat Surface Scan
No new security-relevant surface beyond the plan's `<threat_model>`. The sweep is the all-tenant maintenance write already registered (T-02-05 mitigate via single bounded UPDATE on the partial index; T-02-07 mitigate via no-boot-time-offline; T-02-08 accept for the deliberate all-tenant span on the no-RLS gateway schema). No network endpoints, auth paths, or schema changes were added.

## User Setup Required
None - no external service configuration. `SweepInterval`/`HeartbeatTimeout` env vars (added in plan 01) keep their safe defaults (30s / 180s).

## Next Phase Readiness
- **Plan 03 (registry/rediscovery):** the durable session substrate is now self-healing across restarts and replicas; the per-pod `Registry` + `GetActiveSession` rediscovery read attach at the seams plan 01 left (the `gateway_instance_id` on every open row is already recorded).
- No blockers.

## Self-Check: PASSED

All 3 created files verified present on disk; all 4 task commits verified in git history.

---
*Phase: 02-gateway-state-sessions*
*Completed: 2026-06-20*
