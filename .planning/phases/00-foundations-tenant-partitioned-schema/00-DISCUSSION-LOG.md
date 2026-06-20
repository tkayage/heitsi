# Phase 0: Foundations + Tenant/Partitioned Schema - Discussion Log

> **Audit trail only.** Do not use as input to planning, research, or execution agents.
> Decisions are captured in CONTEXT.md — this log preserves the alternatives considered.

**Date:** 2026-06-20
**Phase:** 0-Foundations + Tenant/Partitioned Schema
**Areas discussed:** PK / ID strategy

---

## Area selection

Presented 4 gray areas (PK/ID strategy, Partitioning scheme + automation, DB topology + RLS boundary, Tenant resolution + envelope home). User selected **PK / ID strategy** only; delegated the other three to Claude's discretion + researcher validation.

---

## PK / ID strategy

### Gateway hot-path tables PK

| Option | Description | Selected |
|--------|-------------|----------|
| bigint identity | Smallest index footprint, best B-tree locality; single trusted writer; cross-service identity via envelope event_id | ✓ |
| UUIDv7 | Globally unique, generatable in Go, heavier 16-byte index | |
| bigint PK + UUID surrogate | bigint internal PK + UUID public_id; two id columns per row | |

**User's choice:** bigint identity

### Reference tables PK

| Option | Description | Selected |
|--------|-------------|----------|
| UUID for reference, bigint for telemetry | Entity rows get UUID (non-enumerable in APIs/URLs); telemetry stays bigint | ✓ |
| bigint everywhere | Uniform, smaller, but exposes sequential entity IDs | |
| UUID everywhere | Uniform UUIDv7, wider index on hot path | |

**User's choice:** UUID for reference, bigint for telemetry

### UUID version (reference PKs + envelope event_id)

| Option | Description | Selected |
|--------|-------------|----------|
| UUIDv7 | Time-ordered, keeps insert locality, generatable in Go | ✓ |
| UUIDv4 random | Random, poor index locality | |
| Postgres gen_random_uuid() (v4) in-DB | In-DB default, v4, ID unknown until after insert | |

**User's choice:** UUIDv7

### Command/session tables PK

| Option | Description | Selected |
|--------|-------------|----------|
| UUID PK | Entity-like; cross service/API boundaries; fits FOR UPDATE SKIP LOCKED + correlation_id | ✓ |
| bigint PK | Smaller, but sequential IDs weaker for externally-referenced rows | |
| You decide per-table | Defer each of the three to researcher | |

**User's choice:** UUID PK

**Notes:** Resulting model — telemetry/event tables = bigint identity with composite `(tenant_id, <partition_key>, id)` PK and UUID FK columns; reference tables = UUIDv7; command/response/session = UUIDv7; envelope event_id = UUIDv7. Split is intentional (insert locality on hot path vs non-enumerable external IDs) — must be preserved in planning.

---

## Claude's Discretion

User delegated three Phase-0 gray areas to Claude + researcher validation (defaults recorded as D-08/D-09/D-10 in CONTEXT.md):
- **Partitioning scheme + automation** — default: monthly RANGE on `received_at` for raw/position, partitions pre-created by goose-managed maintenance; research pg_partman vs goose/cron.
- **DB topology + RLS boundary** — default: single Postgres, `gateway` (tenant_id-only, no RLS) + `read_model` (RLS) schemas, `SET LOCAL app.tenant_id`; TEN-05 two-tenant isolation test.
- **Tenant resolution + envelope home** — default: device-registry lookup by serial resolves tenant_id at ingest; envelope in `packages/shared-events` as JSON Go struct (resolving the `shared-proto` naming conflict).

## Deferred Ideas

None — discussion stayed within phase scope.
