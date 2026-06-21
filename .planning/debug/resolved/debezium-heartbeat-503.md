---
slug: debezium-heartbeat-503
status: resolved
trigger: "Debezium Server exits ~10s after start on an idle docker-compose stack with 503 No Responders, tied to the WAL-safety heartbeat UPDATE on gateway.debezium_heartbeat being emitted as a CDC event the Outbox SMT cannot route"
created: 2026-06-21
updated: 2026-06-21
phase: "03-cdc-broker-plumbing"
---

# Debug Session: debezium-heartbeat-503

## Symptoms

**Expected behavior:**
`docker compose -f infrastructure/docker/docker-compose.yml up` brings up a stable CDC
pipeline where Debezium Server stays running indefinitely on an idle stack (no inserts),
continuously tailing the WAL, with the replication slot's `confirmed_flush_lsn` advancing
in quiet windows via the heartbeat (CDC-04 WAL-safety guarantee).

**Actual behavior:**
Debezium Server starts, authenticates as the `debezium` role, connects to Postgres, and
begins streaming — then **exits cleanly (Exited 0) ~10 seconds after start**, which equals
`heartbeat.interval.ms=10000`. On an idle stack it dies at the first heartbeat tick. The
container does not auto-restart (no restart policy).

**Error messages (from `docker compose logs debezium`):**
```
WARN  [io.deb.tra.out.EventRouterDelegate] Unexpected update message received and ignored
ERROR [io.deb.ser.nat.jet.NatsJetStreamChangeConsumer] Failed to publish batch:
      java.lang.RuntimeException: java.io.IOException:
      Error Publishing: 503 No Responders Available For Request
        at io.debezium.server.nats.jetstream.NatsJetStreamChangeConsumer.handleBatchAsync(...)
INFO  Received request to stop the engine
INFO  debezium-server-dist stopped
```
`503 No Responders` from JetStream = a publish to a subject no stream captures. The
`HEITSI_EVENTS` stream captures only `telemetry.>` and `device.>`.

**Timeline:**
Surfaced 2026-06-21 during Phase-03 UAT, after two compose fixes (quick tasks 260621-cr3
migrate-before-Debezium, and 260621-ekz nats-box stream provisioner) made `docker compose up`
self-contained enough for Debezium to actually connect and run idle long enough to hit the
10s heartbeat. Was masked before because `scripts/e2e-cdc-check.sh` inserts an outbox row and
observes its event within the first few seconds — i.e. before the first heartbeat fires — then
tears down, so the 10s death was never reached in the passing e2e path.

**Reproduction:**
```bash
docker compose -f infrastructure/docker/docker-compose.yml down -v
docker compose -f infrastructure/docker/docker-compose.yml up -d
# wait > 10s, then:
docker compose -f infrastructure/docker/docker-compose.yml ps -a        # debezium = Exited (0)
docker compose -f infrastructure/docker/docker-compose.yml logs debezium # WARN ... ignored + 503
```

## Context / Prior Investigation

- Config under suspicion: `infrastructure/docker/debezium/application.properties`
  - `debezium.source.table.include.list=gateway.outbox_event,gateway.debezium_heartbeat`
  - `debezium.source.heartbeat.interval.ms=10000`
  - `debezium.source.heartbeat.action.query=UPDATE gateway.debezium_heartbeat SET last_heartbeat = now() WHERE id = 1`
  - `debezium.source.publication.name=heitsi_outbox_pub` (created in migration 00009 FOR TABLE gateway.outbox_event, gateway.debezium_heartbeat)
  - Outbox SMT: `transforms.outbox.route.by.field=subject`, `route.topic.regex=(?<routedByValue>.*)`, `route.topic.replacement=$${routedByValue}`
  - Sink: `nats-jetstream`, `create-stream=false` (Go/dev-provisioner owns HEITSI_EVENTS).
- The config comment at the `table.include.list` line asserts: "BOTH tables captured: the
  heartbeat table MUST be included or the slot never advances during quiet windows
  (Pitfall 1 / CDC-04)." **This claim is the crux and must be proven or disproven.**
- The WARN `EventRouterDelegate: Unexpected update message received and ignored` fires on the
  heartbeat-table UPDATE (an UPDATE op with no `subject` column) immediately before each 503.
- Stream `HEITSI_EVENTS` confirmed present with subjects `telemetry.>` + `device.>` (the
  ekz provisioner works). So the 503 is genuinely a no-such-subject publish, not a missing stream.
- NOT yet definitively isolated: WHICH subject the 503 publish targets — the heartbeat-table
  change routed to its default topic `heitsi.gateway.debezium_heartbeat`, vs Debezium's internal
  periodic heartbeat message to `__debezium-heartbeat.heitsi`. This distinction determines the fix.

## Leading Hypothesis

Removing `gateway.debezium_heartbeat` from `table.include.list` (while KEEPING it in the
`heitsi_outbox_pub` publication and KEEPING `heartbeat.action.query`) stops its change from
being emitted to an uncaptured subject — eliminating the 503 — while the slot still advances,
because the heartbeat UPDATE remains in the WAL/publication and Debezium reads-and-flushes
past it even when the table is filtered from emission.

