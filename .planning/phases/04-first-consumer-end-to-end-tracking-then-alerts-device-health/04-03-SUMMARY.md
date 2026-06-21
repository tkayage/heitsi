---
phase: 04-first-consumer-end-to-end-tracking-then-alerts-device-health
plan: 03
subsystem: alerts
tags: [nats-jetstream, consumer, alerts, sos, lifecycle, notifications, rls, idempotency, ai-seam]

# Dependency graph
requires:
  - phase: 04-01 (consumer spine)
    provides: consumer.Consumer durable pull + run loop, consumer.Dedup tx helper, consumer.ApplyFunc, read_model.processed_event, WithTenant pattern, StartNATS/StartPostgres harness
  - phase: 00 (read-model FORCE RLS)
    provides: migration 00006 FORCE-RLS clone pattern, WithTenant tx helper
  - phase: 03 (CDC outbox)
    provides: events.Envelope, telemetry.alarm/position/status.created subjects, ingest alarm/position/status body projections
provides:
  - "read_model.alert (alert_source seam, lifecycle status/severity, partial unique open-alert index excluding SOS) + read_model.notification_request, both FORCE RLS"
  - "alert package: pure Detector (IsSOS, overspeed sustain-window, ignition transition), Lifecycle (OpenOrKeep/Acknowledge/Resolve), MatchNotificationRules + RequestNotifications, Handler.Apply"
  - "cmd/alert durable pull consumer binary binding FilterSubjects [alarm, position, status]; Durable 'alert'"
  - "consumer.Config.NoTermOnParseError option (Nak-not-Term poison messages — SOS safety)"
  - "sqlc queries: InsertAlert, UpsertOpenAlert, GetOpenAlert, AcknowledgeAlert, ResolveAlert, ListAlerts, InsertNotificationRequest"
affects: [04-04 device-health + alert acknowledge HTTP API + absence-of-event detections, 05 notification delivery]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "SOS-never-dropped: SOS predicate branched BEFORE any dedup/debounce; SOS uses plain INSERT (distinct presses = distinct rows); consumer Naks (never Term) poison messages via NoTermOnParseError"
    - "Pluggable alert_source seam: a schema column default 'telemetry' lets an AI/ADAS source plug in later (subject binding + detector) with no schema change — NO AI ingestion built (ALR-06 deferred)"
    - "Alert effect clones the tracking consumer: detectors are pure (unit-tested -short), lifecycle/notification effects run on the consumer's tenant-scoped qtx (no second tx)"
    - "Non-SOS open-alert dedupe via partial unique index (tenant_id, vehicle_id, alert_type) WHERE status<>'resolved' AND alert_type<>'sos' + UpsertOpenAlert ON CONFLICT RETURNING (xmax=0) AS created"

key-files:
  created:
    - services/device-gateway/migrations/00013_read_model_alert.sql
    - services/device-gateway/queries/alert.sql
    - services/device-gateway/alert/detector.go
    - services/device-gateway/alert/detector_test.go
    - services/device-gateway/alert/lifecycle.go
    - services/device-gateway/alert/notification.go
    - services/device-gateway/alert/handler.go
    - services/device-gateway/alert/handler_test.go
    - services/device-gateway/cmd/alert/main.go
    - services/device-gateway/cmd/alert/config.go
  modified:
    - services/device-gateway/consumer/consumer.go
    - services/device-gateway/db/sqlc/alert.sql.go
    - services/device-gateway/db/sqlc/models.go

key-decisions:
  - "SOS uses a plain INSERT (InsertAlert), not the dedupe upsert: two distinct SOS event_ids are two rows; only the consumer's processed_event collapses a REDELIVERY of the same event_id"
  - "consumer.Config.NoTermOnParseError makes the alert consumer Nak (not Term) an unparseable envelope — a poison message might be an SOS, which must never be dropped; tracking/device-health keep the Term default"
  - "Non-SOS dedupe via a PARTIAL unique index that EXCLUDES SOS (alert_type <> 'sos') so the SOS plain-INSERT path can never collide with the open-alert constraint"
  - "Fixed severity->channel rules (critical->email+sms, high->email+sms, warning/info->email); per-tenant rule DSL is out of scope per REQUIREMENTS — only requests, no delivery (Phase 5)"
  - "Overspeed sustain window keyed on received_at (the ordering key), latched per run so a continued over-limit run fires once; an under-limit point resets it"

patterns-established:
  - "Alert consumer = consumer spine + FilterSubjects plural + NoTermOnParseError; SOS branch checked first in Handler.Apply and EvaluateAlarm"
  - "RequestNotifications only on a newly-created alert (created=true); ON CONFLICT (tenant_id, alert_id, channel) dedupes regardless"

