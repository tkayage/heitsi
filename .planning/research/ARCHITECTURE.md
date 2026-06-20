# Architecture Research

**Domain:** Database-first vehicle-telemetry / IoT ingestion platform (multi-tenant SaaS)
**Researched:** 2026-06-20
**Confidence:** HIGH (design is already specified in README/PROJECT; external research confirms patterns and surfaces concrete trade-offs)

## Standard Architecture

### System Overview

The platform is a **CDC-fed, event-driven pipeline** with a strict one-way data flow from device to read models. The gateway is the only writer of raw telemetry; everything downstream is a consumer that builds query-optimized read models. Customer-facing APIs read **only** from read models, never from gateway tables.

```
┌──────────────────────────────────────────────────────────────────────┐
│  EDGE / DEVICE                                                         │
│   MC105 device  ──JT/T 808 (location/cmd)──┐                          │
│                 ──JT/T 1078 (A/V control)──┤  (TCP, persistent conn)  │
└────────────────────────────────────────────┼──────────────────────────┘
                                              │
┌─────────────────────────────────────────────▼──────────────────────────┐
│  INGESTION (write side)                                                 │
│   ┌──────────────────────── Device Gateway (Go) ─────────────────────┐ │
│   │ TCP listener → codec(decode) → 1) persist RAW → 2) persist NORMAL │ │
│   │ session tracking · fast ACK to device · command dispatcher loop   │ │
│   └────────────────────────────────┬──────────────────────────────────┘ │
│                                     │ writes only                        │
│   ┌─────────────────────────────────▼──────────────────────────────────┐│
│   │  GATEWAY DB (PostgreSQL, owned solely by gateway)                   ││
│   │  device_raw_message · device_position_event · device_alarm_event    ││
│   │  device_status_event · device_ai_event · device_video_event         ││
│   │  device_command · device_command_response · device_*_session/state  ││
│   └─────────────────────────────────┬──────────────────────────────────┘│
└─────────────────────────────────────┼───────────────────────────────────┘
                                       │ WAL (logical replication slot)
┌──────────────────────────────────────▼──────────────────────────────────┐
│  TRANSPORT (CDC + broker)                                                │
│   Debezium Server (standalone) ──publish──► NATS JetStream               │
│     reads WAL, one event per row insert     streams: TELEMETRY,          │
│     routed to subject by source table       DEVICE_COMMANDS, ALERTS …    │
└──────────────────────────────────────┬──────────────────────────────────┘
                                        │ telemetry.* / device.command.*
┌────────────────────────────────────────▼─────────────────────────────────┐
│  PROCESSING (read side — idempotent durable consumers)                    │
│  ┌──────────┐ ┌──────────┐ ┌──────────────┐ ┌──────────────┐ ┌─────────┐ │
│  │ Tracking │ │  Alert   │ │ Device-Health│ │ Notification │ │  Video  │ │
│  │ service  │ │ service  │ │   service    │ │   service    │ │ service │ │
│  └────┬─────┘ └────┬─────┘ └──────┬───────┘ └──────┬───────┘ └────┬────┘ │
│       │ owns its read-model DB (or schema); none reads gateway tables     │
│       ▼            ▼              ▼                ▼               ▼       │
│  [latest_loc]  [alerts]     [health_snap]    [deliveries]  writes →       │
│  [route_hist]  [alert_rule]                                device_command │
└───────────────────────────────────────────────────────────────────────────┘
                                        │ read-model queries
┌────────────────────────────────────────▼──────────────────────────────────┐
│  SERVING (BFF layer)                                                        │
│   Admin API/BFF      Customer API/BFF      Mobile API/BFF                    │
│   └─ Admin Portal    └─ Customer Portal    └─ Flutter app                    │
│   (OIDC/JWT · RBAC · tenant context on every request)                       │
└─────────────────────────────────────────────────────────────────────────────┘
```

### Component Responsibilities

