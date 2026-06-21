---
phase: 04-first-consumer-end-to-end-tracking-then-alerts-device-health
plan: 04
subsystem: alerts
tags: [sweeper, offline-detection, gps-lost, network-lost, alert-api, acknowledge, rls, tenant-isolation, idempotency]

# Dependency graph
requires:
  - phase: 04-03 (alert consumer)
    provides: read_model.alert + notification_request (FORCE RLS), Lifecycle.OpenOrKeep/Acknowledge + RequestNotifications, UpsertOpenAlert/InsertAlert/ListAlerts/AcknowledgeAlert queries, alert Detected/AlertType/Severity model, cmd/alert composition root
  - phase: 02 (session/online-state)
    provides: session.Sweeper ticker template, SweepStale tenant-UNSCOPED scan pattern, gateway.device_latest_state (last_seen_at liveness) + gateway.device_status_event (gps_status/network_status)
  - phase: 00 (read-model FORCE RLS + WithTenant)
    provides: WithTenant tx helper, FORCE-RLS tenant_isolation policy, api.HandlerConfig + TenantFromContext + RequireRole + writeJSON mount seam, StartPostgres harness
provides:
  - "alert.OfflineSweeper: timer-driven absence-of-event detection cloning session.Sweeper (no boot work); device_offline (ALR-04) + gps_lost/network_lost backstop (ALR-05)"
  - "ScanOfflineDevices (device_latest_state last_seen_at) + ScanGpsNetworkLost (latest device_status_event per device) — the sanctioned tenant-UNSCOPED scans; per-device alert WRITE under WithTenant"
  - "alert types device_offline / gps_lost / network_lost (non-SOS, idempotent UpsertOpenAlert open-or-keep)"
  - "(*HandlerConfig).ListAlerts + .AcknowledgeAlert handlers + GetAlertByID query; GET /alerts + POST /alerts/:id/ack mounted on api.Handler (cmd/bff)"
  - "migration 00014: scoped read-only SELECT grants on the two gateway liveness/status tables the unscoped scan reads"
  - "cmd/alert runs the OfflineSweeper under the shutdown ctx with sweepDone gating pool.Close; OFFLINE_CUTOFF + SWEEP_INTERVAL config"
affects: [04-05 device-health (device_health read model + GET /devices/:id/health), 05 notification delivery]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "Absence-of-event detection = clone session.Sweeper: Go-computed cutoff (test-clock-deterministic), no boot-time work, Warn-and-continue per tick AND per device; the SCAN is tenant-unscoped on the pool, every alert WRITE is tenant-scoped via WithTenant (RLS-policed)"
    - "Offline/gps-lost/net-lost are deterministic NON-SOS types → idempotent UpsertOpenAlert open-or-keep keyed on the partial unique index; a device that stays offline across many ticks keeps exactly one open alert (no duplicate, no leader election / advisory lock)"
    - "POST /alerts/:id/ack is a WRITE that still goes through WithTenant: RLS WITH CHECK admits only the caller tenant's alert; a cross-tenant id sees zero rows → re-read via GetAlertByID under the same tenant tx disambiguates 404 (RLS-hidden) vs 409 (not 'new')"
    - "heitsi_app needs scoped read-only SELECT on the gateway liveness/status tables the unscoped scan reads (migration 00014, mirrors 00009 debezium grants) — the consumer/sweeper pool is the NON-OWNER role so FORCE RLS is genuinely policed on the writes"

key-files:
  created:
    - services/device-gateway/alert/sweeper.go
    - services/device-gateway/alert/sweeper_test.go
    - services/device-gateway/migrations/00014_alert_sweep_grants.sql
    - services/device-gateway/api/alert_handler.go
    - services/device-gateway/api/alert_handler_test.go
  modified:
    - services/device-gateway/queries/alert.sql
    - services/device-gateway/alert/detector.go
    - services/device-gateway/cmd/alert/config.go
    - services/device-gateway/cmd/alert/main.go
    - services/device-gateway/api/routes.go
    - services/device-gateway/db/sqlc/alert.sql.go

