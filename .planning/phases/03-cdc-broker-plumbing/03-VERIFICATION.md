---
phase: 03-cdc-broker-plumbing
verified: 2026-06-21T00:00:00Z
human_verified: 2026-06-22T00:00:00Z
status: verified
score: 9/9 must-haves verified
behavior_unverified: 0
overrides_applied: 0
behavior_unverified_items:
  - truth: "Stopping the Debezium connector keeps WAL bounded — the slot is invalidated/dropped at max_slot_wal_keep_size rather than filling the disk (CDC-04 / success #2)"
    test: "On a host with >=8 GiB free disk and a healthy Debezium sink: docker compose up -d postgres nats debezium; bash scripts/e2e-cdc-check.sh (confirm one event flows); bash scripts/e2e-wal-safety-check.sh"
    expected: "After `docker compose stop debezium` + WAL pressure, pg_replication_slots.wal_status transitions reserved -> unreserved -> lost (slot invalidated) while the postgres data volume stays bounded (no disk-full); the gateway monitor logs the matching warn then error alerts"
    why_human: "Requires a running compose stack and deliberately forcing >2 GiB of WAL; the host had only ~4.2 GiB free (unsafe to breach the cap). The runtime slot->lost transition cannot be observed by grep/build. Monitor classification code IS present, wired, and unit-tested (alertFor lost->high); only the live cap-breach observation is deferred."
  - truth: "A durable pull consumer that was down for a deploy window comes back and loses no events because the stream is Limits-retention sized to the downtime tolerance (success #3)"
    test: "With compose up and a healthy Debezium sink: bash scripts/e2e-consumer-zeroloss-check.sh"
    expected: "A durable AckExplicit pull consumer on HEITSI_EVENTS acks one event, is stopped, N=25 outbox rows are inserted while down; `nats stream report` shows the Limits stream holding the N messages with no live consumer; on restart the consumer drains exactly N events (zero loss) with no unacked gap"
    why_human: "Requires a running stack with the Debezium sink publishing (the fresh-volume sink returned 503 No Responders on this host). The script exists, is committed, and bash -n clean; the HEITSI_EVENTS stream is provisioned with LimitsPolicy/FileStorage in broker/provision.go. Only the live drain count is unobservable without a streaming connector."
  - truth: "snapshot.mode=no_data is verified: a connector restart does not replay historical outbox rows as fresh events (success #4)"
    test: "After scripts/e2e-wal-safety-check.sh Check 3: `docker compose start debezium` with a `nats sub 'telemetry.>'` running across the restart"
    expected: "No flood of historical events after the restart (only genuinely-new inserts appear) — snapshot.mode=no_data resumes from the current LSN"
    why_human: "snapshot.mode=no_data is statically present in application.properties (line 64), but proving NO historical replay is a runtime behavior across a connector restart that requires a streaming sink, deferred on this host. Static config presence is necessary but not sufficient to prove the no-replay behavior."
human_verification:
  - test: "WAL-safety / slot-drop e2e — bash scripts/e2e-wal-safety-check.sh on a host with >=8 GiB free disk and a healthy Debezium sink"
    expected: "wal_status reaches 'lost' while postgres volume stays bounded; monitor logs warn then error alerts; heartbeat advances confirmed_flush_lsn in a quiet window"
    why_human: "Live cap-breach + slot-invalidation cannot be observed without a running stack; deferred for host disk-headroom safety"
  - test: "Zero-loss durable-consumer e2e — bash scripts/e2e-consumer-zeroloss-check.sh"
    expected: "Stream holds N=25 events with no live consumer (LimitsPolicy); on restart the durable consumer drains exactly N with no gap"
    why_human: "Requires a streaming Debezium sink (fresh-volume sink returned 503 No Responders on this host)"
  - test: "no_data no-replay — Check 3 of e2e-wal-safety-check.sh across a debezium restart with nats sub 'telemetry.>' running"
    expected: "No flood of historical events after restart"
    why_human: "Runtime cross-restart behavior; requires a streaming sink"
---

# Phase 3: CDC + Broker Plumbing Verification Report

**Phase Goal:** Inserts on gateway event tables are captured by Debezium Server and published to NATS JetStream on per-type subjects, each carrying the full standard envelope; the Postgres replication slot is protected against WAL growth and streams sized so a consumer can be down for a deploy without losing data.
**Verified:** 2026-06-21 (automated) · 2026-06-22 (human verification complete)
**Status:** verified
**Re-verification:** No — initial verification

## Human Verification Outcome (2026-06-22)

All three deferred success criteria were run live against the docker-compose stack and
**PASSED** (recorded in `03-UAT.md`, 3/3 passed, 0 issues). Score is now **9/9**.