| Component | Responsibility (what it owns) | Typical Implementation |
|-----------|-------------------------------|------------------------|
| **Device Gateway** | Decode JT808/1078; persist raw packet, then normalized event; track sessions/online-state; fast-ACK device; dispatch persisted commands; store command responses. **Only writer of gateway DB.** | Go, raw TCP server, pgx + sqlc, per-connection goroutine, command-dispatch worker polling `device_command` |
| **Gateway DB** | Durable source of truth for raw + normalized telemetry and command lifecycle. Append-only event tables. | PostgreSQL with `wal_level=logical`, one logical replication slot for Debezium |
| **Debezium Server** | Tail the WAL, emit one change event per row, route to a NATS subject by source table. **Standalone — no Kafka required.** | Debezium Server (Quarkus app) with the native NATS JetStream sink; or Debezium Server + Kafka if Kafka is later desired |
| **NATS JetStream** | Durable, replayable transport; per-stream retention; durable consumers with explicit ack + bounded redelivery; optional producer dedup via `Nats-Msg-Id`. | JetStream streams (TELEMETRY, DEVICE_COMMANDS, ALERTS, VIDEO, NOTIFICATIONS) bound to wildcard subjects |
| **Processing services** | Each consumes a subject subset, applies idempotency, builds a read model it solely owns. Tenant-aware. | Go durable consumers; own DB/schema per service; `processed_event` dedup table |
| **BFF / read-model APIs** | Serve portals/mobile from read models only; enforce OIDC/JWT + RBAC + tenant scoping. | Go (Chi/Gin); query read models; **never** read gateway raw/event tables |
| **Subscription service** | Plans + entitlements; checked by BFFs and Video service before privileged actions. | Go; entitlement-check API |

## Recommended Project Structure

Matches the README monorepo (`apps/services/packages/infrastructure`). Each Go service follows the standard internal layout.

```
vehicle-telemetry-platform/
├── services/
│   ├── device-gateway/          # write side: codec + persistence + dispatcher
│   │   ├── cmd/api/main.go
│   │   ├── internal/
│   │   │   ├── codec/            # JT808/1078 decode/encode (built fresh; PoC is reference)
│   │   │   ├── tcp/              # listener, session manager, fast-ACK
│   │   │   ├── repository/       # sqlc-generated; ONLY writer of gateway tables
│   │   │   ├── dispatcher/       # polls device_command, sends, writes responses
│   │   │   └── domain/
│   │   └── migrations/           # gateway schema (raw + normalized + command tables)
│   ├── tracking-service/         # consumes telemetry.position/status → location read model
│   ├── alert-service/            # consumes position/alarm/status/ai → alerts read model
│   ├── device-health-service/    # consumes status/position/command.response → health snapshot
│   ├── subscription-service/     # plans + entitlements
│   ├── notification-service/     # consumes alert.created → email/SMS/push
│   ├── video-service/            # writes device_command; NO direct device calls
│   ├── admin-api/ customer-api/ mobile-api/   # BFFs (read models only)
│   └── _template/                # health/ready, env config, structured logs, pgx, NATS
├── packages/
│   ├── shared-events/            # event envelope struct + schema_version + subject constants
│   ├── shared-tenant/            # tenant context propagation + RBAC middleware
│   └── shared-config/
├── infrastructure/
│   ├── postgres/                 # wal_level=logical, publication, REPLICA IDENTITY config
│   ├── debezium/                 # connector/sink config (tables → NATS subjects)
│   ├── nats/                     # stream + durable consumer definitions
│   └── docker/ k8s/
└── tools/
    └── simulator/                # JT808 TCP simulator (from PoC) — primary dev/test harness
```

### Structure Rationale

- **`device-gateway/internal/repository` is the sole writer of gateway tables.** No other service imports gateway repositories. This enforces the database-first boundary in code, not just convention.
- **Each processing service owns its read-model store.** Separate DB or separate schema; cross-service reads happen via the BFF or via events, never by querying another service's tables.
- **`packages/shared-events`** centralizes the event envelope and `schema_version`, so producers (Debezium routing/SMT) and consumers agree on shape and version handling.
- **`tools/simulator`** is first-class: the JT808 simulator drives the gateway over real TCP from day one, de-risking the protocol path without bench hardware.

