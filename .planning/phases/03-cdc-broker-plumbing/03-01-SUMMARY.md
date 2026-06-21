---
phase: 03-cdc-broker-plumbing
plan: 01
subsystem: device-gateway / CDC spine
status: complete
tags: [cdc, debezium, nats-jetstream, outbox, transactional-outbox, tenant-isolation]
requires:
  - "Phase 1 ingest tx (PersistMessage/PersistEvents, WithTenant)"
  - "packages/shared-events.Envelope (11-field CDC-03 envelope)"
  - "postgres wal_level=logical (compose)"
provides:
  - "gateway.outbox_event + gateway.debezium_heartbeat tables (migration 00009)"
  - "InsertOutboxEvent sqlc query + transactional outbox wired into the ingest tx"
  - "server-side subject allow-list (ingest/outbox.go)"
  - "broker.Provision — idempotent HEITSI_EVENTS JetStream stream provisioner"
  - "docker-compose nats:2.11 + quay.io/debezium/server:3.5; Debezium application.properties"
  - "scripts/e2e-cdc-check.sh"
affects:
  - "Phase 4 consumers (consume the bare envelope off telemetry.>/device.> subjects)"
tech-stack:
  added:
    - "github.com/nats-io/nats.go v1.52.0 (jetstream subpackage)"
    - "quay.io/debezium/server:3.5 (CDC, Outbox Event Router SMT, nats-jetstream sink)"
    - "nats:2.11 (-js)"
  patterns:
    - "transactional outbox (one INSERT in the existing WithTenant tx; Debezium is the only publisher)"
    - "server-side subject allow-list (device data never picks a NATS subject)"
    - "idempotent CreateOrUpdateStream provisioning in Go"
key-files:
  created:
    - "services/device-gateway/migrations/00009_outbox_and_heartbeat.sql"
    - "services/device-gateway/queries/outbox.sql"
    - "services/device-gateway/db/sqlc/outbox.sql.go"
    - "services/device-gateway/ingest/outbox.go"
    - "services/device-gateway/ingest/outbox_test.go"
    - "services/device-gateway/broker/provision.go"
    - "services/device-gateway/broker/provision_test.go"
    - "infrastructure/docker/debezium/application.properties"
    - "scripts/e2e-cdc-check.sh"
  modified:
    - "services/device-gateway/ingest/repository.go"
    - "services/device-gateway/db/sqlc/models.go"
    - "services/device-gateway/main.go"
    - "services/device-gateway/go.mod"
    - "infrastructure/docker/docker-compose.yml"
decisions:
  - "Body must be the BARE envelope: set debezium.format.value.schemas.enable=false (the SMT payload-expand alone left a Connect {schema,payload} wrapper)."
  - "Escape route.topic.replacement as $${routedByValue} so Quarkus does not eval it to null."
  - "Go owns the HEITSI_EVENTS stream (sink create-stream=false) to avoid subject-overlap collisions."
  - "device_status_event has no device-event time column → its envelope occurred_at = server received_at."
metrics:
  duration_min: 23
  completed: 2026-06-21
  tasks_completed: 4
  commits: 6
---

# Phase 3 Plan 01: CDC Outbox → NATS Spine Summary

The transactional-outbox CDC spine is proven end-to-end on a live stack: an INSERT into
`gateway.outbox_event` (written atomically in the existing Phase-1 ingest transaction)
is captured by Debezium Server and published to the per-type NATS JetStream subject
carried in the row's `subject` column, with the full 11-field CDC-03 envelope as the
(bare) message body. CDC-01, CDC-02, and CDC-03 were demonstrated against running
postgres + nats:2.11 + Debezium Server 3.5 (not just asserted in source).

## What was built

- **Migration 00009** — `gateway.outbox_event` (uuid PK = envelope event_id, 11-field
  envelope as `payload` jsonb, `subject` column) and `gateway.debezium_heartbeat`
  (1 seed row). Least-privilege Debezium grant: `ALTER ROLE heitsi REPLICATION` +
  `GRANT SELECT` on ONLY the two captured tables (threat T-03-EP).
- **InsertOutboxEvent** sqlc query (`:exec`, `id` supplied explicitly) + generated code.
- **ingest/outbox.go** — server-side subject allow-list (7 locked subjects; device data
  never picks a subject — T-03-TAMPER) and `buildOutboxParams`, which mints one UUIDv7
  reused as both the envelope `EventID` and the outbox row `id`, assembles the full
  `events.Envelope` (OccurredAt = device event time, not received_at), and marshals it
  into the payload.
- **repository.go** — a shared `persistEventsTx` inserts each position/alarm/status row,
  captures its RETURNing PK (previously discarded), and writes the matching outbox row in
  the SAME `WithTenant` tx. Used by both `PersistMessage` and `PersistEvents`, so the
  multi-packet completion path emits outbox rows too. No post-commit NATS publish.
- **broker/provision.go** — idempotent `CreateOrUpdateStream(HEITSI_EVENTS)` (subjects
  `telemetry.>`, `device.>`; Limits/File; 7d / 1 GiB) + `Provision` startup one-shot,
  wired into `main.go` (skips cleanly when `NATS_URL` is unset).
- **Infra** — docker-compose `nats` + `debezium` services; postgres gains
  `-c max_slot_wal_keep_size=2GB` (CDC-04). `application.properties`: pgoutput /
  `snapshot.mode=no_data`, scoped publication, heartbeat with a static action query,
  Outbox Event Router SMT (subject→topic verbatim), nats-jetstream sink
  `create-stream=false`. `scripts/e2e-cdc-check.sh` drives the whole loop.

