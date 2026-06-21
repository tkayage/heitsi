---
phase: 03-cdc-broker-plumbing
reviewed: 2026-06-21T00:00:00Z
depth: standard
files_reviewed: 23
files_reviewed_list:
  - services/device-gateway/migrations/00009_outbox_and_heartbeat.sql
  - services/device-gateway/queries/outbox.sql
  - services/device-gateway/queries/slotmon.sql
  - services/device-gateway/db/sqlc/outbox.sql.go
  - services/device-gateway/db/sqlc/slotmon.sql.go
  - services/device-gateway/db/sqlc/models.go
  - services/device-gateway/ingest/outbox.go
  - services/device-gateway/ingest/outbox_test.go
  - services/device-gateway/ingest/repository.go
  - services/device-gateway/broker/provision.go
  - services/device-gateway/broker/provision_test.go
  - services/device-gateway/broker/monitor.go
  - services/device-gateway/broker/monitor_test.go
  - services/device-gateway/config.go
  - services/device-gateway/main.go
  - services/device-gateway/sqlc.yaml
  - services/device-gateway/sqlc-catalog-stubs/pg_catalog_views.sql
  - infrastructure/docker/docker-compose.yml
  - infrastructure/docker/debezium/application.properties
  - scripts/e2e-cdc-check.sh
  - scripts/e2e-wal-safety-check.sh
  - scripts/e2e-consumer-zeroloss-check.sh
findings:
  critical: 1
  blocker: 1
  warning: 5
  info: 4
  total: 10
status: issues_found
---

# Phase 3: Code Review Report

**Reviewed:** 2026-06-21
**Depth:** standard
**Files Reviewed:** 23
**Status:** issues_found

## Summary

Phase 3 wires the transactional outbox into the existing tenant-scoped ingest
transaction, adds a Go NATS JetStream provisioner and a replication-slot monitor,
and supplies Debezium Server config plus three docker-compose-driven e2e scripts.

The core correctness goals are met and well-tested: the outbox INSERT genuinely runs
inside the same `WithTenant` transaction as the event insert (`persistEventsTx`), the
previously-discarded event PK is now captured (`id, err := qtx.Insert...Event`) and
threaded into `aggregate_id`/`source_record_id`, `tenant_id` is carried from the
resolved device through `toPgUUID(tenantID)` with no observable cross-tenant path, and
the NATS subject is always chosen from a server-side allow-list keyed by source table
(never device data). The monitor and provisioner respect context cancellation, close
the NATS connection, and the SQL probe is parameterized.

The headline defect is a **security claim that does not hold**: the migration documents
a "least-privilege Debezium role" but actually grants `REPLICATION` to `heitsi` — the
compose `POSTGRES_USER` and table owner, i.e. effectively the cluster superuser. The
documented threat T-03-EP is therefore not mitigated; the WAL is tailed by an
omnipotent role. There is also a real correctness gap in the position outbox path
(`OccurredAt` silently becomes the zero time when `gps_time` is NULL), plus several
warnings around a nil-logger panic vector, dead production code, and a regex-metachar
false-match risk in the e2e assertions.

## Critical Issues

### CR-01: "Least-privilege Debezium role" actually grants REPLICATION to the superuser/owner

**File:** `services/device-gateway/migrations/00009_outbox_and_heartbeat.sql:47-52`
**Issue:** The migration header (lines 19-25) and inline comments claim the role tailing
the WAL is granted "ONLY the REPLICATION attribute plus SELECT on exactly these two
tables — never superuser, never a broad gateway grant" and that this mitigates threat
T-03-EP. In reality the role granted is `heitsi`, which is the compose `POSTGRES_USER`
(`infrastructure/docker/docker-compose.yml:15`) and the owner of the `gateway` schema
and every table in it. That role:
- already has implicit `SELECT` (and `INSERT/UPDATE/DELETE`) on `outbox_event` and
  `debezium_heartbeat` as their owner, so the two `GRANT SELECT` statements are no-ops;
- is the bootstrap superuser in a default `postgres` image, so adding `REPLICATION`
  hands the WAL-tailing connector full cluster privileges — the exact opposite of least
  privilege.

Debezium connects as `heitsi` (`infrastructure/docker/debezium/application.properties:51`),
so a compromised Debezium Server has superuser access to the whole database, not just
read access to two tables. The stated threat mitigation (T-03-EP) is not implemented.

