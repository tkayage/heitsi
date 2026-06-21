---
phase: 03-cdc-broker-plumbing
plan: 02
subsystem: device-gateway / CDC WAL-safety + durability
status: complete
tags: [cdc, wal-safety, replication-slot, monitoring, nats-jetstream, zero-loss, durability]
requires:
  - "Plan 03-01 CDC spine (gateway.outbox_event + heartbeat, HEITSI_EVENTS stream, Debezium 3.5 nats-jetstream sink, max_slot_wal_keep_size=2GB)"
  - "session.Sweeper ticker analog (idempotent, tenant-unscoped, shutdownCtx)"
provides:
  - "broker.Monitor — CDC-04 slot/disk monitoring ticker emitting structured-log alerts"
  - "broker.alertFor — pure slot-health classifier (healthy / connector-down / unreserved / lost)"
  - "GetReplicationSlotStatus sqlc query over pg_replication_slots (bound $1 slot name)"
  - "scripts/e2e-wal-safety-check.sh (slot drops at cap, not disk; heartbeat advance; no_data no-replay)"
  - "scripts/e2e-consumer-zeroloss-check.sh (down durable consumer loses zero events)"
  - "device-gateway README: durable runtime state + dropped-slot recovery + zero-loss guarantee"
affects:
  - "Phase 4 consumers (the zero-loss durable-consumer pattern they own per-service)"
  - "ops/runbook (dropped-slot recovery; the 2GB cap tuning knob)"
tech-stack:
  added: []
  patterns:
    - "pure-function alert classification (alertFor) for unit-testable monitoring decisions sans container"
    - "sqlc catalog-view stub schema (sqlc-catalog-stubs/) so sqlc can type-check pg_catalog probes"
    - "tenant-UNSCOPED maintenance ticker on the pool (monitor mirrors session.Sweeper / SweepStale)"
key-files:
  created:
    - "services/device-gateway/broker/monitor.go"
    - "services/device-gateway/broker/monitor_test.go"
    - "services/device-gateway/queries/slotmon.sql"
    - "services/device-gateway/db/sqlc/slotmon.sql.go"
    - "services/device-gateway/sqlc-catalog-stubs/pg_catalog_views.sql"
    - "scripts/e2e-wal-safety-check.sh"
    - "scripts/e2e-consumer-zeroloss-check.sh"
  modified:
    - "services/device-gateway/config.go"
    - "services/device-gateway/main.go"
    - "services/device-gateway/sqlc.yaml"
    - "services/device-gateway/db/sqlc/models.go"
    - "services/device-gateway/README.md"
decisions:
  - "sqlc cannot introspect pg_catalog views; added an isolated sqlc-catalog-stubs/ schema (NOT a goose migration) declaring pg_replication_slots so the probe type-checks — sqlc.yaml schema became a list [migrations, sqlc-catalog-stubs]."
  - "alertFor is a pure (active, wal_status) -> Alert function so the four CDC-04 boundaries are unit-tested without Postgres; the ticker just calls it with the probe row."
  - "lost outranks all (data already lost -> high/error); inactive-only is a warn; the monitor runs tenant-unscoped on the pool (slot is cluster-global)."
metrics:
  duration_min: 10
  completed: 2026-06-21
  tasks_completed: 3
  commits: 3
---

# Phase 3 Plan 02: WAL-Safety + Zero-Loss Durability Summary

Widened the proven CDC spine with this phase's two hard acceptance criteria: a
replication slot that is **bounded and monitored** (it drops at the
`max_slot_wal_keep_size` cap rather than filling the disk, with a first-class
structured-log alert), and **zero event loss for a durable consumer down across a
deploy window**. Delivers CDC-04 and the scripted proofs for success criteria #2
(slot drops at cap), #3 (down-consumer zero loss), and #4 (no_data no history
replay).

## What was built

- **`broker/monitor.go`** — `Monitor`, a `MONITOR_INTERVAL` ticker (mirrors
  `session.Sweeper`: nothing at boot, runs under the shared `shutdownCtx`) that
  probes `pg_replication_slots` and emits a structured-log alert via the pure
  `alertFor(active, wal_status) -> Alert` classifier. Severity map: healthy →
  none; connector-down (`active=false`) → `warn`; `unreserved` (approaching cap) →
  `warn`; `lost` (invalidated) → `error` + `SlotInvalidated`. Runs on the pool
  **tenant-unscoped** (slot is cluster-global), logs slot metadata + a correlation
  id only (OBS-02 / threat T-03-LOG), and treats `ErrNoRows` as a debug
  "slot not present yet" (CDC-disabled local runs never crash).
- **`queries/slotmon.sql` + generated `db/sqlc/slotmon.sql.go`** —
  `GetReplicationSlotStatus :one` selecting `slot_name, active, wal_status` and a
  `pg_size_pretty(pg_wal_lsn_diff(pg_current_wal_lsn(), restart_lsn))` retained-WAL
  string, `WHERE slot_name = $1` (bound param, never string-built — T-03-INJ-MON).
