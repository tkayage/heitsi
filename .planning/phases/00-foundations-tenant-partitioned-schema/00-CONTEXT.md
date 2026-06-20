# Phase 0: Foundations + Tenant/Partitioned Schema - Context

**Gathered:** 2026-06-20
**Status:** Ready for planning

<domain>
## Phase Boundary

Stand up the platform's foundation so nothing downstream needs retrofitting:

1. **Monorepo skeleton** — `apps/ services/ packages/ infrastructure/` per `README §9 Task 1`.
2. **Reusable Go service template** — flat domain-package layout per `/home/tonny/pakacha_backend` (see D-11), exposing `GET /health` and `GET /ready`, env-based config, structured slog logging with correlation IDs, pgx pool, and NATS connection where required (`OBS-01`, `OBS-02`). **This layout supersedes `README §9 Task 2`'s `cmd/api/main.go` + `internal/{...}` template.**
3. **Gateway + read-model schema** — reference tables (tenants, customers, fleets, vehicles, devices) and all raw/event/command tables with `tenant_id` leading every PK/index, time-partitioning on raw/position tables, and RLS as defense-in-depth on read-model schemas — **correct from the first migration** (`TEN-01..05`, `REF-01/02`).
4. **Shared event envelope** — defined once in `packages/shared-events` (`event_id, event_type, tenant_id, device_id, vehicle_id, source_table, source_record_id, occurred_at, published_at, schema_version, payload`).

**Out of scope (later phases):** the JT808 codec + ingest write-path (Phase 1), session/online-state logic (Phase 2), Debezium/NATS wiring (Phase 3), consumers + read APIs (Phase 4), commands/subscription/notifications/BFFs (Phase 5). Phase 0 builds the *structures*, not the *behaviors* that fill them.
</domain>

<decisions>
## Implementation Decisions

### ID / Primary-Key Strategy (discussed — locked)

The single area the user chose to drive. Fully resolved:

- **D-01 — Telemetry/event tables** (`device_raw_message`, `device_position_event`, `device_alarm_event`, `device_ai_event`, `device_status_event`, `device_video_event`): **`bigint` identity PK** via `GENERATED ALWAYS AS IDENTITY`. Rationale: smallest index footprint + best B-tree insert locality on the hottest path; the gateway is the single trusted writer so client-side ID generation isn't needed; cross-service identity is carried by the envelope's `event_id` (UUID), not the row PK. Matches `CLAUDE.md` "bigint for single-writer gateway tables."
- **D-02 — Composite PK shape for partitioned telemetry tables:** because Postgres requires the partition key to be part of every unique/PK constraint, and `TEN-02` requires `tenant_id` to lead, these PKs are composite: `(tenant_id, <partition_key>, id)` (e.g. `(tenant_id, received_at, id)`). `tenant_id` and `device_id`/`vehicle_id` are stored as **UUID FK columns** referencing the reference tables.
- **D-03 — Reference tables** (`tenants`, `customers`, `fleets`, `vehicles`, `devices`): **UUIDv7 PK**. Rationale: these IDs are exposed in admin/customer/BFF APIs and URLs — UUID is non-enumerable, leaks no row counts, is stable across environments, and is generatable in Go before insert.
- **D-04 — Command/session tables** (`device_command`, `device_command_response`, `device_connection_session`): **UUIDv7 PK**. Rationale: entity-like, lower volume, cross service/API boundaries (command dispatch via `FOR UPDATE SKIP LOCKED`, `correlation_id` matching), so a globally-unique non-enumerable ID fits better than a sequential bigint.
- **D-05 — Envelope `event_id`:** **UUIDv7** (in `packages/shared-events`).
- **D-06 — ID generation libraries:** `github.com/google/uuid` for UUIDv7 (per `CLAUDE.md` supporting-libraries table); Postgres `GENERATED ALWAYS AS IDENTITY` for bigint. Prefer UUIDv7 over v4/`gen_random_uuid()` everywhere a UUID is used, for B-tree insert locality.
- **D-07 — `device_latest_state`:** key naturally on `(tenant_id, device_id)` (UUID); it is an upserted latest-snapshot table, not an append log. (Planner to confirm during schema design.)

### Per-Service Structure / Service Template Layout (user-directed — locked)

User directed that each service adopt the structure of `/home/tonny/pakacha_backend` (a flat domain-package modular monolith), **superseding `README §9 Task 2`'s `cmd/api/main.go` + `internal/{...}` layout**. Adopt the **structure only** — NOT pakacha's library choices (it uses zerolog + GORM + `julienschmidt/httprouter`, all of which conflict with heitsi's locked stack of slog + pgx/sqlc + Chi; keep heitsi's stack).