## Wave-0 body-shape finding (CONFIRMED — Phase 4 carry-forward)

Empirically observed against the live stack (`nats sub 'telemetry.>'` + an outbox INSERT,
`scripts/e2e-cdc-check.sh` PASS). Also recorded verbatim in the
`infrastructure/docker/debezium/application.properties` header.

- **Subject:** exactly `telemetry.position.created`, VERBATIM — no `topic.prefix`
  prepended (Assumption A3 CONFIRMED).
- **Body:** the BARE 11-field envelope JSON, e.g.
  `{"payload":{...},"event_id":"...","device_id":"...","tenant_id":"...","event_type":"telemetry.position.created","occurred_at":"...","published_at":"...","source_table":"device_position_event","schema_version":1,"source_record_id":"7"}`.
  **Assumption A2 was PARTLY WRONG:** `table.expand.json.payload=true` alone is NOT
  enough — with the default Kafka-Connect value converter the body was WRAPPED as
  `{"schema":{...},"payload":{...}}`. The bare envelope appears only once
  `debezium.format.value.schemas.enable=false` is ALSO set. **Phase-4 consumers can
  `json.Unmarshal` the message body directly into `events.Envelope` — no unwrap needed.**
- **tenant_id:** delivered as a NATS header `tenant_id` AND inside the body. The header
  VALUE is itself Connect-schema-wrapped (`{"schema":{...},"payload":"<uuid>"}`) because
  headers use the Connect header converter, not the value converter — Phase-4 code reading
  the header must take `.payload`, or simply read `tenant_id` from the (bare) envelope body.

## Deviations from Plan

### Auto-fixed Issues (found running the live e2e — Rule 1)

**1. [Rule 1 - Bug] Debezium NPE on startup from an un-escaped config expression**
- **Found during:** Task 4 (live compose e2e)
- **Issue:** `route.topic.replacement=${routedByValue}` is eval'd by Quarkus/MicroProfile
  config as `${...}`, resolves to null, and crashes Debezium Server at startup with an
  NPE in `DebeziumServer.configToProperties`.
- **Fix:** escaped it as `$${routedByValue}` so the literal `${routedByValue}` reaches the SMT.
- **Files:** infrastructure/docker/debezium/application.properties
- **Commit:** 55bc8f1

**2. [Rule 2 - Missing critical config] Connect schema wrapper broke the CDC-03 body contract**
- **Found during:** Task 4 (Wave-0 observation)
- **Issue:** the published body was `{"schema":{...},"payload":{...}}` (Connect-wrapped),
  not the bare envelope CDC-03 requires.
- **Fix:** added `debezium.format.value.schemas.enable=false` (+ key equivalents) so the
  payload jsonb is emitted as the bare body.
- **Files:** infrastructure/docker/debezium/application.properties
- **Commit:** 55bc8f1

**3. [Rule 3 - Blocking config] Debezium offset store NPE**
- **Found during:** Task 4
- **Issue:** Debezium Server needs an offset backing store; the unset/Memory config left a
  null value.
- **Fix:** `offset.storage.file.filename=/debezium/data/offsets.dat` + `flush.interval.ms=5000`
  and a `heitsi_dbzdata` volume.
- **Files:** application.properties, docker-compose.yml
- **Commit:** 55bc8f1

**4. [Test fix] UUIDv7 version assertion type**
- `env.EventID.Version()` returns `uuid.Version`, not `uint8`; corrected the test assertion
  (no implementation change). Commit 12922bb.

## Manual e2e verification (performed — live stack)

Unlike the documented fallback, a live docker stack WAS available, so the checkpoint e2e
was actually run rather than deferred:
- `docker compose up -d postgres nats debezium` → all healthy/streaming.
- `scripts/e2e-cdc-check.sh` → PASS: an inserted outbox row landed on
  `telemetry.position.created` with the bare 11-field envelope (event_id matched).
- `broker/provision_test.go` (real nats:2.11 container) → PASS: Provision is idempotent
  (second call no error, stream converged to `telemetry.>`,`device.>`).

To reproduce: `bash scripts/e2e-cdc-check.sh` (needs Docker); `--down` tears it down.

## Threat mitigations applied

- T-03-TAMPER: subject from a server-side allow-list; regex guard test
  (`^[a-z_]+(\.[a-z_]+)+$`) on every locked subject.
- T-03-EP: Debezium role granted only REPLICATION + SELECT on the two tables.
- T-03-INJ: heartbeat action query is a static, parameterless UPDATE.
- T-03-INFO-TENANT: tenant_id written inside the WithTenant tx into every envelope (+ NATS header).
- T-03-INFO-SECRET: dev creds flagged non-secret in the properties header (move to secrets before prod).

## Known Stubs

None. The four `telemetry.ai_event.created` / `telemetry.video.created` /
`device.command.*` subjects are defined as reserved constants in the allow-list but are
not yet wired to a producer — that is intentional (those event sources are later phases),
not a stub blocking this plan's goal.

## Verification

- `go build github.com/heitsi/heitsi/services/device-gateway/...` — PASS.
- `go test ./ingest/... -count=1` — PASS (incl. testcontainers ingest e2e).
- `go test ./broker/... -run Provision` — PASS (real NATS container idempotency).
- Source assertions: subject allow-list + regex guard; least-privilege grant;
  `create-stream=false`; heartbeat table in `table.include.list`; `max_slot_wal_keep_size=2GB`.
- Live compose e2e: CDC-01/02/03 demonstrated (outbox INSERT → subject → bare envelope).

## Self-Check: PASSED

All created files present on disk; all 5 task commits (bc80bbf, 8a9afdb, 12922bb,
55bc8f1, 38c9a8d) found in git history.