## Architectural Patterns

### Pattern 1: Database-first ingestion (raw-then-normalized, same transaction)

**What:** Gateway persists the raw packet **and** its normalized event(s) in one DB transaction before ACKing the device. Raw is the audit/forensic source; normalized rows are what CDC propagates. Append-only event tables effectively act as an outbox.

**When to use:** When durability and replayability beat lowest-possible latency, and when you want a forensic raw record to re-parse after a codec fix. This is the right default for telemetry where loss is worse than a few ms of latency.

**Trade-offs:**
- (+) No event is published unless it is durably committed → no phantom events; full replay by re-tailing or re-emitting from raw.
- (+) Codec bug? Re-process `device_raw_message` to rebuild normalized rows.
- (−) Two writes per packet and CDC hop add end-to-end latency (sub-second, not real-time-RTOS).
- (−) Storage grows fast; raw table needs partitioning + retention from day one.

```go
// pseudo: single transaction, raw first then normalized, then fast ACK
tx := db.Begin(ctx)
rawID := repo.InsertRaw(tx, tenantID, deviceID, msgType, rawBytes, parsed)
switch msgType {
case "position": repo.InsertPosition(tx, tenantID, deviceID, vehicleID, rawID, pos)
case "alarm":    repo.InsertAlarm(tx, tenantID, deviceID, vehicleID, rawID, alm)
// ...
}
tx.Commit(ctx)        // only now is the event eligible for CDC
sendDeviceAck(conn)   // ACK after durable commit
```

### Pattern 2: CDC on normalized event tables (Debezium Server → NATS, no Kafka)

**What:** Debezium tails the Postgres WAL via a logical replication slot and emits one change event per inserted row, routed to a NATS JetStream subject **by source table** (`device_position_event` → `telemetry.position.created`, etc.). Use **Debezium Server** (standalone Quarkus app with native NATS JetStream sink) — Kafka/Kafka-Connect is **not** required for this stack.

**When to use:** When you want the application code decoupled from publishing (gateway just writes SQL) and you accept managing one CDC process. Ideal here because the gateway must stay simple and fast.

**Trade-offs:**
- (+) Gateway has zero broker code; publishing can't fail the write path.
- (+) Debezium Server avoids the operational weight of a full Kafka cluster; NATS JetStream is the only broker.
- (−) CDC events carry row state, not business intent — mitigated because the normalized tables already model intent (a row in `device_alarm_event` *is* an alarm).
- (−) Operational care: replication slot must be monitored — a stuck/abandoned slot bloats WAL and can fill the disk. `REPLICA IDENTITY` and publication setup must be correct.
- (−) One more moving part to run, restart-safe, and observe (slot lag).

> Topology note: prefer **insert-driven** subjects on append-only event tables (`*.created`). For `device_command`/`device_command_response`, updates matter (status transitions) — capture updates there and key the event on the command id + status.

### Pattern 3: Idempotent durable consumers (BYOID + dedup table)

**What:** Every consumer is idempotent. JetStream gives durable consumers with explicit ack and bounded redelivery (at-least-once), plus optional producer-side dedup via the `Nats-Msg-Id` header (time-windowed). True effect-once still requires a consumer-side dedup key. Use the event's stable `event_id` (derived from `source_table` + `source_record_id`) as the dedup key.

**When to use:** Always, for every CDC consumer. At-least-once delivery means duplicates *will* happen on redelivery/replay.

**Trade-offs:**
- (+) Safe to replay the whole stream (e.g., to rebuild a read model) without double-counting.
- (−) A `processed_event` table write per message; prune it on a window.