**Fix:** Create a dedicated, non-owner login role with only the privileges Debezium needs,
and point `application.properties` at it:
```sql
-- in the migration (or a bootstrap script run once):
CREATE ROLE debezium WITH LOGIN REPLICATION PASSWORD :'debezium_pw';
GRANT USAGE ON SCHEMA gateway TO debezium;
GRANT SELECT ON gateway.outbox_event       TO debezium;
GRANT SELECT ON gateway.debezium_heartbeat TO debezium;
-- the heartbeat action query UPDATEs the heartbeat row, so it also needs:
GRANT UPDATE ON gateway.debezium_heartbeat TO debezium;
-- publication membership for pgoutput:
-- (publication.autocreate.mode=filtered requires the role to own the tables OR
--  the publication must be pre-created by the owner; verify Debezium can create it
--  as a non-owner, otherwise pre-create heitsi_outbox_pub here.)
```
Then set `debezium.source.database.user=debezium` and source the password from a
secret. At minimum, if a dedicated role is genuinely out of scope for the dev milestone,
the migration's "least privilege / T-03-EP mitigated" comments must be removed or
explicitly downgraded to "DEV ONLY — superuser; not least-privilege" so the security
posture is not misrepresented.

## Warnings

### BL-01: Position outbox OccurredAt silently becomes the zero time when gps_time is NULL

**File:** `services/device-gateway/ingest/repository.go:145`
**Issue:** `buildOutboxParams(rd, "device_position_event", id, positions[i].GpsTime.Time, ...)`
passes `positions[i].GpsTime.Time`. `GpsTime` is a `pgtype.Timestamptz`; when the device
frame carries no/invalid GPS time the value is not `Valid` and `.Time` is the Go zero
value (`0001-01-01T00:00:00Z`). `buildOutboxParams` does not check validity, so the
envelope's `OccurredAt` is stamped as year 0001 rather than a real device time. The
comment at outbox.go:106-107 explicitly says `OccurredAt` is "the DEVICE event time …
NOT the server received_at (Pitfall 4)", but a NULL gps_time produces a nonsensical
timestamp that downstream consumers (ordering, retention, alerting) will mis-handle.
The same pattern applies to alarm `EventTime.Time` (repository.go:165).
**Fix:** Carry the `pgtype.Timestamptz` validity into the decision and fall back to
`received_at` (the server observation time, as already done for status events) when the
device time is not valid:
```go
occurred := positions[i].ReceivedAt.Time
if positions[i].GpsTime.Valid {
    occurred = positions[i].GpsTime.Time
}
ob, err := buildOutboxParams(rd, "device_position_event", id, occurred, outboxBody(positions[i]))
```
Classified BLOCKER-tier (BL-) because it writes incorrect event data into the durable
bus payload that consumers cannot recover from.

### WR-01: Monitor panics on nil logger (no guard in NewMonitor/probe)

**File:** `services/device-gateway/broker/monitor.go:141-179`
**Issue:** `probe` unconditionally calls `m.log.Debug/.Warn/.Error`. `NewMonitor`
(lines 109-117) does not guard against a nil `log`. The sibling `Provisioner` was
written defensively (`provision.go:71` guards `if p.logger != nil`), and the provisioner
test constructs `New(js, nil)` with a nil logger — so a nil logger is a real call
pattern in this package. If a future caller (or a test mirroring the provisioner test)
constructs `NewMonitor(pool, nil, ...)` and a tick fires, the gateway crashes on the hot
maintenance path. `main.go` happens to pass a real logger today, so this is latent.
**Fix:** Default the logger in the constructor:
```go
if log == nil {
    log = slog.Default()
}
```

### WR-02: Outbox payload double-encodes tenant_id/device_id and includes raw_message_id

**File:** `services/device-gateway/ingest/repository.go:145,165,186` and `ingest/outbox.go:89-95`
**Issue:** `outboxBody(positions[i])` marshals the full `InsertDevicePositionEventParams`
struct (with `emit_json_tags`) as the envelope `Payload`. That struct already carries
`tenant_id`, `device_id`, `vehicle_id`, and `raw_message_id` (just assigned at
repository.go:134-135). The result is an envelope whose top-level `tenant_id`/`device_id`
are duplicated inside `payload`, and which also leaks the internal `raw_message_id`
(a gateway-internal bigint with no meaning to consumers) onto the bus. This is not a
cross-tenant leak (the inner tenant_id equals the outer), but it bloats the payload and
risks consumers trusting the inner copy. Confirm this is the intended contract; if not,
marshal a projection without the routing/identity columns.
**Fix:** Define a small body struct (or sqlc projection) that excludes
`tenant_id/device_id/vehicle_id/raw_message_id`, or document explicitly that the payload
intentionally repeats them.

### WR-03: nats.Connect ignores the provided context (no connect timeout/cancellation)

