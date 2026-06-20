---
phase: 02-gateway-state-sessions
plan: 03
subsystem: device-gateway/session
status: complete
tags: [GW-07, multi-replica, rediscovery, registry, tenant-scoped, tdd]
dependency_graph:
  requires:
    - "02-01: session package (Service/Repository), tcp.handleConn session seam, device_latest_state write-path"
    - "02-02: sweeper + restart-safety (offline derived from last_seen_at, no boot-offline)"
  provides:
    - "session.Registry: per-pod ephemeral device_id -> live net.Conn routing cache (Bind/Unbind/Get, RWMutex)"
    - "session.Repository.GetActiveSession: tenant-scoped rediscovery read returning the owning gateway_instance_id"
    - "tcp.ServerConfig.Registry wiring: handleConn binds on first resolvable frame, unbinds on disconnect"
  affects:
    - "Phase 5 dispatcher: rediscovers the owning replica via GetActiveSession, then routes to the per-pod Registry conn"
tech_stack:
  added: []
  patterns:
    - "map+RWMutex routing cache mirroring tcp.Server conns/connMu, keyed by device_id"
    - "tenant-scoped :one read composed inside WithTenant; pgx.ErrNoRows -> found=false (not an error)"
key_files:
  created:
    - services/device-gateway/session/registry.go
    - services/device-gateway/session/registry_test.go
    - services/device-gateway/session/multireplica_test.go
  modified:
    - services/device-gateway/queries/session.sql
    - services/device-gateway/db/sqlc/session.sql.go
    - services/device-gateway/session/repository.go
    - services/device-gateway/tcp/server.go
    - services/device-gateway/main.go
    - services/device-gateway/ingest/ingest_e2e_test.go
    - services/device-gateway/README.md
decisions:
  - "[02-03]: Registry is process-local ephemeral routing cache (RWMutex so concurrent Get does not serialize); net.Conn never persisted — only gateway_instance_id is the durable cross-pod indirection"
  - "[02-03]: GetActiveSession is tenant-scoped via WithTenant (returns a device's private session), distinct from the sanctioned unscoped SweepStale* path; ErrNoRows maps to found=false"
  - "[02-03]: Registry Bind/Unbind keyed off the captured resolved device id, gated on sessionOpen so a never-resolved connection is a no-op"
  - "[02-03]: SIM-02 e2e now wires the full session substrate and asserts a session row stamped with gateway_instance_id + a heartbeat-fresh device_latest_state last_seen_at"
metrics:
  duration_min: 6
  tasks: 4
  files_changed: 10
  completed: 2026-06-20
---

# Phase 2 Plan 3: Multi-Replica Rediscoverable Routing Summary

Per-pod ephemeral `device_id → net.Conn` Registry plus a tenant-scoped
`GetActiveSession` rediscovery read that makes the owning gateway replica
discoverable from Postgres alone (`gateway_instance_id`) — completing GW-07's
third success criterion (multi-replica-ready routing substrate) without ever
persisting the unserializable live socket.

## What was built

- **`session.Registry`** (`registry.go`) — `map[uuid.UUID]net.Conn` guarded by an
  `RWMutex`, with `NewRegistry`/`Bind`/`Unbind`/`Get`. It generalizes the
  `tcp.Server` `conns`/`connMu` idiom (keyed by device_id, RWMutex so the
  read-heavy routing `Get` does not serialize). Documented and used strictly as an
  ephemeral routing cache — **not** the online/offline source of truth, and the
  `net.Conn` is never persisted or shared across pods.

