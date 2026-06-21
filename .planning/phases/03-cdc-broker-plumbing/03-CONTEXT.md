# Phase 3: CDC + Broker Plumbing - Context

**Gathered:** 2026-06-21
**Status:** Ready for planning
**Mode:** Smart discuss (autonomous) — grey areas proposed in batch, all accepted

<domain>
## Phase Boundary

Inserts on gateway event tables are captured by Debezium Server and published to NATS
JetStream on per-type subjects, each carrying the full standard event envelope. The
Postgres replication slot is protected against WAL growth, and JetStream streams are
sized so a durable consumer can be down for a deploy window without losing events.

In scope: outbox table + transactional write, Debezium Server (pgoutput) configuration,
Outbox Event Router SMT → NATS subject mapping, JetStream stream/consumer topology,
WAL/slot safety knobs, and slot-lag/disk monitoring.

Out of scope: the consumers themselves (Phase 4 builds the first idempotent consumer
and the read models). This phase proves an insert lands on the correct subject with a
correct envelope, and that the pipeline is durable and WAL-safe.

</domain>

<decisions>
## Implementation Decisions

### Subject Routing & Event Envelope
- Routing via the **Outbox pattern** + Debezium **Outbox Event Router SMT** — the SMT maps
  the `subject` column straight to the NATS subject (exact control; matches CDC-03's
  explicit envelope). Chosen over SMT topic-rewrite (Option A) and a thin relay (Option C).
- The gateway assembles the **full 11-field CDC-03 envelope in Go** and writes it as the
  `outbox_event.payload` JSON — not assembled from CDC `after` columns by an SMT.
  Envelope fields: event_id, event_type, tenant_id, device_id, vehicle_id, source_table,
  source_record_id, occurred_at, published_at, schema_version, payload.
- Single shared **`outbox_event`** table:
  `(id, aggregate_type, aggregate_id, event_type, subject, tenant_id, payload, created_at)`.
- The outbox row is inserted in the **same transaction** as the raw + normalized event
  (transactional outbox — eliminates the dual-write gap). This extends the Phase 1
  persist-raw-then-normalize transaction with the outbox insert.
- Per-type subjects: `telemetry.position.created`, `telemetry.alarm.created`,
  `telemetry.status.created`, `telemetry.ai_event.created`, `telemetry.video.created`,
  `device.command.created`, `device.command.response.created`. The `subject` column on
  each outbox row carries the exact target subject.

### Snapshot & Connector Lifecycle
- **`snapshot.mode = no_data`** (schema-only): captures schema, then streams from the
  current LSN. A connector restart never replays historical telemetry as fresh events
  (success criterion #4). `never`/`initial` rejected.
- Logical decoding plugin: **`pgoutput`** (built into Postgres; no wal2json install).
- Postgres **publication scoped to the `outbox_event` table only** — Debezium reads one
  table, not every event table.
- Debezium deployed as a **single `quay.io/debezium/server:3.5` container** in
  docker-compose, configured via env / properties.

### NATS JetStream Streams & Consumers
- **One stream** capturing `telemetry.>` and `device.>` subjects (not stream-per-type).
- **Limits retention** (success criterion #3) — events persist independent of consumer ack
  so multiple independent consumers can read. WorkQueue rejected (deletes on ack).
- Retention sized to tolerate a deploy/downtime window: **max-age ~7 days + a max-bytes cap**.
- **Durable pull consumers, one per service**, using the new `jetstream` package with
  `AckExplicitPolicy`. Each service owns its durable consumer so one being down doesn't
  affect others.

### WAL/Slot Safety & Monitoring
- **`heartbeat.interval.ms = 10000`** (10s) plus a heartbeat action that touches a
  heartbeat table, so the replication slot advances during low-telemetry windows.
- **`max_slot_wal_keep_size` bounded** (~2GB) so the slot is dropped rather than filling
  the disk (success criterion #2). Unbounded rejected.
- Monitoring: **SQL probe on `pg_replication_slots`** (slot lag) + disk-free, surfaced as
  first-class alerts (log/metric in v1; full Prometheus deferred).
- Documented recovery: a dropped slot → connector recreates with `no_data` and resumes
  from the current LSN (bounded data loss is the deliberate trade vs disk-full).

</decisions>

<code_context>
## Existing Code Insights

### Reusable Assets
- Phase 1 gateway write-path already persists raw payload then normalized event in one
  transaction (per CLAUDE.md core principle). The outbox insert extends that same tx.
- Phase 0 schema is tenant-scoped + time-partitioned; `tenant_id` is present on every
  event table and must be carried into the envelope.
- Phase 2 device sessions / online-offline state — command routing subjects
  (`device.command.created`, `device.command.response.created`) connect here.

### Established Patterns
- sqlc (pgx/v5 mode) for typed queries; goose for migrations. The `outbox_event` table is
  a new goose migration; the insert is a new sqlc query bundled into the write-path tx.
- Env-based config (caarlos0/env) — Debezium + NATS connection settings follow this.
- docker-compose already brings up Postgres (wal_level=logical) + NATS-JS; add the
  Debezium Server service here.

### Integration Points
- Gateway transaction (Phase 1 handler) gains the outbox insert.
- docker-compose gains `quay.io/debezium/server:3.5` + Debezium properties.
- Postgres needs a publication + replication slot for the outbox table.
- NATS JetStream stream + per-service durable consumer definitions (provisioned via
  `nats` CLI or a small bootstrap step).

</code_context>

<specifics>
## Specific Ideas

- Envelope must carry all 11 CDC-03 fields exactly; `published_at` is set at publish time
  (Debezium/SMT) while `occurred_at` comes from the device/event.
- Use the NATS CLI (`nats stream report`, `nats consumer info`) for verifying the pipeline
  and debugging backpressure during this phase.
- Acceptance is proven by: insert a row → assert it appears on the correct subject with a
  complete envelope; stop the connector → assert WAL stays bounded and slot lag is alerted;
  bring a downed durable consumer back → assert zero event loss.

</specifics>

<deferred>
## Deferred Ideas

- Consumer idempotency (CDC-05) and the first read-model consumer — Phase 4.
- Full Prometheus/Grafana observability stack — v1 uses log/metric + SQL probes.
- AI-event normalization source decision — already parked at project level (see memory).

</deferred>
