---
phase: 04-first-consumer-end-to-end-tracking-then-alerts-device-health
plan: 01
subsystem: infra
tags: [nats-jetstream, pgx, sqlc, goose, rls, testcontainers, idempotency, cdc, tracking]

# Dependency graph
requires:
  - phase: 03 (CDC outbox + Debezium → NATS)
    provides: events.Envelope contract, gateway.outbox_event, HEITSI_EVENTS stream (broker.Provision), telemetry.position.created subject
  - phase: 00 (read-model FORCE RLS)
    provides: migration 00006 RLS pattern, WithTenant tx helper, read_model.vehicle_latest_location, StartPostgres/Migrate harness
provides:
  - "consumer package: Dedup tx helper (CDC-05 spine), durable pull Consumer + run loop, ApplyFunc type"
  - "read_model.processed_event table (FORCE RLS, PK tenant_id+consumer+event_id)"
  - "read_model.route_point (append history) + read_model.vehicle_track_state (state-machine home, plan 04-02) tables"
  - "sqlc queries: InsertProcessedEvent, UpsertVehicleLatestLocation, AppendRoutePoint"
  - "tracking package: PositionBody decode, Handler.Apply position effect"
  - "cmd/tracking durable pull consumer binary"
  - "testsupport.StartNATS(t) testcontainer helper"
affects: [04-02 tracking state machine, 04-03 alert consumer, 04-04 device-health consumer, 04-05 read APIs]

# Tech tracking
tech-stack:
  added: [github.com/testcontainers/testcontainers-go/modules/nats@v0.43.0]
  patterns:
    - "Idempotent consumer spine: InsertProcessedEvent + effect in ONE WithTenant tx; ack only after commit; Nak on tx error"
    - "Durable JetStream pull consumer (AckExplicitPolicy, MaxDeliver -1, MaxAckPending 256) on HEITSI_EVENTS"
    - "consumer.ApplyFunc effect runs on the consumer-supplied tenant-scoped qtx (no second tx)"
    - "read-model migrations clone 00006 FORCE-RLS pattern verbatim"

key-files:
  created:
    - services/device-gateway/consumer/dedup.go
    - services/device-gateway/consumer/consumer.go
    - services/device-gateway/consumer/dedup_test.go
    - services/device-gateway/tracking/handler.go
    - services/device-gateway/tracking/body.go
    - services/device-gateway/tracking/handler_test.go
    - services/device-gateway/cmd/tracking/main.go
    - services/device-gateway/cmd/tracking/config.go
    - services/device-gateway/migrations/00010_processed_event.sql
    - services/device-gateway/migrations/00011_read_model_tracking.sql
    - services/device-gateway/queries/processed_event.sql
    - services/device-gateway/queries/tracking.sql
    - services/device-gateway/internal/testsupport/nats.go
  modified:
    - services/device-gateway/go.mod
    - services/device-gateway/go.sum
    - services/device-gateway/db/sqlc/models.go
    - services/device-gateway/db/sqlc/processed_event.sql.go
    - services/device-gateway/db/sqlc/tracking.sql.go

key-decisions:
  - "processed_event PK is (tenant_id, consumer, event_id) — consumer column mandatory so the three consumers dedup independently against the same event_id"
  - "Extracted applyOnFirstDelivery seam from Dedup so the n==1/n==0 decision is unit-testable under -short without containers"
  - "route_point PK (tenant_id, received_at, id); received_at is the ordering key; gps_time nullable"
  - "tracking effect skips (acks, no write) when env.VehicleID is nil — no orphan rows for unassigned devices"

patterns-established:
  - "Idempotent consumer: ack only after the dedup+effect WithTenant tx commits (RESEARCH Pitfall 1); duplicate (n==0) skips effect, commits no-op, still acks"
  - "Consumer holds the NATS connection for its lifetime (inverts broker/provision.go close-after-provision) and runs cons.Consume under the shutdown ctx"
  - "Container-backed CDC test publishes the same envelope twice through real JetStream to prove exactly-one effect"

requirements-completed: [CDC-05, TRK-01, TRK-02]

# Metrics
duration: 10min
completed: 2026-06-21
status: complete
---

# Phase 4 Plan 01: First Consumer End-to-End — Tracking Spine Summary

**Idempotent durable JetStream pull consumer that dedups via read_model.processed_event and applies a latest-location upsert + route_point append in one WithTenant transaction — the CDC-05 deliver-twice-one-effect spine, proven against real Postgres + NATS.**

## Performance

- **Duration:** ~10 min
- **Started:** 2026-06-21T12:27:53Z
- **Completed:** 2026-06-21T12:37:18Z
- **Tasks:** 3
- **Files modified:** 18 (13 created, 5 modified)

