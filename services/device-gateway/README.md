# device-gateway

The heitsi vehicle-telemetry gateway service — and the **canonical service
template** every later heitsi service is cloned from. Phase 0 establishes the
observable service shell: liveness/readiness probes, correlation-ID structured
logging, and thin role-gating, all assembled through an explicit composition-root
`main.go` on heitsi's locked stack (Chi v5 · pgx/pgxpool · log/slog ·
caarlos0/env · goose).

> **Phase 0 scope.** This is a runnable, observable shell — not the full gateway.
> The JT808/JT1078 ingest path, NATS JetStream publishing, and domain routes are
> added by later phases at the seams left here (`HandlerConfig`, the tenant/role
> context, the `NATS_URL` config field).

## Architecture

`main.go` is the composition root (D-11/D-12): it wires dependencies explicitly,
top-to-bottom, with no DI framework and no global config side-effects.

```
config (caarlos0/env)  →  logger (slog JSON)  →  pgxpool  →  api.HandlerConfig  →  Chi router  →  http.ListenAndServe
```

- `config.go` — typed env config (`MustLoadConfig`).
- `db/pool.go` — `MustPool(ctx, dsn) *pgxpool.Pool` (single `DATABASE_URL` DSN, Ping-verified).
- `db/migrate.go` — embedded goose migrations (`Migrate` / `MigrateDown`).
- `api/routes.go` — `HandlerConfig` (the single wiring seam) + `Handler(config)` (the Chi router).
- `api/health_handler.go` — `Health` (liveness) and `Ready` (readiness) probes.
- `api/middleware.go` — correlation-ID, tenant-context, and `RequireRole` middleware + typed context getters.

## Endpoints

| Method | Path          | Auth        | Description                                                              |
| ------ | ------------- | ----------- | ----------------------------------------------------------------------- |
| GET    | `/health`     | none        | Liveness. Always `200 {"status":"alive"}`; never touches the DB.        |
| GET    | `/ready`      | none        | Readiness. Pings the pgxpool (2s timeout). `200 {"status":"ready"}` or `503 {"db":"down"}`. |
| GET    | `/admin/ping` | role: admin | Probe route demonstrating `RequireRole("admin")` (TEN-03). `200` / `403`. |

Every response carries an `X-Correlation-ID` header; the inbound value is echoed
when present, otherwise a fresh UUID is minted. The correlation ID is threaded
into every structured log line for that request (OBS-02).

## Configuration

All configuration is read from the environment (caarlos0/env). Secrets such as
`DATABASE_URL` are **never logged**.

| Variable       | Required | Default | Description                                              |
| -------------- | -------- | ------- | -------------------------------------------------------- |
| `DATABASE_URL` | yes      | —       | pgx DSN, e.g. `postgres://user:pass@host:5432/heitsi`.   |
| `PORT`         | no       | `8080`  | HTTP listen port.                                        |
| `LOG_LEVEL`    | no       | `info`  | `debug` · `info` · `warn` · `error` (case-insensitive).  |
| `NATS_URL`     | no       | —       | Forward-compat seam for Phase 3; unused in Phase 0.      |
| `TCP_PORT`     | no       | `6808`  | JT/T 808 device listener port.                           |
| `HEARTBEAT_TIMEOUT` | no  | `180s`  | Window after a device's `last_seen_at` before the sweep flips it offline. MUST be ≥ the ~180s TCP read deadline so a quiet connection is reaped by the read deadline before the sweep offlines it. |
| `SWEEP_INTERVAL`    | no  | `30s`   | How often the heartbeat-timeout offline sweep runs.      |
| `GATEWAY_INSTANCE_ID` | no | `os.Hostname()` | Identifies this gateway replica; stamped onto every session row as `gateway_instance_id` (gateway-controlled, never device-supplied). K8s sets `HOSTNAME` to the pod name. |

## Device sessions & online state (GW-07)

A connected device's liveness and the replica that owns its live socket are
tracked durably in Postgres — never in an authoritative in-memory map.

