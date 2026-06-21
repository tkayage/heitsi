---
phase: 4
slug: first-consumer-end-to-end-tracking-then-alerts-device-health
status: planned
nyquist_compliant: true
wave_0_complete: false
created: 2026-06-21
---

# Phase 4 — Validation Strategy

> Per-phase validation contract for feedback sampling during execution.

---

## Test Infrastructure

| Property | Value |
|----------|-------|
| **Framework** | go test (+ testcontainers-go: Postgres + NATS) |
| **Config file** | none — Wave 0 adds `testcontainers-go/modules/nats@v0.43.0` to go.mod |
| **Quick run command** | `go test ./...` (per affected service module) |
| **Full suite command** | `go build github.com/heitsi/heitsi/... && go test github.com/heitsi/heitsi/...` |
| **Estimated runtime** | ~depends (testcontainers spin-up) |

---

## Sampling Rate

- **After every task commit:** Run `go test ./...` for the touched module
- **After every plan wave:** Run the full suite
- **Before `/gsd-verify-work`:** Full suite must be green
- **Max feedback latency:** integration tests gate on container startup

---

## Per-Task Verification Map

Derived from RESEARCH.md §Validation Architecture (per-requirement test commands) and the plan tasks.

| Task ID | Plan | Wave | Requirement | Threat Ref | Secure Behavior | Test Type | Automated Command | File Exists | Status |
|---------|------|------|-------------|------------|-----------------|-----------|-------------------|-------------|--------|
| 04-01 T1 | 01 | 1 | CDC-05/TRK-01/02 (substrate) | T-04-01/SC | FORCE RLS read-model tables; dep pinned | build/grep | `go build ./... && grep FORCE migrations/00010_* migrations/00011_*` | ❌ creates | ⬜ pending |
| 04-01 T2 | 01 | 1 | CDC-05 | T-04-04 | ack-after-commit; dedup in tx | integration (PG+NATS) | `go test ./consumer/... -run TestDedupTwiceOneEffect` | ❌ creates | ⬜ pending |
| 04-01 T3 | 01 | 1 | TRK-01, TRK-02 | T-04-01 | tenant-scoped upsert/append | integration | `go test ./tracking/... -run 'TestLatestLocation\|TestRouteAppend'` | ❌ creates | ⬜ pending |
| 04-02 T1 | 02 | 2 | TRK-03, TRK-04, TRK-05 | T-04-08 | order by received_at; reject GPS-jump | unit (-short) | `go test ./tracking/... -run 'TestTripDebounce\|TestStopIdle\|TestDistanceJumpFilter' -short` | ❌ creates | ⬜ pending |
| 04-02 T2 | 02 | 2 | TRK-06 | T-04-05/06 | RLS read; uuid.Parse params | integration (RLS) | `go test ./api/... -run TestTrackingReadAPIs` | ❌ creates | ⬜ pending |
| 04-03 T1 | 03 | 2 | ALR-01, ALR-02, ALR-03, ALR-06(seam) | T-04-09/12 | SOS predicate; alert_source seam | unit (-short) | `go test ./alert/... -run 'TestOverspeedSustained\|TestIgnitionTransition\|TestIsSOS' -short` | ❌ creates | ⬜ pending |
| 04-03 T2 | 03 | 2 | ALR-03, ALR-07, ALR-08 | T-04-09/10 | SOS never dropped; lifecycle | integration | `go test ./alert/... -run 'TestSOSNeverDropped\|TestAlertLifecycle'` | ❌ creates | ⬜ pending |
| 04-04 T1 | 04 | 3 | ALR-04, ALR-05 | T-04-14/16 | sweep no boot work; scoped write | unit/clock + integration | `go test ./alert/... -run 'TestOfflineSweep\|TestGpsNetworkLost'` | ❌ creates | ⬜ pending |
| 04-04 T2 | 04 | 3 | ALR-07 (API) | T-04-13/15 | acknowledge under RLS WITH CHECK | integration (RLS) | `go test ./api/... -run 'TestAlertReadAPIs\|TestAlertAck'` | ❌ creates | ⬜ pending |
| 04-05 T1 | 05 | 4 | DH-01 | T-04-19/20 | dedup; ack-after-commit | integration | `go test ./devicehealth/... -run TestHealthSnapshot` | ❌ creates | ⬜ pending |
| 04-05 T2 | 05 | 4 | DH-02 | T-04-17/18 | RLS read; uuid.Parse | integration (RLS) | `go test ./api/... -run TestHealthReadAPI` | ❌ creates | ⬜ pending |

> ALR-06 (AI/ADAS-DMS alarm ingestion) is DEFERRED — no detection/ingestion test this phase. Only the `alert_source` schema seam is built and asserted present (04-03 T1 grep gate). ALR-06 stays Pending in REQUIREMENTS traceability; ROADMAP success criterion #3's "ingests ADAS/DMS AI alarms" clause is intentionally partially met (AI clause deferred, user-accepted).

---

## Wave 0 Requirements

Wave 0 is folded into plan 04-01 (the spine plan) — it MUST complete before any other plan's tests run:

- [ ] Add `github.com/testcontainers/testcontainers-go/modules/nats@v0.43.0` to go.mod (must equal core v0.43.0 — Pitfall 6) — 04-01 T1
- [ ] `internal/testsupport/nats.go` — `StartNATS(t)` helper (returns connection URL; skips under -short) — 04-01 T1
- [ ] migrations 00010 (processed_event) + 00011 (route_point, vehicle_track_state) with FORCE RLS — 04-01 T1
- [ ] `consumer/dedup_test.go` — CDC-05 deliver-twice-one-effect proof — 04-01 T2
- [ ] pure state-machine unit tests run in -short with no containers: `tracking/state_test.go`, `alert/detector_test.go` — 04-02 T1 / 04-03 T1
- [ ] extend `internal/isolation_test` coverage via the per-plan RLS API tests (TEN-05 style) — 04-02/04/05 read-API tests

Subsequent migrations created later in the phase: 00012 (trip, 04-02), 00013 (alert + notification_request, 04-03), 00014 (device_health, 04-05).

---

## Manual-Only Verifications

None. Every task has an automated `<verify>` command (unit in -short or container-backed integration). The full CDC spine (device→DB→CDC→NATS→consumer) is also exercisable manually via docker-compose, but the phase gate is the automated CDC-05 deliver-twice test, not a manual run.

---

## Validation Sign-Off

- [ ] All tasks have `<automated>` verify or Wave 0 dependencies
- [ ] Sampling continuity: no 3 consecutive tasks without automated verify
- [ ] Wave 0 covers all MISSING references
- [ ] No watch-mode flags
- [ ] Feedback latency acceptable
- [ ] `nyquist_compliant: true` set in frontmatter

**Approval:** pending
