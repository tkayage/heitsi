# Phase 3: CDC + Broker Plumbing - Research

**Researched:** 2026-06-21
**Domain:** Change Data Capture (Debezium Server + Postgres logical replication) → NATS JetStream, transactional outbox
**Confidence:** HIGH

<user_constraints>
## User Constraints (from CONTEXT.md)

### Locked Decisions

**Subject Routing & Event Envelope**
- Routing via the **Outbox pattern** + Debezium **Outbox Event Router SMT** — the SMT maps the `subject` column straight to the NATS subject (Option B). Chosen over SMT topic-rewrite (Option A) and a thin relay (Option C).
- The gateway assembles the **full 11-field CDC-03 envelope in Go** and writes it as the `outbox_event.payload` JSON — not assembled from CDC `after` columns by an SMT. Fields: event_id, event_type, tenant_id, device_id, vehicle_id, source_table, source_record_id, occurred_at, published_at, schema_version, payload.
- Single shared **`outbox_event`** table: `(id, aggregate_type, aggregate_id, event_type, subject, tenant_id, payload, created_at)`.
- The outbox row is inserted in the **same transaction** as the raw + normalized event (transactional outbox). This extends the Phase 1 persist-raw-then-normalize transaction.
- Per-type subjects: `telemetry.position.created`, `telemetry.alarm.created`, `telemetry.status.created`, `telemetry.ai_event.created`, `telemetry.video.created`, `device.command.created`, `device.command.response.created`. The `subject` column carries the exact target subject.

**Snapshot & Connector Lifecycle**
- **`snapshot.mode = no_data`** (schema-only). `never`/`initial` rejected.
- Logical decoding plugin **`pgoutput`**.
- Postgres **publication scoped to the `outbox_event` table only**.
- Debezium deployed as a **single `quay.io/debezium/server:3.5` container** in docker-compose.

**NATS JetStream Streams & Consumers**
- **One stream** capturing `telemetry.>` and `device.>`. (NOT stream-per-type.)
- **Limits retention** — events persist independent of consumer ack. WorkQueue rejected.
- Retention sized to tolerate a deploy/downtime window: **max-age ~7 days + a max-bytes cap**.
- **Durable pull consumers, one per service**, using the new `jetstream` package with `AckExplicitPolicy`.

**WAL/Slot Safety & Monitoring**
- **`heartbeat.interval.ms = 10000`** plus a heartbeat action that touches a heartbeat table, so the slot advances during low-telemetry windows.
- **`max_slot_wal_keep_size` bounded** (~2GB) so the slot is dropped rather than filling the disk. Unbounded rejected.
- Monitoring: **SQL probe on `pg_replication_slots`** (slot lag) + disk-free, surfaced as first-class alerts (log/metric in v1; full Prometheus deferred).
- Documented recovery: a dropped slot → connector recreates with `no_data` and resumes from the current LSN (bounded data loss is the deliberate trade vs disk-full).

### Claude's Discretion
- (Within the locked design) exact property values for heartbeat table DDL, stream/consumer config knobs (ack_wait, max_deliver), monitoring probe cadence, and whether streams/consumers are provisioned via `nats` CLI vs a Go bootstrap step. Research recommends below.

### Deferred Ideas (OUT OF SCOPE)
- Consumer idempotency (CDC-05) and the first read-model consumer — Phase 4.
- Full Prometheus/Grafana observability stack — v1 uses log/metric + SQL probes.
- AI-event normalization source decision — parked at project level (see memory).
</user_constraints>

<phase_requirements>
## Phase Requirements

| ID | Description | Research Support |
|----|-------------|------------------|
| CDC-01 | Debezium captures inserts on gateway event tables and publishes them to NATS JetStream | Debezium Server 3.5 (pgoutput) → outbox table → native nats-jetstream sink. The publication is scoped to `outbox_event`; the Go write-path inserts the outbox row in the existing ingest tx so every normalized event becomes an outbox INSERT that Debezium captures. |
| CDC-02 | Events routed to per-type subjects | Outbox Event Router SMT with `route.by.field=subject`, `route.topic.regex=(?<routedByValue>.*)`, `route.topic.replacement=${routedByValue}` → the outbox `subject` column value becomes the topic, which the NATS sink uses verbatim as the subject (`streamNameMapper.map(record.destination())`). |
| CDC-03 | Each published event carries the standard 11-field envelope | Envelope assembled in Go (`packages/shared-events.Envelope`, already defined) and written to `outbox_event.payload`; SMT lifts that JSON to the message body via `table.expand.json.payload=true` + `table.field.event.payload=payload`. |
| CDC-04 | Replication slot protected against WAL growth | `heartbeat.interval.ms=10000` + `heartbeat.action.query` on a captured heartbeat table; bounded `max_slot_wal_keep_size`; SQL probe on `pg_replication_slots.wal_status`/retained-WAL + disk-free alerts. |
</phase_requirements>

## Summary