**Two things MUST both be verified before declaring fixed:**
1. Debezium stays up on an idle stack with NO 503 for well over 10s (multiple heartbeat ticks).
2. `pg_replication_slots.confirmed_flush_lsn` for `heitsi_outbox_slot` still ADVANCES in a
   quiet window (no inserts) — proving the CDC-04 WAL-safety heartbeat still functions and the
   config comment's "MUST be included" claim is what's wrong, not the fix.

If hypothesis 1 holds but 2 fails (slot stops advancing), the fix is wrong / incomplete and an
alternative is needed (e.g. a dedicated heartbeat stream/subject, routing the heartbeat to a
captured subject, or `heartbeat.topics.prefix` under a captured prefix).

## Current Focus

reasoning_checkpoint:
  hypothesis: "The 503/timeout is caused by Debezium's INTERNAL periodic heartbeat MESSAGE being forwarded by the nats-jetstream sink to subject `__debezium-heartbeat.heitsi`, which no JetStream stream captures. It is unrelated to the heartbeat-TABLE UPDATE (that is dropped by the Outbox SMT and never published). Provisioning a stream that captures `__debezium-heartbeat.>` makes the publish succeed, stopping the crash; slot advancement is preserved because it comes from the heartbeat.action.query row change being processed/flushed, independent of the heartbeat-message publish."
  confirming_evidence:
    - "Core `nats sub '>'` captured the failing publish on `__debezium-heartbeat.heitsi` (msg #10), NOT on `heitsi.gateway.debezium_heartbeat`."
    - "nats-jetstream sink jar (3.5.2.Final) has NO skip.heartbeat.messages property (only Redis sink does), so it WILL forward the internal heartbeat message to NATS — confirmed by bytecode string scan of the sink's known config keys."
    - "After provisioning a stream capturing `__debezium-heartbeat.>` and restarting debezium on the idle stack: debezium stayed RUNNING ~60s (no death), ZERO 503/timeout/stop-engine lines, 7 heartbeat messages captured in the control stream."
    - "confirmed_flush_lsn advanced in a quiet (no-insert) window across the test: 0/1BB1968 -> 0/1BF45F8 -> 0/1BF49D8, slot active=t."
  falsification_test: "If, with the control stream present, debezium still 503'd OR the slot LSN did NOT advance idle, the hypothesis is wrong. Neither occurred."
  fix_rationale: "Capturing `__debezium-heartbeat.>` in a dedicated stream gives the internal heartbeat publish a responder, eliminating the root-cause 503, without polluting the data stream (HEITSI_EVENTS stays telemetry.>+device.> only) and without relying on a sink property the nats-jetstream sink does not have. Keeps WAL-safety (CDC-04) intact because the action query still runs and its row change is still flushed."
  blind_spots: "Did not test the cold `compose up` path end-to-end with the permanent provisioner change yet (validated via nats-CLI-added stream + restart). Will verify with full down -v / up -d. Dedicated control stream must be added to BOTH the Go provisioner (prod owner) and the dev provision-stream service to stay consistent."

next_action: "Implement permanent fix: add HEITSI_CDC_CONTROL stream (__debezium-heartbeat.>) to broker/provision.go and the dev provision-stream compose service; fix the misleading table.include.list comment; then full down -v / up -d verification of both bars."

## Evidence