- **D-11 — Per-service directory layout.** Each service under `services/<name>/` is organized as:
  ```text
  services/<name>/
    main.go              # composition root: init config, logger, pgx pool, NATS, wire services → router, serve
    config.go            # env-based config struct (caarlos0/env), GetEnv helpers
    go.mod               # per-service module (monorepo = multi-module)
    Dockerfile           # multi-stage, distroless/static runtime
    api/                 # HTTP layer (Chi)
      routes.go          # router construction + a HandlerConfig dependency struct wiring all services
      middleware.go      # correlation-ID, tenant-context, auth, logging middleware
      <domain>_handler.go  # one handler file per domain (e.g. health_handler.go, device_handler.go)
    <domain>/            # one Go package per business domain
      entity.go          # domain types/models
      repository.go      # data access (sqlc-generated queries wrapped here; NO GORM)
      service.go         # business logic
    db/                  # db setup/migration-run/seed helpers
    migrations/          # goose plain-SQL up/down migrations
  ```
- **D-12 — Wiring convention.** Follow pakacha's `HandlerConfig` pattern: `main.go` constructs each domain `*.Service`, assembles them into an `api.HandlerConfig` struct, and `api.routes.go` mounts handlers from it. Keeps dependency wiring explicit and centralized (no global state, no DI framework).
- **D-13 — Domain package contract.** Every domain package exposes the triad `entity.go` / `repository.go` / `service.go`. Handlers live in `api/<domain>_handler.go`, never inside the domain package — matching pakacha's separation of transport (`api/`) from domain logic.
- **D-14 — Shared vs service-local code.** Cross-service shared libraries (logger, auth/JWT, http utils, the event envelope, S3/R2, NATS helpers) live in the monorepo's top-level `packages/` (e.g. `packages/shared-events`, `packages/shared-config`), analogous to pakacha's `pkg/`. A service may keep a service-local `pkg/` only for code used by that single service. **Research/planner task:** decide the Go module boundary — per-service `go.mod` consuming `packages/*` via `replace`/workspace (`go.work`) vs a single root module. Default: Go workspace (`go.work`) with per-service modules.

### Claude's Discretion (recorded defaults — researcher to validate)

User explicitly delegated these three Phase-0 gray areas. Treat the following as the working decision unless research surfaces a concrete reason to change; record any change with rationale.

- **D-08 — Partitioning scheme + automation:** monthly `RANGE` partitioning on `received_at` for `device_raw_message` and `device_position_event` (the two highest-volume tables). Future partitions pre-created ahead of time by a goose-managed maintenance step (migration/job), not at insert time. **Research task:** evaluate `pg_partman` vs a hand-rolled goose/cron partition-maintenance job for a solo operator; pick one and note the default partition pre-creation window. Confirm whether `device_alarm_event`/`device_status_event` volumes justify partitioning in v1 or stay unpartitioned initially.
- **D-09 — DB topology + RLS boundary:** single Postgres 16 instance, logical separation via **two schemas** — `gateway` (system-internal, single trusted writer, `tenant_id`-scoping only, **no RLS** on the hot insert path) and `read_model` (customer/BFF-facing, **RLS enabled** as defense-in-depth). Tenant context propagated per-transaction via `SET LOCAL app.tenant_id = '<uuid>'`, with RLS policies keyed on `current_setting('app.tenant_id')`. The `TEN-05` isolation test provisions two tenants sharing the same `device_id` and asserts neither can read the other's rows (exercising both tenant-leading indexes and RLS). **Research task:** confirm schema-vs-separate-DB choice against Debezium publication scoping needs (Phase 3) and the RLS session-GUC mechanics.
- **D-10 — Tenant resolution + envelope home:**
  - Incoming device `tenant_id` is **resolved at ingest via a device-registry lookup** keyed on the device serial/identifier against the `devices` reference table (which carries the resolved `tenant_id`); every persisted row then carries that resolved `tenant_id` (`Success Criterion 3`).
  - Reference model hierarchy: `tenants → customers → fleets → vehicles → devices`, all tenant-scoped; a device assigns to a vehicle and a vehicle to a fleet within a tenant (`REF-02`).
  - **Envelope home = `packages/shared-events`** (per ROADMAP Success Criterion 5), resolving the naming conflict against `README §9 Task 1`'s `packages/shared-proto`. Default representation is a **Go struct serialized as JSON** (CDC/Debezium carries JSON; `CLAUDE.md` marks `buf`/protobuf as optional, only-if-needed). **Research task:** confirm JSON-only is sufficient for the envelope and whether `shared-proto` should still exist for any future gRPC, or be dropped/renamed.

