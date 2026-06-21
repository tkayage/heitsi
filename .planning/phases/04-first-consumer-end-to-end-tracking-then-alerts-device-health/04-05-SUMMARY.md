---
phase: 04-first-consumer-end-to-end-tracking-then-alerts-device-health
plan: 05
subsystem: device-health
tags: [nats-jetstream, pgx, sqlc, goose, rls, idempotency, device-health, read-api, bff]

# Dependency graph
requires:
  - phase: 04-01 (consumer spine)
    provides: consumer.New durable pull + Dedup tx (CDC-05), consumer.ApplyFunc, read_model.processed_event, testsupport.StartNATS, broker.Provision
  - phase: 04-04 (alert grants)
    provides: migration 00014 (last used number), the read-API WithTenant 404-on-ErrNoRows pattern, cmd/bff read-only server
  - phase: 00 (read-model FORCE RLS)
    provides: migration 00006 RLS clone pattern, WithTenant tx helper, StartPostgres/Migrate harness
provides:
  - "read_model.device_health latest per-device snapshot table (FORCE RLS, PK tenant_id+device_id)"
  - "sqlc queries: UpsertDeviceHealth (ON CONFLICT tenant_id,device_id), GetDeviceHealth"
  - "devicehealth package: StatusBody decode, Handler.Apply snapshot upsert effect"
  - "cmd/device-health durable pull consumer binary (Durable 'device-health', telemetry.status.created)"
  - "api.(*HandlerConfig).DeviceHealth + GET /devices/{id}/health route on cmd/bff"
affects: []

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "Third consumer cloned from the 04-01 spine with ZERO new infrastructure (durable pull + dedup tx + ack-after-commit)"
    - "Device-health snapshot upsert runs on the consumer-supplied tenant qtx (no second tx); online derived true on a fresh status event"
    - "read-model migration clones 00006 FORCE-RLS verbatim; tenant_id leads PK/index"
    - "BFF read API reads read_model only, no explicit tenant filter — FORCE RLS is the sole gate (cross-tenant 404)"

key-files:
  created:
    - services/device-gateway/migrations/00015_read_model_device_health.sql
    - services/device-gateway/queries/device_health.sql
    - services/device-gateway/devicehealth/handler.go
    - services/device-gateway/devicehealth/handler_test.go
    - services/device-gateway/cmd/device-health/config.go
    - services/device-gateway/cmd/device-health/main.go
    - services/device-gateway/api/health_read_handler.go
    - services/device-gateway/api/health_read_handler_test.go
  modified:
    - services/device-gateway/api/routes.go
    - services/device-gateway/db/sqlc/models.go
    - services/device-gateway/db/sqlc/device_health.sql.go

key-decisions:
  - "Migration numbered 00015 (NOT the plan's 00014): 00014_alert_sweep_grants.sql already exists from plan 04-04; the next free number avoids a goose version collision"
  - "online is derived true on every status event — a fresh telemetry.status.created means the device reported in; the absence-of-event offline sweep is the alert consumer's job (plan 04-04), not the device-health snapshot's"
  - "vehicle_id is nullable in the snapshot — a device may report health before assignment to a vehicle (no orphan-row skip like tracking; the snapshot is keyed on device_id, not vehicle_id)"
  - "Read handler method named DeviceHealth (not Health) so it does not collide with the existing (*HandlerConfig).Health liveness probe; route path /devices/{id}/health is distinct from /health"

requirements-completed: [DH-01, DH-02]

# Metrics
duration: 5min
completed: 2026-06-21
status: complete
---

# Phase 4 Plan 05: Device-Health Snapshot Consumer + Read API Summary

**A third consumer on the proven 04-01 backbone — a durable pull consumer on `telemetry.status.created` that upserts a latest per-device health snapshot (online/gps/network/recording/storage/firmware) deduped in one WithTenant tx, plus `GET /devices/:id/health` reading `read_model.device_health` under FORCE RLS — closing ROADMAP success criterion #5 with zero new infrastructure.**