- **Online status is derived, then persisted (crit 1).** Every inbound frame
  (including the `0x0002` heartbeat) bumps the session's `last_seen_at` and upserts
  `gateway.device_latest_state` to `online_status='online'` with a fresh
  `last_seen_at`. The **database row is the source of truth** for who is online —
  there is no in-memory liveness map.

- **Offline is produced by a sweep, not at boot (crit 2 / restart-safety).** A
  periodic sweeper (`SWEEP_INTERVAL`) flips any session/state whose `last_seen_at`
  predates `now() - HEARTBEAT_TIMEOUT` to `offline`. The gateway does **nothing on
  boot**: offline is produced only by the sweep's time-based cutoff, so a fast
  restart inside the heartbeat window never mass-offlines connected devices. The
  sweep is an idempotent, tenant-unscoped set-UPDATE safe to run from every replica
  with no leader election or advisory lock.

- **The owning replica is rediscoverable (crit 3 — multi-replica ready).** The
  active session row records `gateway_instance_id` (= `GATEWAY_INSTANCE_ID`),
  identifying which gateway replica holds the live socket. On reconnect to a
  different replica, the new active row records the new owning instance and the
  prior row is superseded — so a future (Phase 5) dispatcher can rediscover the
  owner purely from `GetActiveSession` (tenant-scoped), without the socket ever
  being persisted.

- **The per-pod Registry is an ephemeral routing cache, not a source of truth.**
  Each pod keeps an in-memory `device_id → live net.Conn` Registry, bound on the
  first resolvable frame and unbound on disconnect. A `net.Conn` is unserializable
  and process-local — it is **never persisted or shared across pods**; only the
  durable `gateway_instance_id` indirection crosses replicas. The Registry starts
  empty after a restart and refills naturally as devices reconnect. This phase
  builds the rediscoverable routing *substrate* only — there is **no command
  dispatch** over the socket (dispatch + its authorization are Phase 5).

## Running migrations

Migrations are authored as goose plain-SQL up/down files under `migrations/` and
embedded in the binary. They are applied **explicitly** via the `-migrate` flag
(a deploy/CLI step), never silently at boot in a multi-instance deploy.

```bash
export DATABASE_URL='postgres://heitsi:heitsi_dev@localhost:5432/heitsi?sslmode=disable'
go run github.com/heitsi/heitsi/services/device-gateway -migrate
```

## Running the service

```bash
export DATABASE_URL='postgres://heitsi:heitsi_dev@localhost:5432/heitsi?sslmode=disable'
export PORT=8080
export LOG_LEVEL=info
go run github.com/heitsi/heitsi/services/device-gateway

# liveness — always 200
curl -i http://localhost:8080/health

# readiness — 200 when the DB pings, 503 when it is down
curl -i http://localhost:8080/ready

# correlation-ID is echoed/minted on every response
curl -i -H 'X-Correlation-ID: trace-abc-123' http://localhost:8080/health
```

### Docker

The build context is the **repository root** (the service is one module in a
`go.work` workspace and depends on the local `packages/shared-*` modules):

```bash
docker build -f services/device-gateway/Dockerfile -t heitsi/device-gateway .
docker run --rm -e DATABASE_URL=... -p 8080:8080 heitsi/device-gateway
```

The runtime image is `gcr.io/distroless/static:nonroot` — no shell, no package
manager, unprivileged user — minimizing the base-image attack surface.

## Security notes (Phase 0)

The tenant and role context are wired as **seams only**, sourced from the
`X-Tenant-ID` and `X-Role` request headers. **These are NOT authenticated in
Phase 0** — they exist so the tenant-scoping and `RequireRole` access-control
wiring is in place and tested. Real OIDC/JWT claim→tenant validation arrives in
Phase 5; until then these headers must not be treated as a trust boundary.

## Tests

```bash
# quick suite — no Docker required
go test github.com/heitsi/heitsi/services/device-gateway/... -short

# full suite — requires Docker (testcontainers Postgres 16 + pg_partman)
go test github.com/heitsi/heitsi/services/device-gateway/...
```
