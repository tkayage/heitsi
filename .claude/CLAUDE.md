<!-- GSD:project-start source:PROJECT.md -->

## Project

**heitsi — Vehicle Telemetry SaaS Platform**

heitsi is a multi-tenant vehicle telemetry SaaS platform for fleet operators. It ingests telemetry from MC105 in-vehicle devices (GPS/location, alarms, AI/ADAS events, device health, and video) through a database-first Go gateway, processes it through an event-driven pipeline, and surfaces live tracking, alerting, subscriptions, and (later) live/recorded video to customers via React (Next.js) web portals and a Flutter mobile app. Operators manage customers, fleets, vehicles, devices, and subscriptions through a dedicated admin portal.

**Core Value:** Telemetry from a real MC105 device reliably lands in the platform — raw payload persisted, normalized into events, propagated through CDC → NATS to processing services, and reflected as the vehicle's live location and alerts. If everything else fails, the ingestion-to-tracking pipeline must work.

### Constraints

- **Tech stack**: Backend in Go (Chi or Gin), PostgreSQL with pgx + sqlc, Debezium for CDC, NATS JetStream as broker, S3-compatible object storage, OIDC/JWT auth, RBAC + tenant isolation, Docker, Kubernetes-ready. Frontends in React / Next.js App Router (admin + customer portals) and Flutter (mobile). — Frontend stack changed from SvelteKit → React on 2026-06-23 to match the imported Hi-Fi Prototype (React).
- **Architecture**: Database-first gateway with CDC → NATS; gateway must persist raw payloads before processing and acknowledge devices quickly; processing consumers must be idempotent. — Core design principle; ensures durability and decoupling.
- **Multi-tenancy**: Every service must be tenant-aware; no query or mutation without tenant context. — Hard SaaS isolation requirement.
- **Protocol**: Must interoperate with real MC105 hardware over JT/T 808 + JT/T 1078. — Devices are fixed; platform adapts to them.
- **Team**: Solo developer building a real commercial product. — Favor working vertical depth in the pipeline over broad shallow scaffolding.
- **Definition of Done** (per feature): migrations where needed, API handlers where needed, tenant isolation enforced, basic validation, structured logs with correlation IDs, error handling, unit tests for business logic, integration tests where applicable, visible in the relevant frontend, documented in the service README.

<!-- GSD:project-end -->

<!-- GSD:stack-start source:research/STACK.md -->

## Technology Stack

## TL;DR — Prescriptive Picks

| Concern | Pick | One-line why |
|---------|------|--------------|
| Go HTTP router (BFFs/health) | **Chi v5** | stdlib `net/http`-native, no framework lock-in; Gin's value (binding/validation) is irrelevant for read-model BFFs |
| JT808/JT1078 TCP | **Raw `net` + bufio + custom codec** | No framework exists; build a length/0x7e-delimited frame reader; PoC already proves the codec |
| Postgres driver | **jackc/pgx v5** | The Postgres driver in Go; native protocol, `COPY`, `pgxpool`, JSONB, LISTEN/NOTIFY |
| Query layer | **sqlc v1.31.x (pgx/v5 mode)** | Compile-time-checked SQL → typed Go; no ORM runtime cost; perfect for a schema-first gateway |
| Migrations | **pressly/goose v3** | Library + CLI, embeddable, plain SQL up/down; simplest for solo ops |
| CDC | **Debezium 3.5.x via Debezium Server** (NOT Kafka Connect) | Native NATS JetStream sink exists; avoids running a Kafka cluster |
| CDC → NATS bridge | **Debezium Server `nats-jetstream` sink** | First-party sink — **no custom bridge code needed** (the big de-risk) |
| Broker | **NATS Server 2.11.x LTS-track + JetStream** | One static binary, persistent streams, durable pull consumers |
| NATS Go client | **nats.go with the new `jetstream` package** | The modern API; pull consumers + explicit ack = idempotent processing |
| Multi-tenancy | **`tenant_id` scoping + Postgres RLS as defense-in-depth** | App-level `tenant_id` everywhere; RLS as a backstop on read-model schemas |
| Auth | **coreos/go-oidc v3 (discovery/verify) + golang-jwt/jwt v5** | OIDC discovery + JWKS validation against your IdP; standard, boring, correct |
| Object storage | **aws-sdk-go-v2 (S3)** | Works against any S3-compatible store (R2/MinIO); PoC already uses it |
| Logging | **log/slog (stdlib)** | Ecosystem has converged; correlation IDs via `slog.With`; no dep |
| Config | **env vars via caarlos0/env v11** (+ optional viper only if file config needed) | Spec mandates env-based config; struct-tag parsing beats viper's surface area |
| Containers | **Docker multi-stage (distroless/static runtime)** | Tiny static Go images; Compose for dev, K8s-ready manifests later |

