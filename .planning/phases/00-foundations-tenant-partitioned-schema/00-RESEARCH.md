# Phase 0: Foundations + Tenant/Partitioned Schema - Research

**Researched:** 2026-06-20
**Domain:** Go monorepo bootstrap, multi-tenant Postgres 16 schema design (partitioning + RLS), reusable service template
**Confidence:** HIGH (stack is locked + verified) / MEDIUM (partitioning-vs-identity nuance, pg_partman-vs-cron choice)

## Summary

Phase 0 is a greenfield foundation phase: it creates a multi-module Go monorepo, a reusable
service template (flat domain-package layout cloned structurally from `/home/tonny/pakacha_backend`
but on heitsi's locked slog/pgx+sqlc/Chi stack), the gateway + read-model schema with
`tenant_id`-leading composite keys and time-partitioning correct from the first migration, RLS on
read-model schemas, and the shared event envelope in `packages/shared-events`. No runtime behavior
(codec, CDC, consumers) is built here — only the structures everything downstream sits on.

The entire technology stack is **locked** in `./.claude/CLAUDE.md` and was independently
re-verified against the Go module proxy and PostgreSQL docs during this research (all versions
current as of 2026-06-20). The research therefore focuses on the *how* of the three delegated gray
areas (D-08 partitioning automation, D-09 DB topology + RLS mechanics, D-10 tenant resolution +
envelope) and the module-boundary question (D-14), not on picking libraries.

**Primary recommendation:** Build a `go.work` multi-module monorepo; create the telemetry/event
tables as **time-RANGE-partitioned parents with composite PK `(tenant_id, <partition_key>, id)`
where `id` is a `bigint` fed by an explicit `CREATE SEQUENCE ... DEFAULT nextval()`** (NOT
`GENERATED ALWAYS AS IDENTITY`, which is only fully supported on partitioned tables in PG17);
isolate `gateway` (no RLS, hot path) from `read_model` (RLS + `FORCE ROW LEVEL SECURITY`, tenant
context via `SET LOCAL app.tenant_id` per pgx transaction) in two schemas of one Postgres 16
instance; manage partitions with **pg_partman + its background worker** (premake 3); and define the
envelope as a single JSON-serialized Go struct in `packages/shared-events`, renaming
`shared-proto`→`shared-events`.

<user_constraints>
## User Constraints (from CONTEXT.md)

### Locked Decisions

**ID / Primary-Key Strategy (D-01..D-07):**
- **D-01** — Telemetry/event tables (`device_raw_message`, `device_position_event`,
  `device_alarm_event`, `device_ai_event`, `device_status_event`, `device_video_event`): **`bigint`
  identity PK** (smallest index footprint + best B-tree insert locality; gateway is single trusted
  writer; cross-service identity carried by envelope `event_id` UUID, not row PK).
- **D-02** — Composite PK shape for partitioned telemetry tables: `(tenant_id, <partition_key>, id)`
  (e.g. `(tenant_id, received_at, id)`), because Postgres requires the partition key in every
  unique/PK constraint and TEN-02 requires `tenant_id` to lead. `tenant_id` and
  `device_id`/`vehicle_id` stored as **UUID FK columns** referencing reference tables.
- **D-03** — Reference tables (`tenants`, `customers`, `fleets`, `vehicles`, `devices`): **UUIDv7 PK**
  (non-enumerable, leaks no row counts, stable across envs, generatable in Go before insert).
- **D-04** — Command/session tables (`device_command`, `device_command_response`,
  `device_connection_session`): **UUIDv7 PK**.
- **D-05** — Envelope `event_id`: **UUIDv7** (in `packages/shared-events`).
- **D-06** — ID libs: `github.com/google/uuid` for UUIDv7; Postgres identity/sequence for bigint.
  Prefer UUIDv7 over v4/`gen_random_uuid()` everywhere for B-tree insert locality.
- **D-07** — `device_latest_state`: key on `(tenant_id, device_id)` (UUID); upserted
  latest-snapshot table, not an append log. (Planner to confirm during schema design.)

**Per-Service Structure / Service Template Layout (D-11..D-14):**
- **D-11** — Per-service directory layout (flat domain-package; **supersedes README §9 Task 2's
  `cmd/`+`internal/{...}`**): `services/<name>/` with `main.go`, `config.go`, `go.mod`, `Dockerfile`,
  `api/` (`routes.go`, `middleware.go`, `<domain>_handler.go`), `<domain>/`
  (`entity.go`/`repository.go`/`service.go`), `db/`, `migrations/`.
- **D-12** — Wiring: pakacha `HandlerConfig` pattern — `main.go` builds each `*.Service`, assembles
  an `api.HandlerConfig`, `api.routes.go` mounts handlers from it. No global state, no DI framework.
- **D-13** — Domain package contract: every domain package exposes `entity.go`/`repository.go`/
  `service.go`; handlers live in `api/<domain>_handler.go`, never inside the domain package.
- **D-14** — Shared vs service-local code: cross-service libs (logger, auth/JWT, http utils, event
  envelope, S3/R2, NATS helpers) live in top-level `packages/`; a service may keep a service-local
  `pkg/` for single-service code. **Module boundary = researcher/planner decision; default Go
  workspace (`go.work`) with per-service modules.**

### Claude's Discretion (validated below — see Open Questions for any change)
- **D-08** — Partitioning scheme + automation (validated: monthly RANGE on `received_at`; pg_partman).
- **D-09** — DB topology + RLS boundary (validated: single PG16, two schemas, `SET LOCAL`).
- **D-10** — Tenant resolution + envelope home (validated: device-registry lookup; JSON struct in
  `packages/shared-events`; drop `shared-proto`).

### Deferred Ideas (OUT OF SCOPE)
None. The three delegated gray areas (D-08/09/10) are **in-scope Phase-0 defaults**, validated
here — not deferrals. Out-of-phase items: JT808 codec/ingest (Phase 1), sessions/online-state
(Phase 2), Debezium/NATS wiring (Phase 3), consumers + read APIs (Phase 4), commands/subscription/
notifications/BFFs (Phase 5).
</user_constraints>

<phase_requirements>
## Phase Requirements

| ID | Description | Research Support |
|----|-------------|------------------|
| TEN-01 | Every record/query scoped by `tenant_id`; no access without tenant context | `tenant_id` NOT NULL leading column on every table; sqlc queries take `tenant_id` as a param (compile-time enforcement); RLS backstop on read_model. See Architecture Pattern 3 + 4. |
| TEN-02 | `tenant_id` leads PK / first index on all telemetry + read-model tables | Composite PK `(tenant_id, <partition_key>, id)` (D-02); composite indexes leading with `tenant_id`. See Pattern 2. |
| TEN-03 | RBAC foundation: roles to users, gate API actions by role within a tenant | Thinnest-correct v1 shape: `users` + `roles` (or role enum column) tenant-scoped; role-check middleware on Chi. See Pattern 5 + RBAC section. |
| TEN-04 | Postgres RLS enforces tenant isolation on read-model/BFF schemas (defense-in-depth) | `read_model` schema with `ENABLE`+`FORCE ROW LEVEL SECURITY`, policies on `current_setting('app.tenant_id')`. See Pattern 4. |
| TEN-05 | Automated isolation test: two tenants sharing same `device_id` can't read each other's data | testcontainers-go Postgres; provision 2 tenants, shared device_id; assert tenant A's `SET LOCAL` session sees only A's rows. See Validation Architecture. |
| REF-01 | Store tenants/customers/fleets/vehicles/devices as tenant-scoped reference tables | UUIDv7 PK reference tables (D-03), all carrying `tenant_id` (except `tenants` itself = the root). See Pattern 1. |
| REF-02 | Device→vehicle, vehicle→fleet assignment within a tenant | FK columns `vehicles.fleet_id`, `devices.vehicle_id` (nullable, tenant-checked); hierarchy `tenants→customers→fleets→vehicles→devices`. See Pattern 1. |
| OBS-01 | Every service exposes `GET /health` and `GET /ready` | Service template: liveness `/health` (process up) + readiness `/ready` (pings pgxpool / NATS). See Pattern 6. |
| OBS-02 | Every service emits structured logs with correlation IDs | slog JSON handler + correlation-ID middleware injecting `X-Correlation-ID` into `slog.With` via context. See Pattern 7. |
</phase_requirements>

## Architectural Responsibility Map

| Capability | Primary Tier | Secondary Tier | Rationale |
|------------|-------------|----------------|-----------|
| Raw + normalized telemetry persistence | Database (`gateway` schema) | — | Single trusted writer; hot insert path; tenant_id-scoping only, no RLS overhead |
| Reference data (tenant/customer/fleet/vehicle/device) | Database (reference tables) | API/Backend (admin CRUD later) | Authoritative tenant hierarchy; read by gateway tenant-resolution + by BFFs |
| Tenant isolation enforcement | Database (RLS on `read_model`) | API/Backend (sqlc tenant param) | Defense-in-depth: app passes tenant param; DB refuses cross-tenant rows as backstop |
| Tenant resolution at ingest | API/Backend (gateway, Phase 1) | Database (`devices` lookup) | Device serial → `devices.tenant_id`; Phase 0 only builds the lookup *table*, not the lookup *code* |
| Event envelope contract | Shared package (`packages/shared-events`) | — | One Go struct, JSON-serialized; consumed by every Phase 4 consumer |
| Health/readiness + structured logging | API/Backend (service template) | — | Cross-cutting per-service concern; OBS-01/02 |
| Schema migration | Database (goose migrations) | API/Backend (migration runner) | Plain-SQL up/down; run via CLI/deploy step (not silently at app boot) |

## Standard Stack

> The entire stack is **locked** in `./.claude/CLAUDE.md`. Versions below were re-verified against
> `proxy.golang.org` and `github.com/sqlc-dev/sqlc` releases on 2026-06-20. **Do not propose
> alternatives** — only these are in scope.

### Core
| Library | Version | Purpose | Why Standard |
|---------|---------|---------|--------------|
| Go | 1.24+ (toolchain) | Implementation language | `[CITED: CLAUDE.md]` Spec mandate; pgx v5 supports Go 1.25+ |
| `github.com/go-chi/chi/v5` | v5.3.0 | HTTP routing for `/health`, `/ready`, future BFFs | `[VERIFIED: proxy.golang.org]` stdlib-native middleware; zero lock-in |
| PostgreSQL | 16.x | Gateway + read-model DB | `[CITED: CLAUDE.md]` logical replication for CDC (Phase 3); JSONB; partitioning |
| `github.com/jackc/pgx/v5` | v5.10.0 | Postgres driver + `pgxpool` | `[VERIFIED: proxy.golang.org]` native protocol; `CopyFrom`; JSONB codecs |
| sqlc | v1.31.1 | Typed Go from hand-written SQL | `[VERIFIED: github releases]` compile-time-checked SQL; `sql_package: "pgx/v5"` |
| `github.com/pressly/goose/v3` | v3.27.1 | Schema migrations (plain SQL up/down) | `[VERIFIED: proxy.golang.org]` embeddable via `go:embed`; CLI + library |
| `github.com/google/uuid` | v1.6.0 | UUIDv7 for reference/command PKs + envelope `event_id` | `[VERIFIED: proxy.golang.org]` `NewV7()` confirmed present in master |

### Supporting
| Library | Version | Purpose | When to Use |
|---------|---------|---------|-------------|
| `log/slog` | stdlib (Go 1.21+) | Structured JSON logging + correlation IDs | Every service (OBS-02) |
| `github.com/caarlos0/env/v11` | v11.4.1 | Env vars → typed config struct | Every service `config.go` `[VERIFIED: proxy.golang.org]` |
| `github.com/stretchr/testify` | v1.11.1 | Assertions/mocks in tests | Unit + integration tests `[VERIFIED: proxy.golang.org]` |
| `github.com/testcontainers/testcontainers-go` | v0.43.0 | Real Postgres in integration tests | TEN-05 isolation test, migration tests `[VERIFIED: proxy.golang.org]` |
| `github.com/nats-io/nats.go` (`jetstream` pkg) | v1.52.0 | NATS client (services that need it) | Only services consuming/publishing; **not** needed in Phase 0 except as a template seam `[VERIFIED: proxy.golang.org]` |
| pg_partman | 5.x (Postgres extension) | Declarative partition maintenance | Gateway DB partition automation (D-08) |

### Alternatives Considered
| Instead of | Could Use | Tradeoff |
|------------|-----------|----------|
| `go.work` multi-module | Single root module | Simpler tooling but couples every service's dependency graph; pakacha uses single-module but heitsi has 10+ services + shared packages → workspace wins (see D-14 resolution) |
| pg_partman | Hand-rolled goose/cron partition job | Fewer extensions but custom code to maintain + test; pg_partman's BGW removes the cron dependency for a solo operator (see D-08 resolution) |
| `bigint ... DEFAULT nextval(seq)` | `GENERATED ALWAYS AS IDENTITY` | Identity is cleaner syntactically but only fully supported on **partitioned** tables in PG17; explicit sequence is PG16/17-safe (see Open Question #1) |

**Installation:**
```bash
# Per-service module deps (run inside each services/<name>/)
go get github.com/go-chi/chi/v5@v5.3.0
go get github.com/jackc/pgx/v5@v5.10.0
go get github.com/pressly/goose/v3@v3.27.1
go get github.com/google/uuid@v1.6.0
go get github.com/caarlos0/env/v11@v11.4.1
go get github.com/stretchr/testify@v1.11.1
go get github.com/testcontainers/testcontainers-go@v0.43.0
# Dev tools (binaries)
go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1
go install github.com/pressly/goose/v3/cmd/goose@v3.27.1
# Postgres extension (in the gateway DB container)
#   pg_partman 5.x  (CREATE EXTENSION pg_partman; configure bgw in postgresql.conf)
```

**Version verification (performed this session):**
- `go-chi/chi/v5` → v5.3.0 (proxy.golang.org)
- `jackc/pgx/v5` → v5.10.0 (proxy.golang.org)
- `pressly/goose/v3` → v3.27.1 (proxy.golang.org)
- `google/uuid` → v1.6.0, `NewV7()` present (proxy.golang.org + master source)
- `caarlos0/env/v11` → v11.4.1 (proxy.golang.org)
- `nats-io/nats.go` → v1.52.0 (proxy.golang.org)
- `stretchr/testify` → v1.11.1 (proxy.golang.org)
- `testcontainers/testcontainers-go` → v0.43.0 (proxy.golang.org)
- `sqlc` → v1.31.1 (github releases)

## Package Legitimacy Audit

> The automated `package-legitimacy check` seam supports only npm/PyPI/crates, not Go modules.
> Each Go module below was instead verified directly against `proxy.golang.org` (the authoritative
> Go module registry) and corroborated against `./.claude/CLAUDE.md`'s locked, already-vetted stack.
> All are long-established, widely-adopted modules from the locked stack.

| Package | Registry | Source Repo | Verdict | Disposition |
|---------|----------|-------------|---------|-------------|
| `github.com/go-chi/chi/v5` | proxy.golang.org | github.com/go-chi/chi | OK | Approved (locked) |
| `github.com/jackc/pgx/v5` | proxy.golang.org | github.com/jackc/pgx | OK | Approved (locked) |
| `github.com/pressly/goose/v3` | proxy.golang.org | github.com/pressly/goose | OK | Approved (locked) |
| `github.com/google/uuid` | proxy.golang.org | github.com/google/uuid | OK | Approved (locked) |
| `github.com/caarlos0/env/v11` | proxy.golang.org | github.com/caarlos0/env | OK | Approved (locked) |
| `github.com/nats-io/nats.go` | proxy.golang.org | github.com/nats-io/nats.go | OK | Approved (locked) |
| `github.com/stretchr/testify` | proxy.golang.org | github.com/stretchr/testify | OK | Approved (locked) |
| `github.com/testcontainers/testcontainers-go` | proxy.golang.org | github.com/testcontainers/testcontainers-go | OK | Approved (locked) |
| sqlc (CLI) | github.com/sqlc-dev/sqlc | github.com/sqlc-dev/sqlc | OK | Approved (locked) |
| pg_partman | github.com/pgpartman/pg_partman | github.com/pgpartman/pg_partman | OK | Approved (mature PG extension) |

**Packages removed due to [SLOP] verdict:** none
**Packages flagged as suspicious [SUS]:** none

## Architecture Patterns

### System Architecture Diagram

Phase 0 builds *structures* (boxes), not the *flows* between them. The diagram shows what exists
after Phase 0 and the seams later phases plug into (dashed = built later).

```text
                         ┌──────────────────────────────────────────┐
                         │            heitsi monorepo                │
                         │  go.work ── per-service go.mod modules    │
                         └──────────────────────────────────────────┘
                                          │
        ┌─────────────────────────────────┼─────────────────────────────────┐
        ▼                                 ▼                                   ▼
  packages/                         services/<name>/                   infrastructure/
  ├ shared-events  ──(import)──►    main.go (composition root)         ├ docker/ (compose)
  │  (envelope                      ├ config.go (caarlos0/env)         ├ postgres/ (init.sql,
  │   Go struct,                    ├ api/ routes·middleware·handlers  │   wal_level=logical,
  │   JSON)                         ├ <domain>/ entity·repo·service    │   pg_partman)
  ├ shared-config                   ├ db/ (pgxpool, migration runner)  └ k8s/ (later)
  └ shared-logger ──(import)──►     └ migrations/ (goose *.sql)
     (slog + corr-id)                        │
                                             ▼
                              ┌──────────────────────────────────┐
                              │   PostgreSQL 16 (single instance) │
                              │                                   │
                              │  schema: gateway                  │
                              │   reference tables (UUIDv7 PK):   │
                              │    tenants→customers→fleets→      │
                              │    vehicles→devices               │
                              │   telemetry tables (PARTITION BY  │
                              │    RANGE(received_at), PK         │
                              │    (tenant_id,received_at,id)):   │
                              │    device_raw_message,            │
                              │    device_position_event, ...     │
                              │   command/session (UUIDv7 PK)     │
                              │   ── tenant_id scoping, NO RLS    │
                              │   ── pg_partman maintains parts   │
                              │                                   │
                              │  schema: read_model               │
                              │   ── RLS ENABLED + FORCED         │
                              │   ── policies on                  │
                              │      current_setting('app.tenant')│
                              └──────────────────────────────────┘
                                             ▲
                                             │  SET LOCAL app.tenant_id (per pgx tx)
                              ┌──────────────┴───────────────┐
                              │  TEN-05 isolation test        │
                              │  (testcontainers-go Postgres) │
                              └───────────────────────────────┘
            - - - - - - - - - built later - - - - - - - - - -
            Gateway codec (P1) → Debezium (P3) → NATS JetStream (P3) → consumers (P4)
```

### Recommended Project Structure
```text
heitsi/
├── go.work                      # workspace: ./packages/* + ./services/*
├── apps/                        # SvelteKit/Flutter (created empty/later; v2)
│   ├── admin-portal/
│   ├── customer-portal/
│   └── mobile-app/
├── services/
│   └── <name>/                  # one Go module each (the template)
│       ├── go.mod
│       ├── main.go              # composition root (D-11/D-12)
│       ├── config.go            # caarlos0/env struct + helpers
│       ├── Dockerfile           # multi-stage → distroless/static
│       ├── api/
│       │   ├── routes.go        # Handler(*HandlerConfig) http.Handler (Chi)
│       │   ├── middleware.go    # correlation-id, tenant-context, (auth later)
│       │   └── health_handler.go
│       ├── <domain>/            # entity.go / repository.go / service.go (D-13)
│       ├── db/                  # pgxpool setup, migration runner, sqlc output
│       │   ├── pool.go
│       │   ├── migrate.go
│       │   └── sqlc/            # generated; querier wrapped in repository.go
│       ├── migrations/          # goose plain-SQL up/down (embedded via go:embed)
│       ├── queries/             # *.sql for sqlc
│       └── sqlc.yaml
├── packages/
│   ├── shared-events/           # go.mod; envelope struct (was shared-proto)
│   ├── shared-config/           # go.mod; common env helpers (optional)
│   └── shared-logger/           # go.mod; slog handler + correlation-id ctx helpers
├── infrastructure/
│   ├── docker/                  # docker-compose.yml (postgres + pg_partman)
│   ├── postgres/                # init scripts: schemas, extensions, wal_level
│   ├── debezium/                # placeholder (Phase 3)
│   └── nats/                    # placeholder (Phase 3)
└── docs/
```

> The **gateway service** is the natural owner of the gateway-DB migrations in Phase 0 (it's the
> single trusted writer). The TEN-05 isolation test can live either in the gateway service's test
> suite or in a dedicated `services/<gateway>/...` integration test package. Planner to decide.

### Pattern 1: Tenant-scoped reference hierarchy (REF-01/REF-02)
**What:** Five reference tables with UUIDv7 PKs (D-03), every non-root table carrying a NOT NULL
`tenant_id`, FK chains expressing the hierarchy.
**When to use:** All reference data this phase.
**Example:**
```sql
-- Source: derived from README §4 intro + D-03/D-10; standard PG DDL
CREATE TABLE gateway.tenants (
    id          uuid PRIMARY KEY,              -- UUIDv7 generated in Go
    name        text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE gateway.customers (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES gateway.tenants(id),
    name        text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE gateway.fleets (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES gateway.tenants(id),
    customer_id uuid NOT NULL REFERENCES gateway.customers(id),
    name        text NOT NULL
);
CREATE TABLE gateway.vehicles (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES gateway.tenants(id),
    fleet_id    uuid REFERENCES gateway.fleets(id),     -- REF-02 vehicle→fleet
    plate       text
);
CREATE TABLE gateway.devices (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES gateway.tenants(id),
    vehicle_id  uuid REFERENCES gateway.vehicles(id),   -- REF-02 device→vehicle
    serial      text NOT NULL,                          -- D-10 ingest lookup key
    UNIQUE (tenant_id, serial)
);
-- Tenant-leading composite indexes (TEN-02):
CREATE INDEX ON gateway.customers (tenant_id, id);
CREATE INDEX ON gateway.devices   (tenant_id, serial);   -- registry lookup at ingest
```
> **Tenant-boundary check on assignment (REF-02):** enforce that a `vehicle.fleet_id` and a
> `device.vehicle_id` reference rows in the *same tenant*. A plain FK can't express this; use a
> composite FK on `(tenant_id, id)` or an app-layer/`CHECK`-via-trigger guard. Recommended:
> add `UNIQUE (id, tenant_id)` on parents and a **composite FK** `(vehicle_id, tenant_id) REFERENCES
> vehicles(id, tenant_id)` so cross-tenant assignment is impossible at the DB level. `[ASSUMED]`

### Pattern 2: Time-partitioned telemetry table with composite PK (D-01/D-02, TEN-02)
**What:** RANGE-partitioned parent on `received_at`, composite PK `(tenant_id, received_at, id)`,
`id` from an explicit sequence (PG16/17-safe — see Open Question #1).
**When to use:** `device_raw_message`, `device_position_event` (D-08 high-volume two). Alarm/status:
see Open Question #2.
**Example:**
```sql
-- Source: PostgreSQL partitioning docs + composite-PK rule (postgresql.org)
CREATE SEQUENCE gateway.device_position_event_id_seq AS bigint;

CREATE TABLE gateway.device_position_event (
    id           bigint      NOT NULL DEFAULT nextval('gateway.device_position_event_id_seq'),
    tenant_id    uuid        NOT NULL,
    device_id    uuid        NOT NULL,
    vehicle_id   uuid,
    latitude     double precision,
    longitude    double precision,
    -- ... (README §4.2 fields) ...
    gps_time     timestamptz,
    received_at  timestamptz NOT NULL,        -- partition key (server receive time)
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, received_at, id)  -- partition key MUST be in PK
) PARTITION BY RANGE (received_at);

-- tenant-leading query index (TEN-02), e.g. latest-by-device:
CREATE INDEX ON gateway.device_position_event (tenant_id, device_id, received_at DESC);
```
> **Why explicit sequence, not `GENERATED ALWAYS AS IDENTITY`:** full identity support on
> *partitioned* tables (shared sequence across partitions) landed in **PostgreSQL 17**; on PG16 the
> behavior is limited/ambiguous. An explicit `CREATE SEQUENCE` + `DEFAULT nextval()` gives identical
> bigint-PK semantics and is portable across PG16/17. `[VERIFIED: depesz PG17 commit writeup +
> postgresql.org]` Reference tables (non-partitioned) may still use `GENERATED ALWAYS AS IDENTITY`
> if they ever need a bigint — but D-03 makes those UUIDv7, so this only applies to telemetry tables.

### Pattern 3: tenant_id as a mandatory sqlc query parameter (TEN-01)
**What:** Every sqlc query that touches a tenant-scoped table takes `tenant_id` as an argument; a
query that omits it won't compile against the generated method signature.
**When to use:** All repository methods.
**Example:**
```sql
-- queries/device.sql  → sqlc generates GetDeviceBySerial(ctx, tenantID, serial)
-- name: GetDeviceBySerial :one
SELECT * FROM gateway.devices
WHERE tenant_id = $1 AND serial = $2;
```
```yaml
# sqlc.yaml
version: "2"
sql:
  - engine: postgresql
    schema: "migrations"
    queries: "queries"
    gen:
      go:
        package: "sqlc"
        out: "db/sqlc"
        sql_package: "pgx/v5"
```

### Pattern 4: RLS on read_model with SET LOCAL per pgx transaction (TEN-04, D-09)
**What:** `read_model` schema tables get `ENABLE ROW LEVEL SECURITY` + `FORCE ROW LEVEL SECURITY`
(so even the table owner is policed) and a policy keyed on a session GUC. Tenant context is set
per-transaction with `SET LOCAL`, which auto-resets at commit/rollback — safe with pooled conns.
**When to use:** read_model schema (Phase 4 fills it; Phase 0 proves the mechanism + the test).
**Example:**
```sql
-- Source: PG docs + multi-tenant RLS guides (dev.to, oneuptime)
ALTER TABLE read_model.vehicle_latest_location ENABLE ROW LEVEL SECURITY;
ALTER TABLE read_model.vehicle_latest_location FORCE  ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON read_model.vehicle_latest_location
    USING (tenant_id = current_setting('app.tenant_id')::uuid);
```
```go
// pgx: tenant context is per-transaction, never on a raw pooled conn
// Source: pgx v5 + RLS SET LOCAL pattern
func WithTenant(ctx context.Context, pool *pgxpool.Pool, tenantID uuid.UUID,
    fn func(pgx.Tx) error) error {
    tx, err := pool.Begin(ctx)
    if err != nil { return err }
    defer tx.Rollback(ctx)
    // set_config(..., true) == SET LOCAL: scoped to this tx only
    if _, err := tx.Exec(ctx,
        "SELECT set_config('app.tenant_id', $1, true)", tenantID.String()); err != nil {
        return err
    }
    if err := fn(tx); err != nil { return err }
    return tx.Commit(ctx)
}
```
> **Pooling rule:** RLS via `SET LOCAL` is only safe with *transaction-scoped* setting. Never `SET`
> (session-level) `app.tenant_id` on a connection you return to the pool — the next borrower would
> inherit it. `set_config(key, val, true)` and `SET LOCAL` are equivalent and both tx-scoped.
> `[VERIFIED: multiple RLS guides + PG docs]`
> **Gateway schema gets NO RLS** (D-09): it's the single trusted writer on the hot insert path;
> `tenant_id`-scoping in queries is sufficient and avoids per-row policy overhead.

### Pattern 5: Thinnest-correct RBAC foundation (TEN-03)
**What:** A `users` table (tenant-scoped) + a role, and a Chi middleware that gates actions by role
within the tenant. For a *foundation* phase, do NOT build a full permissions matrix.
**When to use:** This phase establishes the shape; real enforcement grows in Phase 5 (BFFs).
**Example:**
```sql
CREATE TABLE gateway.users (
    id         uuid PRIMARY KEY,                          -- UUIDv7
    tenant_id  uuid NOT NULL REFERENCES gateway.tenants(id),
    email      text NOT NULL,
    role       text NOT NULL DEFAULT 'viewer',            -- enum-like: owner|admin|operator|viewer
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, email)
);
```
> **Thinnest v1 = a `role` enum column on `users`**, not a normalized `roles`/`permissions`/
> `role_permissions` graph. pakacha's reference uses exactly this (a `role` string + an
> `AdminMiddleware` checking it). A role-gating Chi middleware (`RequireRole("admin")`) reading the
> role from request context (populated from the validated token/claim later) is the correct
> foundation. Defer fine-grained permissions to when a real BFF needs them. `[ASSUMED]` (confirm the
> exact role set with the user during planning.)

### Pattern 6: Health vs readiness split (OBS-01)
**What:** `/health` = liveness (process is up, returns 200 unconditionally). `/ready` = readiness
(checks pgxpool `Ping` and, where the service uses NATS, the JetStream connection); returns 503 if a
dependency is down.
**Example:**
```go
// api/health_handler.go
func (h *HandlerConfig) Health(w http.ResponseWriter, r *http.Request) {
    writeJSON(w, http.StatusOK, map[string]string{"status": "alive"})
}
func (h *HandlerConfig) Ready(w http.ResponseWriter, r *http.Request) {
    ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
    defer cancel()
    if err := h.Pool.Ping(ctx); err != nil {
        writeJSON(w, http.StatusServiceUnavailable, map[string]string{"db": "down"})
        return
    }
    writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}
```

### Pattern 7: slog + correlation-ID middleware (OBS-02)
**What:** A JSON `slog.Handler` at the root; Chi middleware that reads/generates an
`X-Correlation-ID`, stores a request-scoped logger in context via `slog.With`, and every handler
logs through `LoggerFromContext(ctx)`.
**Example:**
```go
// api/middleware.go
func CorrelationID(base *slog.Logger) func(http.Handler) http.Handler {
    return func(next http.Handler) http.Handler {
        return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
            cid := r.Header.Get("X-Correlation-ID")
            if cid == "" { cid = uuid.NewString() }
            w.Header().Set("X-Correlation-ID", cid)
            l := base.With("correlation_id", cid, "path", r.URL.Path)
            ctx := context.WithValue(r.Context(), loggerKey{}, l)
            next.ServeHTTP(w, r.WithContext(ctx))
        })
    }
}
```
> Live in `packages/shared-logger` so every service reuses one implementation. `chi/middleware`
> also ships a `RequestID` middleware you can layer; prefer the project's own correlation-id so the
> header name and slog field are consistent platform-wide.

### Anti-Patterns to Avoid
- **Carrying pakacha's libraries forward:** pakacha uses zerolog + GORM + httprouter + viper. heitsi
  is slog + pgx/sqlc + Chi + caarlos0/env. **Adopt pakacha's *structure* (D-11/12/13), reject its
  *deps*.** `[CITED: CONTEXT.md D-11]`
- **`GENERATED ALWAYS AS IDENTITY` on partitioned tables under PG16:** use explicit sequences.
- **Session-level `SET app.tenant_id` on a pooled connection:** leaks tenant context across borrows;
  always `SET LOCAL` / `set_config(..., true)` inside a transaction.
- **RLS on the gateway hot-insert path:** unnecessary overhead; gateway is single trusted writer
  with `tenant_id`-scoping (D-09).
- **Running migrations silently at app boot in multi-instance deploys:** race on concurrent starts;
  prefer an explicit CLI/deploy migration step (boot-time acceptable for single-instance dev).
- **A normalized RBAC permission graph in Phase 0:** over-engineering a foundation; a `role` column
  + role-gating middleware is the correct thin shape.
- **Forgetting the partition key in a PK/unique constraint:** Postgres errors `unique constraint on
  partitioned table must include all partitioning columns`.

## Don't Hand-Roll

| Problem | Don't Build | Use Instead | Why |
|---------|-------------|-------------|-----|
| Partition creation/retention | A bespoke "create next month's partition" cron in Go | **pg_partman** (`create_parent` + BGW) | Edge cases: default partition, retention, premake, DST/month boundaries; pg_partman's BGW removes the external scheduler for self-hosted PG (D-08) |
| UUIDv7 generation | Custom time-ordered UUID encoder | `github.com/google/uuid` `NewV7()` | RFC 9562 correctness; already locked (D-06) |
| Tenant isolation enforcement | Manual `WHERE tenant_id=` audited by hand only | RLS (`FORCE`) on read_model **+** sqlc tenant params | Defense-in-depth; DB refuses cross-tenant rows even on an app bug (TEN-04) |
| Cross-module local dev wiring | `replace ../packages/...` directives in every go.mod | **`go.work`** workspace | Keeps go.mod files clean/commit-ready; no publish-to-test loop (D-14) |
| SQL query type safety | Reflection-based ORM or string-concatenated SQL | **sqlc** | Compile-time-checked SQL; tenant param can't be silently dropped |
| Migration ordering/versioning | A hand-maintained list of `ALTER`s | **goose** plain-SQL up/down | Versioned, embeddable, reversible |
| Structured logging | A custom JSON log formatter | **`log/slog`** JSON handler | Stdlib, converged standard; correlation IDs via `With` |

**Key insight:** In multi-tenant Postgres, the two things most often hand-rolled and most often
wrong are (a) partition lifecycle and (b) tenant isolation. Delegate (a) to pg_partman and (b) to
RLS-as-backstop + compile-checked tenant params — both reduce the surface where a solo developer's
bug becomes a cross-tenant data leak.

## Common Pitfalls

### Pitfall 1: Identity column on a PG16 partitioned table
**What goes wrong:** Declaring `id bigint GENERATED ALWAYS AS IDENTITY` on a `PARTITION BY RANGE`
parent under PG16 yields surprising/limited sequence behavior (full shared-sequence support is a
PG17 feature).
**Why it happens:** The feature landed in PG17 (Eisentraut, Jan 2024); PG16 docs don't loudly forbid
it, so it's easy to assume it works.
**How to avoid:** Use an explicit `CREATE SEQUENCE ... ; id bigint DEFAULT nextval(...)`. Portable
across PG16/17; identical bigint-PK semantics.
**Warning signs:** Migrations succeed on PG17 dev but behave differently on a PG16 target; insert
errors about identity on partitions.

### Pitfall 2: Partition key absent from the primary key
**What goes wrong:** `CREATE TABLE ... PARTITION BY RANGE(received_at)` with `PRIMARY KEY (tenant_id,
id)` fails: *unique constraint on partitioned table must include all partitioning columns*.
**Why it happens:** Postgres can only enforce uniqueness per-partition, so the partition key must be
in every unique/PK constraint.
**How to avoid:** PK = `(tenant_id, received_at, id)` (D-02 already encodes this).
**Warning signs:** Migration fails at `CREATE TABLE` of the first partitioned table.

### Pitfall 3: Tenant context leaking across pooled connections
**What goes wrong:** Setting `app.tenant_id` at session scope leaves it on the connection when it
returns to the pgxpool; the next request (possibly another tenant) inherits it → cross-tenant read.
**Why it happens:** Conflating session and transaction scope.
**How to avoid:** Only ever `SET LOCAL` / `set_config(key,val,true)` inside an explicit transaction;
wrap every tenant-scoped DB op in the `WithTenant` helper (Pattern 4).
**Warning signs:** TEN-05 test passes single-threaded but flakes under concurrency; occasional
wrong-tenant rows.

### Pitfall 4: FORCE missing → owner bypasses RLS
**What goes wrong:** `ENABLE ROW LEVEL SECURITY` alone does not police the table *owner* (the role
the app usually connects as), so RLS silently does nothing for the app.
**Why it happens:** RLS only applies to non-owner roles unless forced.
**How to avoid:** Always `ALTER TABLE ... FORCE ROW LEVEL SECURITY` on read_model tables. The TEN-05
test must connect as the same role the app uses (not a superuser/owner that bypasses RLS).
**Warning signs:** TEN-05 test reads cross-tenant rows even though policies exist.

### Pitfall 5: Two schemas vs Debezium publication scoping (forward-looking, Phase 3)
**What goes wrong:** Choosing schema separation now could complicate Debezium publication/filtering
later if not anticipated.
**Why it happens:** Debezium captures from publications scoped by table; schema choice affects the
`table.include.list` / publication definition.
**How to avoid:** Two schemas in one DB is **compatible** with Debezium — it captures from the
`gateway` schema's event tables via a publication; `read_model` is downstream and not captured.
Keep CDC-captured tables in `gateway`. A single instance (not separate DBs) keeps one replication
slot/publication, which is simpler for a solo operator. `[ASSUMED — confirm during Phase 3 spike]`

## Code Examples

### Composition root wiring (D-11/D-12, from pakacha structure on heitsi stack)
```go
// services/<name>/main.go  (slog/pgx, NOT zerolog/gorm)
func main() {
    cfg := MustLoadConfig()                         // caarlos0/env
    logger := sharedlogger.New(cfg.LogLevel)        // slog JSON handler
    pool := db.MustPool(ctx, cfg.DatabaseURL)       // pgxpool
    defer pool.Close()

    deviceRepo := device.NewRepository(pool)        // wraps sqlc querier
    deviceSvc  := device.NewService(deviceRepo)

    router := api.Handler(&api.HandlerConfig{        // D-12 HandlerConfig
        Logger:        logger,
        Pool:          pool,
        DeviceService: deviceSvc,
    })
    http.ListenAndServe(":"+cfg.Port, router)
}
```

### Embedded goose migrations, run explicitly (multi-schema gateway DB)
```go
// db/migrate.go
//go:embed migrations/*.sql
var migrationsFS embed.FS

func Migrate(ctx context.Context, db *sql.DB) error {
    goose.SetBaseFS(migrationsFS)
    if err := goose.SetDialect("postgres"); err != nil { return err }
    return goose.Up(db, "migrations")        // run via CLI/deploy step, not silent boot in prod
}
```
```sql
-- migrations/00001_schemas_and_extensions.sql
-- +goose Up
CREATE SCHEMA IF NOT EXISTS gateway;
CREATE SCHEMA IF NOT EXISTS read_model;
CREATE EXTENSION IF NOT EXISTS pg_partman SCHEMA gateway;  -- or a dedicated partman schema
-- +goose Down
DROP SCHEMA IF EXISTS read_model CASCADE;
DROP SCHEMA IF EXISTS gateway CASCADE;
```
> Multi-schema: schema-qualify all DDL (`gateway.device_position_event`) inside migrations, or `SET
> search_path` at the top of a migration. Keep the goose version table explicit (e.g.
> `public.goose_db_version` or a dedicated `migrations` schema) so it isn't dropped with `gateway`.

### Shared event envelope (D-05/D-10, packages/shared-events)
```go
// packages/shared-events/envelope.go
package events

type Envelope struct {
    EventID        uuid.UUID       `json:"event_id"`        // UUIDv7 (D-05)
    EventType      string          `json:"event_type"`      // e.g. "telemetry.position.created"
    TenantID       uuid.UUID       `json:"tenant_id"`
    DeviceID       uuid.UUID       `json:"device_id"`
    VehicleID      *uuid.UUID      `json:"vehicle_id,omitempty"`
    SourceTable    string          `json:"source_table"`
    SourceRecordID string          `json:"source_record_id"` // string: bigint or uuid PKs
    OccurredAt     time.Time       `json:"occurred_at"`
    PublishedAt    time.Time       `json:"published_at"`
    SchemaVersion  int             `json:"schema_version"`
    Payload        json.RawMessage `json:"payload"`
}
```
> **JSON-only is sufficient** (D-10): Debezium/CDC carries JSON, NATS messages are bytes, consumers
> `json.Unmarshal`. `buf`/protobuf is marked optional-only in CLAUDE.md and adds a build toolchain
> no current requirement needs. **Recommendation: rename `packages/shared-proto` →
> `packages/shared-events`; do not create a protobuf package now.** Revisit only if a future gRPC
> service appears. `source_record_id` is a **string** so it can hold either a bigint (telemetry) or
> a UUID (command) PK uniformly. `[ASSUMED — confirm string-typed source_record_id with planner]`

## State of the Art

| Old Approach | Current Approach | When Changed | Impact |
|--------------|------------------|--------------|--------|
| `replace` directives for local multi-module | `go.work` workspace | Go 1.18 (2022) | Clean commit-ready go.mod across services |
| `database/sql` + manual scanning | pgx v5 native + sqlc codegen | pgx v5 era | Faster, compile-checked queries |
| Manual partition cron scripts | pg_partman + BGW | pg_partman 4/5 | No external scheduler needed self-hosted |
| Identity disallowed on partitioned tables | Identity supported on partitioned tables | **PostgreSQL 17** | On PG16 still use explicit sequences |
| zerolog/zap | `log/slog` (stdlib) | Go 1.21 (2023) | Ecosystem converged; no logging dep in shared pkgs |

**Deprecated/outdated:**
- Legacy `nc.JetStream()` API → use the `nats.go/jetstream` package (relevant Phase 3, not Phase 0).
- `GENERATED ALWAYS AS IDENTITY` as the default for partitioned-table PKs under PG16 → explicit
  sequence.

## Assumptions Log

| # | Claim | Section | Risk if Wrong |
|---|-------|---------|---------------|
| A1 | Composite FK `(id, tenant_id)` is the cleanest DB-level guard against cross-tenant assignment | Pattern 1 | If user prefers app-layer checks only, REF-02 enforcement moves to service layer; low risk |
| A2 | Thinnest-correct RBAC = a `role` enum column + role-gating middleware (no permission graph) | Pattern 5 | If finer RBAC is wanted in v1, schema needs `roles`/`permissions` tables; medium — confirm role set |
| A3 | JSON-only envelope is sufficient; `shared-proto` should be dropped/renamed to `shared-events` | Code Examples | If a near-term gRPC need exists, protobuf package must stay; low (CLAUDE.md marks proto optional) |
| A4 | `source_record_id` typed as string to hold bigint-or-uuid PKs uniformly | Code Examples | If consumers need typed IDs, envelope shape changes; low |
| A5 | Two schemas in one PG instance is compatible with Phase-3 Debezium publication scoping | Pitfall 5 | If Debezium needs separate DBs, topology changes; resolved by Phase-3 spike, not Phase 0 |
| A6 | pg_partman (with BGW) over a hand-rolled cron job is the right call for a solo operator | D-08 / Don't Hand-Roll | If self-hosting can't load the extension, fall back to a goose-managed maintenance migration; low |
| A7 | Alarm/status tables stay **unpartitioned** in v1 (lower volume than raw/position) | Open Question #2 | If alarm volume is high, retrofitting partitioning later is a rewrite; medium — confirm expected volumes |
| A8 | Migrations run via explicit CLI/deploy step (boot-time only acceptable for single-instance dev) | Pattern, Code Examples | If always single-instance, boot-time is fine; low |

## Open Questions

1. **Identity vs explicit sequence for partitioned-telemetry PKs (PG16 vs PG17).**
   - What we know: Full identity-on-partitioned-table support is a PostgreSQL 17 feature; PG16 docs
     don't explicitly forbid it but behavior is limited. CLAUDE.md says "Postgres 16 (or 17)".
   - What's unclear: The exact PG version the project will deploy on.
   - Recommendation: Use **explicit `CREATE SEQUENCE` + `DEFAULT nextval()`** for all partitioned
     telemetry tables (portable PG16/17). Keep `GENERATED ... AS IDENTITY` only as an option for
     non-partitioned tables (none needed since reference PKs are UUIDv7). A 30-minute spike on the
     chosen PG image confirms before locking the first migration.

2. **Do `device_alarm_event` / `device_status_event` need partitioning in v1? (D-08)**
   - What we know: D-08 scopes partitioning to the two highest-volume tables (raw + position).
   - What's unclear: Expected alarm/status event rates for the target fleet size.
   - Recommendation: Leave alarm/status/ai/video **unpartitioned** in v1 (simpler, still
     `tenant_id`-leading), but design their DDL so adding partitioning later is a contained
     migration (keep a `received_at` column + composite-PK-ready shape). Confirm expected volumes
     with the user; if alarms are high-cardinality, partition them too from day one to avoid a
     rewrite.

3. **`go.work` committed or gitignored?**
   - What we know: `go.work` is an opt-in local-dev coordinator; teams differ on committing it.
   - Recommendation: For a solo monorepo, **commit `go.work`** (single source of truth for which
     modules participate); gitignore `go.work.sum` if it churns. Per-service CI builds each module
     independently (so they must still build without the workspace).

4. **Where does the gateway-DB migration set + TEN-05 test live?**
   - Recommendation: Migrations owned by the gateway service (single trusted writer); TEN-05
     isolation test as an integration test in that service's suite using testcontainers-go. Planner
     to confirm the exact package home.

## Environment Availability

| Dependency | Required By | Available | Version | Fallback |
|------------|------------|-----------|---------|----------|
| Go toolchain | All services + tests | ✓ (assumed dev machine) | 1.24+ required | none — blocking; install if missing |
| Docker | testcontainers-go (TEN-05, migration tests), local Postgres | needs verification on dev/CI host | — | none for testcontainers; could point tests at an external PG but loses isolation |
| PostgreSQL 16 (+ pg_partman) | gateway/read-model schema, partition automation | provided via Docker image | 16.x + pg_partman 5.x | partman image variant or `CREATE EXTENSION` on a partman-enabled image |
| sqlc CLI | code generation | install via `go install` | v1.31.1 | commit generated code so non-dev builds don't need it |
| goose CLI | migration apply (CLI path) | install via `go install` | v3.27.1 | embedded library path covers app-side; CLI optional |

**Missing dependencies with no fallback:** Docker (for testcontainers-driven TEN-05 + integration
tests) — the planner should add an early verification/setup task confirming Docker is available on
dev and CI hosts. The Postgres image used must include **pg_partman** (use a partman-enabled image,
e.g. a `*-partman` tag or a custom Dockerfile, and `wal_level=logical` for forward-compat with
Phase 3 even though CDC isn't wired here).

**Missing dependencies with fallback:** sqlc/goose CLIs (commit generated code + use the embedded
goose library so non-dev builds don't require the binaries).

## Validation Architecture

### Test Framework
| Property | Value |
|----------|-------|
| Framework | Go `testing` (stdlib) + `stretchr/testify` v1.11.1 + `testcontainers/testcontainers-go` v0.43.0 |
| Config file | none — Go test discovery; testcontainers spins ephemeral Postgres |
| Quick run command | `go test ./... -short` (skips containerized integration tests) |
| Full suite command | `go test ./...` (or per-module under `go.work`: `go test ./services/... ./packages/...`) |

### Phase Requirements → Test Map
| Req ID | Behavior | Test Type | Automated Command | File Exists? |
|--------|----------|-----------|-------------------|-------------|
| TEN-05 | Two tenants, shared device_id, neither reads the other's rows | integration | `go test ./services/<gateway>/... -run TestTenantIsolation` | ❌ Wave 0 |
| TEN-04 | RLS `FORCE` blocks cross-tenant SELECT under a wrong `app.tenant_id` | integration | `go test ./services/<gateway>/... -run TestRLS` | ❌ Wave 0 |
| TEN-02 | Every telemetry/read-model table has `tenant_id` as leading PK/index column | integration (schema introspection) | `go test ./services/<gateway>/... -run TestSchemaTenantLeading` | ❌ Wave 0 |
| TEN-01 | Repository methods require a tenant param (compile-time) + reject missing context | unit | `go test ./services/<gateway>/<domain>/... -run TestTenantScoped` | ❌ Wave 0 |
| REF-01/02 | Reference tables exist; device→vehicle→fleet assignment within a tenant; cross-tenant assignment rejected | integration | `go test ./services/<gateway>/... -run TestReferenceHierarchy` | ❌ Wave 0 |
| TEN-02 (partition) | Partitioned tables created; insert routes to correct monthly partition; PK includes partition key | integration | `go test ./services/<gateway>/... -run TestPartitioning` | ❌ Wave 0 |
| OBS-01 | `GET /health` → 200; `GET /ready` → 200 when DB up, 503 when down | unit/integration | `go test ./services/<gateway>/api/... -run TestHealthReady` | ❌ Wave 0 |
| OBS-02 | Logs are JSON and carry a correlation_id propagated from the request header | unit | `go test ./packages/shared-logger/... -run TestCorrelationID` | ❌ Wave 0 |
| TEN-03 | Role-gating middleware allows/denies by role within a tenant | unit | `go test ./services/<gateway>/api/... -run TestRequireRole` | ❌ Wave 0 |

### TEN-05 cross-tenant isolation test — concrete structure
```go
// Source: testcontainers-go Postgres module + RLS SET LOCAL pattern
func TestTenantIsolation(t *testing.T) {
    ctx := context.Background()
    // 1. start ephemeral Postgres (pg16 + pg_partman image), run goose Up
    pg := startPostgres(t, ctx)               // testcontainers
    pool := connect(t, ctx, pg)               // connect as the *app* role (NOT owner/superuser)
    runMigrations(t, pool)

    // 2. provision two tenants that share the same external device_id/serial
    tA, tB := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
    seedTenantWithDevice(t, pool, tA, "MC105-SHARED-SERIAL")
    seedTenantWithDevice(t, pool, tB, "MC105-SHARED-SERIAL")
    seedReadModelRow(t, pool, tA, /* a vehicle_latest_location row */)
    seedReadModelRow(t, pool, tB, /* a different row */)

    // 3. as tenant A, assert only A's rows are visible (read_model, RLS path)
    rowsA := selectAsTenant(t, pool, tA)      // WithTenant: SET LOCAL app.tenant_id
    require.True(t, allBelongTo(rowsA, tA))
    require.False(t, anyBelongTo(rowsA, tB))  // <-- core isolation assertion

    // 4. as tenant B, symmetric assertion
    rowsB := selectAsTenant(t, pool, tB)
    require.False(t, anyBelongTo(rowsB, tA))

    // 5. negative: attempt cross-tenant read by querying A's id under B's context → 0 rows
    require.Empty(t, selectSpecificIDAsTenant(t, pool, tB, rowsA[0].ID))
}
```
> The test must connect as the **non-owner application role** (RLS `FORCE` polices owners too, but
> superusers/`BYPASSRLS` roles ignore RLS — so the test role must be an ordinary role). It exercises
> both layers: tenant-leading indexes (gateway path, scoping in the query) and RLS (read_model path,
> policy on `current_setting`).

### Sampling Rate
- **Per task commit:** `go test ./<changed-module>/... -short` (unit tests, no containers).
- **Per wave merge:** `go test ./...` (full suite incl. testcontainers integration tests).
- **Phase gate:** full suite green + all 5 ROADMAP success criteria demonstrably tested before
  `/gsd-verify-work`.

### Wave 0 Gaps
- [ ] `services/<gateway>/internal_test/isolation_test.go` — TEN-05 + TEN-04 (testcontainers harness)
- [ ] `services/<gateway>/internal_test/schema_test.go` — TEN-02 schema introspection + partitioning
- [ ] `services/<gateway>/internal_test/reference_test.go` — REF-01/02 hierarchy + cross-tenant guard
- [ ] `services/<gateway>/api/health_test.go` — OBS-01
- [ ] `packages/shared-logger/correlation_test.go` — OBS-02
- [ ] shared test helper: `startPostgres` / `runMigrations` (testcontainers + goose) used by all
      integration tests
- [ ] Framework install: `go get testcontainers/testcontainers-go@v0.43.0`, `stretchr/testify@v1.11.1`

## Security Domain

> `security_enforcement: true`, ASVS Level 1 (`security_asvs_level: 1`), block on high.

### Applicable ASVS Categories

| ASVS Category | Applies | Standard Control |
|---------------|---------|-----------------|
| V2 Authentication | partial (foundation) | OIDC/JWT deferred to BFF/auth phase; Phase 0 only lays the `users`/`role` table + middleware seam |
| V3 Session Management | no | No user sessions in Phase 0 (token validation arrives with BFFs) |
| V4 Access Control | **yes** | **Tenant isolation = the core access-control control.** RLS (`FORCE`) on read_model + `tenant_id` param on every sqlc query + role-gating middleware (TEN-01/03/04). TEN-05 is the access-control test. |
| V5 Input Validation | partial | Basic validation per DoD; env config validated via caarlos0/env required tags; no external request surface yet beyond health |
| V6 Cryptography | partial | UUIDv7 generation via `google/uuid` (never hand-roll). No secret handling beyond env-injected DSN |

### Known Threat Patterns for Go + Postgres multi-tenant foundation

| Pattern | STRIDE | Standard Mitigation |
|---------|--------|---------------------|
| Cross-tenant data read (broken object/tenant authorization) | Information Disclosure / Elevation | RLS `FORCE` on read_model + tenant-param sqlc queries + composite tenant-leading PKs; proven by TEN-05 |
| Tenant context leak across pooled connections | Information Disclosure | `SET LOCAL` / `set_config(...,true)` per-transaction only; never session-level on a pooled conn |
| SQL injection | Tampering | pgx parameterized queries via sqlc (no string-built SQL); never interpolate `tenant_id` into SQL text — bind it |
| RLS bypass via owner/superuser connection | Elevation | App connects as a non-owner, non-`BYPASSRLS` role; `FORCE ROW LEVEL SECURITY`; test role mirrors app role |
| Cross-tenant reference assignment (device of tenant A attached to vehicle of tenant B) | Tampering | Composite FK `(id, tenant_id)` on assignment columns (Pattern 1) or app-layer tenant check |
| Secrets in code/logs | Information Disclosure | DSN/secret from env (caarlos0/env); slog must not log the DSN or tokens; correlation IDs are non-secret |

## Sources

### Primary (HIGH confidence)
- proxy.golang.org module `@latest` endpoints — verified current versions for chi/pgx/goose/uuid/
  env/nats.go/testify/testcontainers (2026-06-20).
- github.com/sqlc-dev/sqlc releases — sqlc v1.31.1.
- PostgreSQL 16 official docs (CREATE TABLE, Table Partitioning) — composite-PK-includes-partition-
  key rule; identity/partition behavior.
- depesz "Waiting for PostgreSQL 17 – Support identity columns in partitioned tables" + the
  committed patch writeup — identity-on-partitioned-tables is a PG17 feature.

### Secondary (MEDIUM confidence)
- Multiple RLS multi-tenancy guides (dev.to "PostgreSQL RLS in Go", oneuptime, ricofritzsche) —
  SET LOCAL / transaction-pooling / FORCE ROW LEVEL SECURITY pattern (cross-checked, consistent).
- pg_partman GitHub + Percona/Tiger/AWS RDS docs — `create_parent`, premake, BGW vs pg_cron.
- go.dev workspaces tutorial + multiple monorepo workspace guides — go.work multi-module pattern.
- pressly/goose docs (embed-sql-migrations, schema/`-table` option) — embedded FS + multi-schema.

### Tertiary (LOW confidence)
- None relied upon for load-bearing claims; assumptions are logged in the Assumptions Log.

### Codebase ground truth
- `/home/tonny/pakacha_backend` (main.go, api/routes.go, api/middleware.go, config.go, user/entity.go,
  go.mod) — structural reference for D-11/12/13 (single-module, `HandlerConfig`, flat domain
  packages, `role`-string RBAC). Its zerolog/GORM/httprouter/viper deps are **reference-only** and
  not carried forward.
- heitsi `README.md` §4/§5/§9/§10/§12, `.planning/{ROADMAP,REQUIREMENTS,STATE}.md`,
  `00-CONTEXT.md`, `./.claude/CLAUDE.md`.

## Metadata

**Confidence breakdown:**
- Standard stack: HIGH — every version verified against the Go module proxy + sqlc releases; stack
  is locked in CLAUDE.md.
- Architecture (tenant-leading composite PKs, two-schema topology, RLS-as-backstop): HIGH — matches
  CLAUDE.md's documented multi-tenancy pattern + cross-checked PG docs.
- Partitioning automation (pg_partman vs cron): MEDIUM — pg_partman recommended, but the BGW-vs-cron
  and "which PG image ships partman" details warrant a confirmation during planning.
- Identity-vs-sequence on partitioned tables: MEDIUM — PG17 feature; resolved by recommending
  explicit sequences, but a 30-min spike on the chosen PG image should confirm before locking
  migration 1.
- RBAC thin-shape, envelope JSON-only, alarm/status partitioning: MEDIUM — sound defaults, flagged
  in the Assumptions Log for user confirmation during planning.

**Research date:** 2026-06-20
**Valid until:** 2026-07-20 (stable stack; re-verify versions if planning slips a month)
