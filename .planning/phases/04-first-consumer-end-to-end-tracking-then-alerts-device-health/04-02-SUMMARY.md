---
phase: 04-first-consumer-end-to-end-tracking-then-alerts-device-health
plan: 02
subsystem: tracking
tags: [tracking, state-machine, haversine, gps-jump-filter, trip-detection, rls, bff, sqlc, read-api]

# Dependency graph
requires:
  - phase: 04 (plan 01 — tracking spine)
    provides: consumer.ApplyFunc, tracking.Handler/PositionBody, read_model.route_point + vehicle_track_state tables, queries/tracking.sql (UpsertVehicleLatestLocation/AppendRoutePoint), processed_event dedup, StartPostgres/Migrate harness
  - phase: 00 (read-model FORCE RLS)
    provides: migration 00006 RLS pattern, WithTenant tx helper, api.Handler/HandlerConfig/TenantFromContext/RequireRole, read_model.vehicle_latest_location
provides:
  - "tracking.State + Thresholds + (*State).Advance — pure trip/stop/idle/distance state machine ordered by received_at"
  - "tracking.Haversine great-circle distance helper (metres)"
  - "read_model.trip table (FORCE RLS, tenant-leading PK) via migration 00012"
  - "sqlc queries: GetVehicleTrackState, UpsertVehicleTrackState, OpenTrip, CloseTrip, GetVehicleLatestLocation, ListRoutePointsAfter (cursor), ListTripsForVehicle"
  - "api handlers: VehicleLocation, RouteHistory, VehicleTrips (read-model-only, RLS) + GET /vehicles/{id}/location|route|trips route group"
  - "cmd/bff: dedicated read-only HTTP binary (read models only, no NATS)"
affects: [04-03 alert consumer, 04-04 device-health consumer, future BFF read endpoints]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "Pure I/O-free state machine (State.Advance) so trip/stop/idle/distance is unit-testable under -short with no DB/container"
    - "Reject-before-effect ordering: fix gate → GPS-jump gate → distance/trip logic; a rejected point persists nothing (TRK-05)"
    - "Tracking compute on ingest into vehicle_track_state/trip; read API only SELECTs (no compute on read)"
    - "Read APIs read read_model only under WithTenant with NO explicit tenant filter — FORCE RLS is the sole gate; cross-tenant id → 404/empty"
    - "Dedicated cmd/bff read process split from the writer consumers (BFF-01)"

key-files:
  created:
    - services/device-gateway/migrations/00012_read_model_trip.sql
    - services/device-gateway/tracking/geo.go
    - services/device-gateway/tracking/state.go
    - services/device-gateway/tracking/state_test.go
    - services/device-gateway/api/tracking_handler.go
    - services/device-gateway/api/tracking_handler_test.go
    - services/device-gateway/cmd/bff/main.go
    - services/device-gateway/cmd/bff/config.go
  modified:
    - services/device-gateway/queries/tracking.sql
    - services/device-gateway/tracking/handler.go
    - services/device-gateway/api/routes.go
    - services/device-gateway/cmd/tracking/main.go
    - services/device-gateway/db/sqlc/tracking.sql.go
    - services/device-gateway/db/sqlc/models.go

key-decisions:
  - "State is a PURE in-memory machine (no DB/I/O); the handler tracks the persisted open_trip_id in a stateWithTrip wrapper so state.go stays unit-testable and trip-id-free"
  - "Stop is confirmed only when a stationary streak (speed < 1 km/h epsilon) lasts >= StopDebounce measured on received_at; jitter inside the window does not fragment a trip (TRK-03)"
  - "GPS-jump gate computes implied speed = haversine(last,cur)/Δreceived_at; out-of-order/same-instant redelivery (Δt<=0) is accepted as a state-update point but contributes zero distance"
  - "Read API limit is clamped to bounded maxima (route 2000, trips 500) as a DoS guard; route cursor is RFC3339 ?after, default epoch"
  - "Tracking read routes are gated to roles admin+operator (RequireRole), reusing the Phase-0 access-control seam"

patterns-established:
  - "buildPoint maps PositionBody → state-machine Point; missing lat/lon or gps_fix_status != 'valid' marks the fix invalid so the reject path runs (no orphan route point)"
  - "Read handler: TenantFromContext → uuid.Parse path param (400 on bad) → WithTenant → sqlc read → writeJSON (404 on pgx.ErrNoRows for location)"