## Recommended Stack

### Core Technologies

| Technology | Version | Purpose | Why Recommended |
|------------|---------|---------|-----------------|
| **Go** | 1.26+ (latest stable go1.26.x; toolchain ≥1.26; pgx v5 supports Go 1.25+) | Implementation language for gateway + all services | Spec mandate + user directive to use latest Go; great concurrency for a TCP gateway fanning thousands of device sockets; static binaries |
| **Chi** | v5.3.0 | HTTP routing for BFF/admin/health/readiness endpoints | Thin layer over `net/http` — handlers are stdlib `http.HandlerFunc`, middleware is `func(http.Handler) http.Handler`. Zero lock-in, trivial to test, composable. BFFs here serve read models, so Gin's binding/validation engine adds weight with no benefit |
| **PostgreSQL** | 16.x (or 17.x) | Gateway DB (raw + normalized tables), read models, all service state | CDC requires logical replication (`wal_level=logical`) which Postgres + Debezium support first-class; JSONB for `raw_payload`/`parsed_payload`; mature partitioning for high-volume position tables |
| **pgx** | v5 (github.com/jackc/pgx/v5) | Postgres driver + connection pool (`pgxpool`) | De-facto Go Postgres driver. Native wire protocol (faster than `database/sql`), `COPY` for batch inserts (batch location 0x0704), JSONB codecs, prepared-statement cache. sqlc emits pgx code directly |
| **sqlc** | v1.31.1 | Generate typed Go from hand-written SQL | Schema-first matches the database-first gateway design exactly. Compile-time validation of every query against the schema; no ORM magic, no N+1 surprises, no reflection cost. Use `sql_package: "pgx/v5"` |
| **goose** | v3 (github.com/pressly/goose/v3) | Schema migrations | Plain-SQL up/down migrations, usable as CLI and embedded library (`//go:embed` migrations, run on boot or via CLI). Simpler mental model than golang-migrate for a solo dev; first-class pgx support |
| **Debezium** | 3.5.x (3.5.2.Final, 2026-06-02) | CDC from gateway tables | Industry-standard Postgres CDC. **Crucially, ships a Debezium Server distribution with a native NATS JetStream sink** — see the bridge section. Use the `pgoutput` logical decoding plugin (built into Postgres, no `wal2json` install) |
| **NATS Server** | 2.11.x (current stable line; 2.12/2.14 newer) | Message broker + JetStream persistence | Single static binary, trivial to operate solo. JetStream gives durable streams, replay, and **durable pull consumers with explicit ack** — the foundation for idempotent, at-least-once processing. Pin to 2.11.x for stability unless you need a 2.12+ feature |
| **nats.go** | latest (use the `jetstream` sub-package) | Go client for publish/consume | The **new `jetstream` package** (not the legacy `nc.JetStream()` API) is the supported path. Pull consumers via `Consume()`/`Fetch()` + `AckExplicitPolicy` give per-message ack control needed for idempotency |

### Supporting Libraries