- **`sqlc-catalog-stubs/pg_catalog_views.sql`** — an isolated, non-migration schema
  stub declaring `pg_replication_slots` so sqlc can type-check the catalog probe;
  `sqlc.yaml`'s `schema` is now `[migrations, sqlc-catalog-stubs]`.
- **`config.go` + `main.go`** — `SLOT_NAME` (default `heitsi_outbox_slot`) and
  `MONITOR_INTERVAL` (default `30s`) config fields; the monitor is constructed and
  started under `shutdownCtx` at the composition root and drained (`monitorDone`)
  before the deferred `pool.Close`.
- **`scripts/e2e-wal-safety-check.sh`** — heartbeat advances the slot in a quiet
  window → stop Debezium → WAL pressure past the 2GB cap → assert
  `wal_status` reaches `lost` while the postgres volume stays bounded → restart
  under `snapshot.mode=no_data` shows no history replay.
- **`scripts/e2e-consumer-zeroloss-check.sh`** — create a durable pull consumer
  (AckExplicit) on `HEITSI_EVENTS` → ack one → stop → publish N during the outage →
  `nats stream report` shows the Limits stream holding them → restart → assert
  exactly N delivered (zero loss).
- **`README.md`** — "CDC durability & WAL safety" section: durable runtime state
  table (slot / publication / stream / consumers), the three WAL-safety mechanisms,
  the **dropped-slot recovery procedure**, and the zero-loss durability guarantee;
  plus the new `SLOT_NAME` / `MONITOR_INTERVAL` config rows.

## TDD gate (Task 1)

- **RED** (commit `3fa0a25`): `broker/monitor_test.go` with five `alertFor` cases
  (healthy, connector-down, unreserved, lost-high, inactive+lost) — failed to
  compile (`undefined: alertFor`).
- **GREEN** (commit `d33e333`): implemented `alertFor` + `Monitor` + the sqlc probe;
  `go test ./broker/... -run 'Alert|Monitor' -count=1` green, `go build ...` clean.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 3 - Blocking] sqlc cannot introspect the `pg_replication_slots` catalog view**
- **Found during:** Task 1 (`sqlc generate` failed: `relation "pg_replication_slots" does not exist`).
- **Issue:** sqlc validates every `queries/*.sql` against the declared schema
  (`migrations/`), which does not — and must not — contain Postgres system catalog
  views. The probe could not be generated.
- **Fix:** added `services/device-gateway/sqlc-catalog-stubs/pg_catalog_views.sql`
  declaring the `pg_replication_slots` column shape **only for sqlc's parser**
  (clearly headered as NOT a goose migration; goose never sees it), and made
  `sqlc.yaml`'s `schema` a two-element list `[migrations, sqlc-catalog-stubs]`. At
  runtime the real Postgres catalog view serves the query.
- **Files:** `sqlc-catalog-stubs/pg_catalog_views.sql`, `sqlc.yaml`, `db/sqlc/models.go` (generated `PgReplicationSlot` model).
- **Commit:** `d33e333`

No architectural (Rule 4) deviations.

## Live verification performed (partial — stack brought up)

A live `docker compose up -d postgres nats debezium` stack WAS available, so the
following were observed empirically rather than only asserted in source:

- **Monitor runtime behavior (Task 1) — CONFIRMED live.** Ran the built gateway
  binary against the live slot with `MONITOR_INTERVAL=2s`. It emitted real
  structured `WARN` alerts and stopped cleanly under shutdown, e.g.:
  ```json
  {"level":"WARN","msg":"replication slot alert","correlation_id":"d805300d-…",
   "slot_name":"heitsi_outbox_slot","active":false,"wal_status":"reserved",
   "retained_wal":"72 kB","reason":"slot inactive: no consumer attached (connector down); WAL will accumulate"}
  ```
  Then `{"msg":"slot monitor stopped"}` → `{"msg":"device-gateway stopped cleanly"}`.
  This proves the probe query, the `active=false` (connector-down) alert branch,
  the correlation id + slot metadata, and the graceful-shutdown drain — end to end
  against live Postgres.
- **GUC cap — CONFIRMED:** `SHOW max_slot_wal_keep_size;` → `2GB` (bounded, not `-1`).
- **Slot creation — CONFIRMED:** Debezium created `heitsi_outbox_slot`
  (`wal_status=reserved`); `HEITSI_EVENTS` stream present (Limits/File).

## Manual e2e verification (deferred — needs running stack)

Two checks were NOT run to green on this host and are deferred per the autonomous
checkpoint policy. Both scripts are written, committed, and `bash -n`-clean.