```go
// dedup at the read-model boundary, in the same tx as the read-model write
func handle(ctx, ev Event) error {
    tx := db.Begin(ctx)
    inserted := repo.MarkProcessed(tx, ev.TenantID, ev.EventID) // INSERT .. ON CONFLICT DO NOTHING
    if !inserted { tx.Rollback(); return ack() }                // already applied → ack & skip
    repo.ApplyToReadModel(tx, ev)                               // update latest_location, etc.
    tx.Commit(ctx)
    return ack()
}
```

### Pattern 4: Event envelope + schema versioning

**What:** Every event carries the README envelope: `event_id, event_type, tenant_id, device_id, vehicle_id, source_table, source_record_id, occurred_at, published_at, schema_version, payload`. `schema_version` lets consumers handle field additions without breaking. Define the envelope once in `packages/shared-events` and apply it via a Debezium SMT (single message transform) / routing config so producers and consumers never drift.

**When to use:** From the first event. Retrofitting a versioned envelope after consumers exist is painful.

**Trade-offs:** (+) Forward/backward-compatible evolution; (−) requires discipline — additive changes only, bump `schema_version` on breaking changes and branch in the consumer.

### Pattern 5: Command write-path (persist-then-dispatch)

**What:** No service calls the device directly. A command (e.g. `start_live_stream`) is written to `device_command` (status `pending`) by the Video/Admin service. The gateway's dispatcher picks it up (poll or CDC on `device.command.created`), sends it to the device over the live session, marks `sent`, and stores the device's reply in `device_command_response`. Device-health/video services consume `device.command.response.created` to learn the outcome.

**When to use:** All outbound device interactions. Guarantees commands are durable, auditable, retryable, and tenant-scoped.

**Trade-offs:**
- (+) Survives gateway restarts; full audit trail; uniform path for all command types.
- (+) `correlation_id` links request → dispatch → response across services.
- (−) Added latency vs a direct call; needs `expires_at`/timeout handling for offline devices (device may be offline when command is issued).

```
Video service → INSERT device_command(status=pending, correlation_id)
   → gateway dispatcher: SELECT pending for online device → send → UPDATE status=sent
   → device replies → INSERT device_command_response
   → CDC: device.command.response.created → device-health / video service updates state
```

### Pattern 6: CQRS read-model separation (hard boundary)

**What:** Write model = gateway tables. Read models = per-service query stores built by consumers. BFFs serve portals/mobile **exclusively** from read models. This is a non-negotiable rule from the README ("Customer-facing APIs must not read directly from gateway raw tables").

**When to use:** Always. It is the core decoupling that lets the write path stay simple/fast and the read path stay query-optimized and independently scalable.

**Trade-offs:** (+) Read and write scale independently; gateway schema can change without breaking APIs; (−) eventual consistency (a position is visible after the CDC hop), and data is stored more than once.

## Data Flow

### Telemetry ingest flow (device → portal)

```
MC105 packet
   ↓ TCP
Gateway: decode → BEGIN → INSERT raw → INSERT normalized event → COMMIT → ACK device
   ↓ WAL
Debezium Server: row → envelope → publish telemetry.position.created (NATS JetStream)
   ↓ durable consumer (at-least-once)
Tracking service: dedup(event_id) → UPDATE latest_location + INSERT route_history (one tx)
   ↓ query
Customer BFF: GET /vehicles/:id/location (tenant-scoped) → reads tracking read model
   ↓
Customer Portal map / Flutter live map
```

### Alert flow

```
telemetry.position/alarm/status/ai.created
   ↓ Alert service consumer (idempotent)
evaluate rules (overspeed/ignition/SOS/offline/GPS-lost/ADAS) → alert lifecycle row
   ↓ writes alert.created (its own outbox/event, CDC or direct publish)
Notification service: consume alert.created → apply subscription limits → email/SMS/push → record delivery
```

### Command flow (write-path)

