---
phase: 03-cdc-broker-plumbing
reviewed: 2026-06-21T00:00:00Z
depth: standard
files_reviewed: 12
files_reviewed_list:
  - services/device-gateway/migrations/00009_outbox_and_heartbeat.sql
  - services/device-gateway/ingest/outbox.go
  - services/device-gateway/ingest/repository.go
  - services/device-gateway/broker/provision.go
  - services/device-gateway/broker/monitor.go
  - services/device-gateway/config.go
  - services/device-gateway/main.go
  - infrastructure/docker/docker-compose.yml
  - infrastructure/docker/debezium/application.properties
  - scripts/e2e-cdc-check.sh
  - scripts/e2e-wal-safety-check.sh
  - scripts/e2e-consumer-zeroloss-check.sh
findings:
  critical: 0
  warning: 0
  info: 2
  total: 2
status: resolved
---

> **Iteration-2 resolution (orchestrator note):** The 2 warnings below (WR-06 inert
> zero-time guard / the real BL-01 defect, and WR-07 WAL-script replay-count regression)
> were fixed and verified in commits `d05a463` and `61c3812` — producers and the
> repository guard now agree (`Valid: !IsZero()` + `.Valid && !.Time.IsZero()`), with a
> new regression test `TestNormalizeZeroDeviceTimeNotValid`; the e2e script now emits a
> single-line integer. `go build`, `go vet`, package tests, and `bash -n` are green. Only
> the 2 Info-tier items (dead message-id helpers; committed dev-default credentials)
> remain — out of the critical+warning fix scope, deferred as tech debt.

# Phase 3: Code Review Report (iteration 2)

**Reviewed:** 2026-06-21
**Depth:** standard
**Files Reviewed:** 12
**Status:** issues_found

## Summary

This is a re-review of the iteration-1 fixes (CR-01 Debezium over-privilege, BL-01
NULL device-time → zero-time on the bus, and five warnings). The build is clean
(`go build ./services/device-gateway/...`) and the broker + ingest test suites pass.

**Resolved cleanly:**

- **CR-01 (Debezium over-privilege) — RESOLVED.** Migration 00009 now creates a
  dedicated, non-owner `debezium` login role (`NOSUPERUSER NOCREATEDB NOCREATEROLE
  NOBYPASSRLS`), idempotently mirroring the 00001 `heitsi_app` pattern, grants only
  `USAGE` on the schema + `SELECT` on the two captured tables + `UPDATE` on
  `debezium_heartbeat`, pre-creates `heitsi_outbox_pub` as the owner, and
  `application.properties` switches `debezium.source.database.user=debezium` with
  `publication.autocreate.mode=disabled`. The publication/role/grant set is internally
  consistent: the connector can read both tables, UPDATE the heartbeat row, and use the
  pre-created slot/publication. The Up always creates the role, so the Down `REVOKE …
  FROM debezium` + `DROP PUBLICATION IF EXISTS` + `DROP TABLE` apply→rollback cycle is
  clean (the prior IN-02 redundant-REVOKE note no longer applies — the grantee is now a
  separate role, so the REVOKEs are meaningful). WR-05 (heartbeat UPDATE grant) is
  folded in at line 77.
- **WR-01 (nil-logger panic) — RESOLVED.** `NewMonitor` now defaults `log` to
  `slog.Default()` (monitor.go:119), matching the sibling Provisioner.
- **WR-02 (payload double-encode) — RESOLVED.** `outbox.go` now marshals device-facing
  projection structs (`positionBody`/`alarmBody`/`statusBody`) that omit
  `tenant_id/device_id/vehicle_id/raw_message_id`.
- **WR-03 (ctx-honoring connect) — RESOLVED (acceptably).** `Provision` pre-checks
  `ctx.Err()` and bounds `nats.Connect` with `nats.Timeout(5s)` +
  `RetryOnFailedConnect(false)`, so a hung endpoint can no longer stall boot
  indefinitely. (ctx is not threaded into the dial itself, but the 5s bound resolves
  the stated concern.)
- **WR-04 (`grep -F` for dotted subjects) — RESOLVED** in intent (all subject matches
  now use `-F`), but the WAL script's replacement introduced a new edge case — see WR-07.

**Not actually fixed / regressions:**

- **BL-01 fix guards the wrong predicate (WR-06 below).** The new fallback keys on
  `pgtype.Timestamptz.Valid`, but the only producers of `GpsTime`/`EventTime`
  (`normalize.go:47,125`) hardcode `Valid: true` even for a zero `Time`. The guard can
  therefore never be false on the real ingest path, so it does not actually protect
  against the zero-time-on-the-bus vector it documents.
- **WR-07:** the `grep -cF … || echo 0` rewrite in the WAL script double-emits `0` on
  the zero-match (expected PASS) path, printing a bash arithmetic syntax error.

No Critical findings remain. Two Warnings and two Info items below.

## Warnings

### WR-06: BL-01 fallback checks `.Valid`, but producers hardcode `Valid: true` — the zero-time guard is inert