## Accomplishments
- The heitsi spine now closes device→DB→CDC→NATS→consumer→read model for the first time: a `telemetry.position.created` event drained by a durable pull consumer lands as a `vehicle_latest_location` upsert + a `route_point` row.
- CDC-05 gate proven: publishing the SAME `event_id` twice through real JetStream redelivery yields exactly one `route_point` row and one `processed_event` row (ROADMAP success criterion #1).
- Reusable `consumer` package (Dedup tx + durable-pull run loop) that alert + device-health consumers clone unchanged.
- Two new FORCE-RLS read-model tables (`processed_event`, `route_point`) plus `vehicle_track_state` for the plan-04-02 state machine.

## Task Commits

Each task was committed atomically:

1. **Task 1: NATS testcontainer helper + migrations 00010/00011 + sqlc queries** - `ab93626` (feat)
2. **Task 2: Consumer skeleton (durable pull + dedup tx) + CDC-05 deliver-twice test** - `20968b4` (feat)
3. **Task 3: Tracking position effect + cmd/tracking composition root** - `7c85eb8` (feat)

_Note: TDD tasks 2 and 3 landed source + tests in a single commit each (the failing-then-passing cycle was run locally; the committed state is green)._

## Files Created/Modified
- `consumer/dedup.go` - `Dedup` (InsertProcessedEvent + effect in one WithTenant tx) + `applyOnFirstDelivery` decision seam + `ApplyFunc`.
- `consumer/consumer.go` - durable pull `Consumer`, `New`, `Run(ctx)`: connect, `CreateOrUpdateConsumer` (AckExplicit, MaxDeliver -1, MaxAckPending 256), `cons.Consume`, ack-after-commit / Nak-on-error / Term-unparseable.
- `consumer/dedup_test.go` - `TestDedupApplyOnFirstDelivery` (-short unit) + `TestDedupTwiceOneEffect` (CDC-05, container-backed).
- `tracking/body.go` - `PositionBody` decode mirroring ingest positionBody; `parseTime` (RFC3339/time.Time/nil tolerant).
- `tracking/handler.go` - `Handler.Apply` (consumer.ApplyFunc): latest-location upsert + route_point append on the supplied tenant-scoped qtx; unassigned-device skip.
- `tracking/handler_test.go` - `TestLatestLocation` (TRK-01), `TestRouteAppend` (TRK-02), `TestApplyUnassignedDeviceSkips` (container-backed).
- `cmd/tracking/{config.go,main.go}` - Config (DATABASE_URL/NATS_URL + GPS_JUMP_MAX_KMH/STOP_DEBOUNCE seam) + composition root with graceful shutdown gating pool.Close on the run loop's exit.
- `migrations/00010_processed_event.sql` - read_model.processed_event, FORCE RLS, PK (tenant_id, consumer, event_id).
- `migrations/00011_read_model_tracking.sql` - read_model.route_point + read_model.vehicle_track_state, tenant-leading PKs, FORCE RLS, cursor index.
- `queries/processed_event.sql` - `InsertProcessedEvent :execrows` ON CONFLICT DO NOTHING.
- `queries/tracking.sql` - `UpsertVehicleLatestLocation`, `AppendRoutePoint`.
- `internal/testsupport/nats.go` - `StartNATS(t)` (skips under -short; `nats.Run(ctx, "nats:2.11")`; returns connection URL).
- `go.mod`/`go.sum` - testcontainers-go/modules/nats v0.43.0 (matches core v0.43.0).
- `db/sqlc/{models.go,processed_event.sql.go,tracking.sql.go}` - sqlc-generated.

## Decisions Made
- **processed_event PK includes `consumer`**: the same event_id reaches all three consumers; each dedups independently. A shared (tenant_id, event_id) key would let the first consumer suppress the others' effects.
- **`applyOnFirstDelivery` extracted from `Dedup`**: the n==1-apply / n==0-skip decision is pure and now unit-tested under `-short` (no Docker). The full transactional proof remains the container-backed integration test.
- **received_at as the route_point ordering key**: prefer the body's `received_at`, fall back to `env.OccurredAt` (the gateway already falls the device clock back to received_at when GPS time is absent, BL-01).

## Deviations from Plan

None - plan executed exactly as written. The only structural addition beyond the literal task text was the `applyOnFirstDelivery` helper (a refactor seam to satisfy the plan's own requirement for a no-container unit test of the dedup decision); it changes no behavior.

## Issues Encountered
None. sqlc/goose are not on PATH but the sqlc binary is at `$GOPATH/bin/sqlc` (v1.31.1, matching the repo) and goose runs embedded via `db.Migrate`, so both worked without PATH changes.

## Test Status (container-backed)

Docker WAS available in this environment, so **all container-backed tests were RUN and PASSED**:
- `go build ./...` — OK
- `go test -short ./...` — all green (includes `TestDedupApplyOnFirstDelivery`)
- `go test ./consumer/... -run TestDedupTwiceOneEffect` — PASS (22.3s) — **CDC-05 / ROADMAP criterion #1**
- `go test ./tracking/... -run TestLatestLocation|TestRouteAppend|TestApplyUnassignedDeviceSkips` — PASS (82.7s) — TRK-01, TRK-02
- migrations 00010 + 00011 applied cleanly in-test (goose up to version 11)

No tests were written-but-not-run; nothing for the verifier to flag on Docker availability.

## User Setup Required
None - no external service configuration required. In deployment, `cmd/tracking` must connect its DATABASE_URL as the non-owner `heitsi_app` role so FORCE RLS is genuinely policed (documented in code; compose/README wiring is a later plan).

## Next Phase Readiness
- Consumer spine + read-model substrate ready for plan 04-02 (tracking state machine over `vehicle_track_state`/`route_point`), 04-03 (alert consumer cloning the skeleton with FilterSubjects + SOS-never-Term override), 04-04 (device-health), 04-05 (read APIs).
- `vehicle_track_state` table exists but is unwritten this plan — plan 04-02 owns the running trip/stop/idle/distance columns.

## Self-Check: PASSED

All 13 created files exist on disk; all 3 task commits (ab93626, 20968b4, 7c85eb8) present in git history; SUMMARY.md created.

---
*Phase: 04-first-consumer-end-to-end-tracking-then-alerts-device-health*
*Completed: 2026-06-21*
