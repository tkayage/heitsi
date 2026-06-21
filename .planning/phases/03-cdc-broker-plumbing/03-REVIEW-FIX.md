---
phase: 03-cdc-broker-plumbing
fixed_at: 2026-06-21T00:00:00Z
review_path: .planning/phases/03-cdc-broker-plumbing/03-REVIEW.md
iteration: 2
findings_in_scope: 9
fixed: 9
skipped: 0
status: all_fixed
---

# Phase 3: Code Review Fix Report

**Fixed at:** 2026-06-21
**Source review:** .planning/phases/03-cdc-broker-plumbing/03-REVIEW.md
**Iteration:** 2 (auto fix+review loop)

## Iteration 2 — regressions caught by the re-review (both fixed)

The iteration-1 fixes were re-reviewed and two were found to not fully close their defect:

- **WR-06** (`d05a463`) — the BL-01 "fix" guarded `pgtype.Timestamptz.Valid`, but producers
  hardcoded `Valid: true` even for a zero time, so the `received_at` fallback was dead code.
  Fixed so producer and guard agree: `normalize.go` sets `Valid: !GpsTime.IsZero()` (position
  + alarm) and `repository.go persistEventsTx` requires `.Valid && !.Time.IsZero()` before
  using device time. Added regression test `TestNormalizeZeroDeviceTimeNotValid`. No path can
  now stamp `0001-01-01` onto `OccurredAt`.
- **WR-07** (`61c3812`) — `scripts/e2e-wal-safety-check.sh` `grep -cF … || echo 0` double-emitted
  `0`, producing a multiline `REPLAY_COUNT` and a `[[` syntax error. Replaced with
  `grep -F … | wc -l | tr -d ' '` + `:-0` guard → guaranteed single-line integer.

Verified: `go build ./...`, `go vet`, `go test ./ingest/... ./broker/...`, and `bash -n` all green.

## Iteration 1 — original findings

**Summary:**
- Findings in scope: 7 (Critical + Blocker + Warning)
- Fixed: 7
- Skipped: 0

In-scope = Critical (CR-01), Blocker-tier (BL-01), and all five Warnings (WR-01..WR-05).
The four Info findings (IN-01..IN-04) were out of scope for this `critical_warning` pass;
notes on each appear under "Out-of-scope (Info) — not addressed" below.

Post-fix verification: `go build ./...` clean; `go test ./broker/... ./ingest/...` pass;
the goose-based schema tests (`TestSchemaInvariants`, `TestMigrationsReversible`,
`TestDeviceSerialUniqueReversible`) pass against a real Postgres container, proving the
modified migration 00009 applies and rolls back cleanly.

## Fixed Issues

### CR-01 + WR-05: Real least-privilege Debezium role (and heartbeat UPDATE grant)

**Files modified:** `services/device-gateway/migrations/00009_outbox_and_heartbeat.sql`, `infrastructure/docker/debezium/application.properties`
**Commit:** b1f91f3
**Applied fix:** These two findings are correlated and fixed together. Replaced the
no-op `ALTER ROLE heitsi WITH REPLICATION` + owner SELECT grants with a dedicated,
non-owner login role `debezium`, created idempotently via the same
`DO $$ ... CREATE ROLE ...` pattern used for `heitsi_app` in migration 00001
(`LOGIN REPLICATION ... NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS`, dev-default
password `debezium_dev`). Granted exactly: `USAGE` on schema `gateway`, `SELECT` on
`outbox_event` and `debezium_heartbeat`, and — per WR-05 / Pitfall 1 — `UPDATE` on
`debezium_heartbeat` so the heartbeat action query can advance the slot in quiet
windows. Because the non-owner role cannot `CREATE PUBLICATION`, the `heitsi_outbox_pub`
publication is now pre-created (idempotently) by the owner in the migration, and
`application.properties` switches `publication.autocreate.mode` from `filtered` to
`disabled`. `application.properties` now authenticates as `debezium`/`debezium_dev`
instead of the `heitsi` owner/superuser. The Down path REVOKEs the grants and DROPs the
publication (the role itself is intentionally left in place — it may back an active slot
and DROP ROLE fails while it holds grants). Migration header comments rewritten so the
security posture (T-03-EP genuinely mitigated) is no longer misrepresented.

### BL-01: Position/alarm OccurredAt no longer stamps the Go zero time on NULL device time