key-decisions:
  - "ScanGpsNetworkLost pinned to the MOST-RECENT gateway.device_status_event per device (DISTINCT ON (tenant_id, device_id) ORDER BY received_at DESC), NOT read_model.device_health (not created until 04-05) and NOT device_latest_state (has no gps_status/network_status columns — those live ONLY on device_status_event)"
  - "ScanOfflineDevices pinned to gateway.device_latest_state.last_seen_at (the Phase-2 SweepStaleLatestState liveness substrate) — the offline alert tracks the same derived-liveness signal the session sweep flips 'offline'"
  - "Added migration 00014 granting heitsi_app read-only SELECT on the two gateway scan tables (the consumer pool is heitsi_app, which had USAGE on schema gateway but no table SELECT) — Rule 3 blocking-issue fix; scoped + read-only, matching the SweepStale tenant-unscoped exception (threat T-04-16, accepted: liveness/status columns only, no tenant-private payload)"
  - "Added GetAlertByID :one so the acknowledge handler distinguishes 404 (no alert visible to the tenant / cross-tenant RLS-hidden) from 409 (alert exists but not in 'new' state) on the AcknowledgeAlert :execrows 0-rows case"
  - "device_offline severity 'high', gps_lost/network_lost severity 'warning'; a device-status row reporting BOTH lost gps and lost network opens TWO distinct-type alerts"

patterns-established:
  - "OfflineSweeper.sweepOnce(ctx, cutoff) is split out of Run so the test drives a single deterministic tick with an explicit cutoff (clock determinism, like session.Repository.SweepStale)"
  - "Synthetic envelope per scanned device feeds the existing Lifecycle.OpenOrKeep + RequestNotifications unchanged (TenantID/DeviceID/VehicleID + OccurredAt=now); RequestNotifications fires only on a newly-created alert"

requirements-completed: [ALR-04, ALR-05]

# Metrics
duration: 8min
completed: 2026-06-21
status: complete
---

# Phase 4 Plan 04: Offline Sweeper + Alert Lifecycle API Summary

**A timer-driven `alert.OfflineSweeper` (cloning the Phase-2 `session.Sweeper`, no boot-time work) that fires device-offline alerts from `device_latest_state.last_seen_at` staleness (ALR-04) and backstops gps-lost/network-lost from the most-recent `device_status_event` per device (ALR-05) — emitting each per-device alert under `WithTenant` even though the scan is the one sanctioned tenant-unscoped read — plus the `GET /alerts` list and `POST /alerts/:id/ack` acknowledge API where the RLS `WITH CHECK` write makes a cross-tenant ack a 404.**

## Performance
- **Duration:** ~8 min
- **Started:** 2026-06-21T13:01:16Z
- **Completed:** 2026-06-21T13:09:32Z
- **Tasks:** 2
- **Files:** 11 (5 created, 6 modified)

## Accomplishments
- **Device-offline is sweep-driven, not event-driven (ALR-04):** `OfflineSweeper.Run` clones `session.Sweeper` exactly — a `time.Ticker`, a Go-computed `now()-OFFLINE_CUTOFF` cutoff (deterministic under a test clock), `ctx.Done` return, Warn-and-continue on error, and NO work at construction/boot. A stale device produces exactly one `device_offline` alert on a tick; a second tick adds none (idempotent open-or-keep). Proven by `TestOfflineSweep` against real Postgres.
- **GPS-lost / network-lost backstop (ALR-05)** reads the most-recent `gateway.device_status_event` per device; a lost-gps snapshot fires `gps_lost`, a lost-network snapshot fires `network_lost`, and a second tick adds no duplicates. Proven by `TestGpsNetworkLost` (the seed inserts an older OK row + a newer LOST row so the `DISTINCT ON ... received_at DESC` recency is exercised).
- **The sanctioned unscoped-scan / scoped-write split** is honored: both `ScanOfflineDevices` and `ScanGpsNetworkLost` run directly on the pooled querier (tenant-unscoped, liveness/status columns only), and every per-device alert open runs under `WithTenant(row.tenant_id)` on the FORCE-RLS `read_model.alert` table.
- **The alert lifecycle is reachable over HTTP (ALR-07 API surface):** `GET /alerts` lists only the caller tenant's alerts under RLS (optional `?status=`, bounded `?limit=`); `POST /alerts/:id/ack` acknowledges the caller's own `new` alert (200), is a 409 no-op on re-ack, and returns 404 + leaves the row unchanged for a cross-tenant id — proven by `TestAlertReadAPIs` + `TestAlertAck`.
- The sweeper runs alongside the alert consumer in `cmd/alert` under the shared shutdown ctx, with a `sweepDone` channel gating `pool.Close` so no in-flight sweep tx is aborted at shutdown.