This phase wires the database-first gateway to the event bus using a **transactional outbox**: every normalized telemetry event already lands in one tenant-scoped transaction (Phase 1's `PersistMessage`); this phase adds one more INSERT into a new `gateway.outbox_event` table inside that *same* transaction. The gateway assembles the full 11-field envelope (the `events.Envelope` struct already exists in `packages/shared-events`) and writes it as the outbox row's `payload` JSONB, with the exact target NATS subject in a dedicated `subject` column.

Debezium Server 3.5 (single `quay.io/debezium/server:3.5` container) tails Postgres via `pgoutput` against a publication scoped to **only** `outbox_event` (plus a heartbeat table — see Pitfall 1). The **Outbox Event Router SMT** reads the `subject` column and rewrites the record's topic to that exact value; the native **nats-jetstream sink** then publishes each event to a NATS subject equal to the (mapped) topic name [VERIFIED: debezium-server source `NatsJetStreamChangeConsumer` uses `streamNameMapper.map(rec.destination())`]. So `outbox_event.subject = "telemetry.position.created"` lands on NATS subject `telemetry.position.created` carrying the envelope JSON as the message body.

Durability and WAL-safety are the acceptance criteria. A **single Limits-retention stream** (`telemetry.>`, `device.>`, file storage, ~7d max-age + max-bytes cap) lets multiple independent **durable pull consumers** (one per service, `AckExplicitPolicy`) each read the full stream — a consumer down for a deploy loses nothing. The slot is protected by a heartbeat action query (advances the slot in quiet windows) plus a bounded `max_slot_wal_keep_size` (slot is invalidated rather than filling disk), monitored by a SQL probe on `pg_replication_slots`.

**Primary recommendation:** Add `gateway.outbox_event` + a `gateway.debezium_heartbeat` table as one goose migration; add the outbox INSERT (sqlc query) to the existing `PersistMessage`/`PersistEvents`/handshake/command tx; create a Postgres publication over `outbox_event` + `debezium_heartbeat`; provision the JetStream stream + per-service consumers **in Go on startup** (idempotent `CreateOrUpdateStream`/`CreateOrUpdateConsumer`) and set Debezium's sink `create-stream=false` to avoid stream-overlap conflicts; add the Debezium Server container with the Outbox Event Router SMT mapping `subject` → topic verbatim.

## Architectural Responsibility Map

| Capability | Primary Tier | Secondary Tier | Rationale |
|------------|-------------|----------------|-----------|
| Envelope assembly (11 fields) | API/Backend (gateway Go) | — | Envelope is domain data minted at ingest; must not depend on CDC `after` columns (CONTEXT decision). Reuses `events.Envelope`. |
| Transactional outbox write | Database/Storage (Postgres tx) | API/Backend (gateway) | Atomicity with the normalized event row is the whole point — same tenant-scoped tx. |
| CDC capture | CDC/Infra (Debezium Server) | Database/Storage (logical replication slot) | Debezium tails the WAL; Postgres owns slot/publication state. |
| Subject routing | CDC/Infra (Debezium SMT) | — | Outbox Event Router rewrites topic from the `subject` column; declarative, no service code. |
| Stream/consumer provisioning | API/Backend (Go bootstrap) | CDC/Infra (NATS server) | Exact stream subjects + retention need explicit control; Go `jetstream` CreateOrUpdate is idempotent and version-controlled. |
| WAL/slot safety | Database/Storage (Postgres config) | CDC/Infra (Debezium heartbeat) | `max_slot_wal_keep_size` is a Postgres GUC; heartbeat is a Debezium feature touching a Postgres table. |
| Slot/disk monitoring | API/Backend (SQL probe) | — | A small Go ticker querying `pg_replication_slots` + disk-free, emitting structured-log alerts. |

## Standard Stack

### Core
| Library / Component | Version | Purpose | Why Standard |
|---------------------|---------|---------|--------------|
| Debezium Server | `quay.io/debezium/server:3.5` (3.5.x line; 3.5.0.Final 2026-03-31) | CDC from `outbox_event` → NATS JetStream | First-party native `nats-jetstream` sink; no Kafka, no custom bridge [CITED: debezium.io 3.5 release blog]. Matches CLAUDE.md pin. |
| Outbox Event Router SMT | bundled in Debezium 3.5 | Maps outbox columns → topic/subject + lifts payload | The declarative Option-B mechanism the CONTEXT locked [CITED: debezium.io outbox-event-router]. |
| Postgres `pgoutput` | PG16 (already running) | Logical decoding plugin | Built-in, Debezium-supported, no `wal2json` install (CLAUDE.md). |
| NATS Server | `nats:2.11` (JetStream) | Broker + durable persistence | One static binary; Limits streams + durable pull consumers (CLAUDE.md pin). |
| nats.go `jetstream` pkg | `github.com/nats-io/nats.go` **v1.52.0** (2026-05-07) | Go client: provision stream/consumers, (Phase 4) consume | New `jetstream` subpackage is the supported API [VERIFIED: proxy.golang.org @latest v1.52.0; pkg.go.dev `/jetstream` HTTP 200]. |
| pgx v5 / sqlc / goose | pgx **v5.9.2**, sqlc 1.31.x, goose **v3.27.1** | Outbox table migration + typed INSERT in the ingest tx | Already the project's stack (go.mod ground truth). |

### Supporting
| Library / Tool | Version | Purpose | When to Use |
|----------------|---------|---------|-------------|
| `nats` CLI | latest (2.11-compatible) | `nats stream report`, `nats consumer info`, `nats sub` | Verification + debugging during this phase (CONTEXT specifics). |
| testcontainers-go (postgres module) | v0.43.0 (already in go.mod) | Integration tests for the outbox write | Already used for ingest tests. See Validation Architecture for the Debezium+NATS span caveat. |
| `github.com/nats-io/nats.go` (core) | v1.52.0 | TCP connect under the jetstream context | Pulled transitively with the jetstream subpackage. |

### Alternatives Considered (all rejected by CONTEXT — listed for completeness only)
| Instead of | Could Use | Tradeoff (why rejected) |
|------------|-----------|-------------------------|
| Outbox SMT (Option B) | SMT topic-rewrite on table-derived subjects (Option A) | A maps `{prefix}.{schema}.{table}` then regex-renames; can't carry an arbitrary per-row subject as cleanly. CONTEXT chose B for exact subject control. |
| Outbox SMT | Thin Go relay (Option C) | New service, new at-least-once hop to make idempotent. Rejected. |
| Debezium Server | Debezium on Kafka Connect | Requires a Kafka cluster + Connect; pure overhead for a solo dev. |
| Go-provisioned streams | Debezium `create-stream=true` | The sink's auto stream uses the `subjects` filter; we want exact `telemetry.>`+`device.>` with explicit retention. Provision in Go, set sink `create-stream=false` (see Pitfall 3). |

**Installation (Go module):**
```bash
# in services/<consumer-service> (Phase 4) and the gateway bootstrap (Phase 3 provisioner)
go get github.com/nats-io/nats.go@v1.52.0
# import path for the new API:
#   github.com/nats-io/nats.go/jetstream
```

**Version verification performed:**
- `github.com/nats-io/nats.go` → **v1.52.0**, published **2026-05-07** [VERIFIED: proxy.golang.org @latest]. `jetstream` subpackage present in v1.52.0 [VERIFIED: pkg.go.dev HTTP 200].
- `quay.io/debezium/server:3.5` → 3.5.x line, 3.5.0.Final released 2026-03-31 [CITED: debezium.io blog]. Pin the `3.5` floating tag per CLAUDE.md, or pin a concrete `3.5.x.Final` for reproducibility.
- pgx v5.9.2, goose v3.27.1 → ground truth from `services/device-gateway/go.mod`.

## Package Legitimacy Audit

> This phase adds **one** new Go module dependency (`nats.go`) for the provisioner; all other components are Docker images already named in CLAUDE.md.

| Package | Registry | Age | Downloads | Source Repo | Verdict | Disposition |
|---------|----------|-----|-----------|-------------|---------|-------------|
| `github.com/nats-io/nats.go` | Go proxy (not npm) | mature (v1.52.0, May 2026; project years old) | — (Go ecosystem) | github.com/nats-io/nats.go | **OK** | Approved — official NATS Go client, CLAUDE.md-mandated |
| `quay.io/debezium/server:3.5` | quay.io (OCI) | mature | — | github.com/debezium/debezium-server | **OK** | Approved — CLAUDE.md pin |
| `nats:2.11` | Docker Hub official | mature | — | github.com/nats-io/nats-server | **OK** | Approved — CLAUDE.md pin |

**Note on the legitimacy seam:** `gsd-tools query package-legitimacy check` rated `nats.go` **SUS**, but it queried the **npm** registry (`exists: null`, `no-repository`). `nats.go` is a **Go module**, not an npm package — the SUS verdict is a false negative from the wrong ecosystem. Ground-truth verification (proxy.golang.org @latest = v1.52.0, official `nats-io/nats.go` repo, CLAUDE.md-mandated) confirms **OK**. No `checkpoint:human-verify` needed.

**Packages removed due to [SLOP] verdict:** none
**Packages flagged as suspicious [SUS]:** none (the one SUS was a wrong-ecosystem false positive, resolved above)

## Architecture Patterns

### System Architecture Diagram

```
 JT/T 808 device frame
        │
        ▼
 ┌──────────────────────────────────────────────────────────────────┐
 │ device-gateway (Go)  — ONE tenant-scoped transaction (WithTenant) │
 │                                                                    │
 │  1. INSERT device_raw_message      (RETURNING id)  [existing]      │
 │  2. INSERT device_position/alarm/… (raw_message_id)[existing]      │
 │  3. build events.Envelope (11 fields) in Go        [NEW]           │
 │  4. INSERT gateway.outbox_event                    [NEW]           │
 │       (aggregate_type, aggregate_id, event_type,                   │
 │        subject, tenant_id, payload=envelope-JSON)                  │
 │            COMMIT  ──►  only then ACK the device (GW-08 unchanged)  │
 └──────────────────────────────────────────────────────────────────┘
        │ logical replication (pgoutput, slot, publication=outbox_event+heartbeat)
        ▼
 ┌──────────────────────────────────────────────────────────────────┐
 │ Debezium Server 3.5  (quay.io/debezium/server:3.5)                 │
 │   source: PostgresConnector, snapshot.mode=no_data                 │
 │   SMT: Outbox Event Router                                         │
 │     route.by.field=subject                                         │
 │     route.topic.regex=(?<routedByValue>.*)                         │
 │     route.topic.replacement=${routedByValue}   ── topic = subject  │
 │     table.expand.json.payload=true             ── payload → body   │
 │   sink: nats-jetstream  (subject = mapped topic, verbatim)         │
 └──────────────────────────────────────────────────────────────────┘
        │ publish(subject="telemetry.position.created", body=envelope JSON)
        ▼
 ┌──────────────────────────────────────────────────────────────────┐
 │ NATS JetStream (nats:2.11)                                         │
 │   ONE stream "HEITSI_EVENTS": subjects [telemetry.>, device.>]     │
 │     retention=Limits, storage=File, max_age≈7d, max_bytes=<cap>    │
 │   durable pull consumers (one per service, Phase 4):               │
 │     AckExplicitPolicy, ack_wait, max_deliver, FilterSubject        │
 └──────────────────────────────────────────────────────────────────┘
        │ (Phase 4) Consume() + msg.Ack()  — a down consumer loses nothing
        ▼
   read-model consumers (OUT OF SCOPE this phase)
```

### Recommended Project Structure (additions only)
```
services/device-gateway/
├── migrations/
│   └── 00009_outbox_and_heartbeat.sql      # NEW: outbox_event + debezium_heartbeat
├── queries/
│   └── outbox.sql                          # NEW: InsertOutboxEvent (:exec or :one)
├── ingest/
│   ├── outbox.go                           # NEW: build envelope → outbox params
│   ├── repository.go                       # MODIFY: add outbox INSERT to the tx
│   └── service.go                          # MODIFY: derive subject/event_type per event
└── broker/                                 # NEW (or reuse a shared pkg)
    └── provision.go                        # idempotent stream+consumer bootstrap (jetstream)

infrastructure/docker/
├── docker-compose.yml                      # MODIFY: add nats + debezium services
└── debezium/
    └── application.properties              # NEW: Debezium Server config (or inline env)

packages/shared-events/                     # REUSE: Envelope already defined
```

### Pattern 1: Transactional Outbox (extend the existing ingest tx)
**What:** Insert the outbox row in the *same* `WithTenant` transaction as the raw + normalized rows. No separate publish step in Go — Debezium is the publisher.
**When to use:** Every normalized event the gateway produces (position, alarm, status, ai_event, video, command, command_response).
**Example (extending `PersistMessage`, mirrors the existing repo pattern):**
```go
// Source: services/device-gateway/ingest/repository.go (existing PersistMessage shape)
// Add INSIDE the existing WithTenant(ctx, r.pool, tenantID, func(tx pgx.Tx) error { ... })
qtx := r.q.WithTx(tx)
rawID, err := qtx.InsertDeviceRawMessage(ctx, raw)          // existing
// ... existing position/alarm/status inserts (each RETURNING id) ...
for _, ob := range outboxRows {                              // NEW
    if err := qtx.InsertOutboxEvent(ctx, ob); err != nil {   // same tx → atomic
        return err                                           // rollback → device NOT ACKed
    }
}
return nil
```
Key point: the source event PK (the bigint `RETURNING id`) becomes the envelope's `source_record_id` (string) and the outbox `aggregate_id`, so the outbox row is built *after* the event insert returns its id. `published_at` is left null in Go (the row's `created_at`/Debezium emission time is the publish moment) **or** set to `now()` at insert; `occurred_at` comes from the device (`gps_time`/`event_time`). Per CONTEXT, the envelope's `published_at` is conceptually "set at publish time" — simplest correct choice: stamp it at the outbox INSERT with `now()` (close enough to emission; avoids needing an SMT to mutate JSON).