requirements-completed: [ALR-01, ALR-02, ALR-03, ALR-07, ALR-08]

# Metrics
duration: 7min
completed: 2026-06-21
status: complete
---

# Phase 4 Plan 03: Alert Consumer (Detection + Lifecycle + Notification Requests) Summary

**Event-driven alert consumer bound to `telemetry.alarm/position/status.created` that detects overspeed-sustained, ignition transitions, and SOS, runs each through a new->acknowledged->resolved lifecycle, and writes a notification_request per severity->channel rule — with SOS provably never dropped (branched first, plain INSERT, Nak-not-Term) and a deferred `alert_source` AI seam, all on FORCE-RLS read models.**

## Performance

- **Duration:** ~7 min
- **Started:** 2026-06-21T12:50:06Z
- **Completed:** 2026-06-21T12:57:52Z
- **Tasks:** 2
- **Files modified:** 13 (10 created, 3 modified)

## Accomplishments
- The alert vertical now closes the spine for detections: a `telemetry.alarm.created` SOS envelope drained by the durable `alert` consumer lands as a `read_model.alert` row (status 'new', severity 'critical') plus `notification_request` rows, deduped against `processed_event` in one WithTenant tx.
- **SOS-never-dropped proven end-to-end** (ROADMAP criterion + threat T-04-09): TestSOSNeverDropped passes against real Postgres + NATS — one press => one alert + two requests (email+sms); same `event_id` redelivery => still one alert (processed_event dedup); a distinct `event_id` => a second alert (distinct presses not collapsed).
- Overspeed-sustained and ignition-transition detectors are a pure state machine unit-tested under `-short` (no Docker): a brief over-limit spike fires nothing, a sustained run fires exactly one, a transition fires while a repeated reading does not.
- New->acknowledged->resolved lifecycle with idempotent `:execrows` transitions (TestAlertLifecycle); the acknowledge HTTP API is plan 04-04.
- The `alert_source` AI seam exists (column default 'telemetry') with NO AI ingestion path (ALR-06 stays deferred).

## Task Commits

1. **Task 1: migration 00013 + alert queries + pure detectors** - `590a535` (feat)
2. **Task 2: lifecycle + notification matcher + cmd/alert consumer + SOS-never-dropped proof** - `749e307` (feat)

_TDD tasks landed source + tests in one commit each (the failing-then-passing cycle ran locally; the committed state is green)._

## Files Created/Modified
- `migrations/00013_read_model_alert.sql` - `read_model.alert` (tenant-leading PK, `alert_source` default 'telemetry' AI seam, lifecycle status/severity, `alert_open_per_vehicle_type_idx` partial unique EXCLUDING SOS) + `read_model.notification_request` (unique (tenant, alert, channel)); both ENABLE+FORCE RLS cloning 00006.
- `queries/alert.sql` - `InsertAlert` (plain, SOS path), `UpsertOpenAlert :one` (non-SOS dedupe upsert, RETURNING `(xmax=0) AS created`), `GetOpenAlert :one`, `AcknowledgeAlert`/`ResolveAlert :execrows`, `ListAlerts :many` (sqlc.narg status filter), `InsertNotificationRequest :execrows` ON CONFLICT DO NOTHING.
- `alert/detector.go` - pure `Detector`: `IsSOS` (alarm_type contains "emergency"), overspeed sustain-window + ignition-transition state machine; SOS path never consults per-vehicle state.
- `alert/detector_test.go` - TestOverspeedSustained, TestIgnitionTransition, TestIsSOS truth table, TestEvaluateAlarmSOSIgnoresState (`-short`).
- `alert/lifecycle.go` - `Lifecycle.OpenOrKeep` (SOS=InsertAlert, non-SOS=UpsertOpenAlert), `Acknowledge`/`Resolve`.
- `alert/notification.go` - fixed `severityChannels` map, `MatchNotificationRules`, `RequestNotifications` (per-channel request, ON CONFLICT dedupes).
- `alert/handler.go` - `Handler.Apply` (consumer.ApplyFunc): route by EventType, SOS checked first, OpenOrKeep + RequestNotifications on created.
- `alert/handler_test.go` - TestSOSNeverDropped + TestAlertLifecycle (container-backed).
- `cmd/alert/{config.go,main.go}` - Config (DATABASE_URL/NATS_URL + OVERSPEED_LIMIT_KMH/OVERSPEED_SUSTAIN_SECONDS) + composition root binding FilterSubjects [alarm, position, status], Durable "alert", NoTermOnParseError, graceful shutdown gating pool.Close.
- `consumer/consumer.go` - added `Config.NoTermOnParseError`: Nak (not Term) an unparseable envelope so a poison SOS is never dropped (Pitfall 3); default preserves tracking/device-health Term behavior.
- `db/sqlc/{alert.sql.go,models.go}` - sqlc-generated.