| # | Truth | Result | Evidence |
| --- | ----- | ------ | -------- |
| 7 | Stopping Debezium keeps WAL bounded — slot invalidated at the cap, not disk-full | ✓ VERIFIED | `e2e-wal-safety-check.sh` PASS: 3221225472 bytes of WAL in ~4s → wal_status reserved → **lost**, postgres volume bounded at ~1.0G (96G of 135G free) |
| 8 | A down durable consumer comes back and loses no events (Limits-retention) | ✓ VERIFIED | `e2e-consumer-zeroloss-check.sh` PASS: HEITSI_EVENTS retained the events with no consumer; durable consumer drained 25/25 by event_id, num_pending=0 |
| 9 | `snapshot.mode=no_data` does not replay history on connector restart | ✓ VERIFIED | Check 3 PASS: fresh slot recreated, resumed at current LSN, 0 history-replay events on `telemetry.>` across restart |

The initial deferral blockers (host disk headroom; fresh-volume sink 503) were resolved, and
the e2e scripts themselves carried five latent defects that masked the passing behavior — all
fixed and merged to `master` (commit `5140f6f`; fixes `a0ffb50`, `eee301c`). See the resolved
debug session `phase-03-e2e-script-fixes`. The system under test was healthy throughout.

## Goal Achievement

### Observable Truths