| Library | Version | Purpose | When to Use |
|---------|---------|---------|-------------|
| **github.com/aws/aws-sdk-go-v2** + `service/s3` | v2 (s3 ≥ v1.65) | S3-compatible object storage (Cloudflare R2 / MinIO / AWS) | Video clip + media metadata storage later; in v1 only needed if any artifact persistence appears. PoC already wires R2 via this SDK |
| **github.com/coreos/go-oidc/v3** | v3 | OIDC provider discovery + ID-token verification | BFF auth: discover IdP, fetch + cache JWKS, verify ID tokens. Pair with your IdP (Keycloak/Auth0/Zitadel) |
| **github.com/golang-jwt/jwt/v5** | v5 | Access-token (JWT) parsing/validation, custom claims | Validate API access tokens, extract `tenant_id`/roles claims into request context. Minimal, focused — preferred over lestrrat-go/jwx unless you need full JOSE (JWE/JWS) |
| **log/slog** | stdlib (Go 1.21+) | Structured JSON logging with correlation IDs | Every service. `slog.With("correlation_id", id, "tenant_id", t)` threaded through context; JSON handler for prod, text for dev |
| **github.com/caarlos0/env/v11** | v11 | Parse env vars into a typed config struct | Spec mandates env-based config. Struct tags (`env:"DATABASE_URL,required"`) — smaller surface than viper, no file/remote machinery you won't use |
| **github.com/jackc/pgx/v5/pgxpool** | (part of pgx v5) | Connection pooling | All DB access. Configure `MaxConns`, health-check, and `lifecycle` per service |
| **github.com/google/uuid** | latest | UUID v4/v7 for `event_id`, correlation IDs, PKs | Event envelopes + idempotency keys. Prefer **UUIDv7** (time-ordered) for PKs on high-insert tables to keep B-tree locality |
| **github.com/stretchr/testify** | latest | Assertions + mocks in tests | Unit/integration tests (PoC already uses it) |
| **github.com/testcontainers/testcontainers-go** | latest | Spin up Postgres + NATS in integration tests | Integration tests for consumers and the gateway against real Postgres/NATS, satisfying the DoD "integration tests where applicable" |

### Development Tools

| Tool | Purpose | Notes |
|------|---------|-------|
| **sqlc CLI** | Generate query code from `.sql` | Run in `go generate`; commit generated code. Configure `sqlc.yaml` with `engine: postgresql`, `sql_package: pgx/v5` |
| **goose CLI** | Create/apply/rollback migrations | `goose -dir migrations postgres "$DSN" up`; also embed for boot-time migration |
| **Docker + Compose** | Local pipeline: Postgres (logical WAL) + NATS-JS + Debezium Server + services | One `docker-compose.yml` brings up the whole CDC loop for the simulator to drive |
| **NATS CLI (`nats`)** | Inspect streams/consumers, replay, ack lag | `nats stream report`, `nats consumer info` — essential for debugging pipeline backpressure |
| **golangci-lint** | Linting | Standard Go quality gate |
| **buf** (optional) | If you later add gRPC/Protobuf for `shared-proto` | Monorepo has `packages/shared-proto`; only needed if services exchange protobuf |

## The Debezium → NATS JetStream Bridge (the non-trivial part)

### Decision: Use **Debezium Server** with its first-party `nats-jetstream` sink

### Minimal Debezium Server config (verified pattern)

# auth (JWT/seed) supported since 2.7 if your NATS requires it

### Critical limitation you MUST design around (subject mapping)

| Option | How | Verdict |
|--------|-----|---------|
| **A. Adopt table-derived subjects + SMTs** | Configure JetStream streams to capture `telemetry.public.>` and use Debezium **Single Message Transforms** (e.g. `ByLogicalTableRouter`, `TopicRouting`, regex topic-rewrite) to rename `telemetry.public.device_position_event` → `telemetry.position.created`. Filter ops with the `filter`/`outbox` SMT or a `c`-only (create) routing rule. | **RECOMMENDED.** Keeps everything declarative inside Debezium Server; no bespoke service |
| **B. Outbox pattern** | Gateway writes a dedicated `outbox_event` table with `event_type`, `payload`, `subject` columns; Debezium's **Outbox Event Router** SMT maps the `subject` column straight to the NATS subject. | **STRONG alternative.** Gives you clean event envelopes (matches the README's required envelope fields: `event_id, event_type, tenant_id, ...`) and exact subject control. Costs one extra write per event in the gateway |
| **C. Thin relay service** | Subscribe to raw table subjects, re-shape + re-publish to business subjects. | **AVOID unless A/B fail.** It is custom bridge code, a new failure point, and another at-least-once hop to make idempotent |

## Multi-Tenancy Isolation Pattern