## Performance

- **Duration:** ~5 min
- **Started:** 2026-06-21T13:12:39Z
- **Completed:** 2026-06-21T13:17:42Z
- **Tasks:** 2
- **Files modified:** 11 (8 created, 3 modified)

## Accomplishments
- The consumer skeleton (plan 04-01) is now cloned a THIRD time (after tracking + alert) with no new infrastructure: a `telemetry.status.created` event drained by the `device-health` durable pull consumer lands as exactly one `read_model.device_health` snapshot.
- DH-01 proven: a status event upserts one snapshot with the reported gps/network/firmware fields; redelivery of the SAME `event_id` is deduped (processed_event, consumer `device-health`) so it adds no second row — exactly one snapshot effect (CDC-05).
- DH-02 proven: `GET /devices/:id/health` serves the snapshot from read models only, tenant-isolated by FORCE RLS — a cross-tenant device id returns 404 while the owning tenant gets 200 (ROADMAP criterion #5, read side).
- New FORCE-RLS read-model table `read_model.device_health` cloning the 00006 pattern verbatim (tenant-leading PK, fail-closed two-arg `current_setting`).

## Task Commits

Each task was committed atomically:

1. **Task 1: device_health migration + queries + status→snapshot consumer (cmd/device-health)** — `b659ad7` (feat)
2. **Task 2: GET /devices/:id/health read API on cmd/bff** — `915eda9` (feat)

_Note: the TDD task 1 landed source + test in a single commit (the failing-then-passing cycle was run locally; the committed state is green), matching the 04-01 convention._

## Files Created/Modified
- `migrations/00015_read_model_device_health.sql` — `read_model.device_health` latest-snapshot table, ENABLE+FORCE RLS, fail-closed `tenant_isolation` policy, PK (tenant_id, device_id), grants to heitsi_app. Clones 00006 verbatim.
- `queries/device_health.sql` — `UpsertDeviceHealth :exec` (ON CONFLICT (tenant_id, device_id) DO UPDATE), `GetDeviceHealth :one` (WHERE device_id only; RLS scopes).
- `devicehealth/handler.go` — `StatusBody` (mirrors ingest statusBody), `Handler.Apply` (consumer.ApplyFunc): decode payload → derive online=true → upsert snapshot on the supplied tenant qtx; nullable vehicle_id; last_status_at from received_at/OccurredAt; `parseTime`/`toPgUUID` copied per house convention.
- `devicehealth/handler_test.go` — `TestHealthSnapshot` (container-backed, -short skip): one status event ⇒ one snapshot with expected fields; redelivery of same event_id ⇒ still one row (DH-01 + dedup).
- `cmd/device-health/{config.go,main.go}` — Config (DATABASE_URL/NATS_URL/LOG_LEVEL, no thresholds) + composition root cloning cmd/tracking (Durable "device-health", FilterSubject telemetry.status.created, graceful drain gating pool.Close).
- `api/health_read_handler.go` — `(*HandlerConfig).DeviceHealth`: TenantFromContext → uuid.Parse(:id) → WithTenant GetDeviceHealth → 404 on ErrNoRows / 200 snapshot. Reads read_model.device_health only.
- `api/health_read_handler_test.go` — `TestHealthReadAPI` (container-backed): own-tenant 200, cross-tenant 404 (RLS), unknown id 404, bad uuid 400, no tenant forbidden.
- `api/routes.go` — `mountDeviceHealthRoutes` wiring `GET /devices/{id}/health` in a RequireRole(admin,operator) group; called from `api.Handler`.
- `db/sqlc/{models.go,device_health.sql.go}` — sqlc-generated (`ReadModelDeviceHealth`, `UpsertDeviceHealthParams`, `GetDeviceHealth`).

## Decisions Made
- **Migration 00015, not 00014**: the plan frontmatter named `00014_read_model_device_health.sql`, but `00014_alert_sweep_grants.sql` already exists (plan 04-04). Using the next free number 00015 avoids a goose version collision (per the execution constraint).
- **online derived true on every status event**: a fresh `telemetry.status.created` means the device just reported in. Flipping a device offline on silence is the alert OfflineSweeper's job (plan 04-04), not this snapshot's — the snapshot reflects the last reported state.
- **vehicle_id nullable, no unassigned-device skip**: unlike tracking (keyed on vehicle_id, which skips unassigned devices), the health snapshot is keyed on device_id, so an unassigned device still gets a snapshot with a NULL vehicle_id.
- **Method DeviceHealth, not Health**: avoids collision with the existing liveness `(*HandlerConfig).Health` (route `/health`); the new route `/devices/{id}/health` is distinct.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 3 - Blocker] Migration number collision avoided (00014 → 00015)**
- **Found during:** Task 1
- **Issue:** The plan's `files_modified` and `<artifacts>` named `migrations/00014_read_model_device_health.sql`, but `00014_alert_sweep_grants.sql` already exists (committed by plan 04-04). Two files at goose version 14 would collide / one would shadow the other.
- **Fix:** Created the migration as `00015_read_model_device_health.sql` (the next free version). All other artifact names are unchanged. This was anticipated by the execution constraint.
- **Files modified:** migrations/00015_read_model_device_health.sql (named instead of 00014)
- **Verification:** `go test -short ./...` migrates cleanly to version 15; both container tests apply migrations and pass.
- **Commit:** b659ad7