- **`GetActiveSession` rediscovery read** — a `:one` query
  (`queries/session.sql`, regenerated via `sqlc generate`) returning the active
  (`disconnected_at IS NULL`) session's `id` + `gateway_instance_id`, served by
  `device_connection_session_active_idx`. The repo method runs **inside
  `WithTenant`** (tenant-scoped, since it returns a device's private session) and
  maps `pgx.ErrNoRows → (found=false, nil)`. Returns a clean `ActiveSession`
  view ( `ID`, `GatewayInstanceID`, `LastSeenAt`, `Status`).

- **Registry wiring** — `tcp.ServerConfig`/`Server` gain `Registry`; `handleConn`
  `Bind`s the device→conn on the first resolvable frame (alongside the existing
  session open) and `Unbind`s it in the disconnect defer. `main.go` constructs
  `session.NewRegistry()` and wires it in.

- **SIM-02 e2e extension** — `TestIngestSequenceEndToEnd` now wires the session
  substrate (Service + Registry, instance id `sim-instance`) and asserts the full
  register→auth→heartbeat→location→batch→alarm→status sequence leaves exactly one
  `device_connection_session` row stamped with `gateway_instance_id` and a
  `device_latest_state` row whose `last_seen_at` is fresh (≥ sequence start, bumped
  by the heartbeat).

- **README** — new "Device sessions & online state (GW-07)" section documenting the
  derived-online/persisted (crit 1), restart-safe sweep (crit 2), rediscoverable
  owning-instance (crit 3), and the ephemeral per-pod Registry; plus the
  `HEARTBEAT_TIMEOUT` / `SWEEP_INTERVAL` / `GATEWAY_INSTANCE_ID` / `TCP_PORT` env
  vars in the configuration table (DoD: documented in service README).

## TDD flow

| Gate  | Commit  | Detail |
|-------|---------|--------|
| RED   | 9fbd355 | `TestRegistryConcurrent` + `TestTwoInstanceRediscoverable` fail to build (Registry + GetActiveSession undefined) |
| GREEN | 7d6c298 | `registry.go` — race test passes under `-race` once the package compiles |
| GREEN | d01a33c | `GetActiveSession` query + repo method — `TestTwoInstanceRediscoverable` passes (pod-a → pod-b reconnect supersedes, new owner recorded) |
| WIRE  | ab6df19 | Registry wired into handleConn/main; SIM-02 e2e extended; README documented |

## Verification

- `go build github.com/heitsi/heitsi/...` — succeeds.
- `go test -short -race ./services/device-gateway/...` — all green (Registry
  race-clean).
- Full container suite: `go test ./services/device-gateway/session/...` (94s) and
  `TestIngestSequenceEndToEnd` (18s) — `TestRegistryConcurrent`,
  `TestTwoInstanceRediscoverable`, and the extended SIM-02 e2e all pass.
- grep confirms no `net.Conn` is persisted/serialized (the only `net.Conn`
  mentions in queries/generated SQL are doc comments affirming it is never
  persisted) and no command-dispatch path exists in the session package.

## Success criteria

- [x] A device's active session records the owning `gateway_instance_id`; reconnect
  to a different instance rediscovers the new owner from Postgres (crit 3, proven by
  `TestTwoInstanceRediscoverable`).
- [x] The per-pod Registry binds/unbinds the live conn and is race-clean; the socket
  is never persisted.
- [x] The SIM-02 sequence leaves a fresh session + `device_latest_state` row
  (heartbeat bumped `last_seen_at`).
- [x] The README documents the durable-state + rediscoverable-routing model and the
  new env vars.
- [x] GW-07 is fully satisfied across plans 01–03 (crit 1 derived-online, crit 2
  restart-safe sweep, crit 3 rediscoverable routing).

## Threat mitigations applied

- **T-02-09 (cross-tenant read):** `GetActiveSession` runs under `WithTenant` and
  its sqlc `tenant_id` param is compile-time mandatory — no cross-tenant session
  read is expressible.
- **T-02-10 (forged instance id):** `gateway_instance_id` is gateway-controlled
  (config/env), never device-supplied; the rediscovery read only returns the
  recorded owner.
- **T-02-11 (Registry mistaken for truth):** Registry is documented and used as an
  ephemeral routing cache only; online/offline derives from durable Postgres
  `last_seen_at`.
- **T-02-12 (premature dispatch):** accepted — no dispatch path built; substrate
  only (Phase 5 owns dispatch + authorization).
- **T-02-SC (package installs):** no packages installed this phase.

## Deviations from Plan

None — plan executed exactly as written. (sqlc was not on `PATH` but was available
at `$(go env GOPATH)/bin/sqlc`; the plan's verify step anticipated this with a
fallback. `sqlc generate` ran successfully, so the generated code is authoritative
and not hand-edited.)

## Known Stubs

None. The Registry intentionally exposes no dispatch path — that is the documented
Phase 5 boundary, not a stub (the routing substrate is complete and exercised).

## Self-Check: PASSED

- Files created exist: `registry.go`, `registry_test.go`, `multireplica_test.go` — FOUND.
- Commits exist: 9fbd355, 7d6c298, d01a33c, ab6df19 — all present in `git log`.
- `go build github.com/heitsi/heitsi/...` succeeds; `-short -race` suite green;
  container tests (`TestTwoInstanceRediscoverable`, extended SIM-02) pass.
