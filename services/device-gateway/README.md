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
| `NATS_URL`     | no       | —       | NATS JetStream URL. When set, the gateway provisions the `HEITSI_EVENTS` stream at startup; when empty, stream provisioning is skipped (non-CDC local run). |
| `TCP_PORT`     | no       | `6808`  | JT/T 808 device listener port.                           |
| `SLOT_NAME`        | no   | `heitsi_outbox_slot` | Postgres replication slot the CDC-04 slot monitor probes. MUST match Debezium's `debezium.source.slot.name`. |
| `MONITOR_INTERVAL` | no   | `30s`   | How often the slot monitor probes `pg_replication_slots` and alerts on an inactive / unreserved / lost slot. |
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

## CDC durability & WAL safety (Phase 3 — CDC-04)

The gateway publishes telemetry to NATS via a **transactional outbox + Debezium
CDC** spine (Plan 03-01): each event is written to `gateway.outbox_event` inside
the same `WithTenant` ingest transaction, Debezium captures the INSERT off the WAL
through a Postgres logical replication slot, and the NATS JetStream sink publishes
the bare 11-field envelope to the per-type subject in the row's `subject` column.
There is no post-commit Go publish — Debezium is the only publisher.

### Durable runtime state (lives outside git)

After deploy, the durable state that makes the pipeline work is **not** in git — it
lives in Postgres and NATS server state:

| State | Where | Owner | Created by |
| ----- | ----- | ----- | ---------- |
| Replication **slot** `heitsi_outbox_slot` | Postgres | Debezium | `publication.autocreate` / Debezium on first connect |
| **Publication** `heitsi_outbox_pub` (scoped to `gateway.outbox_event` + `gateway.debezium_heartbeat`) | Postgres | Debezium | `publication.autocreate.mode=filtered` |
| Stream **`HEITSI_EVENTS`** (`telemetry.>`, `device.>`; Limits/File; 7d/1 GiB) | NATS | the **gateway** (Go) | `broker.Provision` at startup (idempotent) |
| Per-service **durable pull consumers** | NATS | each consuming service | the service at startup (Phase 4) |

### WAL/slot safety — the slot drops at the cap, it does not fill the disk

An idle or stuck replication slot pins WAL and is a disk-full (DoS) risk. Three
mechanisms bound it (CDC-04):

1. **`max_slot_wal_keep_size=2GB`** (postgres `command:` in compose). When a slot's
   retained WAL exceeds the cap and a checkpoint runs, Postgres **invalidates** the
   slot (`pg_replication_slots.wal_status`: `reserved → unreserved → lost`) and
   reclaims the WAL. Breaching the cap is **bounded data loss — the deliberate trade
   vs. filling the disk.** Size the cap to your real consumer-downtime tolerance
   before prod (2 GiB is a small dev cap).
2. **Heartbeat advances the slot in quiet windows.** Debezium's
   `heartbeat.action.query` touches `gateway.debezium_heartbeat`, which is in the
   publication, so the slot's `confirmed_flush_lsn` advances even with zero telemetry
   — WAL does not accumulate during low-traffic windows.
3. **The slot monitor** (`broker/monitor.go`) — a `MONITOR_INTERVAL` ticker that
   probes `pg_replication_slots` and emits a **first-class structured-log alert**
   when the slot is inactive (connector down → `warn`), unreserved (approaching the
   cap → `warn`), or **lost** (invalidated → `error`, the data-loss boundary). It
   runs on the pool tenant-unscoped (the slot is cluster-global) and logs slot
   metadata + a correlation id only — never DB creds or tenant payload.

Verify end-to-end with `scripts/e2e-wal-safety-check.sh` (heartbeat advance → stop
connector → WAL pressure → slot reaches `lost` while the postgres volume stays
bounded → restart shows no `no_data` history replay).

### Dropped-slot recovery procedure

When the monitor reports `wal_status=lost` (or the slot is gone), the slot has been
invalidated and must be recreated. Recovery is intentionally simple because
`snapshot.mode=no_data` means the connector resumes from the **current** LSN:

1. Confirm the loss: `SELECT slot_name, active, wal_status FROM pg_replication_slots;`
   (the monitor's `error` alert names the slot).
2. Drop the invalidated slot if a stale row remains:
   `SELECT pg_drop_replication_slot('heitsi_outbox_slot');`
3. Restart Debezium (`docker compose restart debezium`). With
   `publication.autocreate` + `snapshot.mode=no_data` it **recreates the slot and
   resumes streaming from the current LSN** — it does **not** replay history.
4. **Accept the bounded gap:** outbox rows whose WAL was reclaimed between the old
   `restart_lsn` and the new slot's start are not republished. This is the
   deliberate WAL-safety trade. If those events matter, they remain queryable in
   `gateway.outbox_event` (the row is still in the table) and can be re-emitted by
   re-touching the row, but routine recovery accepts the gap.

### Zero-loss for a down consumer (deploy-window durability — success #3)

`HEITSI_EVENTS` uses **Limits retention** (not WorkQueue): events persist in the
stream independent of any consumer's ack, for `max-age` (7d) up to `max-bytes`
(1 GiB). Each consuming service owns a **durable pull consumer** whose cursor is
stored server-side. So a consumer taken **down for a deploy window loses no events**
— when it restarts it resumes exactly at its cursor and drains everything published
during the outage, in order, none skipped. One consumer being down never affects
another (independent durables on a shared Limits stream).

Verify with `scripts/e2e-consumer-zeroloss-check.sh` (create durable consumer → ack
one → stop → publish N during the outage → `nats stream report` shows the stream
holding them → restart → assert exactly N delivered).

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

## Authentication (OIDC) — Phase 6

Each BFF (`admin-bff`, `customer-bff`, `mobile-bff`) selects its authentication
mode at startup from a single env knob. The `Authenticator` interface (Phase 0
seam) is unchanged; only which implementation is wired in differs.

| Variable        | Required           | Default  | Description                                                                                                   |
| --------------- | ------------------ | -------- | ------------------------------------------------------------------------------------------------------------- |
| `AUTH_MODE`     | no                 | `header` | `header` (test/dev) or `oidc` (deployed). **Default stays `header`** so existing tests/dev are unaffected.     |
| `OIDC_ISSUER`   | yes when `oidc`    | —        | Zitadel discovery base URL (the BFF appends `/.well-known/openid-configuration`). Dev: `http://localhost:8080`. |
| `OIDC_AUDIENCE` | yes when `oidc`    | —        | The `heitsi-bff` application's **client id**. Enforced as the token `aud` (`SkipClientIDCheck` is never set).  |

### The deploy flip — `AUTH_MODE=oidc` is a DEPLOY change, not a code change

- **`AUTH_MODE=header` (default).** `buildAuthenticator` wires `HeaderAuthenticator{}`
  exactly as before — `tenant_id`/`role` come from the `X-Tenant-ID`/`X-Role`
  headers. This is the **test/dev seam** (T-00-09 is accepted there). It is **NOT a
  trust boundary** and is decommissioned in deployed BFFs by the env flip below.
- **`AUTH_MODE=oidc` (deployed).** Each BFF builds an `OIDCAuthenticator` from
  `oidc.NewProvider(ctx, OIDC_ISSUER)` + `provider.Verifier(&oidc.Config{ClientID: OIDC_AUDIENCE})`
  at startup. If OIDC discovery fails, the BFF **refuses to boot** (`os.Exit(1)`) —
  it **never serves header-trusting requests in oidc mode** (fail closed, T-06-11).

Flipping a deployed BFF to real auth is purely environment:

```bash
AUTH_MODE=oidc OIDC_ISSUER=http://localhost:8080 OIDC_AUDIENCE=<heitsi-bff-client-id>
```

### Claims are the only trust source in `oidc` mode

In `oidc` mode the `X-Tenant-ID` and `X-Role` headers are **ignored entirely** —
`tenant_id` and `role` are derived **only** from JWKS-verified signed claims:

- The Bearer token's signature (RS256 via the IdP JWKS), `iss`, `aud`, and `exp` are
  verified **before any claim is read** (verify-then-map).
- `tenant_id` is derived **solely** from the signed `urn:zitadel:iam:user:resourceowner:id`
  org claim, mapped through `gateway.idp_org_map` (org id → tenant_id).
- `role` is flattened from the `urn:zitadel:iam:org:project:roles` claim to one
  canonical value in the vocabulary **`operator | tenant-admin | viewer`**
  (precedence `operator > tenant-admin > viewer`; Zitadel `admin`/`owner` fold to
  `tenant-admin`; no match → `""` → `RequireRole` denies).

### Fail-closed semantics

- Invalid / forged / expired token → not authenticated → **403**.
- Valid token whose org has **no `idp_org_map` row** → tenant-less → **403**.
- Misconfigured / absent pool → tenant-less (never panics) → **403**.

### The IdP (Zitadel) + `ZITADEL_MASTERKEY`

The self-hosted Zitadel IdP runs from a concrete-tag compose service
(`ghcr.io/zitadel/zitadel:v4.15.3`) with its own Postgres backend. Bringing it up,
creating the two test Organizations, seeding the `gateway.idp_org_map` rows, and
exporting `OIDC_ISSUER`/`OIDC_AUDIENCE` are documented in
[`infrastructure/docker/zitadel/bootstrap.md`](../../infrastructure/docker/zitadel/bootstrap.md).

`ZITADEL_MASTERKEY` is a **32-character** secret sourced from your secret store
(`${ZITADEL_MASTERKEY}` in compose — **never committed**). Once set it is
**immutable**: changing it loses all data Zitadel encrypted with it (client
secrets, signing keys).

> **Pre-deploy verification (deferred).** Before enabling `AUTH_MODE=oidc` against a
> live Zitadel, decode one real access token and confirm the research assumptions the
> verifier relies on: **A1** the token is a JWT (not opaque — Auth Token Type = JWT),
> **A2** `urn:zitadel:iam:user:resourceowner:id` is present and equals the owning org
> id, **A3** `urn:zitadel:iam:org:project:roles` is a nested role map. The OIDC verify
> path is currently proven only against the mock IdP (Plan 06-02). See step 6 of the
> bootstrap doc.

## Security notes (Phase 0)

The tenant and role context were originally wired as **seams only** (Phase 0),
sourced from the `X-Tenant-ID` and `X-Role` request headers and **not
authenticated**. As of **Phase 6** those headers are a trust boundary **only in
`AUTH_MODE=header`** (test/dev). In deployed BFFs running `AUTH_MODE=oidc` the
headers are ignored and `tenant_id`/`role` come exclusively from JWKS-verified
signed claims — see [Authentication (OIDC)](#authentication-oidc--phase-6) above.

## Tests

```bash
# quick suite — no Docker required
go test github.com/heitsi/heitsi/services/device-gateway/... -short

# full suite — requires Docker (testcontainers Postgres 16 + pg_partman)
go test github.com/heitsi/heitsi/services/device-gateway/...
```