| Layer | Approach | Why |
|-------|----------|-----|
| Every table | Mandatory `tenant_id` column (already in the README schema) + composite indexes leading with `tenant_id` | Simple, performant, shardable later; matches the "never query without tenant context" rule |
| Application | `tenant_id` injected from validated JWT claim into request/event context; repository layer requires it as a parameter (sqlc queries take `tenant_id` as an arg) | Compile-time-ish enforcement — a query without the tenant param won't compile |
| Database (read models / BFF) | **RLS policies** keyed on `current_setting('app.tenant_id')`, set per-connection/per-tx via `SET LOCAL` | Backstop against an app-layer bug leaking cross-tenant rows. Apply on customer/mobile-facing schemas where blast radius is highest |
| Gateway raw tables | `tenant_id` scoping only (no RLS needed) | Gateway is system-internal, single trusted writer; RLS overhead unjustified on the hottest insert path |

## Installation

# Go module deps (gateway + services)

# Dev tools (install as binaries)

# Infrastructure (Docker images, pin tags in compose)

#   postgres:16            (configure wal_level=logical)

#   nats:2.11              (run with -js / jetstream{} block)

#   quay.io/debezium/server:3.5   (Debezium Server, nats-jetstream sink)

## Alternatives Considered

| Recommended | Alternative | When to Use Alternative |
|-------------|-------------|-------------------------|
| **Chi** | Gin | If you wanted heavy request-body binding/validation across many write endpoints. Here BFFs are read-model-centric, and the PoC's Gin use is reference-only — don't carry it forward. Echo/Fiber: similar trade-offs, no compelling edge |
| **sqlc** | GORM / ent / sqlx | If you needed dynamic query building or rich ORM relations. For a schema-first, high-throughput ingestion DB, sqlc's compile-checked SQL is strictly better; avoid ORM overhead on the hot path |
| **goose** | golang-migrate / Atlas | golang-migrate is also fine (more adopted, CLI-first). Atlas if you later want declarative schema/diffing. goose wins on embeddability + simplicity for solo ops |
| **Debezium Server (nats-jetstream sink)** | Debezium on Kafka Connect + Kafka→NATS bridge | Only if you already run Kafka for other reasons, or need Kafka's connector ecosystem. For this greenfield, Kafka is pure operational overhead |
| **Debezium Server** | Sequin / pg CDC libs (e.g. listening to logical replication directly in Go) | Sequin (Postgres→NATS/streams) is a credible lighter alternative worth a spike; a hand-rolled `pglogrepl` consumer gives full control but is more code to make reliable. Debezium is the safest, most documented default |
| **coreos/go-oidc + golang-jwt** | lestrrat-go/jwx v3 | jwx if you need full JOSE (JWE encryption, advanced JWK handling). For OIDC discovery + JWT validation, go-oidc + golang-jwt is the simpler, standard combo |
| **caarlos0/env** | spf13/viper | viper if you genuinely need layered file + env + remote config with hot-reload. Spec says env-based, so prefer the smaller lib; PoC's viper use is reference-only |
| **log/slog** | zerolog / zap | zerolog/zap only if benchmarks show slog's allocation on the gateway's hottest log path is a real bottleneck (it rarely is). The ecosystem has converged on slog; staying stdlib avoids a logging import in shared packages |
| **UUIDv7 PKs** | bigint identity / Snowflake IDs | bigint if you want the smallest index footprint and a single-writer table (gateway). UUIDv7 wins when IDs must be generatable client-side / across services without coordination |

## What NOT to Use

| Avoid | Why | Use Instead |
|-------|-----|-------------|
| **Kafka + Kafka Connect** (as the CDC transport) | Adds an entire distributed broker + Connect cluster a solo dev must operate, just to then bridge to NATS. Doubles infra and adds a hop | Debezium **Server** with the native `nats-jetstream` sink |
| **A custom Go "CDC→NATS bridge" service** (as the default) | Reinvents what Debezium Server already does; new failure point requiring its own idempotency/offset handling | Native sink + SMT topic routing or the Outbox SMT |
| **Legacy `nc.JetStream()` API** | Older nats.go JetStream API; the `jetstream` package is the modern, supported one with better pull-consumer ergonomics | `github.com/nats-io/nats.go/jetstream` (new API) |
| **`wal2json` decoding plugin** | Extra extension to install/maintain on Postgres | `pgoutput` — built into Postgres, Debezium-supported |
| **ORM (GORM/ent) on the gateway hot path** | Reflection + dynamic SQL cost and N+1 risk on the highest-throughput inserts; obscures the SQL you need to tune | sqlc-generated typed queries; `pgx COPY` for batch inserts |
| **Core NATS without JetStream** | No persistence/replay — a dropped consumer loses telemetry; breaks the durability guarantee | JetStream streams + durable pull consumers |
| **Database-per-tenant / schema-per-tenant** | Each tenant needs its own Debezium connector + stream wiring; unmanageable for solo ops with CDC | Shared schema + `tenant_id` scoping (+ RLS backstop) |
| **At-most-once / no dedupe consumers** | JetStream is at-least-once; redelivery WILL duplicate without idempotency keys | `ON CONFLICT DO NOTHING` processed-events table keyed on `event_id` |
| **Reusing PoC caching/session model in the gateway** | PROJECT.md mandates a fresh database-first codec; PoC's in-memory session/device caches conflict with persist-raw-first | Build the codec fresh; persist raw before ack |

