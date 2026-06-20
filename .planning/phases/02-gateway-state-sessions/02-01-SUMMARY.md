---
phase: 02-gateway-state-sessions
plan: 01
subsystem: database
tags: [postgres, pgx, sqlc, goose, jt808, tcp, multi-tenant, session-state]

# Dependency graph
requires:
  - phase: 01-device-ingestion
    provides: ingest write-path (ResolveTenant, WithTenant tx, rawParams/source_ip), tcp listener + handleConn lifecycle, device_connection_session + device_latest_state tables (migration 00004)
  - phase: 00-foundation
    provides: WithTenant tenant-context tx helper, sqlc pgx/v5 codegen, testcontainers harness (StartPostgres/Migrate)
provides:
  - "session package: Repository (WithTenant Open/Touch/Close) + Service (UUIDv7 mint, gateway_instance_id stamp)"
  - "migration 00008: gateway_instance_id column + active/last_seen partial indexes on device_connection_session"
  - "5 sqlc session queries (OpenSession/SupersedeOpenSessions/CloseSession/TouchLastSeen/UpsertLatestStateSeen)"
  - "durable online_status DERIVED from last_seen_at, persisted in Postgres (GW-07 crit 1) — no in-memory liveness map"
  - "config: HeartbeatTimeout/SweepInterval/GatewayInstanceID"
  - "ingest.Handle returns HandleResult (resolved tenant/device) so the TCP layer can open/close sessions"
affects: [02-02-sweeper, 02-03-registry-rediscovery, 04-command-routing, 05-alerting]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "Best-effort durable session lifecycle wired alongside (not inside) the persist-then-ACK invariant"
    - "Tenant-resolution result returned from ingest.Handle to drive TCP-layer session open/close"
    - "Sanctioned non-tenant-leading partial index (last_seen_at) for an all-tenant sweep, cf. global UNIQUE(serial)"

key-files:
  created:
    - services/device-gateway/session/repository.go
    - services/device-gateway/session/service.go
    - services/device-gateway/session/derive_test.go
    - services/device-gateway/queries/session.sql
    - services/device-gateway/migrations/00008_session_instance_routing.sql
    - services/device-gateway/db/sqlc/session.sql.go
  modified:
    - services/device-gateway/config.go
    - services/device-gateway/ingest/service.go
    - services/device-gateway/tcp/server.go
    - services/device-gateway/main.go
    - services/device-gateway/db/sqlc/models.go

key-decisions:
  - "session id minted as UUIDv7 in the service layer (D-04); OpenSession is :exec, not :one RETURNING"
  - "ingest.Handle signature extended to return HandleResult{Resolved,TenantID,DeviceID,TouchErr}; only tcp/server.go calls Handle, so no test breakage"
  - "session toucher injected into ingest via optional WithSession setter (interface-typed) to avoid an import cycle and keep NewService(repo,codec) call sites unchanged"
  - "session.Close uses context.WithoutCancel so a clean disconnect closes the row even after the conn's ctx is cancelled at shutdown"

patterns-established:
  - "Pattern: WithTenant supersede-then-insert in one tx guarantees at most one open session row per device"
  - "Pattern: per-frame Touch (session bump + latest_state upsert) in one tx; best-effort, never suppresses ACK"

requirements-completed: [GW-07]

# Metrics
duration: 10min
completed: 2026-06-20
status: complete
---

# Phase 2 Plan 1: Durable Tenant-Scoped Sessions + Derived Online State Summary

**A connected device now produces a durable, tenant-scoped gateway.device_connection_session row plus a device_latest_state snapshot whose online_status is DERIVED from last_seen_at and stored in Postgres — proving online/offline is no longer an in-memory concern (GW-07 crit 1).**

## Performance

- **Duration:** 10 min (execution; excludes container test wall-time)
- **Started:** 2026-06-20T19:14:22Z
- **Completed:** 2026-06-20T19:24:39Z
- **Tasks:** 5
- **Files modified:** 11 (6 created, 5 modified)

## Accomplishments
- Migration 00008 adds `gateway_instance_id` + two partial indexes (`active_idx`, `lastseen_idx`) to `device_connection_session`; applies and reverses cleanly.
- New `session` package: `Repository` (WithTenant `Open`/`Touch`/`Close`) and `Service` (mints UUIDv7, stamps `gateway_instance_id`). No in-memory online map — the Postgres row is the source of truth.
- Five sqlc session queries authored and regenerated via the installed `sqlc v1.31.1`.
- Every resolvable inbound frame (incl. 0x0002 heartbeat) bumps `last_seen_at` and upserts `device_latest_state` to `online`; a reconnect supersedes the prior open row (at most one active row per device).
- TCP handleConn opens a session on the first resolvable frame and closes it on disconnect; all session writes are best-effort (log-and-continue) and never alter the persist-then-ACK path.
- GW-07 crit-1 proven by `TestOnlineDerivedFromLastSeen` reading `online_status` back from the DB.

