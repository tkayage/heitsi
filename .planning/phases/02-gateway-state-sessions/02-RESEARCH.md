# Phase 2: Gateway State + Sessions - Research

**Researched:** 2026-06-20
**Domain:** Durable device connection-session + online/offline state in Postgres; restart-safe gateway; multi-replica-ready ephemeral socket routing (Go, pgx/sqlc, JT/T 808 TCP)
**Confidence:** HIGH

## Summary

Phase 2 turns the two empty Phase-0 tables (`gateway.device_connection_session`, `gateway.device_latest_state`) into the gateway's durable source of truth for "is this device online and who holds its socket?", replacing any reliance on a volatile in-memory map. The hard work is **not** new technology — every dependency is already vendored (pgx v5.9.2, google/uuid, caarlos0/env, testcontainers, stdlib `net`/`time`/`log/slog`) and there is **nothing new to install** [VERIFIED: services/device-gateway/go.mod]. The hard work is three *design* decisions, all of which the CONTEXT.md has already locked: (1) derive `online_status` from `last_seen_at` + a heartbeat-timeout sweep rather than storing ground-truth liveness; (2) never mass-offline on boot — let the sweep's timeout window carry surviving devices across a restart so no false offline alerts fire; (3) record `gateway_instance_id` on the session row so the owning replica is rediscoverable, while the live `net.Conn` lives in a per-pod in-memory registry that is rebuilt naturally on reconnect.

The implementation is a contained vertical addition to the **existing** Phase-1 ingest path. `tcp/server.go` already owns the connect/disconnect lifecycle and a tracked-conns map (`s.conns` + WaitGroup) that is the natural home for the device→`net.Conn` registry. `ingest.Service.Handle` already runs once per inbound frame and is the single chokepoint for the `last_seen_at` bump. The `WithTenant` tx helper + sqlc `pgx/v5` codegen + goose migration 00008 are the only persistence mechanics, all already established. The sweep is a single `time.Ticker` goroutine started in `main.go`'s composition root running one idempotent `UPDATE`.

**Primary recommendation:** Add migration 00008 (`gateway_instance_id` + helper indexes on `device_connection_session`), four sqlc queries (open-session, close-session, touch-last-seen, sweep-stale), a small `session` package that wires session open/close into the TCP conn lifecycle and the `last_seen_at` bump into `ingest.Service.Handle`, a per-pod in-memory `Registry` (device_id → `net.Conn`) co-located with the TCP server, and a ticker-driven sweeper in `main.go`. Prove criterion 2 and criterion 3 with two testcontainers tests that simulate a restart and a two-instance reconnect. Run the sweep concurrently from every replica with no leader election — the `UPDATE` is idempotent and the CONTEXT explicitly favors this.

<user_constraints>
## User Constraints (from CONTEXT.md)

### Locked Decisions

**Session Lifecycle & State Derivation**
- **One `device_connection_session` row per TCP connection** — inserted on connect, `disconnected_at` + `status` set on close. The device→active-session is the latest open (non-disconnected) row.
- **Every inbound frame** (any message type, incl. 0x0002 heartbeat) bumps `last_seen_at` on the session and on `device_latest_state` — wired into the existing ingest path from Phase 1.
- **`online_status` is DERIVED**, not stored as ground truth: a device is online iff `last_seen_at` is within the heartbeat timeout, else offline. Written on each frame and by the sweep. Never a volatile in-memory map (criterion 1).
- **Offline-alert emission is OUT OF SCOPE** — Phase 2 maintains the durable online/offline STATE only; the device-offline *alert* is Phase 4.

**Heartbeat Sweep & Restart Safety**
- **In-gateway periodic sweeper** (ticker, ~30s) runs an idempotent DB `UPDATE … WHERE last_seen_at < now() - timeout` marking stale sessions/devices offline. DB-driven so the derived state is correct across restarts and across replicas.
- **Heartbeat timeout is configurable, default ~180s** (≈3× heartbeat interval, matches the Phase-1 TCP read deadline) via caarlos0/env config.
- **No mass-offline on boot (criterion 2):** on restart the gateway does NOT mark devices offline; it relies on `last_seen_at` + the sweep timeout, so a device still within its window stays online → no false offline alerts, and the device→session mapping persists for command routing.
- **New session row per reconnect**; the prior still-open session is closed (by clean disconnect or a stale-session sweep that sets `disconnected_at`/status when its last_seen ages out).

**Multi-Replica / Per-Pod Routing (criterion 3)**
- **Ephemeral per-pod in-memory registry** (device→live `net.Conn`) for routing a command to the socket; the **durable** device→session→owning-pod mapping lives in Postgres.
- **Migration 00008 adds `gateway_instance_id` to `device_connection_session`** (and any missing routing columns) so the owning replica is recorded and **rediscoverable on reconnect**.
- **Build the rediscoverable routing SUBSTRATE only** — session→instance mapping + the per-pod registry — proven by a restart→reconnect test. Actual command DISPATCH is Phase 5.
- **`gateway_instance_id` comes from config/env** (pod name / hostname / UUID), set on session insert.

### Claude's Discretion
- Exact sweeper concurrency model (single goroutine ticker vs leader-elected) — favor a simple per-pod idempotent ticker; the UPDATE is safe to run from every replica concurrently.
- Whether to expose a minimal read endpoint for session/online state now or defer to the Phase-5 BFF.
- Stale-open-session cleanup detail (how a session left open by a crashed pod is closed).

### Deferred Ideas (OUT OF SCOPE)
- Device-offline ALERT generation (Phase 4, device-offline sweep / ALR-*).
- Command write-path + live dispatch over the routed socket (Phase 5, CMD-*).
- AI/ADAS event emission remains parked (see heitsi-ai-events-deferred — unrelated to this phase).
</user_constraints>

<phase_requirements>
## Phase Requirements