## Decisions Made
- **SOS plain INSERT vs non-SOS upsert** — the partial unique open-alert index deliberately excludes `alert_type <> 'sos'`, so an SOS InsertAlert can never collide with the dedupe constraint; two presses are two rows (ALR-03). Non-SOS types use UpsertOpenAlert keyed on that index so a sustained overspeed / repeated ignition keeps one open row.
- **NoTermOnParseError as a consumer option** — rather than fork the run loop, the alert consumer sets a flag that flips the unparseable-envelope path from Term to Nak. With MaxDeliver -1 a poison message redelivers indefinitely rather than being dropped — the safe direction for a possible SOS.
- **RequestNotifications only on created** — a kept-open non-SOS alert was already notified; ON CONFLICT makes re-requesting safe regardless, so the skip is an optimization, not a correctness dependency. SOS always returns created=true, so SOS always requests.

## Deviations from Plan

None - plan executed exactly as written. Two minor implementation refinements within the plan's own intent:
1. The plan's `ListAlerts` status filter was written with `sqlc.narg('status')` (nullable arg) rather than a plain `@status` so a NULL status returns every row as the plan specifies ("optional status filter") — without narg, sqlc emits a non-null `Status string` that an empty value would (incorrectly) filter on. No behavior change vs the plan's stated intent.
2. Added an `InsertAlert` query alongside `UpsertOpenAlert` (the plan described UpsertOpenAlert as the open-or-keep path and an explicit "SOS uses a plain INSERT"); InsertAlert is that SOS plain-INSERT path. Within plan scope.

**Total deviations:** 0 auto-fixed bugs. **Impact:** none — all plan artifacts present and behavior matches the plan.

## ALR-06 Deferral (traceable)
ALR-06 (AI/ADAS-DMS alarm ingestion) remains **Pending/deferred**. Only the seam is built: `read_model.alert.alert_source text NOT NULL DEFAULT 'telemetry'`. No AI subject is bound, no AI detector exists, no AI ingestion path is wired. A future phase plugs an 'ai' source in by adding a subject binding + a `Detector` method — no schema change. Documented in detector.go and migration 00013 headers.

## Issues Encountered
None. sqlc binary at `$HOME/go/bin/sqlc` (v1.31.1) regenerated cleanly; goose runs embedded via `db.Migrate`.

## Test Status (container-backed)

Docker WAS available — **all container-backed tests were RUN and PASSED**:
- `go build ./...` — OK
- `go vet ./alert/... ./cmd/alert/...` — clean
- `go test -short ./...` — all green (includes detector units: TestOverspeedSustained, TestIgnitionTransition, TestIsSOS, TestEvaluateAlarmSOSIgnoresState)
- `go test ./alert/... -run 'TestSOSNeverDropped|TestAlertLifecycle'` — PASS (45.98s) — ALR-03 + ALR-07 backend, real Postgres + NATS
- migration 00013 applied cleanly in-test (goose up to version 13)

No tests were written-but-not-run; nothing for the verifier to flag on Docker availability.

## Threat Mitigations Applied
- **T-04-09 (SOS dropped):** SOS branched first in EvaluateAlarm/Handler.Apply; plain INSERT; NoTermOnParseError Naks poison messages. Proven by TestSOSNeverDropped.
- **T-04-10 (cross-tenant alert write/read):** all writes via WithTenant(env.TenantID); alert + notification_request ENABLE+FORCE RLS; consumer connects as non-owner heitsi_app.
- **T-04-11 (injection via alarm_type/severity):** fields consumed via typed json.Unmarshal; sqlc parameterized inserts; alarm_type compared with strings.Contains, never interpolated.
- **T-04-12 (AI seam misuse):** accepted residual — only the alert_source column default exists; no AI ingestion path built.

## Next Phase Readiness
- Ready for plan 04-04: the acknowledge HTTP API (Lifecycle.Acknowledge backend + ListAlerts query already exist), the absence-of-event detections (offline/gps-lost/net-lost sweeper), and the device-health consumer.
- `MatchNotificationRules`/`notification_request` are the seam Phase 5 (NTF-*) drains for actual email/SMS delivery.

## Self-Check: PASSED

All 10 created files exist on disk; both task commits (590a535, 749e307) present in git history; SUMMARY.md created. Container-backed TestSOSNeverDropped + TestAlertLifecycle PASS.

---
*Phase: 04-first-consumer-end-to-end-tracking-then-alerts-device-health*
*Completed: 2026-06-21*