- timestamp: 2026-06-21 — Debezium dies at ~10s == heartbeat.interval.ms on idle stack (Exited 0); WARN EventRouterDelegate ignored + ERROR 503 No Responders in logs. HEITSI_EVENTS stream confirmed present (telemetry.> + device.>).
- timestamp: 2026-06-21 — REPRODUCED with a core `nats sub '>'` subscriber running BEFORE debezium started. Captured the exact failing publish:
    checked: core wildcard subscriber output (/tmp .../bugk1yhdj.output, msg #10)
    found: `[#10] Received on "__debezium-heartbeat.heitsi" with reply "_INBOX..."  {"ts_ms":1782039710477}` — a JetStream-style request (has reply inbox) to subject `__debezium-heartbeat.heitsi`. This is Debezium's INTERNAL periodic heartbeat message, NOT the heartbeat-table UPDATE.
    implication: The 503/timeout is the SINK publishing the internal heartbeat message to `__debezium-heartbeat.heitsi`, a subject NO stream captures (HEITSI_EVENTS = telemetry.> + device.> only). The heartbeat.action.query UPDATE on gateway.debezium_heartbeat is a SEPARATE thing and was DROPPED by the Outbox SMT ("Unexpected update message received and ignored") — it never reached the sink, so `heitsi.gateway.debezium_heartbeat` was NEVER published (absent from subscriber output).
- timestamp: 2026-06-21 — Debezium logs: crash is `io.deb.ser.nat.jet.NatsJetStreamChangeConsumer.handleBatchAsync` "Failed to publish batch" (TimeoutException / 503 No Responders). The connector log echoes `heartbeat.interval.ms=10000` and `heartbeat.action.query=UPDATE gateway.debezium_heartbeat...` — both heartbeat features are active. The internal heartbeat (interval.ms) emits the change-event-stream heartbeat message that the sink forwards to NATS; the nats-jetstream sink does NOT special-case the internal heartbeat subject, so it gets published and 503s.
- timestamp: 2026-06-21 — Inspected debezium-server-nats-jetstream-3.5.2.Final.jar bytecode: the sink's config keys are url/subjects/storage/stream-name/create-stream/auth.*/sync.*/async.*. There is NO `debezium.sink.nats-jetstream.skip.heartbeat.messages` (that property exists ONLY for the Redis sink). => "skip heartbeat at the sink" is NOT an available fix for this sink/version; the heartbeat message MUST be given a stream to land in.
- timestamp: 2026-06-21 — FIX MECHANISM VALIDATED on the live stack. Added a temp stream `HEITSI_CDC_CONTROL` (subjects `__debezium-heartbeat.>`, file, limits, max-age 1h, max-bytes 16MB) via nats CLI, then `restart debezium` on the idle (no-insert) stack:
    found: debezium stayed `running` for ~60s (3+ heartbeat ticks) with ZERO 503/timeout/stop-engine; control stream accumulated 7 heartbeat messages; `confirmed_flush_lsn` advanced idle 0/1BB1968 -> 0/1BF45F8 -> 0/1BF49D8 with slot active=t.
    implication: Both verification bars satisfied by capturing `__debezium-heartbeat.>`. WAL-safety (CDC-04) preserved — slot advances in quiet windows. Confirms the leading hypothesis was wrong about WHERE the 503 came from but the WAL-safety guarantee is intact via heartbeat.action.query.

## Eliminated

- hypothesis: "The 503 publish targets `heitsi.gateway.debezium_heartbeat` (the heartbeat-TABLE UPDATE routed to its default topic), so removing gateway.debezium_heartbeat from table.include.list fixes it"
  evidence: "Core wildcard subscriber captured the failing publish on `__debezium-heartbeat.heitsi` (Debezium's INTERNAL heartbeat), NOT `heitsi.gateway.debezium_heartbeat`. The table UPDATE was dropped by the Outbox SMT before reaching the sink (never published). Removing the table from table.include.list would not stop the internal-heartbeat publish, so it would NOT fix the 503."
  timestamp: 2026-06-21

## Resolution

root_cause: |
  Debezium's heartbeat.interval.ms emits an INTERNAL heartbeat MESSAGE (separate from
  the heartbeat.action.query UPDATE) into the change-event stream on subject
  `__debezium-heartbeat.heitsi`. The nats-jetstream sink (3.5.2.Final — which has NO
  skip.heartbeat.messages property, unlike the Redis sink) forwards that message to
  NATS. No JetStream stream was bound to `__debezium-heartbeat.>`, so the publish got
  503 No Responders / async-publish TimeoutException, and the connector stopped the
  engine ~10s after start (the first heartbeat tick) on an idle stack. The
  heartbeat-TABLE UPDATE was a red herring: the Outbox SMT drops it ("Unexpected
  update message received and ignored") and it was never published.
fix: |
  Provision a dedicated JetStream stream HEITSI_CDC_CONTROL capturing
  `__debezium-heartbeat.>` (file storage, limits retention, max-age 1h, max-bytes
  16MB, discard old) so the internal heartbeat publish has a responder. Added in BOTH
  owners to keep dev/prod consistent: broker.EnsureStream (prod, services/device-gateway/broker/provision.go)
  and the dev provision-stream compose service (infrastructure/docker/docker-compose.yml).
  The business HEITSI_EVENTS stream is unchanged (telemetry.>+device.> only) — control
  traffic does not pollute the data stream. table.include.list is unchanged; its
  misleading comment was corrected to explain the two distinct heartbeat mechanisms.
verification: |
  Cold path `docker compose down -v && up -d` (full dependency chain). Verified BOTH bars:
  (1) BAR 1 — Debezium stayed `running` 50s+ (5+ heartbeat ticks) with ZERO
      503/No-Responders/TimeoutException/stop-engine in logs; 5 heartbeat messages
      captured in HEITSI_CDC_CONTROL.
  (2) BAR 2 — pg_replication_slots.confirmed_flush_lsn for heitsi_outbox_slot advanced
      in a quiet (no-insert) window: 0/1B6FD38 -> 0/1BF10A0, slot active=t (CDC-04 intact).
  Regression: happy-path outbox INSERT still landed on telemetry.position.created with
  the bare 11-field envelope body + tenant_id header (WAVE-0 contract unchanged).
  Unit: broker provisioner test (TestProvisionIdempotent) extended to assert
  HEITSI_CDC_CONTROL exists with `__debezium-heartbeat.>` and that the business stream
  does NOT capture control traffic — PASS.
files_changed:
  - services/device-gateway/broker/provision.go
  - services/device-gateway/broker/provision_test.go
  - infrastructure/docker/docker-compose.yml
  - infrastructure/docker/debezium/application.properties