## Task Commits
1. **Task 1: OfflineSweeper + sweep queries + grants, wired into cmd/alert** — `25934d6` (feat)
2. **Task 2: alert list + acknowledge read APIs** — `96f5c87` (feat)

## Plan-Checker Advisory Resolution (ScanGpsNetworkLost source)
The advisory flagged that `ScanGpsNetworkLost`'s source was under-pinned. **Resolved:** the source is the **most-recent `gateway.device_status_event` per device** (`SELECT DISTINCT ON (tenant_id, device_id) ... ORDER BY tenant_id, device_id, received_at DESC`, served by `device_status_event_tenant_device_idx`). This is concrete and already exists. It is explicitly NOT `read_model.device_health` (not created until plan 04-05, a later wave) and NOT `gateway.device_latest_state` — inspection of migration 00004 confirmed `device_latest_state` has NO `gps_status`/`network_status` columns; those columns live ONLY on `device_status_event`. `ScanOfflineDevices` uses `gateway.device_latest_state.last_seen_at` (the Phase-2 liveness substrate).

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 3 - Blocking] Granted heitsi_app read-only SELECT on the gateway scan tables (migration 00014)**
- **Found during:** Task 1 (first `TestOfflineSweep` run)
- **Issue:** `TestOfflineSweep`/`TestGpsNetworkLost` failed with `ERROR: permission denied for table device_latest_state (SQLSTATE 42501)`. The alert consumer/sweeper effect pool connects as the non-owner `heitsi_app` role (so FORCE RLS polices the `read_model.alert` writes), but `heitsi_app` had only `USAGE` on schema `gateway` — no table-level SELECT on `device_latest_state` / `device_status_event`. The plan pinned those tables as the scan source but did not grant the read. The sweeper could not run as designed.
- **Fix:** added migration `00014_alert_sweep_grants.sql` granting `heitsi_app` read-only `SELECT` on exactly those two tables (with `REVOKE` on Down). Scoped + read-only, mirroring migration 00009's scoped debezium grants. Aligns with threat T-04-16 (accepted): the scan reads liveness/status columns only, never tenant-private payload, and remains the sanctioned tenant-unscoped exception.
- **Files modified:** services/device-gateway/migrations/00014_alert_sweep_grants.sql
- **Verification:** `TestOfflineSweep` + `TestGpsNetworkLost` PASS after the grant.
- **Commit:** 25934d6

**2. [Rule 2 - Missing critical] Added GetAlertByID :one for correct ack status codes**
- **Found during:** Task 2
- **Issue:** `AcknowledgeAlert :execrows` returns 0 for BOTH "no alert for this tenant" (RLS-hidden cross-tenant id) AND "alert exists but not in 'new' state". The plan asked for 404 on cross-tenant and 200/409 otherwise, which a single rows-affected count cannot disambiguate.
- **Fix:** added `GetAlertByID :one` (RLS-scoped); the handler re-reads under the same tenant tx — row absent ⇒ 404, row present but not 'new' ⇒ 409, transition fired ⇒ 200 with the row.
- **Files modified:** services/device-gateway/queries/alert.sql, services/device-gateway/db/sqlc/alert.sql.go, services/device-gateway/api/alert_handler.go
- **Verification:** `TestAlertAck` asserts 200 (own new), 409 (re-ack), 404 (cross-tenant, B unchanged), 400 (bad uuid) — all PASS.
- **Commit:** 96f5c87