| #   | Truth | Status | Evidence |
| --- | ----- | ------ | -------- |
| 1 | Inserting an event row in the ingest tx also writes one gateway.outbox_event row with the full 11-field envelope (CDC-01/03) | ✓ VERIFIED | `repository.go:persistEventsTx` captures each position/alarm/status RETURNing PK and calls `buildOutboxParams` + `qtx.InsertOutboxEvent` inside the same `WithTenant` tx (3 call sites). `outbox.go:buildOutboxParams` builds `events.Envelope` with all 11 fields and json.Marshals it into payload. `TestOutboxEnvelopeRoundTrip` PASS. |
| 2 | A position/alarm/status insert produces the exact per-type NATS subject from a server-side allow-list, never device data (CDC-02) | ✓ VERIFIED | `outbox.go` `sourceTableSubjects` allow-list maps the 3 wired tables to locked subjects; `buildOutboxParams` errors on an unknown table rather than minting a subject. `TestOutboxSubjectAllowList` + `TestOutboxSubjectRegexGuard` (`^[a-z_]+(\.[a-z_]+)+$`) PASS. |
| 3 | With compose up, inserting a gateway.outbox_event row makes the envelope JSON appear on the matching NATS subject via Debezium (CDC-01/02/03) | ✓ VERIFIED | Live e2e ran in Plan 01 (`scripts/e2e-cdc-check.sh` PASS per 03-01-SUMMARY): outbox INSERT landed on `telemetry.position.created` with the bare 11-field envelope, event_id matched. Script asserts BOTH subject + event_id. Debezium config (Outbox Event Router SMT, schemas.enable=false) present and correct. |
| 4 | The Go provisioner idempotently creates HEITSI_EVENTS (telemetry.>, device.>) so re-running startup does not error (CDC-01 infra) | ✓ VERIFIED | `broker/provision.go` `EnsureStream` uses `CreateOrUpdateStream` (LimitsPolicy, FileStorage, 7d/1GiB). Wired in `main.go:79`. `TestProvisionIdempotent` (real nats:2.11 container) PASS per 03-01-SUMMARY. |
| 5 | The observed NATS message body shape (bare vs wrapped) is captured in writing before the contract is finalized (acceptance #1) | ✓ VERIFIED | Wave-0 finding recorded verbatim in `application.properties` header (lines 9-35) and 03-01-SUMMARY: bare 11-field envelope after `debezium.format.value.schemas.enable=false`; no topic.prefix; tenant_id as Connect-wrapped NATS header. |
| 6 | A Go ticker probes pg_replication_slots and emits a first-class structured-log alert when the slot is inactive or wal_status is unreserved/lost (CDC-04) | ✓ VERIFIED | `broker/monitor.go` `Monitor.Run` ticker calls `GetReplicationSlotStatus` (bound `$1`, tenant-unscoped) and classifies via pure `alertFor`; wired under shutdownCtx in `main.go:120`. All 5 `TestAlertFor_*` PASS. 03-02-SUMMARY records a live WARN alert from the built binary against the real slot. |
| 7 | Stopping the Debezium connector keeps WAL bounded — slot invalidated at the cap, not disk-full (CDC-04 / success #2) | ⚠️ PRESENT_BEHAVIOR_UNVERIFIED | `max_slot_wal_keep_size=2GB` in compose (live-confirmed `SHOW`=2GB); `scripts/e2e-wal-safety-check.sh` (178 lines, asserts wal_status->lost + bounded volume) committed. Live cap-breach deferred (host ~4.2 GiB free). See Human Verification. |
| 8 | A down durable consumer comes back and loses no events (Limits-retention; success #3) | ⚠️ PRESENT_BEHAVIOR_UNVERIFIED | Stream is LimitsPolicy/FileStorage in `provision.go`; `scripts/e2e-consumer-zeroloss-check.sh` (160 lines, durable AckExplicit consumer, publish N down, assert exactly N drained) committed. Live drain deferred (fresh-volume sink 503 No Responders). See Human Verification. |
| 9 | snapshot.mode=no_data does not replay history on connector restart (success #4) | ⚠️ PRESENT_BEHAVIOR_UNVERIFIED | `snapshot.mode=no_data` present (application.properties:64); no-replay is a cross-restart runtime behavior, deferred with the streaming sink. See Human Verification. |

**Score:** 6/9 truths verified (3 present, behavior-unverified)

### Required Artifacts

| Artifact | Expected | Status | Details |
| -------- | -------- | ------ | ------- |
| `migrations/00009_outbox_and_heartbeat.sql` | outbox+heartbeat tables, seed row, least-priv grant | ✓ VERIFIED | Both CREATE TABLEs, seed id=1, `ALTER ROLE heitsi REPLICATION` + `GRANT SELECT` on exactly the 2 tables; no broad grant. |
| `queries/outbox.sql` + `db/sqlc/outbox.sql.go` | InsertOutboxEvent :exec | ✓ VERIFIED | `InsertOutboxEvent` + `InsertOutboxEventParams` exported (generated). |
| `ingest/outbox.go` | envelope/subject allow-list + params builder | ✓ VERIFIED | 159 lines; allow-list, regex-guarded, 11-field envelope. |
| `broker/provision.go` | idempotent JetStream provisioner | ✓ VERIFIED | `EnsureStream`/`Provision` via CreateOrUpdateStream. |
| `broker/monitor.go` | slot monitor + pure alertFor | ✓ VERIFIED | `Monitor`, `alertFor`, tenant-unscoped, ErrNoRows-safe. |
| `queries/slotmon.sql` | GetReplicationSlotStatus over pg_replication_slots | ✓ VERIFIED | Bound `$1` slot name; read-only SELECT. |
| `infrastructure/docker/debezium/application.properties` | pgoutput + Outbox Router SMT + nats-jetstream sink | ✓ VERIFIED | EventRouter SMT, schemas.enable=false, create-stream=false, both tables in include.list, static heartbeat query. |
| `infrastructure/docker/docker-compose.yml` | nats:2.11 -js + debezium:3.5; max_slot_wal_keep_size | ✓ VERIFIED | Both services; `max_slot_wal_keep_size=2GB` on postgres. |
| `scripts/e2e-cdc-check.sh` | insert -> assert-on-subject | ✓ VERIFIED | 127 lines, asserts subject + event_id; ran PASS live (Plan 01). |
| `scripts/e2e-wal-safety-check.sh` | slot bounded/dropped at cap | ⚠️ PRESENT (deferred run) | 178 lines, committed, bash -n clean; live run deferred. |
| `scripts/e2e-consumer-zeroloss-check.sh` | down-consumer zero loss | ⚠️ PRESENT (deferred run) | 160 lines, committed, bash -n clean; live run deferred. |

### Key Link Verification

| From | To | Via | Status |
| ---- | -- | --- | ------ |
| `ingest/repository.go` | `db/sqlc/outbox.sql.go` | `qtx.InsertOutboxEvent` in the WithTenant tx (3 sites) | ✓ WIRED |
| `ingest/outbox.go` | `packages/shared-events/envelope.go` | `events.Envelope` built + marshalled | ✓ WIRED |
| `application.properties` | migration 00009 | `table.include.list = gateway.outbox_event,gateway.debezium_heartbeat` | ✓ WIRED |
| `main.go` | `broker/provision.go` | `broker.Provision(ctx, cfg.NATSURL, logger)` at startup | ✓ WIRED |
| `main.go` | `broker/monitor.go` | `broker.NewMonitor(...).Run(shutdownCtx)` under shutdown | ✓ WIRED |
| `broker/monitor.go` | `db/sqlc/slotmon.sql.go` | `GetReplicationSlotStatus` + alertFor on active/wal_status | ✓ WIRED |

### Behavioral Spot-Checks

| Behavior | Command | Result | Status |
| -------- | ------- | ------ | ------ |
| Gateway builds with nats.go + broker pkg | `go build .../device-gateway/...` | BUILD OK | ✓ PASS |
| Subject allow-list + regex guard + envelope round-trip | `go test ./ingest/ -run TestOutbox` | ok | ✓ PASS |
| alertFor CDC-04 boundary classification (5 cases) | `go test ./broker/ -run TestAlertFor` | ok | ✓ PASS |
| Live CDC spine (outbox INSERT -> subject -> bare envelope) | `scripts/e2e-cdc-check.sh` | PASS (Plan 01, live) | ✓ PASS |
| No post-commit NATS publish from Go | `grep js.Publish\|nc.Publish ingest/` | none | ✓ PASS |

### Probe Execution

The two WAL-safety / zero-loss compose probes (`e2e-wal-safety-check.sh`, `e2e-consumer-zeroloss-check.sh`) require a running docker-compose stack with a streaming Debezium sink and >=8 GiB free disk. Not run in this verification (no safe stack on host; same blockers documented in 03-02-SUMMARY). They are committed, bash -n clean, and routed to Human Verification. The CDC-spine probe (`e2e-cdc-check.sh`) was run PASS during Plan 01's live execution.

### Requirements Coverage

| Requirement | Source Plan | Description | Status | Evidence |
| ----------- | ----------- | ----------- | ------ | -------- |
| CDC-01 | 03-01 | Debezium captures inserts and publishes to JetStream | ✓ SATISFIED | Outbox INSERT in tx + Debezium SMT + live e2e PASS (truths 1,3,4) |
| CDC-02 | 03-01 | Per-type subject routing | ✓ SATISFIED | Server-side allow-list + route.by.field=subject (truth 2) |
| CDC-03 | 03-01 | Full 11-field envelope as body | ✓ SATISFIED | 11-field `events.Envelope`; bare-body confirmed live (truths 1,5) |
| CDC-04 | 03-02 | Replication slot protected (heartbeat + cap + monitoring) | ✓ SATISFIED (monitoring + cap present); ⚠️ live cap-breach deferred | Heartbeat (10s static query), `max_slot_wal_keep_size=2GB`, monitor ticker + alerts all present and unit-tested; live slot->lost deferred (truths 6,7) |

All 4 plan-declared requirement IDs (CDC-01..04) are accounted for and map to Phase 3 in REQUIREMENTS.md (lines 175-178). No orphaned requirements.

### Anti-Patterns Found

| File | Line | Pattern | Severity | Impact |
| ---- | ---- | ------- | -------- | ------ |
| — | — | No TBD/FIXME/XXX debt markers in any phase-modified file | ℹ️ Info | None |

The four reserved subjects (ai_event, video, command, command.response) defined in the allow-list without producers are an accepted scope boundary (later phases), explicitly documented in CONTEXT and 03-01-SUMMARY Known Stubs — not a stub blocking this phase's goal.

### Human Verification Required

The three success criteria below have their code, config, and scripts fully present, committed, and (where unit-testable) green, but their runtime invariants require a live docker-compose stack (Postgres + Debezium Server 3.5 + NATS 2.11) with a healthy sink and adequate disk. They were deferred during autonomous execution for two non-code blockers: host disk headroom (~4.2 GiB free; the WAL test deliberately forces >2 GiB) and a fresh-volume Debezium sink returning 503 No Responders.

1. **WAL-safety / slot-drop** — `bash scripts/e2e-wal-safety-check.sh` (>=8 GiB free disk, healthy sink).
   Expected: `wal_status` reaches `lost` while the postgres data volume stays bounded; monitor logs warn then error; heartbeat advances `confirmed_flush_lsn` with no inserts.
2. **Zero-loss durable consumer** — `bash scripts/e2e-consumer-zeroloss-check.sh`.
   Expected: `nats stream report` shows the Limits stream holding N=25 with no live consumer; on restart the durable consumer drains exactly N (zero loss, no gap).
3. **no_data no-replay** — Check 3 of the WAL-safety script across a `docker compose start debezium`.
   Expected: no flood of historical events on `telemetry.>` after restart.

### Gaps Summary

No gaps. Every must-have artifact exists, is substantive, and is correctly wired; all unit-testable behavior passes; the CDC spine (CDC-01/02/03) was demonstrated end-to-end against a live stack in Plan 01. The three outstanding items (success criteria #2/#3/#4) are genuinely-deferred manual e2e observations whose code and scripts are committed — per the phase's autonomous deferral policy these are `human_needed`, not gaps. Status is `human_needed` because the human-verification section is non-empty.

---

_Verified: 2026-06-21_
_Verifier: Claude (gsd-verifier)_