</decisions>

<canonical_refs>
## Canonical References

**Downstream agents MUST read these before planning or implementing.**

### Phase scope & requirements
- `.planning/ROADMAP.md` § "Phase 0: Foundations + Tenant/Partitioned Schema" — goal, requirements list (TEN-01..05, REF-01/02, OBS-01/02), and the 5 success criteria that gate this phase.
- `.planning/REQUIREMENTS.md` — full text of TEN-01..05 (tenant isolation, tenant-leading keys, RBAC foundation, RLS, isolation test), REF-01/02 (reference tables + assignment), OBS-01/02 (health/ready + structured logs).
- `.planning/PROJECT.md` § "Key Decisions" — database-first gateway, monorepo, fresh-codec, tenant-aware-everything.

### Schema, envelope & repo structure (THE authoritative shapes for this phase)
- `README.md` §4 (4.1–4.7) — field-level schema for `device_raw_message`, `device_position_event`, `device_alarm_event`, `device_status_event`, `device_video_event`, `device_command`, `device_command_response` (note: `device_ai_event` and `device_latest_state` are named in §4 intro/Task 3 but not field-detailed — planner to design from alarm/status analogues).
- `README.md` §5 — CDC/NATS subjects and the **full event envelope field list** (the contract `packages/shared-events` must implement).
- `README.md` §9 Task 1 — monorepo directory layout (note `shared-proto` vs ROADMAP's `shared-events` — resolved toward `shared-events` per D-10).
- `README.md` §9 Task 2 — Go service template intent (health/ready, env config, structured logging, PG + NATS). **NOTE: its `cmd/`+`internal/...` directory layout is SUPERSEDED by D-11** (pakacha flat domain-package layout); only the capability list still applies.
- `/home/tonny/pakacha_backend` — **structural reference (layout only, NOT libraries)** for the per-service template per D-11/D-12/D-13: root `main.go`+`config.go`, `api/` (`routes.go`, `middleware.go`, `*_handler.go`), domain packages (`entity.go`/`repository.go`/`service.go`), `db/`. Ignore its zerolog/GORM/httprouter deps — heitsi uses slog/pgx+sqlc/Chi.
- `README.md` §9 Task 3 — gateway migration table + index list.
- `README.md` §10 — coding rules; §12 — Definition of Done.

### Tech stack (LOCKED — do not re-decide)
- `.claude/CLAUDE.md` "Technology Stack" — Go 1.26+ (latest stable)/Chi v5/pgx v5/sqlc v1.31/goose v3/Postgres 16/slog/`caarlos0/env`/`google/uuid`/testify/testcontainers; multi-tenancy isolation pattern (tenant_id scoping + RLS backstop); what-NOT-to-use list.

</canonical_refs>

<code_context>
## Existing Code Insights

### Reusable Assets
- **None in-repo.** This is a greenfield repository — only `README.md` (the implementation-plan extract) and `.planning/` exist; no Go code, no monorepo dirs, no codebase maps. Phase 0 creates the skeleton from scratch.
- **Reference-only (do NOT copy):** the prior PoC at `/home/tonny/jt808-server-go` grounds aws-sdk-go-v2 S3/R2 usage and the JT808 TCP simulator, but `PROJECT.md` mandates a fresh database-first codebase — its caching/session/Gin/zerolog/viper choices are explicitly reference-only and must not be carried forward.

### Established Patterns
- The Go service template defined in this phase **becomes the pattern** every later service is generated from — health/ready, env config, slog+correlation-IDs, pgx pool, optional NATS. Get it right here.
- `tenant_id`-leading composite keys + the RLS/`SET LOCAL` session pattern (D-02, D-09) become the mandatory shape for every table added in Phases 1–5.

### Integration Points
- Gateway event-table schema (this phase) is what Debezium reads in Phase 3 — partition/PK choices here constrain CDC publication design.
- `packages/shared-events` envelope (this phase) is the contract every consumer in Phase 4 deserializes.

</code_context>

<specifics>
## Specific Ideas

- User wants telemetry hot-path IDs optimized for insert locality (chose `bigint` deliberately over a uniform-UUID convenience) while keeping externally-exposed entity IDs non-enumerable (UUIDv7). The split is intentional — preserve it; don't "simplify" to a single ID type during planning.
</specifics>

<deferred>
## Deferred Ideas

None — discussion stayed within phase scope. The three delegated gray areas (D-08/09/10) are in-scope defaults, not deferrals; the researcher should validate them within Phase 0, not push them to a later phase.

</deferred>

---

*Phase: 0-Foundations + Tenant/Partitioned Schema*
*Context gathered: 2026-06-20*