**Files modified:** `services/device-gateway/ingest/repository.go`
**Commit:** ce0726b (combined with WR-02 — see note)
**Applied fix:** In `persistEventsTx`, both the position and alarm outbox paths now
guard the `pgtype.Timestamptz` `.Valid` flag before using `.Time`. When `GpsTime`
(position) / `EventTime` (alarm) is not Valid, `occurred` falls back to the server
`ReceivedAt.Time` — the same server-observation semantics the status path already uses —
instead of writing `0001-01-01T00:00:00Z` onto the durable bus. This is a semantic/logic
change to event-time selection; flagged for human verification that the received_at
fallback is the intended contract for OccurredAt when the device omits a timestamp.

### WR-02: Outbox payload projection excludes routing/identity columns

**Files modified:** `services/device-gateway/ingest/outbox.go`, `services/device-gateway/ingest/repository.go`
**Commit:** ce0726b
**Applied fix:** Replaced `outboxBody(positions[i]|alarms[i]|statuses[i])` (which
marshalled the full sqlc params struct) with per-type projection structs
(`positionBody`/`alarmBody`/`statusBody`) and helpers
(`positionOutboxBody`/`alarmOutboxBody`/`statusOutboxBody`) that omit `tenant_id`,
`device_id`, `vehicle_id`, and `raw_message_id`. Those identity/routing fields already
live at the top level of `events.Envelope`, so the payload no longer duplicates
tenant_id/device_id (removing the risk of a consumer trusting a divergent inner copy) and
no longer leaks the gateway-internal `raw_message_id` bigint onto the bus. The envelope
round-trip tests (which pass an explicit body) are unaffected.

> Note: BL-01 and WR-02 both edit the same lines/region of `repository.go`
> (`persistEventsTx`), so they could not be cleanly split into two independent commits;
> they share commit `ce0726b`.

### WR-01: NewMonitor defaults a nil logger

**Files modified:** `services/device-gateway/broker/monitor.go`
**Commit:** 7f2b330
**Applied fix:** Added `if log == nil { log = slog.Default() }` in `NewMonitor`,
mirroring the defensive `if p.logger != nil` guard the sibling `Provisioner` already
uses. A caller (or a test mirroring the provisioner's `New(js, nil)`) can now construct a
Monitor with a nil logger without the hot maintenance path (`probe`) panicking on tick.

### WR-03: Provision bounds the NATS connect and honors ctx

**Files modified:** `services/device-gateway/broker/provision.go`
**Commit:** a580863
**Applied fix:** Added a `connectTimeout = 5 * time.Second` constant; `Provision` now
checks `ctx.Err()` up front (so an already-cancelled startup context aborts immediately)
and calls `nats.Connect(natsURL, nats.Timeout(connectTimeout), nats.RetryOnFailedConnect(false))`
so a hung/slow NATS endpoint fails fast instead of stalling boot indefinitely.

### WR-04: e2e assertions use fixed-string grep for the dotted subject

**Files modified:** `scripts/e2e-cdc-check.sh`, `scripts/e2e-wal-safety-check.sh`
**Commit:** 42cb0d2
**Applied fix:** Switched `grep -q`/`grep -A3`/`grep -c` on `${SUBJECT}`
(`telemetry.position.created`) to fixed-string `grep -qF`/`grep -F -A3`/`grep -cF`, so
the `.` characters are matched literally and the PASS/FAIL gate can no longer be widened
by a regex-metachar false match (e.g. `telemetryXpositionXcreated`). `bash -n` clean on
both scripts.

## Out-of-scope (Info) — not addressed

These were not in the `critical_warning` fix scope and were left as-is:

- **IN-01** (dead message-id subject helpers used only by tests): not touched.
- **IN-02** (redundant REVOKE-before-DROP in Down): the Down path was rewritten for
  CR-01; the new REVOKEs target the non-owner `debezium` role (no owner-self-revoke
  notice), so the original IN-02 noise concern is largely moot, but the lines were kept
  intentionally for explicitness.
- **IN-03** (e2e heredoc SQL interpolation): not touched (fixed-input test harness).
- **IN-04** (committed local-dev DB password): partially advanced — CR-01 introduces a
  distinct dev-default credential (`debezium`/`debezium_dev`) and the migration +
  `application.properties` comments explicitly flag it as NON-SECRET dev-only, to be
  moved to secret management before any non-dev deployment. The committed passwords
  themselves remain (in scope as documented dev defaults).

---

_Fixed: 2026-06-21_
_Fixer: Claude (gsd-code-fixer)_
_Iteration: 1_