requirements-completed: [TRK-03, TRK-04, TRK-05, TRK-06]

# Metrics
duration: 8min
completed: 2026-06-21
status: complete
---

# Phase 4 Plan 02: Tracking State Machine + Read APIs Summary

**Widens the tracking spine from raw point persistence to full semantics: a pure, unit-tested trip/stop/idle/distance state machine ordered by received_at with a reject-before-effect GPS-jump + fix filter and haversine distance accumulation, computed on ingest into `vehicle_track_state`/`trip`, and the three `GET /vehicles/:id/location|route|trips` read APIs served from read models only under FORCE RLS on a dedicated `cmd/bff` binary.**

## Performance
- **Duration:** ~8 min
- **Started:** 2026-06-21T12:39:52Z
- **Completed:** 2026-06-21T12:47:38Z
- **Tasks:** 2
- **Files modified:** 14 (8 created, 6 modified)

## Accomplishments
- ROADMAP success criterion #2 met: latest location + route history + trips/stops/idle + distance with debounce and GPS-jump filtering, exposed via the three endpoints.
- `tracking.State.Advance` is a pure I/O-free state machine: TRK-03 (trip debounce against jitter), TRK-04 (stop/idle thresholds), TRK-05 (distance over accepted points + implausible-speed rejection) are all unit-proven under `-short` without a container.
- The Tracking handler now loads `vehicle_track_state`, runs the state machine, and persists location + route_point + track_state + opens/closes a `trip` row **only when the point is accepted** — a GPS-jump/failed-fix point persists nothing (TRK-05) — all in the consumer's single tenant tx.
- New `read_model.trip` table (FORCE RLS, tenant-leading PK) cloning the 00006 pattern.
- Dedicated `cmd/bff` read-only HTTP binary (DATABASE_URL only, no NATS) serving the three endpoints; reads carry no explicit tenant filter so FORCE RLS is the sole isolation gate, proven by the cross-tenant 404/empty assertions.

## Task Commits
1. **Task 1: Trip migration + tracking queries + pure GPS-jump/trip/stop/idle/distance state machine** — `a00a9ed` (feat)
2. **Task 2: Wire state machine into handler + read APIs on cmd/bff** — `b08c28a` (feat)

_TDD tasks: the failing-then-passing cycle was run locally; committed state is green._

## Files Created/Modified
- `migrations/00012_read_model_trip.sql` — `read_model.trip` (tenant-leading PK, started/ended/distance/status/start+end fix), index `(tenant_id, vehicle_id, started_at)`, ENABLE+FORCE RLS, fail-closed tenant_isolation policy (clone 00006).
- `tracking/geo.go` — `Haversine(lat1,lon1,lat2,lon2) float64` great-circle metres, mean radius 6371000, no geo dependency.
- `tracking/state.go` — `Thresholds` (GPSJumpMaxKmh/StopDebounce/SatelliteFloor + normalize defaults), `Point`, `State` (mirrors vehicle_track_state columns), `Decision`, `(*State).Advance` reject-before-effect ordering on received_at.
- `tracking/state_test.go` — `TestTripDebounce`, `TestStopIdle`, `TestDistanceJumpFilter` (pure, `-short`, no DB).
- `tracking/handler.go` — rewritten Apply: `WithThresholds`, `loadState` (zero State on pgx.ErrNoRows), `buildPoint`, persists location/route/track_state + OpenTrip/CloseTrip on accept only; `stateWithTrip` carries the persisted open_trip_id.
- `queries/tracking.sql` — appended GetVehicleTrackState, UpsertVehicleTrackState, OpenTrip, CloseTrip, GetVehicleLatestLocation, ListRoutePointsAfter (cursor by received_at), ListTripsForVehicle (no explicit tenant filter; RLS scopes).
- `api/tracking_handler.go` — VehicleLocation (404 on ErrNoRows), RouteHistory (RFC3339 ?after cursor + bounded limit), VehicleTrips; all WithTenant, uuid.Parse path param (400), parseLimit clamp, pgUUID helper.
- `api/routes.go` — `mountTrackingRoutes` role-gated (admin/operator) group mounting the three GETs; wired into Handler.
- `cmd/bff/{main.go,config.go}` — read-only HTTP composition root, DATABASE_URL required, no NATS_URL; hardened *http.Server + graceful shutdown.
- `cmd/tracking/main.go` — passes configured GPSJumpMaxKMH/StopDebounce into the handler via WithThresholds.
- `db/sqlc/{tracking.sql.go,models.go}` — sqlc-generated (v1.31.1).