## Stack Patterns by Variant

- Use Debezium Server native sink + **SMT topic rewrite** (Option A) to map to `telemetry.position.created`.
- Because it's fully declarative — no extra tables, no extra services.
- Use the **Outbox pattern** (Option B): gateway writes `outbox_event(aggregate, event_type, subject, payload)`; Debezium **Outbox Event Router** SMT maps the `subject` column → NATS subject.
- Because it gives clean, versioned events and precise subjects without fighting table-name routing.
- Use `pgx` `CopyFrom` for batch position inserts; partition `device_position_event` by time (monthly) or by `tenant_id`.
- Because single-row inserts won't keep up and partitioning keeps indexes hot.
- Use **Keycloak** or **Zitadel** (self-host) — both expose standard OIDC discovery that coreos/go-oidc consumes directly.
- Because rolling your own auth server is out of scope for the pipeline milestone.

## Version Compatibility

| Package A | Compatible With | Notes |
|-----------|-----------------|-------|
| pgx v5 | Go 1.25+, PostgreSQL 14+ | Pin Postgres ≥16 for partitioning/perf; logical replication required for CDC |
| sqlc v1.31.x | pgx/v5 | Set `sql_package: "pgx/v5"` in `sqlc.yaml`; pgx v5 supported since sqlc 1.18 |
| Debezium Server 3.5.x | NATS JetStream (any 2.10+), Postgres `pgoutput` | 3.5.2.Final upgrades its internal Kafka client to 4.1.2 but you don't run Kafka; NATS sink auth (JWT/seed) since 2.7, header replication since 3.2 |
| nats.go (jetstream pkg) | NATS Server 2.9+ (use 2.11.x) | New `jetstream` package requires reasonably modern server; pull consumers + explicit ack |
| Chi v5.3.0 | Go (4 most recent majors) | Pure `net/http`; slog/middleware compose cleanly |
| coreos/go-oidc v3 + golang-jwt/jwt v5 | Any OIDC IdP (Keycloak/Auth0/Zitadel) | go-oidc handles discovery/JWKS; golang-jwt validates access tokens + claims |
| aws-sdk-go-v2 s3 | Cloudflare R2 / MinIO / AWS S3 | Set custom endpoint + path-style for R2/MinIO; PoC config is a working reference |

## Confidence Assessment

| Area | Confidence | Notes |
|------|------------|-------|
| Go / Chi / pgx / sqlc / goose | HIGH | Verified current versions (Chi v5.3.0, sqlc v1.31.1, pgx v5 / Go 1.25+) against official docs/releases |
| Debezium Server native NATS sink | HIGH | Confirmed across Debezium blog + two independent walkthroughs; 3.5.2.Final current (2026-06-02) |
| Subject-routing limitation (table-derived, not per-event-type) | HIGH | Explicitly confirmed: native sink emits `{prefix}.{schema}.{table}`, no per-op split — drives the Outbox/SMT recommendation |
| NATS Server / nats.go jetstream API | HIGH | New `jetstream` package confirmed as the supported path; 2.11.x current stable line |
| Logging (slog) / config (env) | HIGH | slog is the converged 2025/26 standard; env-based mandated by spec |
| Auth (go-oidc + golang-jwt) | MEDIUM | Standard combo; exact versions depend on chosen IdP — verify JWKS/claim mapping during the auth phase |
| Multi-tenancy RLS-as-backstop | MEDIUM | Pattern is sound and standard; RLS policy specifics need a focused phase (perf-test on read models) |
| Outbox vs SMT-routing final choice | MEDIUM | Both viable; recommend a short spike in the CDC phase to pick before committing schema |