**File:** `services/device-gateway/ingest/repository.go:151-154,178-181`
(producers: `services/device-gateway/ingest/normalize.go:47,125`)
**Issue:** The BL-01 fix added:
```go
occurred := positions[i].ReceivedAt.Time
if positions[i].GpsTime.Valid {
    occurred = positions[i].GpsTime.Time
}
```
(and the symmetric `alarms[i].EventTime.Valid` block). This guards on the
`pgtype.Timestamptz.Valid` flag. But the only code that ever builds these params sets
the flag **unconditionally true**:
```go
// normalize.go:47  (position)
GpsTime:    pgtype.Timestamptz{Time: loc.GpsTime, Valid: true},
// normalize.go:125 (alarm)
EventTime:  pgtype.Timestamptz{Time: loc.GpsTime, Valid: true},
```
So `GpsTime.Valid`/`EventTime.Valid` are *always* true on the real ingest path, and the
`received_at` fallback is dead code — it can never execute. If a frame ever carried a
zero/garbage device time that still set `Valid: true` (exactly the shape these structs
produce), the guard would pass and the Go zero time (`0001-01-01`) would still be stamped
onto `OccurredAt` — the precise defect BL-01 claims to have closed. The mitigation that
actually makes this path safe today is incidental and elsewhere: `bcdTimeToUTC`
(`internal/jt808/bcd.go`) errors on an out-of-range BCD (month/day `00`), so a decoded
location currently always has a real non-zero `GpsTime`. The fix as written protects
against a failure mode (`Valid == false`) that this code never generates, and does **not**
protect against the failure mode it documents (a zero `Time` with `Valid == true`).
**Fix:** Guard on the value, not the flag, so the check matches the data shape the
producers actually emit:
```go
occurred := positions[i].ReceivedAt.Time
if positions[i].GpsTime.Valid && !positions[i].GpsTime.Time.IsZero() {
    occurred = positions[i].GpsTime.Time
}
```
(and likewise for `alarms[i].EventTime`). Alternatively, make `normalize.go` set
`Valid: false` when `loc.GpsTime.IsZero()` so the existing `.Valid` guard becomes
load-bearing. Either way, the producer and the guard must agree on what "no device time"
looks like.

### WR-07: WAL e2e `grep -cF … || echo 0` double-emits `0` and prints a bash syntax error on the PASS path

**File:** `scripts/e2e-wal-safety-check.sh:169` (used at lines 172-173)
**Issue:** The WR-04 fix changed the replay counter to:
```sh
REPLAY_COUNT="$(grep -cF "${SUBJECT}" /tmp/heitsi_wal_sub.log 2>/dev/null || echo 0)"
```
On the expected success path (file exists, **zero** matches — no history replay),
`grep -c` prints `0` to stdout **and** exits 1, so the `|| echo 0` fallback fires and
prints a second `0`. `REPLAY_COUNT` becomes the two-line string `"0\n0"`, and the next
line `if [[ "${REPLAY_COUNT}" -gt 50 ]]` evaluates an invalid arithmetic expression,
emitting `bash: [[: 0\n0: syntax error in expression`. Because the failed `[[` is an
`if` condition, `set -e` does not abort and the script falls through to the (correct)
"no replay" PASS branch — so the gate still passes, but it does so while printing a
confusing error and a malformed `events seen … = 0\n0` log line. If the captured log ever
contained matches *and* a trailing grep error, the multiline value could also mis-evaluate
the `-gt 50` test. The `|| echo 0` was meant to cover a missing file, but `grep -c`
already prints `0` for that case too.
**Fix:** Drop the `echo 0` fallback (or collapse to a single line):
```sh
REPLAY_COUNT="$(grep -cF "${SUBJECT}" /tmp/heitsi_wal_sub.log 2>/dev/null | head -1 || true)"
REPLAY_COUNT="${REPLAY_COUNT:-0}"
```

## Info

### IN-01: Dead production code — message-id subject helpers still have no production caller

**File:** `services/device-gateway/ingest/outbox.go:48-63,73-81`
**Issue:** `messageIDSubjects`, `subjectForMessageID`, and `allLockedSubjects` remain
referenced only from `outbox_test.go`; the canonical production path is
`subjectForSourceTable`. (Carried forward from iteration 1, unchanged.) Two parallel
allow-lists invite drift — a subject added to `sourceTableSubjects` but not
`messageIDSubjects` would go unnoticed.
**Fix:** Move these helpers into the test file, or wire `subjectForMessageID` into the
actual dispatch so the message-id allow-list is load-bearing.

### IN-02: Local-dev credentials committed in compose, Debezium config, and migration

**File:** `infrastructure/docker/docker-compose.yml:16`,
`infrastructure/docker/debezium/application.properties:56`,
`services/device-gateway/migrations/00009_outbox_and_heartbeat.sql:61`
**Issue:** `POSTGRES_PASSWORD: heitsi_dev`, `debezium.source.database.password=debezium_dev`,
and the `CREATE ROLE debezium … PASSWORD 'debezium_dev'` literal are committed.
All three are documented as non-secret local-dev defaults (within scope for the dev
milestone), but the CR-01 fix has now added a *third* committed credential (the
`debezium` role password) that must move to secret management before any non-dev
deployment. The migration header already calls this out (threat T-03-INFO-SECRET).
**Fix:** Track the "move all three to env/secret management before non-dev" action; source
the role password from a goose-time variable / bootstrap secret rather than a SQL literal
when this leaves dev.

---

_Reviewed: 2026-06-21_
_Reviewer: Claude (gsd-code-reviewer)_
_Depth: standard_
