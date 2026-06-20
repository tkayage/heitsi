# Phase 2: Gateway State + Sessions - Context

**Gathered:** 2026-06-20
**Status:** Ready for planning

<domain>
## Phase Boundary

This phase makes device connection sessions and online/offline state **durable and restart-safe**.
The gateway derives online/offline from `last_seen_at` + a heartbeat-timeout sweep stored in
Postgres (never a volatile in-memory map), records one session row per TCP connection, and exposes
a rediscoverable device→session→owning-pod mapping so command routing survives a gateway restart
and supports more than one replica.

**In scope:** GW-07. The Phase-0 schema already scaffolded `gateway.device_connection_session`
(id, tenant_id, device_id, source_ip, connected_at, disconnected_at, last_seen_at, status) and
`gateway.device_latest_state` (… online_status, last_seen_at, …) — this phase FILLS them.
**Out of scope (deferred):** the device-offline ALERT itself (Phase 4 device-offline sweep, ALR-*);
actual command DISPATCH over the live socket (Phase 5, CMD-*). Phase 2 builds the durable state +
the rediscoverable routing substrate those phases consume.

</domain>

<decisions>
## Implementation Decisions

### Session Lifecycle & State Derivation
- **One `device_connection_session` row per TCP connection** — inserted on connect, `disconnected_at`
  + `status` set on close. The device→active-session is the latest open (non-disconnected) row.
- **Every inbound frame** (any message type, incl. 0x0002 heartbeat) bumps `last_seen_at` on the
  session and on `device_latest_state` — wired into the existing ingest path from Phase 1.
- **`online_status` is DERIVED**, not stored as ground truth: a device is online iff
  `last_seen_at` is within the heartbeat timeout, else offline. Written on each frame and by the
  sweep. Never a volatile in-memory map (criterion 1).
- **Offline-alert emission is OUT OF SCOPE** — Phase 2 maintains the durable online/offline STATE
  only; the device-offline *alert* is Phase 4.

### Heartbeat Sweep & Restart Safety
- **In-gateway periodic sweeper** (ticker, ~30s) runs an idempotent DB `UPDATE … WHERE
  last_seen_at < now() - timeout` marking stale sessions/devices offline. DB-driven so the derived
  state is correct across restarts and across replicas.
- **Heartbeat timeout is configurable, default ~180s** (≈3× heartbeat interval, matches the Phase-1
  TCP read deadline) via caarlos0/env config.
- **No mass-offline on boot (criterion 2):** on restart the gateway does NOT mark devices offline;
  it relies on `last_seen_at` + the sweep timeout, so a device still within its window stays online
  → no false offline alerts, and the device→session mapping persists for command routing.
- **New session row per reconnect**; the prior still-open session is closed (by clean disconnect or
  a stale-session sweep that sets `disconnected_at`/status when its last_seen ages out).

### Multi-Replica / Per-Pod Routing (criterion 3)
- **Ephemeral per-pod in-memory registry** (device→live `net.Conn`) for routing a command to the
  socket; the **durable** device→session→owning-pod mapping lives in Postgres.
- **Migration 00008 adds `gateway_instance_id` to `device_connection_session`** (and any missing
  routing columns) so the owning replica is recorded and **rediscoverable on reconnect**.
- **Build the rediscoverable routing SUBSTRATE only** — session→instance mapping + the per-pod
  registry — proven by a restart→reconnect test. Actual command DISPATCH is Phase 5.
- **`gateway_instance_id` comes from config/env** (pod name / hostname / UUID), set on session insert.

### Claude's Discretion
- Exact sweeper concurrency model (single goroutine ticker vs leader-elected) — favor a simple
  per-pod idempotent ticker; the UPDATE is safe to run from every replica concurrently.
- Whether to expose a minimal read endpoint for session/online state now or defer to the Phase-5 BFF.
- Stale-open-session cleanup detail (how a session left open by a crashed pod is closed).

</decisions>

<code_context>
## Existing Code Insights

### Reusable Assets
- `gateway.device_connection_session` + `gateway.device_latest_state` tables already exist
  (migration 00004) — this phase fills them; add `gateway_instance_id` via migration 00008.
- Phase-1 ingest path (`services/device-gateway/ingest`, `tcp/server.go`): the connect/disconnect
  lifecycle and per-frame `last_seen_at` bumps hook into the existing TCP listener + ingest Service.
  The Phase-1 conn-registry/WaitGroup (added for graceful shutdown) is the natural home for the
  ephemeral per-pod socket registry.
- `WithTenant` tx helper + sqlc tenant-param repository pattern; tenant resolved from the device
  (Phase 1 `GetDeviceBySerialAny`). The globally-unique-serial / one-device-one-tenant model holds.
- `internal/testsupport` pg16+pg_partman testcontainers harness for the restart/reconnect + sweep tests.
- caarlos0/env config (`config.go`) for the heartbeat timeout + `gateway_instance_id`.

### Established Patterns
- goose migrations under `migrations/` (next: 00008); sqlc (`pgx/v5`) for typed queries; run
  `sqlc generate` after adding queries; build verify `go build github.com/heitsi/heitsi/...`.
- Database-first: durable state in Postgres; in-memory structures are caches/registries only.

### Integration Points
- Session insert/close + `last_seen_at` bumps wire into `tcp/server.go` conn lifecycle and
  `ingest.Service.Handle`. The sweeper is a new goroutine started in `main.go` composition root.

</code_context>

<specifics>
## Specific Ideas

- Criterion-2 proof: a testcontainers test that opens a session, simulates a gateway restart
  (new Service/sweeper against the same DB) within the timeout window, and asserts the device is
  still online (no false offline) and its session mapping is intact; then advances the clock past
  the timeout and asserts the sweep marks it offline.
- Criterion-3 proof: two simulated gateway instances; a device's active session records the owning
  `gateway_instance_id`, and on reconnect to a different instance the mapping is rediscoverable.

</specifics>

<deferred>
## Deferred Ideas

- Device-offline ALERT generation (Phase 4, device-offline sweep / ALR-*).
- Command write-path + live dispatch over the routed socket (Phase 5, CMD-*).
- AI/ADAS event emission remains parked (see [[heitsi-ai-events-deferred]] — unrelated to this phase).

</deferred>