```
Customer/Admin action → BFF → Video service: entitlement check (subscription) → INSERT device_command(pending)
   ↓ CDC device.command.created (or dispatcher poll)
Gateway dispatcher: device online? → send over session → UPDATE status=sent (or expire if offline)
   ↓ device reply
INSERT device_command_response → CDC device.command.response.created
   ↓
device-health/video service updates state; BFF surfaces result
```

### Tenant context flow

```
JWT (tenant claim) → BFF middleware sets tenant context → every query filtered by tenant_id
Gateway: tenant_id resolved at device-identification time (device→tenant mapping), stamped on every raw + normalized row
Events: tenant_id is a first-class envelope field → consumers filter/scope by it → read models partitioned by tenant_id
```

## Scaling Considerations

| Scale | Architecture Adjustments |
|-------|--------------------------|
| **Pilot (1–50 devices)** | Single Postgres, single Debezium Server, single NATS node, all services as one-replica deployments. Monorepo, docker-compose. Focus on correctness, not throughput. |
| **Growth (50–5k devices)** | Partition `device_raw_message` and event tables by time (monthly) + add retention/archival job. Scale gateway horizontally behind a TCP load balancer (sticky by device). Durable consumers can run >1 replica per service (JetStream work-queue/pull consumers). Watch replication-slot lag. |
| **Scale (5k+ devices)** | NATS JetStream cluster (R3) for HA; consider separate Postgres for hot vs cold telemetry; per-service read-model DBs sized independently; possibly shard gateway DB by tenant. Move raw retention to object storage (S3) after a window. |

### Scaling Priorities

1. **First bottleneck: raw/event table growth + WAL/slot pressure.** Partition append-only tables by time and add retention from day one; monitor replication-slot lag so an unhealthy Debezium can't bloat WAL and fill the disk.
2. **Second bottleneck: single Debezium Server / single NATS node as SPOFs.** Make Debezium restart-safe (it resumes from slot offset) and observable first; cluster NATS JetStream before chasing consumer throughput.
3. **Third: gateway TCP connection capacity.** Per-connection goroutine model in Go scales far, but plan sticky load-balancing and graceful session migration before it's urgent.

## Anti-Patterns

### Anti-Pattern 1: Gateway publishes directly to the broker

**What people do:** Skip CDC; have the gateway write to Postgres *and* publish to NATS in the request path.
**Why it's wrong:** Dual write — the two actions aren't atomic. A crash between them yields either a lost event (DB committed, publish failed) or a phantom event (published, DB rolled back). It also couples the gateway to broker availability and adds latency to device ACK. This is precisely what the database-first design avoids.
**Do this instead:** Write only to the DB (raw + normalized in one tx); let Debezium/CDC be the single source of published events. If you ever need lower latency than CDC, use a transactional outbox table — never a raw dual write.

### Anti-Pattern 2: BFFs / portals querying gateway tables directly

**What people do:** Customer API joins `device_position_event` to render the live map "to avoid duplicating data."
**Why it's wrong:** Couples customer-facing APIs to the write schema, defeats CQRS, lets read load hit the WAL-heavy ingest database, and breaks tenant/read-model independence. Explicitly forbidden by the coding rules.
**Do this instead:** BFFs read only from read models maintained by processing services (tracking/alert/health). Accept eventual consistency.

### Anti-Pattern 3: Non-idempotent consumers (assuming exactly-once)

**What people do:** Treat JetStream delivery as exactly-once and apply each event unconditionally.
**Why it's wrong:** Delivery is at-least-once; redelivery on consumer crash or stream replay double-counts (inflated distance, duplicate alerts/notifications).
**Do this instead:** Dedup on a stable `event_id` in the same transaction as the read-model write (`INSERT ... ON CONFLICT DO NOTHING`). Optionally set `Nats-Msg-Id` for producer-side windowed dedup as defense-in-depth.

### Anti-Pattern 4: Direct device calls from business services