## Sources

- [Debezium 3.5.x release blog + Debezium Server docs](https://debezium.io/documentation/reference/stable/operations/debezium-server.html) — confirmed native NATS JetStream sink, config props, async publishing/auth/header features. HIGH
- [Capture data change in PostgreSQL with Debezium and NATS JetStream (Notch)](https://wearenotch.com/blog/capture-data-change-in-postgresql-debezium-nats-jetstream/) — verified Debezium Server (not Kafka Connect) topology, `nats-jetstream` sink config, `{prefix}.{schema}.{table}` subject limitation. HIGH
- [PostgreSQL + Debezium + NATS practical guide (dev.to/bobur)](https://dev.to/bobur/data-synchronization-in-microservices-with-postgresql-debezium-and-nats-a-practical-guide-ck9) — corroborating bridge walkthrough. MEDIUM
- [nats.go new jetstream package README + NATS by Example migration](https://github.com/nats-io/nats.go/blob/main/jetstream/README.md) — confirmed new API, durable pull consumers, explicit ack. HIGH
- [NATS server releases / docs (2.11–2.14)](https://github.com/nats-io/nats-server/releases) — current server versions, 6-month cadence. HIGH
- [go-chi/chi releases (v5.2.x / v5.3.0)](https://github.com/go-chi/chi/releases) — current Chi version. HIGH
- [pgx v5 pkg.go.dev + sqlc docs (Go 1.25+, Postgres 14+, sqlc 1.31.1, pgx/v5 mode)](https://pkg.go.dev/github.com/jackc/pgx/v5) — driver/sqlc compatibility. HIGH
- [pressly/goose v3 pkg.go.dev](https://pkg.go.dev/github.com/pressly/goose/v3) — migration tool capabilities. HIGH
- [Go logging comparison — slog vs zerolog vs zap (Dash0 / dev.to)](https://www.dash0.com/guides/golang-logging-libraries) — slog as converged 2025/26 default. HIGH
- [Go JWT/OIDC library landscape (WorkOS / lestrrat-go jwx / go-chi jwtauth)](https://workos.com/blog/how-to-handle-jwt-in-go) — golang-jwt v5 vs jwx trade-offs. MEDIUM
- Prior PoC `go.mod` (`/home/tonny/jt808-server-go`) — grounds aws-sdk-go-v2 S3/R2, Gin/zerolog/viper as reference-only choices. HIGH (ground truth, but reference-only per PROJECT.md)

<!-- GSD:stack-end -->

<!-- GSD:conventions-start source:CONVENTIONS.md -->

## Conventions

Conventions not yet established. Will populate as patterns emerge during development.
<!-- GSD:conventions-end -->

<!-- GSD:architecture-start source:ARCHITECTURE.md -->

## Architecture

Architecture not yet mapped. Follow existing patterns found in the codebase.
<!-- GSD:architecture-end -->

<!-- GSD:skills-start source:skills/ -->

## Project Skills

No project skills found. Add skills to any of: `.claude/skills/`, `.agents/skills/`, `.cursor/skills/`, `.github/skills/`, or `.codex/skills/` with a `SKILL.md` index file.
<!-- GSD:skills-end -->

<!-- GSD:workflow-start source:GSD defaults -->

## GSD Workflow Enforcement

Before using Edit, Write, or other file-changing tools, start work through a GSD command so planning artifacts and execution context stay in sync.

Use these entry points:

- `/gsd-quick` for small fixes, doc updates, and ad-hoc tasks
- `/gsd-debug` for investigation and bug fixing
- `/gsd-execute-phase` for planned phase work

Do not make direct repo edits outside a GSD workflow unless the user explicitly asks to bypass it.
<!-- GSD:workflow-end -->

<!-- GSD:profile-start -->

## Developer Profile

> Profile not yet configured. Run `/gsd-profile-user` to generate your developer profile.
> This section is managed by `generate-claude-profile` -- do not edit manually.
<!-- GSD:profile-end -->