## Task Commits

1. **Task 1: Wave-0 failing test (RED)** - `bdacec9` (test)
2. **Task 2: Migration 00008** - `dab52e6` (feat)
3. **Task 3: queries/session.sql + sqlc regenerate** - `69d5107` (feat)
4. **Task 4: session repository + service (GREEN)** - `fe381b0` (feat)
5. **Task 5: config + wire Open/Touch/Close into tcp/ingest/main** - `308b7c1` (feat)

## Files Created/Modified
- `services/device-gateway/session/repository.go` - WithTenant supersede-then-insert Open, Touch (session bump + latest_state upsert), Close; toPgUUID/toPgText/toPgInet helpers.
- `services/device-gateway/session/service.go` - Service mints UUIDv7, stamps gateway_instance_id; Open/Touch/Close delegate to the repository; no in-memory online map.
- `services/device-gateway/session/derive_test.go` - TestOnlineDerivedFromLastSeen + TestReconnectSupersedes (testcontainers).
- `services/device-gateway/queries/session.sql` - 5 tenant-scoped session/state queries.
- `services/device-gateway/migrations/00008_session_instance_routing.sql` - gateway_instance_id + partial indexes (reversible).
- `services/device-gateway/db/sqlc/session.sql.go`, `models.go` - regenerated sqlc.
- `services/device-gateway/config.go` - HeartbeatTimeout/SweepInterval/GatewayInstanceID with hostname default + heartbeat-vs-read-deadline warning.
- `services/device-gateway/ingest/service.go` - Handle returns HandleResult; best-effort per-frame Touch via optional WithSession.
- `services/device-gateway/tcp/server.go` - ServerConfig/Server gain Session/InstanceID; handleConn Open-on-first-resolve + Close-on-disconnect; hostOnly helper.
- `services/device-gateway/main.go` - constructs sessionRepo/Svc and wires into ingest.WithSession + tcp.ServerConfig.

## Decisions Made
- **OpenSession is `:exec`, id minted in Go (UUIDv7, D-04)** — consistent with the project's service-layer minting convention; no DB RETURNING needed.
- **ingest.Handle return arity changed to `(reply, HandleResult, err)`** — the cleanest seam to hand the resolved (tenant, device) to the TCP layer for session open/close. Only `tcp/server.go` calls `Handle`, so existing tests (which drive over TCP) are unaffected.
- **Session toucher injected via an optional, interface-typed `WithSession` setter** — keeps `ingest.NewService(repo, codec)` call sites (3 tests + main) unchanged and avoids an ingest→session import cycle.
- **`session.Close` uses `context.WithoutCancel(ctx)`** — so a clean disconnect can still write the offline row even when the connection's context was already cancelled by gateway shutdown.

## Deviations from Plan

None - plan executed exactly as written.

The plan suggested `OpenSession` could be `:one ... RETURNING id` OR `:exec` with a Go-minted id; the latter was chosen (explicitly sanctioned by the plan and PATTERNS, matching D-04). The Touch wiring landed inside `ingest.Handle` (the per-frame resolve chokepoint) exactly as the plan's `key_links` specified, with the resolved identity surfaced to `handleConn` for Open/Close.

## Issues Encountered
- The plan's Task-2 verify command (`go run ./services/device-gateway -migrate`) requires a live `DATABASE_URL`, which is not available in this environment. Migration application/reversibility is instead proven by the testcontainers-backed `schema_test` (MigrateAndRollback) and the session integration tests, both of which apply migration 00008 to a real Postgres. No deviation to the migration itself.

## User Setup Required
None - no external service configuration required. Three new optional env vars (`HEARTBEAT_TIMEOUT`, `SWEEP_INTERVAL`, `GATEWAY_INSTANCE_ID`) all have safe defaults (180s / 30s / os.Hostname()).

## Next Phase Readiness
- **Plan 02 (sweeper):** the `last_seen_at` partial index and the `SweepInterval`/`HeartbeatTimeout` config are in place; the sweep queries (`SweepStaleSessions`/`SweepStaleLatestState`) are the next additions to `queries/session.sql`, and `main.go` has the `shutdownCtx` seam for the sweeper goroutine.
- **Plan 03 (registry/rediscovery):** `gateway_instance_id` is now recorded on every open session row, ready for the `GetActiveSession` rediscovery read and the per-pod `Registry`.
- No blockers.

## Self-Check: PASSED

All 6 created files verified present on disk; all 5 task commits verified in git history.

---
*Phase: 02-gateway-state-sessions*
*Completed: 2026-06-20*