**File:** `services/device-gateway/broker/provision.go:83-88`
**Issue:** `Provision(ctx, ...)` accepts a `ctx` but `nats.Connect(natsURL)` is called
without any timeout/retry options and does not observe `ctx`. nats.go's default connect
behavior can block on DNS/dial; a cancelled `ctx` (e.g. shutdown during startup) will not
interrupt it. `main.go:79` calls this synchronously before the server starts, so a
hung/slow NATS endpoint stalls boot with no way to abort.
**Fix:** Pass an explicit timeout and honor ctx, e.g.
`nats.Connect(natsURL, nats.Timeout(5*time.Second), nats.RetryOnFailedConnect(false))`,
or run the connect in a goroutine selected against `ctx.Done()`.

### WR-04: e2e assertions use the dotted subject as an unescaped grep regex

**File:** `scripts/e2e-cdc-check.sh:115,117` (and `e2e-wal-safety-check.sh:169`)
**Issue:** `grep -q "${SUBJECT}"` where `SUBJECT="telemetry.position.created"`. The `.`
characters are regex metacharacters, so the pattern also matches `telemetryXpositionXcreated`.
For a PASS/FAIL gate this widens what counts as a match and can mask a wrong-subject
delivery. `grep -c "${SUBJECT}"` in the WAL script has the same issue when counting
replayed events.
**Fix:** Use fixed-string matching: `grep -qF "${SUBJECT}"` / `grep -cF "${SUBJECT}"`.

### WR-05: Heartbeat action query needs UPDATE, but the grant only adds SELECT

**File:** `services/device-gateway/migrations/00009_outbox_and_heartbeat.sql:51-52` and
`infrastructure/docker/debezium/application.properties:69`
**Issue:** The Debezium heartbeat action is
`UPDATE gateway.debezium_heartbeat SET last_heartbeat = now() WHERE id = 1`, executed by
the source DB user. The migration only `GRANT SELECT` on that table. This works today
**only because** the connector user is `heitsi` (the owner — see CR-01), which masks the
missing UPDATE grant. The moment CR-01 is fixed with a dedicated non-owner role, the
heartbeat UPDATE will fail with a permission error and the slot will stop advancing in
quiet windows (the exact Pitfall 1 this phase is guarding against). This is a latent
correlation between two findings.
**Fix:** Add `GRANT UPDATE ON gateway.debezium_heartbeat TO <debezium_role>;` as part of
the CR-01 dedicated-role fix (and the matching `REVOKE` on Down).

## Info

### IN-01: Dead production code — message-id subject helpers used only by tests

**File:** `services/device-gateway/ingest/outbox.go:48-63,73-81`
**Issue:** `messageIDSubjects`, `subjectForMessageID`, and `allLockedSubjects` are
referenced only from `outbox_test.go`; no production caller exists (grep confirms the
canonical path is `subjectForSourceTable`). They exist to give the tests something to
assert. Carrying unused production helpers invites drift (e.g. a subject added to one map
but not the other).
**Fix:** Either move these helpers into the test file, or wire `subjectForMessageID` into
the actual message dispatch so the message-id allow-list is load-bearing.

### IN-02: REVOKE-then-DROP in the Down migration is redundant and can warn

**File:** `services/device-gateway/migrations/00009_outbox_and_heartbeat.sql:55-60`
**Issue:** The Down path `REVOKE SELECT ... ` immediately before `DROP TABLE` is
redundant (dropping the table removes the grants). Because the grantee is the table
owner, the REVOKE may also emit a notice. Harmless, but noise.
**Fix:** Drop the two `REVOKE` lines; the `DROP TABLE IF EXISTS` is sufficient.

### IN-03: e2e scripts inline SQL via heredoc string interpolation

**File:** `scripts/e2e-cdc-check.sh:103-110`, `scripts/e2e-consumer-zeroloss-check.sh:69-73`
**Issue:** `INSERT ... VALUES ('${EVENT_ID}', ... '${SUBJECT}', ...)` interpolates shell
variables directly into SQL sent over `psql` heredocs. The values are script-generated
(kernel UUID, constant subject), so there is no live injection vector today, but the
pattern is unparameterized SQL string-building and would become unsafe if any value ever
came from outside the script.
**Fix:** Acceptable for a fixed-input test harness; if hardened later, pass values via
`psql -v` `:'var'` bound parameters instead of bare interpolation.

### IN-04: Local-dev DB password committed in compose and Debezium config

**File:** `infrastructure/docker/docker-compose.yml:16`, `infrastructure/docker/debezium/application.properties:52`
**Issue:** `POSTGRES_PASSWORD: heitsi_dev` / `debezium.source.database.password=heitsi_dev`
are committed. Both are documented as non-secret local-dev defaults
(application.properties:37-40), which is within scope, but they must be moved to
env/secret management before any non-dev deployment.
**Fix:** Already documented; track the "move to secrets before non-dev" action so it is
not forgotten when CR-01's dedicated role is introduced.

---

_Reviewed: 2026-06-21_
_Reviewer: Claude (gsd-code-reviewer)_
_Depth: standard_