### Pattern 2: Outbox Event Router → exact subject
**What:** The SMT reads `route.by.field` column, applies `route.topic.regex`, substitutes into `route.topic.replacement`, and the NATS sink publishes to that topic name as the subject.
**Config (Debezium Server properties):**
```properties
# Source: debezium.io outbox-event-router (defaults quoted in State of the Art)
debezium.transforms=outbox
debezium.transforms.outbox.type=io.debezium.transforms.outbox.EventRouter
debezium.transforms.outbox.route.by.field=subject
debezium.transforms.outbox.route.topic.regex=(?<routedByValue>.*)
debezium.transforms.outbox.route.topic.replacement=${routedByValue}
debezium.transforms.outbox.table.field.event.id=id
debezium.transforms.outbox.table.field.event.key=aggregate_id
debezium.transforms.outbox.table.field.event.payload=payload
debezium.transforms.outbox.table.expand.json.payload=true
# carry tenant_id as a Kafka/NATS header if useful for routing/observability:
debezium.transforms.outbox.table.fields.additional.placement=tenant_id:header:tenant_id
```
[CITED: debezium.io/documentation/.../outbox-event-router.html — defaults: `route.by.field=aggregatetype`, `route.topic.regex=(?<routedByValue>.*)`, `route.topic.replacement=outbox.event.${routedByValue}`, `table.field.event.payload=payload`, `table.field.event.key=aggregateid`, `table.expand.json.payload=false`.]