**Total deviations:** 1 auto-fixed (1 Rule 3 blocker). **Impact:** none on behavior — only the migration filename/version number changed from the plan text; the table, RLS, and consumer behavior are exactly as specified.

## Authentication Gates
None.

## Issues Encountered
None. sqlc (`/home/tonny/go/bin/sqlc` v1.31.1) and goose (embedded via `db.Migrate`) both worked without PATH changes, matching the 04-01 note.

## Test Status (container-backed)

Docker WAS available, so **all container-backed tests were RUN and PASSED**:
- `go build github.com/heitsi/heitsi/...` — OK
- `go vet ./devicehealth/... ./api/... ./cmd/device-health/...` — clean
- `go test ./devicehealth/... -run TestHealthSnapshot` — **PASS (23.2s)** — DH-01 + dedup
- `go test ./api/... -run TestHealthReadAPI` — **PASS (21.2s)** — DH-02 + cross-tenant RLS isolation
- `go test -short github.com/heitsi/heitsi/...` — all green (full module, includes the new packages)

No tests were written-but-not-run; nothing for the verifier to flag on Docker availability.

## Threat Surface
All four registered threats (T-04-17 cross-tenant read, T-04-18 :id injection, T-04-19 ack-before-commit, T-04-20 tenant-less write) are mitigated exactly as planned: WithTenant + FORCE RLS (no tenant filter, cross-tenant 404 tested), uuid.Parse + sqlc parameterization, ack-after-commit (consumer spine), and snapshot writes only through WithTenant(env.TenantID) on a FORCE-RLS table. No new security surface beyond the threat model.

## Known Stubs
None.

## Next Phase Readiness
- ROADMAP success criterion #5 (latest device-health snapshot + read API) is met. The three-consumer fan-out (tracking, alert, device-health) on one NATS backbone is complete.
- Phase 4 plans 04-01..04-05 are all on master; the consumer spine has been proven cloned three times with no new infrastructure.

## Self-Check: PASSED

All 8 created files exist on disk; both task commits (b659ad7, 915eda9) present in git history; both container tests ran and passed; full module build + vet + -short suite green.

---
*Phase: 04-first-consumer-end-to-end-tracking-then-alerts-device-health*
*Completed: 2026-06-21*