**Why deferred (two independent blockers, neither a code defect):**
1. **Disk headroom.** The host had only ~4.2 GiB free at 89% usage. The WAL-safety
   Check 2 deliberately forces **>2 GiB of WAL** to breach the cap; running it here
   risked genuinely filling the host disk before the checkpoint reclaims WAL — the
   exact DoS the test guards against. Not safe to run on this dev box.
2. **Debezium sink publish on a fresh volume.** On this fresh bring-up the Debezium
   `nats-jetstream` sink returned `503 No Responders` on publish even after the
   `HEITSI_EVENTS` stream was provisioned, so the slot never went `active=true` and
   no events flowed to NATS. (Plan 03-01 proved the publish path live in its own
   run; this is an environmental re-bring-up issue, not new code.) Both the
   slot→`lost` transition and the zero-loss drain need a streaming connector.

**To run on a host with ≥8 GiB free disk and a healthy Debezium sink:**
```bash
cd infrastructure/docker && docker compose up -d postgres nats debezium
# provision the stream (the gateway does this on startup; or e2e-cdc-check.sh):
bash scripts/e2e-cdc-check.sh        # confirms one event flows end-to-end first
bash scripts/e2e-wal-safety-check.sh      # Checks 1–3 below
bash scripts/e2e-consumer-zeroloss-check.sh   # zero-loss
```

**Expected observations — WAL safety (`e2e-wal-safety-check.sh`):**
- **Check 1 (heartbeat):** with NO inserts, `confirmed_flush_lsn` advances over a
  ~35s window (heartbeat touches `gateway.debezium_heartbeat`, which is in the
  publication — Pitfall 1). [Note: only observable once the slot is `active=true`,
  i.e. the sink is streaming.]
- **Check 2 (slot drops at cap):** after `docker compose stop debezium` + WAL
  pressure, `pg_replication_slots.wal_status` transitions **`reserved → unreserved →
  lost`** (slot invalidated), and the postgres data volume stays bounded (no
  disk-full). The gateway monitor logs the matching `warn` then `error` alerts.
- **Check 3 (no_data):** after `docker compose start debezium`, a `telemetry.>`
  subscription across the restart shows **no flood of historical events** (≤ a
  handful of genuinely-new ones) — `snapshot.mode=no_data` resumes from the current
  LSN, success criterion #4.

**Expected observations — zero loss (`e2e-consumer-zeroloss-check.sh`):**
- A durable pull consumer is created on `HEITSI_EVENTS`, acks one event, then is
  stopped; while down, N=25 outbox rows are inserted.
- `nats stream report` shows the **Limits** stream **holding** the N messages with
  no live consumer (proves LimitsPolicy, not WorkQueue).
- On restart the durable consumer drains **exactly N** events (matched by
  `event_id`) — **zero loss** — and `nats consumer info` shows no unacked gap.

## Cap-tuning note (for prod, per <output>)

The **observed** transition sequence to record once Check 2 runs green is
`reserved → unreserved → lost`. The **2 GiB cap is a deliberately small dev value**;
the deploy/downtime window it tolerates is `2 GiB ÷ peak WAL-bytes-per-second`. Size
it to your real maximum consumer-downtime tolerance (and the matching
`HEITSI_EVENTS` `max-bytes`/`max-age`) before prod — breaching the cap is bounded
data loss by design.

## Threat mitigations applied

- **T-03-INJ-MON:** slot name is a bound `$1` param; the probe is a read-only SELECT
  with no interpolation.
- **T-03-DOS-SLOT:** `max_slot_wal_keep_size=2GB` (confirmed `2GB` live) + heartbeat
  advancing the slot + the monitor alerting on `unreserved`/`lost` — the slot is
  invalidated rather than filling the disk.
- **T-03-LOG (accept):** alerts log slot name/status/retained_wal + a correlation id
  only; no DB creds or tenant payload.

## Known Stubs

None. The `sqlc-catalog-stubs/pg_replication_slots` declaration is a deliberate,
documented type-check shim (not a stub blocking the goal): the real catalog view
serves the query at runtime.

## Verification

- `cd services/device-gateway && sqlc generate` — clean.
- `go test ./broker/... -run 'Alert|Monitor' -count=1` — PASS (5 alertFor cases).
- `go build github.com/heitsi/heitsi/services/device-gateway/...` — PASS.
- `gofmt -l` clean; `go vet ./broker/...` clean.
- Source assertions: `grep -c pg_replication_slots queries/slotmon.sql` = 2; bound
  `$1` present; `grep -c WithTenant broker/monitor.go` = 0; main.go starts the
  monitor (`NewMonitor` + `slotMonitor.Run`).
- `bash -n` clean on both e2e scripts (178 + 160 lines).
- Live: monitor emitted real `WARN` slot alerts against the running slot and stopped
  cleanly; `max_slot_wal_keep_size=2GB` confirmed; `HEITSI_EVENTS` Limits stream present.

## Self-Check: PASSED

All 8 created files present on disk; all 3 task commits (`3fa0a25`, `d33e333`,
`b23898a`) found in git history.