### Pattern 3: Idempotent stream + consumer provisioning in Go
**What:** On startup, `CreateOrUpdateStream` / `CreateOrUpdateConsumer` so re-runs are safe.
**Example:**
```go
// Source: github.com/nats-io/nats.go/jetstream README
nc, _ := nats.Connect(natsURL)
js, _ := jetstream.New(nc)
_, err := js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
    Name:      "HEITSI_EVENTS",
    Subjects:  []string{"telemetry.>", "device.>"},
    Retention: jetstream.LimitsPolicy,        // events persist independent of ack
    Storage:   jetstream.FileStorage,
    MaxAge:    7 * 24 * time.Hour,            // deploy-window tolerance
    MaxBytes:  <cap>,                         // disk-bound the stream
})
// Phase 4 adds per-service durable consumers (here for forward reference):
_, err = js.CreateOrUpdateConsumer(ctx, "HEITSI_EVENTS", jetstream.ConsumerConfig{
    Durable:       "tracking",
    AckPolicy:     jetstream.AckExplicitPolicy,
    AckWait:       30 * time.Second,
    MaxDeliver:    -1,                        // redeliver until acked (idempotency is Phase 4)
    FilterSubject: "telemetry.position.created",
})
```

### Anti-Patterns to Avoid
- **Publishing to NATS from Go after the commit.** Defeats the whole outbox; reintroduces the dual-write gap. Debezium is the only publisher.
- **`snapshot.mode=initial`/`always`.** Replays all historical `outbox_event` rows as fresh events on connector (re)start. CONTEXT mandates `no_data`.
- **Letting Debezium auto-create the stream with a wildcard `subjects` filter.** Causes stream-overlap collisions with the Go-provisioned stream (see Pitfall 3). Set sink `create-stream=false`.
- **Publication over all gateway tables.** The publication must be scoped to `outbox_event` (+ heartbeat). A broad publication floods the slot with non-event rows.
- **Heartbeat table NOT in the publication.** The heartbeat action then produces no captured change → slot never advances → WAL grows anyway (Pitfall 1).

## Don't Hand-Roll

| Problem | Don't Build | Use Instead | Why |
|---------|-------------|-------------|-----|
| Capturing inserts → bus | A Go LISTEN/NOTIFY or polling relay | Debezium Server native nats-jetstream sink | Offset tracking, restart safety, exactly-the-WAL semantics are solved; a relay is a new at-least-once hop. |
| Column → subject routing | Custom topic-string building in a relay | Outbox Event Router SMT (`route.by.field`) | Declarative, version-pinned, zero service code. |
| Slot advancing in quiet windows | A cron that writes dummy rows | Debezium `heartbeat.interval.ms` + `heartbeat.action.query` | First-party, tied to the connector lifecycle. |
| Idempotent stream/consumer creation | `if exists … else create` dance | `jetstream.CreateOrUpdateStream/Consumer` | Single idempotent call; converges config on re-run. |
| Bounding WAL on a stuck slot | App-level WAL watcher that drops the slot | `max_slot_wal_keep_size` GUC | Postgres invalidates the slot itself rather than filling disk. |

**Key insight:** Almost the entire phase is *configuration*, not code. The only new Go is: one sqlc INSERT, the envelope-build helper, and a ~30-line idempotent provisioner. Everything else is Debezium properties + Postgres DDL/GUCs + a JetStream stream config.

## Runtime State Inventory

> This is not a rename/refactor phase, but it **provisions durable runtime state** outside the repo (a replication slot, a publication, a NATS stream/consumers). Documented here so the planner adds explicit create/teardown + recovery tasks.

