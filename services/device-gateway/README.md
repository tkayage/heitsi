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