**What people do:** Video service opens a socket to the device to start a stream.
**Why it's wrong:** Bypasses persistence/audit, breaks the single-owner-of-the-device-session rule (gateway owns the connection), loses retry/expiry/correlation, and can't handle offline devices cleanly.
**Do this instead:** Persist to `device_command`; gateway dispatcher sends it; store `device_command_response`. Always persist-then-dispatch.

### Anti-Pattern 5: Tenant filtering only at the API layer

**What people do:** Apply `tenant_id` filters in BFF handlers but leave it implicit in gateway/consumers.
**Why it's wrong:** A single missed filter leaks cross-tenant data; raw/event rows without `tenant_id` can't be safely re-derived.
**Do this instead:** Stamp `tenant_id` on every raw and normalized row at ingest, carry it in the event envelope, and filter on it in every consumer and read-model query. Consider Postgres Row-Level Security on read models as a backstop.

## Integration Points

### External Services

| Service | Integration Pattern | Notes |
|---------|---------------------|-------|
| MC105 device | Persistent TCP, JT/T 808 + JT/T 1078 | Gateway owns the session; ACK fast; commands via dispatcher. Use PoC simulator as test harness. |
| S3-compatible storage | Async upload (later milestone) | Video clips/raw retention archival; v1 only writes video commands as skeleton. |
| Email/SMS/Push providers | Notification service outbound | Apply subscription limits; track delivery status; WhatsApp deferred. |
| OIDC provider | JWT validation at BFFs | Tenant claim drives tenant context + RBAC. |

### Internal Boundaries

| Boundary | Communication | Notes |
|----------|---------------|-------|
| Gateway → everything | CDC events only (via Debezium → NATS) | Gateway never calls a business service directly. |
| Business service → gateway (commands) | Write `device_command`; gateway dispatches | Persist-then-dispatch; correlation_id links the lifecycle. |
| Processing service ↔ processing service | Events (NATS), or via BFF | No cross-service table reads. |
| BFF → read models | Direct DB reads (read models only) | Never read gateway raw/event tables. |
| Service → Subscription | Sync entitlement-check API | Gate privileged actions (video, limits) before writing commands. |

## Suggested Build Order (backend-pipeline-first)

Dependencies flow left-to-right; build the thinnest end-to-end vertical slice first, then widen.

1. **Foundations:** monorepo skeleton, Go service template (health/ready, env config, structured logs + correlation IDs, pgx), `packages/shared-events` (envelope + `schema_version`), `packages/shared-tenant`. *Blocks everything.*
2. **Gateway DB schema:** migrations for tenants/customers/fleets/vehicles/devices + all gateway event/command tables, with indexes and time-partitioning on raw/event tables. *Blocks gateway and CDC.*
3. **Device Gateway (ingest write-path):** HTTP `/ingest/test` first for fast iteration, then TCP + JT808 codec; raw-then-normalized in one tx; session/online tracking; fast ACK. Drive with the **PoC simulator**. *Produces the data CDC needs.*
4. **CDC + broker plumbing:** Postgres `wal_level=logical` + publication/REPLICA IDENTITY; Debezium Server with NATS JetStream sink; table→subject routing; NATS streams (TELEMETRY, DEVICE_COMMANDS, …) + durable consumers. *Connects write side to read side.*
5. **First consumer end-to-end — Tracking service:** idempotent consumer (`processed_event` dedup), latest-location + route-history read model, `GET /vehicles/:id/location`. **This is the smallest full pipeline proof: device → DB → CDC → NATS → read model → API.** Validate before widening.
6. **Alert service:** consume position/alarm/status/ai; rules + alert lifecycle; emit `alert.created`.
7. **Device-Health service:** consume status/position/command.response; latest health snapshot.
8. **Command write-path:** gateway dispatcher (poll/CDC on `device.command.created`), `device_command_response` storage; **Video service skeleton** writes `device_command` only (no media path).
9. **Subscription service:** plans + entitlement-check API (needed to gate command/video actions).
10. **Notification service:** consume `alert.created`; email/SMS/push with delivery tracking + limits.
11. **Tenant-aware RBAC foundation + BFFs:** Admin/Customer/Mobile APIs reading **only** read models; OIDC/JWT + tenant context. (Portals are later, but BFF contracts close the pipeline.)