## Decisions Made
- **Pure state machine, handler tracks trip-id**: `state.go` is I/O-free and has no trip-id field so it unit-tests trivially; the handler's `stateWithTrip` wrapper reconstructs the persisted `open_trip_id` from `vehicle_track_state` to close the right trip row.
- **Δt<=0 redelivery**: out-of-order or same-instant points are accepted as state-update points but contribute zero distance (cannot compute an implied speed), so a redelivered/duplicate point never double-counts distance.
- **buildPoint fix gate**: a position lacking lat/lon, or with `gps_fix_status` present and != "valid", is treated as a failed fix → reject path → no orphan route point.
- **Bounded read limits**: route 2000 / trips 500 maxima clamp every list read (V5 DoS guard); cursor is RFC3339 `?after`, default epoch.

## Deviations from Plan
None - plan executed exactly as written. The only structural addition beyond the literal task text was the `stateWithTrip` wrapper + `buildPoint`/`loadState`/`f64ptr` helpers in handler.go — refactor seams to keep `tracking.State` pure (the plan's own requirement that the state machine unit-test without containers); they change no specified behavior.

## Authentication Gates
None — no external service authentication was required.

## Issues Encountered
None. sqlc binary at `$GOPATH/bin/sqlc` (v1.31.1, matching the repo); goose runs embedded via `db.Migrate`. Docker was available so all container-backed tests ran.

## Threat Surface
- T-04-05 (cross-tenant read) — mitigated and tested: every read handler runs WithTenant(TenantFromContext) with NO tenant filter; cross-tenant vehicle id returns 404 (location) / empty (route, trips) in `TestTrackingReadAPIs`.
- T-04-06 (SQL injection via id/cursor) — mitigated: uuid.Parse + RFC3339 parse before query; sqlc parameterized queries only.
- T-04-08 (bad device clock fragments trips) — mitigated: all ordering/debounce on received_at, never device occurred_at (Pitfall 5).
- T-04-07 (X-Tenant-ID spoof) — accepted this milestone (T-00-09; OIDC is Phase 5); RLS scopes to whatever tenant is asserted.

No new threat surface beyond the plan's threat_model was introduced.

## Test Status (container-backed)
Docker WAS available, so **all container-backed tests were RUN and PASSED**:
- `go build ./...` — OK
- `go vet ./api/... ./tracking/... ./cmd/bff/...` — clean
- `go test -short ./...` — all green (includes TestTripDebounce/TestStopIdle/TestDistanceJumpFilter pure units)
- `go test ./api/... -run TestTrackingReadAPIs` — PASS (19.6s) — TRK-06, RLS isolation (cross-tenant 404/empty)
- `go test ./tracking/... -run TestLatestLocation|TestRouteAppend|TestApplyUnassignedDeviceSkips` — PASS (61.2s) — confirms the rewritten handler still satisfies TRK-01/TRK-02 plus the state-machine wiring
- migration 00012 applied cleanly in-test

No tests were written-but-not-run; nothing for the verifier to flag on Docker availability.

## User Setup Required
None. In deployment, `cmd/bff` (and `cmd/tracking`) must connect their DATABASE_URL as the non-owner `heitsi_app` role so FORCE RLS is genuinely policed (documented in code; compose/README wiring is a later plan).

## Next Phase Readiness
- The tracking vertical slice is complete end-to-end: ingest → state machine → read models → three read APIs under RLS.
- Read-API + cmd/bff template is ready for 04-03 alert list/ack endpoints and 04-04 device-health read endpoint to clone.
- `tracking.State`/`Thresholds` are the reference for any further stateful detection (e.g. alert overspeed-sustained).

## Self-Check: PASSED
All 8 created files exist on disk; both task commits (a00a9ed, b08c28a) present in git history; SUMMARY.md created.

---
*Phase: 04-first-consumer-end-to-end-tracking-then-alerts-device-health*
*Completed: 2026-06-21*