**Total deviations:** 2 auto-fixed (1 Rule 3 blocking, 1 Rule 2 missing-critical). **Impact:** none on plan scope — both are within the plan's stated intent (the sweeper's pinned source must be readable; the ack must return the specified status codes). No architectural change; both honored the LOCKED decisions (no boot-time mass-offline, idempotent set-update sweep, RLS WITH CHECK on acknowledge) and the threat model.

## LOCKED Decisions Honored
- **No boot-time mass-offline:** `OfflineSweeper` does NOTHING at construction; offline derives from `last_seen_at` + a Go-computed cutoff, produced only by ticks (clone of `session.Sweeper`; threat T-04-14). A restart inside the window fires no false offline.
- **Idempotent set-update sweep, no leader election:** offline/gps-lost/net-lost are non-SOS deterministic types going through `UpsertOpenAlert` (partial unique index open-or-keep); every replica can run its own sweeper concurrently with no advisory lock / SKIP LOCKED — runs converge on one open alert per device+type.
- **Alert writes go through the 04-03 lifecycle:** the sweeper builds a synthetic envelope and calls the existing `Lifecycle.OpenOrKeep` + `RequestNotifications` unchanged; no second write path.
- **Acknowledge uses RLS WITH CHECK:** the ack write runs under `WithTenant(TenantFromContext)` with no explicit `WHERE tenant_id`; a cross-tenant id is RLS-hidden → 404.

## Threat Mitigations Applied
- **T-04-13 (acknowledge another tenant's alert):** ack runs under `WithTenant(TenantFromContext)`; RLS WITH CHECK admits only the caller's alert; cross-tenant id → 0 rows → GetAlertByID absent → 404, B's alert unchanged. Tested (`TestAlertAck`).
- **T-04-14 (restart fires false offline):** OfflineSweeper does no boot-time work; offline produced only by ticks over a Go-computed cutoff (clone session.Sweeper). Documented in sweeper.go.
- **T-04-15 (injection via :id path param):** `uuid.Parse(chi.URLParam(...,"id"))` before any query (400 on bad uuid); sqlc parameterized; never interpolated. Tested (bad-uuid → 400).
- **T-04-16 (sweep leaks cross-tenant data):** accepted — the unscoped scan reads only liveness/status columns (no tenant-private payload), mirroring the sanctioned SweepStale exception; migration 00014's grant is read-only and table-scoped to those two tables; alert writes are tenant-scoped.

## Issues Encountered
None outstanding. The `heitsi_app` grant gap (migration 00014) and the ack status-code disambiguation (GetAlertByID) were resolved inline as deviations above.

## Test Status (container-backed)
Docker WAS available — **all container-backed tests were RUN and PASSED**:
- `go build github.com/heitsi/heitsi/...` (via `go build ./...` in services/device-gateway) — OK
- `go vet ./alert/... ./api/... ./cmd/alert/...` — clean
- `go test ./alert/... -run 'TestOfflineSweep|TestGpsNetworkLost'` — PASS (~41s) — ALR-04 + ALR-05, real Postgres
- `go test ./api/... -run 'TestAlertReadAPIs|TestAlertAck'` — PASS (~44s) — ALR-07 API + cross-tenant isolation
- `go test -short ./...` — all green (no regressions across the module)
- migration 00014 applied cleanly in-test (goose up to version 14)

No tests were written-but-not-run; nothing for the verifier to flag on Docker availability.

## Next Phase Readiness
- Ready for plan 04-05: the device-health consumer + `read_model.device_health` table + `GET /devices/:id/health`. The alert read-API mount seam (`mountAlertRoutes`), the `WithTenant` read-handler shape, and the unscoped-scan-then-scoped-write substrate are all in place to clone.
- The Alert suite is now complete end-to-end: event-driven detections (04-03: overspeed/ignition/SOS) + absence-of-event detections (04-04: offline/gps-lost/net-lost) + the list + acknowledge lifecycle API.

## Self-Check: PASSED
All 5 created files exist on disk; both task commits (25934d6, 96f5c87) present in git history; SUMMARY.md created. Container-backed TestOfflineSweep, TestGpsNetworkLost, TestAlertReadAPIs, TestAlertAck all PASS.

---
*Phase: 04-first-consumer-end-to-end-tracking-then-alerts-device-health*
*Completed: 2026-06-21*