> Critical path to "core value working": steps 1→5 deliver the database-first pipeline proven end-to-end. Everything after widens coverage on the same proven backbone.

## Database-first vs Gateway-publishes-directly (decision)

| Dimension | Database-first + CDC (chosen) | Gateway publishes to broker directly |
|-----------|-------------------------------|--------------------------------------|
| Atomicity | Single DB tx; CDC publishes only committed rows → no dual-write | Dual write → lost/phantom events on partial failure |
| Gateway simplicity | Gateway only writes SQL; no broker code in hot path | Gateway couples to broker availability + retry logic |
| Replay/forensics | Re-tail WAL or re-emit from raw; re-parse after codec fixes | No durable raw source unless added separately |
| Latency | Extra CDC hop (sub-second) | Lower latency |
| Operational cost | Must run + monitor Debezium + replication slot | Fewer moving parts |
| Intent in events | Mitigated: normalized tables already model intent | Full control of event shape |

**Verdict:** Database-first + CDC is the right call for this telemetry domain — durability and decoupling dominate, and the sub-second CDC latency is acceptable. The one real cost is operating Debezium Server + the Postgres replication slot, which must be monitored from day one. If a future feature needs lower latency or richer event intent than table-CDC gives, introduce a **transactional outbox table** (enriched events written in the same tx) rather than reverting to gateway-direct dual writes.

## Sources

- [Debezium Server documentation](https://debezium.io/documentation/reference/stable/operations/debezium-server.html) — standalone Debezium with native NATS JetStream sink (HIGH; 403 on direct fetch, corroborated by release notes below)
- [Debezium 3.5.0.Final release notes](https://debezium.io/blog/2026/03/31/debezium-3-5-final-released/) — configurable NATS JetStream stream name (HIGH)
- [Debezium 3.2.0.Final release notes](https://debezium.io/blog/2025/07/09/debezium-3-2-final-released/) — header propagation into JetStream (HIGH)
- [Capture data change in PostgreSQL with Debezium and NATS JetStream — Notch](https://wearenotch.com/blog/capture-data-change-in-postgresql-debezium-nats-jetstream/) — concrete Debezium→NATS topology, logical replication slot mechanics (MEDIUM)
- [Data Synchronization with PostgreSQL, Debezium, and NATS — dev.to](https://dev.to/bobur/data-synchronization-in-microservices-with-postgresql-debezium-and-nats-a-practical-guide-ck9) — Debezium-as-NATS-producer, one-topic-per-table (MEDIUM)
- [CDC vs Outbox Pattern — Luke Greene / Medium](https://medium.com/@luke.greene86/change-data-capture-vs-outbox-pattern-how-to-choose-the-right-tool-for-reliable-event-delivery-e8ee8f5f50bd) — trade-offs: intent loss, at-least-once, hybrid (MEDIUM)
- [Transactional outbox pattern — AWS Prescriptive Guidance](https://docs.aws.amazon.com/prescriptive-guidance/latest/cloud-design-patterns/transactional-outbox.html) — dual-write avoidance, exactly-once semantics (HIGH)
- [NATS JetStream deduplication — nats.io blog](https://nats.io/blog/nats-jetstream-deduplication-for-lfh/) — Nats-Msg-Id windowed dedup (HIGH)
- [NATS JetStream model deep dive — NATS docs](https://docs.nats.io/using-nats/developer/develop_jetstream/model_deep_dive) — durable consumers, explicit ack, redelivery (HIGH)
- README.md / PROJECT.md (this repo) — authoritative gateway schema, CDC subjects, event envelope, coding rules (HIGH)

---
*Architecture research for: database-first vehicle-telemetry ingestion platform*
*Researched: 2026-06-20*