| ID | Description | Research Support |
|----|-------------|------------------|
| GW-07 | Gateway tracks device connection sessions and online/offline state durably (restart-safe, not in-memory only) | Durable session model (this doc's Standard Stack + Architecture Patterns); `last_seen_at`-derived online status; ticker sweep; restart-safety pattern (criterion 2); `gateway_instance_id` rediscoverable routing substrate (criterion 3). All proven by two testcontainers tests in Validation Architecture. |
</phase_requirements>

## Architectural Responsibility Map

| Capability | Primary Tier | Secondary Tier | Rationale |
|------------|-------------|----------------|-----------|
| Durable session lifecycle (open/close, last_seen) | Database / Storage (Postgres `gateway.device_connection_session`) | API/Backend (gateway write-path) | Source of truth must survive a process restart; an in-memory map cannot (criterion 1, criterion 2) |
| Online/offline derivation | Database / Storage (derived from `last_seen_at` + timeout) | API/Backend (sweep + per-frame write) | Derived, not stored ground truth — consistent across restarts and replicas without coordination |
| Heartbeat-timeout sweep | API/Backend (gateway goroutine running one idempotent `UPDATE`) | Database / Storage | Stateless, idempotent, safe to run from every replica; no broker/scheduler dependency |
| Live socket → command routing (the SOCKET handle) | API/Backend (per-pod in-memory `Registry` of device_id→`net.Conn`) | — | A `net.Conn` is inherently process-local and ephemeral; cannot and must not be persisted |
| Owning-replica discovery (which pod holds the socket) | Database / Storage (`gateway_instance_id` on the active session row) | API/Backend | Durable + rediscoverable on reconnect so Phase-5 dispatch can find the owning pod across replicas (criterion 3) |
| Per-frame ingest (decode/persist/ACK) | API/Backend (`ingest.Service.Handle`, already built) | — | Unchanged — Phase 2 only adds a `last_seen_at` bump alongside the existing write-path |

## Standard Stack

### Core
| Library | Version | Purpose | Why Standard |
|---------|---------|---------|--------------|
| Go stdlib `time` (`Ticker`) | go1.26 | Periodic sweep loop | The sweep is one goroutine: `time.NewTicker(interval)` + `select { case <-ticker.C: ...; case <-ctx.Done(): return }`. No scheduler dependency [VERIFIED: services/device-gateway/go.mod go 1.26.0] |
| Go stdlib `net` (`net.Conn`) | go1.26 | The live socket the per-pod registry holds | The registry is `map[uuid.UUID]net.Conn` guarded by a mutex — the same shape Phase-1 already uses for `s.conns` [VERIFIED: services/device-gateway/tcp/server.go] |
| `github.com/jackc/pgx/v5` | v5.9.2 | Pool + tx for session/state writes via `WithTenant` | Already the gateway driver; sqlc emits pgx code directly [VERIFIED: services/device-gateway/go.mod] |
| sqlc (`pgx/v5` mode) | repo-pinned | Typed queries for open/close/touch/sweep | Established: `sqlc.yaml` schema=migrations, queries=queries/, `sql_package: pgx/v5` [VERIFIED: services/device-gateway/sqlc.yaml] |
| `github.com/pressly/goose/v3` (embedded) | repo-pinned | Migration 00008 (`gateway_instance_id` + indexes) | Established: embedded FS + `-migrate` flag in main.go [VERIFIED: services/device-gateway/main.go, migrations/embed.go] |
| `github.com/google/uuid` | v1.6.0 | Session-row PK (UUIDv7) | D-04 across command/session tables; mint `uuid.NewV7()` in the service layer (STATE.md decision) [VERIFIED: services/device-gateway/go.mod] |
| `github.com/caarlos0/env/v11` | v11.4.1 | `HEARTBEAT_TIMEOUT`, `SWEEP_INTERVAL`, `GATEWAY_INSTANCE_ID` config | Established config mechanism; add three fields to the existing `Config` struct [VERIFIED: services/device-gateway/config.go] |
| `log/slog` | stdlib | Structured logs for session open/close + sweep results | Established base logger threaded through context [VERIFIED: services/device-gateway/main.go] |
| `testcontainers-go` + `modules/postgres` | v0.43.0 | Restart + two-instance integration tests | Established harness `internal/testsupport.StartPostgres` [VERIFIED: services/device-gateway/internal/testsupport/postgres.go] |

### Supporting
| Library | Version | Purpose | When to Use |
|---------|---------|---------|-------------|
| `github.com/jackc/pgx/v5/pgtype` | (part of pgx) | `pgtype.UUID`/`pgtype.Timestamptz`/`pgtype.Text` for nullable session columns | Every uuid/nullable param crossing into sqlc (existing `toPgUUID` helper pattern) [VERIFIED: services/device-gateway/ingest/repository.go] |
| `os.Hostname()` (stdlib) | go1.26 | Fallback `gateway_instance_id` when env unset | Default the instance id to hostname/pod name if `GATEWAY_INSTANCE_ID` is empty (K8s sets `HOSTNAME` to the pod name) [ASSUMED] |

### Alternatives Considered
| Instead of | Could Use | Tradeoff |
|------------|-----------|----------|
| In-gateway `time.Ticker` sweep | `pg_cron` extension | Adds a Postgres extension + couples the sweep cadence to DB ops; the CONTEXT explicitly wants an in-gateway sweeper. Avoid. |
| Idempotent `UPDATE` from every replica (no coordination) | `SELECT … FOR UPDATE SKIP LOCKED` claim, or `pg_advisory_lock` leader election | SKIP LOCKED is for *work-claiming queues* where each row must be processed once by one worker. The offline sweep is a **set-update with no per-row side effect** — running it twice produces the identical end state, so coordination is pure overhead. Use SKIP LOCKED/advisory-lock ONLY if a future sweep emits a side effect (e.g. the Phase-4 offline *alert*, which it doesn't here) [CITED: cybertec-postgresql.com SKIP LOCKED]. |
| Per-pod in-memory `net.Conn` registry | A shared/distributed socket registry (Redis, NATS KV) | A `net.Conn` cannot be serialized or shared across processes; only the *owning pod* can write to it. The durable `gateway_instance_id` is the cross-pod indirection. Distributed registry is wrong for this object. |
| Store `online_status` as ground truth | Derive from `last_seen_at` + timeout | A stored boolean drifts on crash/restart (criterion 1 forbids it). Derivation is self-healing: a missed sweep just delays the flip by one interval; a restart loses nothing. |

**Installation:**
```bash
# NONE. Phase 2 introduces no new external dependency — stdlib + already-vendored
# pgx v5.9.2 / google/uuid v1.6.0 / caarlos0/env v11.4.1 / testcontainers v0.43.0.
# Work is: 1 goose migration, ~4 sqlc queries (run `sqlc generate`), Go wiring.
```

**Version verification:** `go 1.26.0`, `pgx v5.9.2`, `caarlos0/env/v11 v11.4.1`, `testcontainers-go v0.43.0`, `google/uuid v1.6.0` all confirmed present in `services/device-gateway/go.mod` [VERIFIED: services/device-gateway/go.mod]. No registry lookup needed because no package is added.

## Package Legitimacy Audit

> No external packages are installed in this phase. The phase uses only the Go standard library and dependencies already vendored and verified in Phase 0/1.

| Package | Registry | Age | Downloads | Source Repo | Verdict | Disposition |
|---------|----------|-----|-----------|-------------|---------|-------------|
| (none added) | — | — | — | — | OK | No new packages — audit trivially clean |

**Packages removed due to [SLOP] verdict:** none
**Packages flagged as suspicious [SUS]:** none

## Architecture Patterns

### System Architecture Diagram

```
                          ┌──────────────── gateway pod (replica N, instance_id = $GATEWAY_INSTANCE_ID) ────────────────┐
  device TCP conn ──────▶ │  tcp/server.go: Accept() → handleConn(conn)                                                 │
  (JT/T 808 frames)       │     │                                                                                       │
                          │     ├─(on connect, after first resolvable frame)─▶ session.Open(tenant,device,ip,instance) │
                          │     │        │                                              │                               │
                          │     │        │   register device_id→conn in Registry        ▼                               │
                          │     │        ▼                                   ┌───────────────────────────┐              │
                          │     │   Registry (per-pod, in-memory)            │  WithTenant tx:           │              │
                          │     │   map[device_id]net.Conn ── ephemeral ──▶  │  INSERT device_connection_│              │
                          │     │                                            │   session (instance_id)   │              │
                          │     │                                            │  UPSERT device_latest_    │              │
                          │     ▼                                            │   state(last_seen, online)│              │
                          │   per inbound frame:                             └───────────┬───────────────┘              │
                          │   ingest.Service.Handle(...)  ──(also)──▶ session.Touch ──────┤   (Postgres = source of     │
                          │     (decode/persist/ACK, Phase 1)         (bump last_seen on  │    truth, durable)          │
                          │     │                                      session + state)   │                             │
                          │     ▼ (on disconnect/EOF/deadline)                            │                             │
                          │   session.Close(session_id) ─────────────────────────────────┤                             │
                          │                                                               │                             │
                          │   sweeper goroutine (time.Ticker ~30s):                       │                             │
                          │     UPDATE … SET status/online='offline'  ────────────────────┘                             │
                          │       WHERE last_seen_at < now() - $timeout  (idempotent; safe from every replica)          │
                          └────────────────────────────────────────────────────────────────────────────────────────────┘
                                                            │
                                       ┌────────────────────┴─────────────────────┐
                                       ▼                                           ▼
                          gateway.device_connection_session            gateway.device_latest_state
                          (1 row/conn; instance_id, last_seen,          (1 row/device; online_status,
                           disconnected_at, status)                      last_seen_at) — Phase-5/4 read here
```
Data flow to trace: a frame enters `handleConn`, the first resolvable frame opens a durable session row tagged with this pod's `instance_id` and registers the live conn in the per-pod registry; every subsequent frame bumps `last_seen_at`; on disconnect the session is closed; independently the sweeper flips any session whose `last_seen_at` has aged past the timeout to offline. On a restart the in-memory registry is empty but the durable session rows remain, so devices inside their timeout window stay online (no false offline) and re-register their conn on the next frame.

### Recommended Project Structure
```
services/device-gateway/
├── session/                 # NEW — durable session lifecycle + per-pod registry
│   ├── service.go           #   Open / Touch / Close (WithTenant tx) — mints UUIDv7, sets instance_id
│   ├── repository.go        #   sqlc-backed: open/close/touch/sweep (mirrors ingest/repository.go)
│   ├── registry.go          #   per-pod map[uuid.UUID]net.Conn + mutex (device_id → live conn)
│   ├── sweeper.go           #   time.Ticker loop calling repo.SweepStale(timeout)
│   └── *_test.go            #   restart (crit 2) + two-instance reconnect (crit 3) testcontainers tests
├── queries/
│   └── session.sql          # NEW — OpenSession / CloseSession / TouchLastSeen / SweepStaleSessions / UpsertLatestStateSeen
├── migrations/
│   └── 00008_session_instance_routing.sql   # NEW — adds gateway_instance_id + indexes
├── config.go                # +HeartbeatTimeout, +SweepInterval, +GatewayInstanceID
├── tcp/server.go            # MODIFY — call session.Open on connect, register conn, session.Close on exit
├── ingest/service.go        # MODIFY (or wrap) — Touch last_seen on every Handle
└── main.go                  # MODIFY — construct session.Service + Registry + start sweeper goroutine
```

### Pattern 1: Derived online status (never a stored boolean as ground truth)
**What:** `online_status` is computed as `last_seen_at >= now() - heartbeat_timeout`. Two writers keep the stored copy fresh: (a) every inbound frame writes `online_status='online'` + `last_seen_at=now()`; (b) the sweep writes `online_status='offline'` where `last_seen_at < now() - timeout`. A reader (Phase 4/5) may also re-derive on read for absolute correctness.
**When to use:** Always for this phase — criterion 1.
**Example:**
```sql
-- queries/session.sql  (sqlc pgx/v5)

-- name: TouchLastSeen :exec
-- Bump the active session's last_seen_at on every inbound frame. The active
-- session is the latest open row for the device under this tenant.
UPDATE gateway.device_connection_session
SET last_seen_at = $3, status = 'online'
WHERE tenant_id = $1 AND device_id = $2 AND disconnected_at IS NULL;

-- name: UpsertLatestStateSeen :exec
-- Keep the per-device snapshot fresh; online_status derived = online on a frame.
INSERT INTO gateway.device_latest_state (tenant_id, device_id, online_status, last_seen_at, updated_at)
VALUES ($1, $2, 'online', $3, now())
ON CONFLICT (tenant_id, device_id)
DO UPDATE SET online_status = 'online', last_seen_at = EXCLUDED.last_seen_at, updated_at = now();
```

### Pattern 2: One idempotent sweep `UPDATE`, runnable from every replica
**What:** A single `UPDATE` with no per-row side effect. Running it from N replicas every ~30s produces the same end state; the second run simply touches zero additional rows. No leader election, no advisory lock, no SKIP LOCKED.
**When to use:** Now — and only until a sweep gains a side effect (the Phase-4 offline *alert*; out of scope here).
**Example:**
```sql
-- name: SweepStaleSessions :execrows
-- Flip sessions stale beyond the timeout to offline + stamp disconnected_at.
-- received-time threshold is computed by the caller (now() - timeout) and passed
-- so the same SQL is deterministic under the test clock.
UPDATE gateway.device_connection_session
SET status = 'offline', disconnected_at = COALESCE(disconnected_at, now())
WHERE disconnected_at IS NULL AND last_seen_at < $1;

-- name: SweepStaleLatestState :execrows
UPDATE gateway.device_latest_state
SET online_status = 'offline', updated_at = now()
WHERE online_status = 'online' AND last_seen_at < $1;
```
```go
// session/sweeper.go
func (s *Sweeper) Run(ctx context.Context) {
    t := time.NewTicker(s.interval) // ~30s
    defer t.Stop()
    for {
        select {
        case <-ctx.Done():
            return
        case <-t.C:
            n, err := s.repo.SweepStale(ctx, time.Now().UTC().Add(-s.timeout))
            if err != nil { s.log.Warn("sweep failed", "error", err); continue }
            if n > 0 { s.log.Info("swept stale sessions offline", "count", n) }
        }
    }
}
```
**Note:** The sweep `UPDATE` spans all tenants, so it runs OUTSIDE `WithTenant` on a plain pooled connection — it is a system-internal maintenance write on the gateway schema (which is `tenant_id`-scoping only, no RLS). Add it as a non-tenant-scoped sqlc method on the pool, mirroring how `ResolveTenant` is the one tenant-unscoped read [VERIFIED: services/device-gateway/ingest/repository.go].

### Pattern 3: Restart-safety = do nothing on boot + trust the timeout window (criterion 2)
**What:** On startup the gateway does NOT scan-and-offline existing sessions. The in-memory registry starts empty; durable session rows persist untouched. A device still within `heartbeat_timeout` of its last frame stays `online` (its row is unchanged and the next frame re-touches it); a device that was genuinely gone gets flipped offline by the first sweep tick the same way it always would. The result: a fast restart inside the window produces zero state change and zero false offline.
**When to use:** Always — this is the whole point of GW-07 being "restart-safe."
**Reconnect reconciliation:** on reconnect the device opens a NEW session row (CONTEXT decision). The prior still-open row for that device is closed in the same `Open` tx (`UPDATE … SET disconnected_at=now(), status='superseded' WHERE device_id=$ AND disconnected_at IS NULL`) so there is at most one active session per device. This also handles a crashed-pod's orphaned-open row: it's superseded on the device's next reconnect, or aged out by the sweep — covering the discretion item "how a session left open by a crashed pod is closed."

### Pattern 4: Per-pod ephemeral registry + durable owning-instance (criterion 3)
**What:** The live `net.Conn` lives only in this pod's in-memory `Registry`. The durable `device_connection_session.gateway_instance_id` records WHICH pod holds it. Phase 5 dispatch will: look up the active session row → read `gateway_instance_id` → route the command to that pod (over an internal channel/NATS, Phase 5's problem) → that pod looks up the `net.Conn` in its local registry and writes. Phase 2 builds only the substrate: the registry + the recorded instance id, proven rediscoverable by the two-instance test.
**When to use:** Now — but build SUBSTRATE ONLY; no dispatch.
**Example:**
```go
// session/registry.go — process-local; co-located with tcp.Server (mirrors s.conns)
type Registry struct {
    mu    sync.RWMutex
    conns map[uuid.UUID]net.Conn // device_id → live socket on THIS pod
}
func (r *Registry) Bind(deviceID uuid.UUID, c net.Conn) { r.mu.Lock(); r.conns[deviceID] = c; r.mu.Unlock() }
func (r *Registry) Unbind(deviceID uuid.UUID)            { r.mu.Lock(); delete(r.conns, deviceID); r.mu.Unlock() }
func (r *Registry) Get(deviceID uuid.UUID) (net.Conn, bool) {
    r.mu.RLock(); defer r.mu.RUnlock(); c, ok := r.conns[deviceID]; return c, ok
}
```

### Anti-Patterns to Avoid
- **In-memory online map as source of truth:** loses state on restart, diverges across replicas — directly forbidden by criterion 1.
- **Mass-offline on boot:** scanning sessions offline at startup is the classic cause of false offline alerts on every deploy — forbidden by criterion 2.
- **SKIP LOCKED / advisory-lock for the offline sweep:** the sweep has no per-row side effect, so coordination is pure overhead and adds a failure mode. Reserve it for the Phase-4 alert-emitting sweep [CITED: cybertec-postgresql.com SKIP LOCKED].
- **Persisting / sharing a `net.Conn`:** a socket handle is process-local and unserializable; the cross-pod indirection is `gateway_instance_id`, not the conn.
- **Session writes that block the ACK path:** the Phase-1 invariant is persist-raw → ACK fast. Keep `Touch`/`Open` lightweight; if a session write must not stall ingest, the discretion exists to make `Touch` best-effort (log-and-continue on error) rather than failing the frame. Decide this in planning (see Open Questions).
- **Forgetting tenant scope on per-device writes:** `Open`/`Touch`/state-upsert run under `WithTenant` (the device's resolved tenant from Phase 1); only the all-tenant `Sweep` runs unscoped.

## Don't Hand-Roll

| Problem | Don't Build | Use Instead | Why |
|---------|-------------|-------------|-----|
| Periodic offline detection | A custom timer-wheel / per-device goroutine timer | One `time.Ticker` + one idempotent SQL `UPDATE` | Per-device timers are O(devices) goroutines and lose state on restart; a set-update is O(1) goroutines and self-healing |
| Distributed offline coordination across replicas | Leader election / advisory locks / SKIP LOCKED | Idempotent `UPDATE` run from every replica | The update is commutative + idempotent; coordination buys nothing here [CITED: cybertec-postgresql.com] |
| Tenant scoping of session writes | Hand-written `WHERE tenant_id=` filters everywhere | The established `WithTenant` tx helper + sqlc tenant params | Compile-time-mandatory tenant param; consistent with the whole codebase [VERIFIED: packages/shared-config/tenant_tx.go] |
| Connection tracking for shutdown + routing | A second conn map | Extend the EXISTING `tcp.Server.conns`/WaitGroup pattern; add a device_id→conn `Registry` alongside it | Phase 1 already tracks every accepted conn for graceful shutdown; the registry is the same shape keyed by device_id [VERIFIED: services/device-gateway/tcp/server.go] |
| Migrations | Ad-hoc DDL at boot | goose migration 00008 (embedded) | Established reversible-migration pattern; applied via `-migrate` flag [VERIFIED: services/device-gateway/main.go] |
| Typed session queries | Hand-rolled `pgx` row scanning | `sqlc generate` from `queries/session.sql` | Compile-checked SQL; matches every other query in the service [VERIFIED: services/device-gateway/sqlc.yaml] |

**Key insight:** This phase is almost entirely *composition of existing primitives*. The temptation to build a clever in-memory liveness tracker or a distributed lock is the trap — the durable-derived-state pattern plus a dumb idempotent sweep is both simpler and the only design that satisfies all three success criteria.

## Runtime State Inventory

> Greenfield-leaning: this phase ADDS state rather than renaming existing state. Included for completeness because it touches durable tables and a config-driven instance id.

| Category | Items Found | Action Required |
|----------|-------------|------------------|
| Stored data | `gateway.device_connection_session` + `gateway.device_latest_state` exist (migration 00004) but are EMPTY — no Go code writes them today [VERIFIED: grep over services/*.go]. This phase fills them; migration 00008 adds `gateway_instance_id`. | Code (write paths) + 1 data-definition migration. No data migration of existing rows (there are none). |
| Live service config | New env vars: `HEARTBEAT_TIMEOUT` (default ~180s), `SWEEP_INTERVAL` (default ~30s), `GATEWAY_INSTANCE_ID` (default = `os.Hostname()`/pod name). Lives in env, not git. | Add to `config.go`; document in service README + deploy manifests. |
| OS-registered state | None — no OS scheduler, cron, or systemd unit. The sweep is an in-process goroutine. | None. |
| Secrets/env vars | None new that are secret. `GATEWAY_INSTANCE_ID` is non-secret (pod identity). DSN unchanged. | None. |
| Build artifacts / installed packages | `sqlc generate` regenerates `db/sqlc/*.go` (adds session/state models + query methods); commit the generated code (established convention). No new external module. | Run `sqlc generate`; commit output; `go build github.com/heitsi/heitsi/...`. |

**Nothing found in OS-registered / secrets categories — verified by inspection of main.go (no scheduler/cron) and config.go (no new secret).**

## Common Pitfalls

### Pitfall 1: False offline on every deploy (the criterion-2 trap)
**What goes wrong:** The gateway marks all sessions offline at startup (or the in-memory map resets), so every rolling deploy fires a storm of device-offline alerts in Phase 4.
**Why it happens:** Treating the in-memory connection set as the source of truth, or "cleaning up" sessions on boot.
**How to avoid:** Do nothing to existing sessions on boot. Online/offline is purely `last_seen_at` + timeout. A device inside its window is unaffected by the restart.
**Warning signs:** Any startup code path that issues an `UPDATE … status='offline'` or iterates devices at boot.

### Pitfall 2: `last_seen_at` bump on the wrong row (or no active row)
**What goes wrong:** `Touch` updates zero rows because no open session exists yet (e.g. frames arriving before `Open`, or after a sweep superseded the row), so the device looks stale despite being live.
**Why it happens:** Ordering — the first resolvable frame must `Open` before/at the same time as the first `Touch`; or a sweep closed the row while the conn is still live.
**How to avoid:** `Open` on first resolvable frame (the tenant must be resolved first — reuse Phase-1 `ResolveTenant`). Make `Touch` also upsert `device_latest_state` so the per-device snapshot is correct even if the session-row update matched zero rows. Set the sweep timeout strictly greater than the TCP read deadline (180s) so a live-but-quiet conn is reaped by the deadline before the sweep would offline it — they must not race. Default timeout = read deadline (180s) is the floor; consider 180–200s.
**Warning signs:** Devices flapping online/offline; `TouchLastSeen` returning 0 rows affected for a connected device.

### Pitfall 3: Session writes stalling the ACK / blocking the read loop
**What goes wrong:** A slow `Open`/`Touch` tx delays the device ACK (Phase-1 invariant: ACK promptly after persist) or blocks `handleConn`.
**Why it happens:** Synchronously running a tenant tx per frame on the hot path.
**How to avoid:** Keep session writes minimal (single-statement upserts). Decide whether `Touch` is on the critical path or best-effort/async (Open Question 1). At minimum, a `Touch` error must NOT drop the connection or suppress the ACK — log and continue.
**Warning signs:** ACK latency regressions; the e2e sequence test slowing down.

### Pitfall 4: Two active session rows for one device
**What goes wrong:** A reconnect (or a crashed-pod orphan) leaves two rows with `disconnected_at IS NULL`, so "the active session" is ambiguous and routing can't pick the owning pod.
**Why it happens:** Inserting a new session on reconnect without closing the prior open one.
**How to avoid:** In the `Open` tx, first supersede any existing open row for the device (`SET disconnected_at=now(), status='superseded' WHERE device_id=$ AND disconnected_at IS NULL`), then insert the new row. Optionally enforce with a partial unique index `UNIQUE (tenant_id, device_id) WHERE disconnected_at IS NULL` — but weigh this against the reconnect race (a partial unique index turns a supersede-ordering bug into an insert failure; acceptable as a hard guard if the supersede runs first in the same tx).
**Warning signs:** `SELECT count(*) … WHERE device_id=$ AND disconnected_at IS NULL > 1`.

### Pitfall 5: Sweep clock vs test determinism
**What goes wrong:** Tests that advance "time" can't drive a sweep that calls `time.Now()` internally.
**Why it happens:** Hardcoding `now()` inside the SQL or the loop.
**How to avoid:** Compute the cutoff (`now() - timeout`) in Go and pass it as a `$1` parameter to `SweepStale` (see Pattern 2). The Phase-1 reassembler already established injectable-clock testing; mirror it [VERIFIED: 01-04-SUMMARY.md reassembly injectable clock].
**Warning signs:** Flaky sweep tests; `time.Sleep` appearing in tests.

## Code Examples

Verified patterns from this codebase (the canonical sources to mirror):

### Tenant-scoped session write (mirror ingest/repository.go)
```go
// session/repository.go
func (r *Repository) OpenSession(ctx context.Context, tenantID, deviceID uuid.UUID, p OpenParams) (uuid.UUID, error) {
    id, _ := uuid.NewV7()
    err := sharedconfig.WithTenant(ctx, r.pool, tenantID, func(tx pgx.Tx) error {
        q := r.q.WithTx(tx)
        if err := q.SupersedeOpenSessions(ctx, sqlc.SupersedeOpenSessionsParams{
            TenantID: toPgUUID(tenantID), DeviceID: toPgUUID(deviceID),
        }); err != nil { return err }
        return q.OpenSession(ctx, sqlc.OpenSessionParams{
            ID: toPgUUID(id), TenantID: toPgUUID(tenantID), DeviceID: toPgUUID(deviceID),
            SourceIp: p.SourceIP, GatewayInstanceID: p.InstanceID,
        })
    })
    return id, err
}
// Source: pattern verified in services/device-gateway/ingest/repository.go (WithTenant + q.WithTx)
```

### Ticker sweeper started in the composition root (mirror main.go TCP listener wiring)
```go
// main.go (additions)
sessionRepo := session.NewRepository(pool)
registry := session.NewRegistry()
sweeper := session.NewSweeper(sessionRepo, logger, cfg.SweepInterval, cfg.HeartbeatTimeout)
go sweeper.Run(shutdownCtx) // cancelled by the same shutdown ctx as the TCP/HTTP servers
// tcp.Server gets sessionRepo + registry + cfg.GatewayInstanceID so handleConn opens/closes sessions
// Source: composition-root wiring verified in services/device-gateway/main.go (TCP listener goroutine)
```

### Migration 00008 shape (mirror 00004 + STATE.md conventions)
```sql
-- migrations/00008_session_instance_routing.sql
-- +goose Up
ALTER TABLE gateway.device_connection_session
    ADD COLUMN gateway_instance_id text;  -- owning replica (pod name/hostname/uuid); rediscoverable on reconnect
-- support "the active session for a device" lookups (routing) and the sweep:
CREATE INDEX device_connection_session_active_idx
    ON gateway.device_connection_session (tenant_id, device_id)
    WHERE disconnected_at IS NULL;
CREATE INDEX device_connection_session_lastseen_idx
    ON gateway.device_connection_session (last_seen_at)
    WHERE disconnected_at IS NULL;  -- partial index drives the sweep's WHERE
-- +goose Down
DROP INDEX IF EXISTS gateway.device_connection_session_lastseen_idx;
DROP INDEX IF EXISTS gateway.device_connection_session_active_idx;
ALTER TABLE gateway.device_connection_session DROP COLUMN IF EXISTS gateway_instance_id;
-- Source: column/index conventions verified in migrations/00004_event_command_session_tables.sql
```
**Note on the sweep index:** the sweep's `WHERE last_seen_at < $1` spans all tenants, so a tenant-leading index doesn't help it; a partial index on `last_seen_at WHERE disconnected_at IS NULL` is the right support. This is the one sanctioned non-tenant-leading index, analogous to the global `UNIQUE(serial)` exception in migration 00007 [VERIFIED: STATE.md, migrations/00007].

## State of the Art

| Old Approach | Current Approach | When Changed | Impact |
|--------------|------------------|--------------|--------|
| In-memory session/device map (the PoC `jt808-server-go` model) | Database-first durable session + derived online state | This project's core design principle | PoC caches are reference-only; reusing them is explicitly forbidden (CLAUDE.md "What NOT to Use") |
| Per-device heartbeat timers | One ticker + idempotent set-update sweep | Standard for fleet-scale telemetry | O(1) goroutines, restart-safe, replica-safe |
| `pg_cron` / external scheduler for sweeps | In-process `time.Ticker` goroutine | CONTEXT decision | No extension/scheduler dependency; sweep lifecycle tied to the gateway process |

**Deprecated/outdated:**
- Legacy `nc.JetStream()` / any NATS coupling: irrelevant here — Phase 2 has no broker dependency (NATS arrives Phase 3).
- Storing `online_status` as authoritative ground truth: rejected by criterion 1.

## Assumptions Log

| # | Claim | Section | Risk if Wrong |
|---|-------|---------|---------------|
| A1 | `GATEWAY_INSTANCE_ID` defaults to `os.Hostname()` (K8s sets HOSTNAME to the pod name) | Standard Stack / Runtime State | Low — if the platform doesn't set a useful hostname, planner specifies an explicit env value in the deploy manifest; functionally a label only until Phase 5 dispatch uses it |
| A2 | Heartbeat timeout default ~180s = the Phase-1 TCP read deadline; sweep interval ~30s | User Constraints (from CONTEXT) / Pitfall 2 | Low — CONTEXT locked these as "~"; planner should confirm the exact numbers and that timeout ≥ read deadline so the deadline reaps a quiet conn before the sweep offlines it |
| A3 | `status` text values: `'online'` / `'offline'` / `'superseded'` (column is free-text in 00004) | Patterns 1–4 | Low — naming only; planner picks the canonical vocabulary and uses it consistently across queries + Phase-4 reads |
| A4 | A single-statement `Touch` per frame is cheap enough to sit on (or near) the ingest path without violating the prompt-ACK invariant | Pitfall 3 / Open Q1 | Medium — if per-frame DB write latency is material at scale, planner chooses async/best-effort Touch or coalescing; affects task structure |

**If this table looks short:** every load-bearing technical claim is `[VERIFIED]` against the codebase; the assumptions above are the genuine gray areas the planner should confirm.

## Open Questions (RESOLVED)

1. **Is the per-frame `last_seen_at` bump on the critical ACK path, best-effort, or coalesced?**
   - What we know: Phase-1's invariant is persist-raw → prompt ACK; `Touch` is a single-statement upsert.
   - What's unclear: whether to run `Touch` synchronously (simplest, correct, slight latency), best-effort (log-and-continue so a session-write failure never blocks ingest), or coalesced (only write if last_seen moved > N seconds, to cut write volume from chatty devices).
   - Recommendation: Start synchronous + best-effort-on-error (a Touch failure logs and continues; never drops the conn or suppresses the ACK). Add coalescing only if a write-volume problem is demonstrated. Flag for the planner to make the explicit task decision.
   - RESOLVED: synchronous + best-effort-on-error `Touch`; never blocks/suppresses the ACK. Locked in Plan 01 (T-02-04 + prohibitions).

2. **Expose a read endpoint for session/online state now, or defer to the Phase-5 BFF?** (CONTEXT discretion)
   - What we know: BFFs reading read-models are Phase 5 (BFF-01); a minimal `/internal` debug read could aid this phase's verification.
   - Recommendation: Defer the customer/admin-facing read to Phase 5. If a verification aid is wanted, add a tiny internal/debug query used only by the tests, not a public route — keeps scope tight.
   - RESOLVED: deferred to Phase 5; no public route added. Internal `GetActiveSession` query exists for tests only (Plan 03).

3. **Enforce single-active-session with a partial unique index, or rely on supersede-ordering alone?**
   - What we know: Pattern 4 supersedes in the same `Open` tx; a partial unique index `WHERE disconnected_at IS NULL` is a hard guard.
   - Recommendation: Implement supersede-first ordering; treat the partial unique index as optional defense-in-depth the planner may add (verify it doesn't break the legitimate reconnect path under the tx ordering).
   - RESOLVED: supersede-ordering only; partial unique index deliberately omitted (would turn a reconnect race into an insert failure). Locked in Plan 01.

## Environment Availability

| Dependency | Required By | Available | Version | Fallback |
|------------|------------|-----------|---------|----------|
| Go toolchain | build/test | ✓ | go1.26.0 (go.mod) | — |
| PostgreSQL (logical WAL) | durable session/state | ✓ (testcontainers pg16+pg_partman; prod Postgres 16) | 16.x | — |
| Docker | testcontainers integration tests | (required for the crit-2/crit-3 tests; `-short` skips) | — | `-short` runs unit tests without Docker |
| sqlc CLI | regenerate db/sqlc from queries/session.sql | (dev tool; generated code is committed) | repo-pinned | Generated code already committed; only needed when queries change |
| goose (embedded) | apply migration 00008 | ✓ (vendored, via `-migrate`) | repo-pinned | — |

**Missing dependencies with no fallback:** none.
**Missing dependencies with fallback:** Docker (integration tests) — `go test -short` runs the unit suite without it, matching the established harness gate.

## Validation Architecture

### Test Framework
| Property | Value |
|----------|-------|
| Framework | Go stdlib `testing` + testcontainers-go (pg16+pg_partman harness) |
| Config file | none — `internal/testsupport.StartPostgres` is the harness; `-short` gates Docker tests |
| Quick run command | `go test -short -race ./services/device-gateway/...` |
| Full suite command | `go test ./services/device-gateway/...` (testcontainers; needs Docker) |

### Phase Requirements → Test Map
| Req ID | Behavior | Test Type | Automated Command | File Exists? |
|--------|----------|-----------|-------------------|-------------|
| GW-07 (crit 1) | Online/offline derived from last_seen + sweep, persisted in Postgres (not in-memory) | integration | `go test ./services/device-gateway/session/ -run TestOnlineDerivedFromLastSeen` | ❌ Wave 0 |
| GW-07 (crit 2) | Restart mid-session inside the window → no false offline, mapping intact; past window → sweep offlines | integration | `go test ./services/device-gateway/session/ -run TestRestartNoFalseOffline` | ❌ Wave 0 |
| GW-07 (crit 3) | Two instances; active session records owning gateway_instance_id; rediscoverable on reconnect to a different instance | integration | `go test ./services/device-gateway/session/ -run TestTwoInstanceRediscoverable` | ❌ Wave 0 |
| GW-07 | Sweep is idempotent + safe run twice / from two callers (same end state) | unit/integration | `go test ./services/device-gateway/session/ -run TestSweepIdempotent` | ❌ Wave 0 |
| GW-07 | last_seen bump on every inbound frame incl. 0x0002 heartbeat (wired into ingest) | integration (extend e2e) | `go test ./services/device-gateway/ingest/ -run TestIngestSequenceEndToEnd` (assert session/state rows) | ⚠️ extend existing 01-04 e2e |
| GW-07 | Reconnect supersedes the prior open session → at most one active row | integration | `go test ./services/device-gateway/session/ -run TestReconnectSupersedes` | ❌ Wave 0 |

### Sampling Rate
- **Per task commit:** `go test -short -race ./services/device-gateway/...` (+ `go build github.com/heitsi/heitsi/...`)
- **Per wave merge:** `go test ./services/device-gateway/session/... ./services/device-gateway/ingest/... ./services/device-gateway/tcp/...` (full, testcontainers)
- **Phase gate:** full suite green before `/gsd-verify-work`

### Wave 0 Gaps
- [ ] `services/device-gateway/session/sweeper_test.go` — covers GW-07 (idempotent sweep, injectable cutoff)
- [ ] `services/device-gateway/session/restart_test.go` — covers GW-07 crit 2 (new Service/sweeper vs same DB inside/after window)
- [ ] `services/device-gateway/session/multireplica_test.go` — covers GW-07 crit 3 (two instance ids, rediscover on reconnect)
- [ ] `services/device-gateway/session/registry_test.go` — covers per-pod Bind/Unbind/Get under `-race`
- [ ] Extend `services/device-gateway/ingest/ingest_e2e_test.go` — assert a session row + `device_latest_state` row with fresh `last_seen_at` after the SIM-02 sequence (heartbeat bumps it)
- [ ] Framework install: none — existing testcontainers harness covers it.

## Security Domain

> `security_enforcement` treated as enabled (no config disabling it found). Scope is system-internal gateway state; no new external surface.

### Applicable ASVS Categories

| ASVS Category | Applies | Standard Control |
|---------------|---------|-----------------|
| V2 Authentication | no | No new auth surface; device identity = resolved tenant from Phase-1 `ResolveTenant` (unchanged) |
| V3 Session Management | n/a (web-session sense) | These are *device TCP* sessions, not user web sessions; no cookies/tokens |
| V4 Access Control | yes | Per-device session/state writes run under `WithTenant`; only the all-tenant maintenance sweep runs unscoped (system-internal, gateway schema is tenant_id-scoping only) [VERIFIED: packages/shared-config/tenant_tx.go] |
| V5 Input Validation | yes | `gateway_instance_id`/`source_ip` are gateway-controlled, not device-supplied; device fields already validated in Phase-1 ingest. No new untrusted input reaches the session writes |
| V6 Cryptography | no | No crypto in this phase |

### Known Threat Patterns for the gateway state layer

| Pattern | STRIDE | Standard Mitigation |
|---------|--------|---------------------|
| Cross-tenant session/state leak via a missing tenant scope | Information Disclosure | Per-device writes go through `WithTenant`; tenant comes from the resolved device, never the wire [VERIFIED] |
| Orphaned-open session from a crashed pod confusing routing | Tampering / Repudiation | Sweep ages out stale open rows; reconnect supersedes them (Pattern 3/4) |
| Sweep amplification / lock contention at fleet scale | Denial of Service | Single bounded `UPDATE` against a partial index on `last_seen_at WHERE disconnected_at IS NULL`; no per-row locking/SKIP-LOCKED needed |
| Session write stalling the device ACK path (availability) | Denial of Service | Keep `Touch`/`Open` single-statement; best-effort-on-error so a state write never blocks ingest or suppresses ACK (Pitfall 3 / Open Q1) |
| Forged `gateway_instance_id` | Spoofing | Not device-supplied — sourced from gateway env/config only (CONTEXT decision) |

## Sources

### Primary (HIGH confidence)
- Codebase (ground truth): `services/device-gateway/migrations/00004_event_command_session_tables.sql` (session/state table shapes), `tcp/server.go` (conn lifecycle + tracked-conns/WaitGroup), `ingest/service.go` + `ingest/repository.go` (Handle chokepoint, `WithTenant`, `ResolveTenant`), `main.go` (composition root + TCP/HTTP shutdown wiring), `config.go` (caarlos0/env), `sqlc.yaml`, `packages/shared-config/tenant_tx.go` (`WithTenant`), `internal/testsupport/postgres.go` (harness), `go.mod` (versions). — verified by direct read 2026-06-20.
- `.planning/phases/01-gateway-codec-ingest-write-path/01-04-SUMMARY.md` — Phase-1 ingest surface, injectable-clock testing, e2e harness. — verified.
- `.planning/STATE.md`, `.claude/CLAUDE.md` — locked stack + database-first/tenant conventions. — verified.

### Secondary (MEDIUM confidence)
- [cybertec-postgresql.com — SKIP LOCKED: Locking for maximum concurrency](https://www.cybertec-postgresql.com/en/skip-locked-one-of-my-favorite-9-5-features/) — confirms SKIP LOCKED is for work-claiming queues (one-row-one-worker), not for idempotent set-updates — supports the "no coordination needed for the offline sweep" decision.

### Tertiary (LOW confidence)
- [oneuptime.com / netdata / supaexplorer — SKIP LOCKED queue patterns](https://www.netdata.cloud/academy/update-skip-locked/) — general corroboration of the SKIP LOCKED queue use-case (the pattern this phase deliberately does NOT need).

## Metadata

**Confidence breakdown:**
- Standard stack: HIGH — every dependency verified present in go.mod; zero new packages.
- Architecture: HIGH — composes existing, verified Phase-0/1 primitives (tables, WithTenant, conn tracking, composition root); patterns map 1:1 to CONTEXT-locked decisions.
- Pitfalls: HIGH — derived from the locked criteria and the verified Phase-1 invariants (prompt ACK, read deadline, injectable clock).
- Sweep concurrency model: HIGH — idempotent set-update is provably coordination-free; SKIP LOCKED alternative cited and correctly scoped out.

**Research date:** 2026-06-20
**Valid until:** 2026-07-20 (stable — internal design over a fixed stack; re-check only if the session/state table shapes or the Phase-1 ingest chokepoint change)