| Category | Items Found | Action Required |
|----------|-------------|------------------|
| Stored data | NEW `gateway.outbox_event` table (grows unbounded unless pruned — Open Question #1); NEW `gateway.debezium_heartbeat` (1 row, updated each heartbeat). | goose migration creates both; consider a retention/prune policy for `outbox_event` (deferred sizing). |
| Live service config | Postgres **replication slot** (e.g. `heitsi_outbox_slot`) + **publication** (e.g. `heitsi_outbox_pub`) created by Debezium/`publication.autocreate.mode` — lives in Postgres, **not** in git. NATS **stream** `HEITSI_EVENTS` + per-service **durable consumers** — live in NATS server state, not git. | Slot/publication: created via Debezium props (autocreate) or an explicit `CREATE PUBLICATION` migration; document drop+recreate recovery. Stream/consumers: provisioned idempotently in Go on startup (in git as code). |
| OS-registered state | None — all containers; no host-level task registration. | None. |
| Secrets/env vars | `NATS_URL` (already a forward-compat seam in `config.go`); Debezium needs `DATABASE_URL`/host creds + (optional) NATS auth (CLAUDE.md: JWT/seed since 2.7). v1 dev: no NATS auth. | Add Debezium env (source DB creds, slot/publication/topic.prefix names) to compose. |
| Build artifacts | sqlc-generated `db/sqlc/*` regenerates after the new `outbox.sql` query + migration. | Re-run `sqlc generate` (already in `go generate`). |

**The canonical question — what durable state exists after the code is deployed?** A Postgres slot + publication, and a NATS stream + N durable consumers. A connector restart with `no_data` resumes from the current LSN; a **dropped/invalidated slot** is the deliberate WAL-safety trade and must have a documented recovery (recreate slot → connector restarts from current LSN → bounded gap).

## Common Pitfalls

### Pitfall 1: Heartbeat action query touches a table NOT in the publication
**What goes wrong:** You set `heartbeat.interval.ms` + a `heartbeat.action.query` UPDATE on a heartbeat table, but the slot still doesn't advance in quiet windows and WAL grows.
**Why it happens:** Debezium's heartbeat advances the confirmed LSN **only if the change it writes is actually captured**. "The action query must operate on a table that is included in the connector's filter configuration." [VERIFIED: Debezium PG connector docs + Red Hat user guide]. With `publication.autocreate.mode=filtered`, Debezium adds tables in `table.include.list` to the publication — so the heartbeat table must be in **both** `table.include.list` and the publication.
**How to avoid:** Include the heartbeat table in `debezium.source.table.include.list` (alongside `outbox_event`); let `publication.autocreate.mode=filtered` add it, or `CREATE PUBLICATION … FOR TABLE outbox_event, debezium_heartbeat`. The action query must produce a row change, e.g. `UPDATE gateway.debezium_heartbeat SET last_heartbeat = now() WHERE id = 1;`.
**Warning signs:** `pg_replication_slots.confirmed_flush_lsn` not advancing while `restart_lsn` falls behind `pg_current_wal_lsn()` during a no-telemetry window.

### Pitfall 2: Debezium auto-creates a NATS stream that overlaps the Go-provisioned one
**What goes wrong:** `nats: error: could not create Stream: subjects overlap with an existing stream (10065)`.
**Why it happens:** JetStream forbids two streams whose subjects overlap [VERIFIED: nats-server issue #6846 / NATS docs]. If `debezium.sink.nats-jetstream.create-stream=true` with a `subjects` filter overlapping `telemetry.>`/`device.>`, it collides with `HEITSI_EVENTS`.
**How to avoid:** Provision the stream in Go (source of truth) and set `debezium.sink.nats-jetstream.create-stream=false`, **or** let Debezium create it and don't provision in Go. CONTEXT favors exact stream control → provision in Go, disable sink stream creation. Ensure the Go stream exists *before* Debezium starts publishing (provisioner runs at gateway/bootstrap startup; if Debezium publishes to a subject with no stream, the message is dropped — JetStream only stores subjects bound to a stream).
**Warning signs:** Debezium logs a publish ack error, or `nats stream report` shows zero messages despite inserts.

### Pitfall 3: `max_slot_wal_keep_size` set but slot still fills disk (or set too low and silently drops events)
**What goes wrong:** Either WAL still grows (cap not actually applied) or the slot is invalidated unexpectedly, losing events.
**Why it happens:** The GUC is applied via `ALTER SYSTEM SET max_slot_wal_keep_size='2GB'; SELECT pg_reload_conf();` or `postgresql.conf` + SIGHUP — a plain `SET` in a session does nothing durable. When a slot exceeds the cap and a checkpoint runs, the slot is marked **lost/invalidated** and WAL is reclaimed [VERIFIED: postgres docs + EDB/Morling]. 2GB is a *deliberately small* dev cap; size it to your real consumer-downtime tolerance.
**How to avoid:** Set it in the compose `command:` (mirrors how `wal_level=logical` is already set there) e.g. `-c max_slot_wal_keep_size=2GB`, so it's declarative and survives restart. Document that breaching it = bounded data loss (the accepted trade vs disk-full).
**Warning signs:** `pg_replication_slots.wal_status` = `unreserved` (approaching) or `lost` (invalidated); `active=false` with growing `retained_wal_size`.

### Pitfall 4: `published_at`/envelope freshness vs `occurred_at`
**What goes wrong:** Consumers can't distinguish event time from publish time, or `published_at` is missing.
**Why it happens:** The envelope is built in Go at INSERT time, but "publish" is when Debezium emits.
**How to avoid:** Stamp `occurred_at` from the device (`gps_time`/`event_time`), and `published_at` with `now()` at the outbox INSERT (acceptably close to emission; avoids an SMT JSON mutation). Document this as the chosen semantic. Do **not** try to have the SMT inject the Debezium emission timestamp into the JSON body — `table.expand.json.payload` lifts the payload as-is.

### Pitfall 5: Subject string contains characters NATS rejects
**What goes wrong:** The mapped topic (= `subject` column value) is published verbatim; an illegal subject token (spaces, `>` `*` mid-token, leading/trailing dots) fails publish.
**Why it happens:** The NATS sink uses `streamNameMapper.map(record.destination())`; the gateway controls the `subject` column entirely.
**How to avoid:** The gateway mints `subject` from a fixed allow-list of the 7 known subjects (CONTEXT lists them) — never from device data. Add a Go-side guard/test that every produced `subject` matches `^[a-z_]+(\.[a-z_]+)+$`.

## Code Examples

### Outbox table DDL (goose migration `00009_outbox_and_heartbeat.sql`)
```sql
-- Source: derived from CONTEXT column list + Debezium outbox-router default expectations
-- +goose Up
CREATE TABLE gateway.outbox_event (
    id             uuid PRIMARY KEY,                 -- UUIDv7 minted in Go (event_id reuse)
    aggregate_type text        NOT NULL,             -- e.g. 'device_position_event'
    aggregate_id   text        NOT NULL,             -- source row PK as string (source_record_id)
    event_type     text        NOT NULL,             -- e.g. 'telemetry.position.created'
    subject        text        NOT NULL,             -- exact NATS subject (route.by.field)
    tenant_id      uuid        NOT NULL,
    payload        jsonb       NOT NULL,             -- the full 11-field envelope JSON
    created_at     timestamptz NOT NULL DEFAULT now()
);
-- Debezium reads this table via the slot; tenant_id present for header placement + isolation.

CREATE TABLE gateway.debezium_heartbeat (
    id             integer PRIMARY KEY,
    last_heartbeat timestamptz NOT NULL DEFAULT now()
);
INSERT INTO gateway.debezium_heartbeat (id, last_heartbeat) VALUES (1, now());

-- +goose Down
DROP TABLE IF EXISTS gateway.debezium_heartbeat;
DROP TABLE IF EXISTS gateway.outbox_event;
```
Note: REPLICA IDENTITY — for an insert-only outbox, default replica identity is fine (Debezium needs the `after` image on INSERT, always present). No `REPLICA IDENTITY FULL` required.

### sqlc query (`queries/outbox.sql`)
```sql
-- name: InsertOutboxEvent :exec
INSERT INTO gateway.outbox_event
    (id, aggregate_type, aggregate_id, event_type, subject, tenant_id, payload)
VALUES ($1, $2, $3, $4, $5, $6, $7);
```

### Debezium Server source/sink properties (compose env or application.properties)
```properties
# --- source (Postgres / pgoutput) ---
debezium.source.connector.class=io.debezium.connector.postgresql.PostgresConnector
debezium.source.database.hostname=postgres
debezium.source.database.port=5432
debezium.source.database.user=heitsi
debezium.source.database.password=heitsi_dev
debezium.source.database.dbname=heitsi
debezium.source.topic.prefix=heitsi
debezium.source.plugin.name=pgoutput
debezium.source.slot.name=heitsi_outbox_slot
debezium.source.publication.name=heitsi_outbox_pub
debezium.source.publication.autocreate.mode=filtered
debezium.source.table.include.list=gateway.outbox_event,gateway.debezium_heartbeat
debezium.source.snapshot.mode=no_data
debezium.source.heartbeat.interval.ms=10000
debezium.source.heartbeat.action.query=UPDATE gateway.debezium_heartbeat SET last_heartbeat = now() WHERE id = 1
# --- Outbox Event Router SMT ---  (see Pattern 2)
# --- sink (NATS JetStream) ---
debezium.sink.type=nats-jetstream
debezium.sink.nats-jetstream.url=nats://nats:4222
debezium.sink.nats-jetstream.create-stream=false
```
Flag: property *namespacing* in Debezium **Server** is `debezium.source.*` / `debezium.sink.*` / `debezium.transforms.*` (NOT the bare Kafka-Connect keys). Verify each key against the 3.5 docs at plan time; the SMT class is `io.debezium.transforms.outbox.EventRouter`.

### Slot/disk monitoring probe (SQL the Go ticker runs)
```sql
-- Source: postgres docs pg_replication_slots (wal_status since PG13)
SELECT slot_name, active, wal_status,
       pg_size_pretty(pg_wal_lsn_diff(pg_current_wal_lsn(), restart_lsn)) AS retained_wal
FROM pg_replication_slots
WHERE slot_name = 'heitsi_outbox_slot';
-- Alert when: active=false (connector down) OR wal_status IN ('unreserved','lost').
```

## State of the Art

| Old Approach | Current Approach | When Changed | Impact |
|--------------|------------------|--------------|--------|
| Debezium on Kafka Connect + Kafka→NATS bridge | Debezium **Server** native `nats-jetstream` sink | 2.x+ | No Kafka cluster; the locked design. |
| Legacy `nc.JetStream()` API | new `github.com/nats-io/nats.go/jetstream` package | nats.go 1.3x+ | Use `jetstream.New`, `CreateOrUpdateStream/Consumer`, `Consume()`/`Fetch()` + `msg.Ack()`. |
| SMT default `route.topic.replacement=outbox.event.${routedByValue}` | Override to `${routedByValue}` for an exact, dotted subject | config | Lets the `subject` column be the verbatim NATS subject. |
| Headers dropped through SMT chain | Headers replicated into JetStream | Debezium **3.2+** | `table.fields.additional.placement=…:header:…` (e.g. tenant_id) survives to NATS. [CITED: debezium 3.2 blog] |

**Deprecated/outdated:**
- `nc.JetStream()` legacy API — use the `jetstream` subpackage.
- `wal2json` — use built-in `pgoutput` (CLAUDE.md).

## Assumptions Log

| # | Claim | Section | Risk if Wrong |
|---|-------|---------|---------------|
| A1 | `published_at` stamped with `now()` at the outbox INSERT (not the exact Debezium emission instant) is an acceptable CDC-03 semantic. | Pattern 1 / Pitfall 4 | Low — sub-second skew; if exactness is required, an SMT/consumer would need to overwrite it. Confirm with user. |
| A2 | `table.expand.json.payload=true` lifts the `payload` JSONB to the NATS message body as raw JSON (not wrapped in a CDC envelope). | Pattern 2 | Medium — if it instead wraps, consumers see a Debezium envelope around our envelope. **Verify with a live `nats sub` during the phase** (this is exactly success criterion #1). [CITED: docs say expand-to-message-content, but confirm shape empirically.] |
| A3 | The NATS sink publishes `subject == mapped topic` verbatim, with no extra prefix. | Summary / diagram | Low — [VERIFIED in source: `streamNameMapper.map(rec.destination())`]; default mapper is identity unless `topics` mapping configured. Confirm no global prefix is injected. |
| A4 | `publication.autocreate.mode=filtered` will add both `outbox_event` and `debezium_heartbeat` to the publication automatically. | Code Examples | Medium — if autocreate is disabled or Debezium lacks DDL rights, must `CREATE PUBLICATION … FOR TABLE …` explicitly in a migration. |
| A5 | A `2GB` `max_slot_wal_keep_size` is an adequate dev cap for the deploy-window tolerance. | Pitfall 3 | Medium — too low drops events on a slow consumer; size against real consumer-downtime × WAL rate. CONTEXT says ~2GB; confirm acceptable loss. |
| A6 | `outbox_event` growth is acceptable unbounded for v1 (no prune). | Runtime State Inventory | Medium — high telemetry volume bloats the table; a prune/retention job may be needed (Open Question #1). |
| A7 | The gateway provisioner (Go) is the right home for stream/consumer creation (vs a `nats` CLI bootstrap container). | Pattern 3 | Low — either works; Go keeps config in version control and idempotent. |

## Open Questions

1. **`outbox_event` retention / pruning.**
   - What we know: It's an append-only CDC source table; rows are only needed until Debezium has streamed them.
   - What's unclear: Whether to prune (e.g. delete rows older than the slot's confirmed LSN, or a time-based cron) in v1.
   - Recommendation: Ship v1 without pruning (simplest; success criteria don't require it); add a `DELETE … WHERE created_at < now() - interval` maintenance job as a fast-follow if table size is a concern. Flag for the planner as an optional task.

2. **Exact message body shape (envelope-only vs Debezium-wrapped).**
   - What we know: `table.expand.json.payload=true` + `table.field.event.payload=payload` is the documented way to emit the payload as the message content.
   - What's unclear: Whether Debezium 3.5 + the NATS sink emit the bare envelope JSON or wrap it.
   - Recommendation: This is *exactly* acceptance criterion #1 — verify empirically with `nats sub 'telemetry.position.created'` early in the phase (a Wave-0 spike), before the gateway write-path is finalized, so the envelope contract is locked against observed output.

3. **Stream-creation ordering / startup race.**
   - What we know: JetStream drops messages published to a subject not bound to any stream.
   - What's unclear: Whether Debezium might publish before the Go provisioner creates the stream on a cold compose `up`.
   - Recommendation: Provision the stream in a dedicated bootstrap step (or a compose `depends_on` + healthcheck) that runs before Debezium starts; or accept that the very first events on a fresh stack may need a re-insert (dev-only).

## Environment Availability

| Dependency | Required By | Available | Version | Fallback |
|------------|------------|-----------|---------|----------|
| Postgres `wal_level=logical` | CDC slot | ✓ | PG16 (compose `command:`) | — already set (docker-compose.yml lines 18-25) |
| `max_wal_senders`/`max_replication_slots` headroom | slot | ✓ | 10/10 (compose) | — already set |
| NATS Server + JetStream | broker | ✗ (not in compose yet) | target `nats:2.11` | add `nats` service with `-js` |
| Debezium Server | CDC | ✗ (not in compose yet) | `quay.io/debezium/server:3.5` | add service |
| `nats` CLI | verification | likely ✗ on host | latest | run via a one-off container or `docker exec` |
| Docker / docker-compose | whole pipeline | ✓ (assumed; PG already runs) | — | — |
| testcontainers-go | outbox unit/integration test | ✓ | v0.43.0 (go.mod) | — |

**Missing dependencies with no fallback:** none blocking — NATS + Debezium are images this phase *adds* to compose (expected work, not a blocker).
**Missing dependencies with fallback:** `nats` CLI — use `docker run --rm natsio/nats-box` or `docker exec` into the nats container.

> Note: I could not probe the live host for installed tool versions in this session; the table reflects compose/go.mod ground truth. The planner should add a Wave-0 check that `docker compose up` brings up nats + debezium healthy.

## Validation Architecture

> nyquist_validation is enabled in config.json.

### Test Framework
| Property | Value |
|----------|-------|
| Framework | Go `testing` + testify + testcontainers-go (postgres module) |
| Config file | none (go test); testcontainers in-process |
| Quick run command | `go test ./services/device-gateway/ingest/... -run Outbox -count=1` |
| Full suite command | `go build github.com/heitsi/heitsi/... && go test github.com/heitsi/heitsi/services/device-gateway/... -count=1` |

### Phase Requirements → Test Map
| Req ID | Behavior | Test Type | Automated Command | File Exists? |
|--------|----------|-----------|-------------------|-------------|
| CDC-01/03 | An ingest tx writes an `outbox_event` row with the full 11-field envelope in `payload` | integration (testcontainers PG) | `go test ./services/device-gateway/ingest/... -run OutboxWrite -count=1` | ❌ Wave 0 |
| CDC-02/03 | The Go `subject`/`event_type` derived per event type matches the 7 locked subjects; envelope round-trips via `events.Envelope` | unit | `go test ./services/device-gateway/ingest/... -run OutboxSubject -count=1` | ❌ Wave 0 |
| CDC-02 | Outbox row appears on the correct NATS subject with the envelope body | e2e (compose) — manual/scripted | `nats sub 'telemetry.>' & ; <insert> ; observe` | ❌ manual (see below) |
| CDC-04 | Stopping the connector keeps WAL bounded; slot-lag probe alerts | e2e (compose) — manual/scripted | stop debezium; watch `pg_replication_slots.wal_status`; assert slot drops not disk-full | ❌ manual |
| CDC-04 | Provisioner is idempotent (re-run = no error, converged config) | integration (testcontainers NATS *or* unit against a nats container) | `go test ./services/device-gateway/broker/... -run Provision -count=1` | ❌ Wave 0 |
| (durability) | A durable consumer down for a window loses no events | e2e (compose) — manual/scripted | create consumer; stop it; insert N; restart; assert N delivered | ❌ manual |

### Sampling Rate
- **Per task commit:** `go build github.com/heitsi/heitsi/... && go test <touched package> -count=1`
- **Per wave merge:** full gateway suite (`…/services/device-gateway/...`)
- **Phase gate:** full suite green + the three compose-driven manual/scripted e2e checks (subject-lands, WAL-bounded, zero-loss) demonstrated before `/gsd-verify-work`.

### Wave 0 Gaps
- [ ] `services/device-gateway/ingest/outbox_test.go` — envelope build + subject derivation (CDC-02/03), and outbox-row-in-tx integration (CDC-01).
- [ ] `services/device-gateway/broker/provision_test.go` — idempotent stream/consumer creation against a NATS testcontainer (CDC-04 durability infra).
- [ ] A scripted e2e (shell or Go `//go:build e2e`) under `infrastructure/` or `services/device-gateway/` that drives compose: insert → `nats sub` assert subject+envelope; stop-connector → assert slot bounded; down-consumer → assert zero loss. **Realistic v1 bar: docker-compose-driven scripted/manual check**, not a single in-process testcontainers test spanning PG+Debezium+NATS (Debezium Server has no first-class testcontainers module; a full-span test is high-effort and brittle — recommend the compose script).
- [ ] Framework install: none (Go test + existing testcontainers postgres module suffice).

## Security Domain

> security_enforcement enabled (ASVS L1).

### Applicable ASVS Categories
| ASVS Category | Applies | Standard Control |
|---------------|---------|-----------------|
| V2 Authentication | no (system-internal pipeline; device auth is GW; BFF auth is Phase 5) | — |
| V3 Session Management | no | — |
| V4 Access Control / tenant isolation | **yes** | `tenant_id` is on every `outbox_event` row and inside the envelope; the outbox INSERT runs inside the existing `WithTenant` tx (SET LOCAL app.tenant_id). Carry `tenant_id` as a NATS header for downstream filtering. |
| V5 Input Validation | **yes** | `subject` minted from a fixed allow-list (never device data); envelope payload is parameterized JSONB ($N placeholders), never string-built. |
| V6 Cryptography | no (dev: no NATS TLS/auth in v1; CLAUDE.md notes JWT/seed available since 2.7 for later) | — |
| V7 Error/Logging | **yes** | Slot/disk alerts as structured logs with correlation IDs (OBS-02); never log DB creds in Debezium config. |

### Known Threat Patterns for {Debezium + Postgres + NATS}
| Pattern | STRIDE | Standard Mitigation |
|---------|--------|---------------------|
| Cross-tenant event leak (a consumer reads another tenant's event) | Information disclosure | `tenant_id` in envelope + header; consumers (Phase 4) MUST filter/scope by it — flag as a Phase-4 carry-forward. |
| Debezium DB user over-privileged | Elevation of privilege | Debezium needs `REPLICATION` + SELECT on the published tables + (for autocreate) CREATE on the publication; grant the minimum, not superuser. Verify the dev `heitsi` role's grants at plan time. |
| Subject injection (device controls the subject) | Tampering | `subject` derived from a server-side allow-list; Go guard + test on the subject regex (Pitfall 5). |
| Replication slot exhaustion → DoS (disk-full) | Denial of service | `max_slot_wal_keep_size` cap + heartbeat + monitoring (the whole CDC-04 design). |
| Secrets in compose/properties | Information disclosure | Source DB password in Debezium config — keep out of logs; v1 dev creds are non-secret, but flag for env/secret management before prod. |

## Sources

### Primary (HIGH confidence)
- Debezium Outbox Event Router docs (defaults for `route.by.field`, `route.topic.regex`, `route.topic.replacement`, `table.field.event.*`, `table.expand.json.payload`, `table.fields.additional.placement`) — debezium.io/documentation/reference/stable/transformations/outbox-event-router.html [CITED]
- Debezium Server NATS JetStream sink — subject = `streamNameMapper.map(rec.destination())` confirmed in `NatsJetStreamChangeConsumer.java` (debezium/debezium-server) [VERIFIED via source]
- nats.go `jetstream` package README (CreateOrUpdateStream/Consumer, StreamConfig/ConsumerConfig fields, Consume/Fetch/Ack) [CITED]; v1.52.0 (2026-05-07) [VERIFIED: proxy.golang.org @latest]; `/jetstream` path live [VERIFIED: pkg.go.dev HTTP 200]
- Postgres `pg_replication_slots` / `max_slot_wal_keep_size` semantics (`wal_status`, ALTER SYSTEM + reload, slot invalidation) — postgresql.org docs + EDB + Morling [VERIFIED/CITED]
- Debezium heartbeat: action-query table must be in the connector filter / publication — Debezium PG docs + Red Hat user guide [VERIFIED]

### Secondary (MEDIUM confidence)
- "Capture data change in PostgreSQL with Debezium and NATS JetStream" (Notch) — confirmed Debezium Server topology, `subjects=postgres.*.*` = stream filter, source props [CITED]
- NATS JetStream stream-overlap constraint — nats-server issue #6846 + NATS streams docs [CITED]
- Debezium 3.2/3.5 release blogs (header replication 3.2+, stream-name configurable) [CITED]

### Tertiary (LOW confidence)
- Various dev.to/Medium outbox+NATS walkthroughs — corroborating only; not relied on for any verified claim.

## Metadata

**Confidence breakdown:**
- Standard stack & versions: HIGH — pinned to CLAUDE.md + ground-truth go.mod + registry checks (nats.go v1.52.0 verified).
- Outbox SMT → subject routing: HIGH — defaults quoted from official docs; sink subject-derivation confirmed in source.
- WAL/slot safety: HIGH — Postgres docs + multiple authoritative sources agree.
- Message body shape (envelope-only vs wrapped): MEDIUM — documented behavior, but flagged for empirical confirmation (A2 / Open Q#2) since it IS acceptance criterion #1.
- Integration-test span: MEDIUM — no first-class Debezium testcontainers module; compose-driven e2e is the realistic v1 bar.

**Research date:** 2026-06-21
**Valid until:** ~2026-07-21 (Debezium 3.x minors move fast — re-verify the exact `debezium.transforms.outbox.*` / sink property keys against the running 3.5 image at plan time; flag any 3.5.x→3.6 drift).
