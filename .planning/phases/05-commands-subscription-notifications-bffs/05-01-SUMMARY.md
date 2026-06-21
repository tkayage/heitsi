---
phase: 05-commands-subscription-notifications-bffs
plan: 01
subsystem: device-gateway / commands
tags: [commands, dispatch, cdc, jt808, correlation, video-skeleton]
status: complete
requires:
  - "Phase 3 outbox→Debezium→NATS spine (gateway.outbox_event, device.command.created subject)"
  - "Phase 4 idempotent consumer spine (consumer.New + processed_event dedup)"
  - "Phase 2 session.Registry (process-local device net.Conn)"
provides:
  - "gateway.device_command.dispatch_serial + (tenant,device,dispatch_serial) index (migration 00018)"
  - "queries/command.sql: InsertDeviceCommand, ClaimCommandForDispatch, RecordDispatchSerial, ResolveCommandByDispatchSerial, InsertCommandResponse, MarkCommandAcknowledged, GetDeviceCommand"
  - "command package: Claim wrapper, Dispatcher (consumer.ApplyFunc), CorrelateResponse"
  - "POST /devices/{id}/commands admin write API (CMD-01)"
  - "ingest inbound 0x0001 general-response correlation branch (CMD-03)"
  - "jt808.EncodeDeviceGeneralResponse (device→platform 0x0001 sim/test primitive)"
  - "heitsi_app DML grants on device_command/_response + INSERT outbox_event + SELECT devices"
affects:
  - "services/device-gateway/main.go (in-gateway dispatcher goroutine + correlator wiring)"
  - "services/device-gateway/ingest/service.go (MessageID switch, optional correlator setter)"
tech-stack:
  added: []
  patterns:
    - "Guarded UPDATE claim (FOR UPDATE SKIP LOCKED semantics) for no-double-dispatch"
    - "In-gateway consumer goroutine (socket locality, Pitfall 1) — not a detached cmd/ binary"
    - "Optional func-typed dependency setter (WithCommandCorrelator) mirroring WithSession"
    - "Persist-raw-first + correlate-in-same-tx (database-first invariant on the 0x0001 branch)"
key-files:
  created:
    - services/device-gateway/migrations/00018_command_dispatch_serial.sql
    - services/device-gateway/queries/command.sql
    - services/device-gateway/db/sqlc/command.sql.go
    - services/device-gateway/command/claim.go
    - services/device-gateway/command/dispatcher.go
    - services/device-gateway/command/response.go
    - services/device-gateway/command/dispatcher_test.go
    - services/device-gateway/command/skeleton_test.go
    - services/device-gateway/command/correlation_test.go
    - services/device-gateway/api/command_handler.go
    - services/device-gateway/api/command_handler_test.go
    - services/device-gateway/ingest/command_correlation_test.go
  modified:
    - services/device-gateway/db/sqlc/models.go
    - services/device-gateway/ingest/service.go
    - services/device-gateway/ingest/repository.go
    - services/device-gateway/ingest/outbox.go
    - services/device-gateway/api/routes.go
    - services/device-gateway/internal/jt808/encode.go
    - services/device-gateway/main.go
key-decisions:
  - "Dispatcher runs as an in-gateway goroutine (single-replica v1), not a detached cmd/command-dispatcher — only the gateway process holds the live net.Conn (CONTEXT locality / Pitfall 1)"
  - "Socket-ownership is checked BEFORE the claim: an unowned device leaves the command 'pending' for redelivery rather than burning the claim"
  - "response_payload (jsonb) carries a structured {ack_serial,result} doc, NOT the raw binary 0x0001 body (the raw frame lives in device_raw_message)"
  - "heitsi_app gets minimal table-scoped grants on gateway.* command tables (00018, mirroring the 00014 sweep-grants pattern) since the dispatcher runs on the non-owner effect pool and gateway.* has no RLS (D-09)"
requirements-completed: [CMD-01, CMD-02, CMD-03, CMD-04]
duration: 34 min
completed: 2026-06-21
---

# Phase 5 Plan 01: Commands — persist→in-gateway-dispatch + response correlation + video skeleton Summary

Outbound-command vertical slice on the proven CDC→NATS spine: an admin write API persists a `gateway.device_command` (status='pending') and a `device.command.created` outbox row in one `WithTenant` tx; an IN-GATEWAY dispatcher goroutine claims the row with a guarded UPDATE (FOR UPDATE SKIP LOCKED semantics + `expires_at`, no double-dispatch), reaches the device's live `net.Conn` via the process-local `session.Registry`, encodes a JT808 frame, writes it, and records the platform-message `dispatch_serial`; the device's inbound 0x0001 general-response is decoded in `ingest/service.go`'s MessageID switch, its `ackSerial` resolved back to the originating command's `correlation_id`, and the response stored + the command flipped to `acknowledged` inside the tenant tx (CMD-03 end-to-end). Video commands are persisted as skeleton rows only — claimed but no media path (CMD-04).

- **Duration:** 34 min (start 2026-06-21T14:08:32Z, end 2026-06-21T14:42:45Z)
- **Tasks:** 3/3
- **Files:** 12 created, 7 modified (19 total)

## Tasks

| # | Name | Commit |
|---|------|--------|
| 1 | Migration 00018 (dispatch_serial) + command claim/correlation queries + RED tests | `548393e` |
| 2 | command package — claim wrapper, dispatcher (registry conn write + video skeleton), response correlation (GREEN) | `b726d0c` |
| 3 | command write API (one-tx command+outbox) + inbound 0x0001 branch in ingest/service.go + in-gateway dispatcher goroutine wiring | `4a3f868` |

## Success Criteria

- **CMD-01:** command persisted to `device_command` (status='pending') before dispatch; command + outbox in one tx — proven by `TestCreateCommand` (1 pending row + 1 `device.command.created` outbox row).
- **CMD-02:** dispatched via the in-gateway dispatcher with the guarded SKIP-LOCKED claim + `expires_at` — no double-dispatch (`TestNoDoubleDispatch`: exactly 1 of 2 concurrent claimers wins; `TestExpiredCommandSkipped`: an expired command claims 0 rows; `TestControlCommandWritesToConn`: exactly one wire write + `dispatch_serial` recorded; `TestDispatchDeviceNotOwnedHere`: unowned device stays pending).
- **CMD-03:** inbound device 0x0001 decoded in `ingest/service.go`, `ackSerial`→`correlation_id` via the recorded `dispatch_serial`, response stored, command→`acknowledged` end-to-end — `TestResponseCorrelation` + `TestResolveCommandByDispatchSerial` + `TestInboundGeneralResponseCorrelates` (+ no-match and nil-correlator no-op proofs).
- **CMD-04:** video commands written as `device_command` skeleton rows, no media path — `TestVideoSkeleton` (start/stop/playback/download all claimed, zero conn writes, NULL `dispatch_serial`).

## Verification Results

- `go build github.com/heitsi/heitsi/...` → clean (exit 0).
- `go test ./command/` → ok (8 tests: NoDoubleDispatch, ExpiredCommandSkipped, CommandClaimTenantScoped, VideoSkeleton×4, ControlCommandWritesToConn, DispatchDeviceNotOwnedHere, ResolveCommandByDispatchSerial, ResponseCorrelation).
- `go test ./api/` → ok (incl. TestCreateCommand: 201 + pending + outbox, operator→403, bad-uuid→400, unknown-type→400, oversized-payload→400).
- `go test ./ingest/` → ok (full suite, incl. TestInboundGeneralResponseCorrelates / NoMatch / NilCorrelatorNoOp; pre-existing ingest tests unchanged — the optional-setter contract holds).
- `go test ./internal/jt808/` → ok (new EncodeDeviceGeneralResponse round-trips through the existing decode path).
- Migration 00018 applies cleanly (goose reached version 18) and its Down reverses the index, column, and grants.
- No `cmd/command-dispatcher` binary exists (Pitfall 1 — dispatcher is in-process only).

All integration tests ran against a real testcontainers Postgres 16 (Docker was available); none are "written but not run".

## Threat Mitigations Applied

- **T-05-01 (double-dispatch):** guarded UPDATE `WHERE status='pending' AND expires_at>now()` + processed_event ledger (`Durable: "command-dispatcher"`).
- **T-05-02 (cross-tenant device command):** command write under `WithTenant`; claim carries explicit `tenant_id` (D-09); `RequireRole("admin")` on the write route.
- **T-05-03 (subject injection):** outbox subject is ALWAYS `device.command.created` from `BuildCommandOutboxParams`' server-side allow-list, never request-derived.
- **T-05-04 (unbounded/unknown command):** `command_type` allow-list (→400) + 64KiB `command_payload` cap via `http.MaxBytesReader` (→400).
- **T-05-05 / T-05-07 (correlation / forged ack):** `dispatch_serial` recorded at wire-write; `ResolveCommandByDispatchSerial` is scoped `tenant_id + device_id + dispatch_serial AND status='dispatching'` — a serial not dispatched to THIS device resolves 0 rows → no false acknowledgement.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 2 — Missing critical functionality] heitsi_app DML grants on gateway command tables**
- **Found during:** Task 2 (`TestDispatchDeviceNotOwnedHere`: `permission denied for table device_command`).
- **Issue:** The in-gateway dispatcher and the 0x0001 correlator run on the non-owner `heitsi_app` effect pool (per the consumer-spine convention), but `heitsi_app` had only schema USAGE on `gateway` — no DML on `device_command` / `device_command_response`, and no SELECT on `devices`. The admin command-write API (mounted on the admin BFF in 05-04, which also connects as `heitsi_app`) additionally needs INSERT on `outbox_event`.
- **Fix:** Added table-scoped grants to migration 00018 (mirroring the 00014 sweep-grants pattern): `SELECT,INSERT,UPDATE` on `device_command`, `SELECT,INSERT` on `device_command_response`, `SELECT` on `devices`, `INSERT` on `outbox_event` — with matching REVOKEs in the Down. gateway.* has no RLS (D-09), so tenant isolation remains the explicit `tenant_id` predicate, not a policy.
- **Files modified:** `migrations/00018_command_dispatch_serial.sql`
- **Commit:** `b726d0c` (device_command/_response/devices), `4a3f868` (outbox_event)

**2. [Rule 1 — Bug] inbound 0x0001 raw body written to a jsonb column**
- **Found during:** Task 3 (`TestInboundGeneralResponseCorrelates`: `invalid byte sequence for encoding "UTF8": 0x83`).
- **Issue:** The 0x0001 branch first passed the raw binary frame body (`msg.Body`) as `response_payload`, which is a `jsonb` column — invalid UTF8/JSON.
- **Fix:** The branch now builds a structured `{"ack_serial":N,"result":M}` JSON document (`generalResponseJSON`); the raw frame still lives verbatim in the persisted `device_raw_message` row.
- **Files modified:** `ingest/service.go`
- **Commit:** `4a3f868`

**3. [Rule 3 — Blocking / missing test primitive] no device→platform 0x0001 encoder**
- **Found during:** Task 3 (writing `TestInboundGeneralResponseCorrelates`).
- **Issue:** `internal/jt808` had `EncodeGeneralResponse` (platform→device 0x8001) but no device→platform 0x0001 encoder to synthesize the inbound response frame for the test.
- **Fix:** Added `EncodeDeviceGeneralResponse` (0x0001, identical body layout) as a simulator/test primitive alongside the existing device-side encoders.
- **Files modified:** `internal/jt808/encode.go`
- **Commit:** `4a3f868`

**Total deviations:** 3 auto-fixed (1 Rule 1 bug, 1 Rule 2 missing grant, 1 Rule 3 missing test primitive). **Impact:** none on plan scope — all three are correctness/enablement fixes that keep the slice within its CMD-01..04 boundary; no architectural change.

Test-data adjustments (not deviations): the command integration tests seed numeric (BCD-valid) device serials and the API outbox-read assertion uses the owner pool (minimal heitsi_app grant surface).

## Known Stubs

**Video commands (CMD-04) are intentional skeletons** — `Dispatcher.Apply` recognizes `video*` `command_type` values, claims the row, but writes NO media/stream frame and records NO `dispatch_serial`. This is the locked CONTEXT decision (real video/media streaming deferred to a later milestone); the skeleton row is the v1 deliverable. `TestVideoSkeleton` asserts the no-op contract.

**Concrete per-command-type JT808 encoding is a documented placeholder** — the dispatcher currently emits a platform general frame (`EncodeGeneralAck`) carrying the chosen serial so the wire-write + serial-record + inbound-0x0001 correlation spine is proven end-to-end. Real per-type frames (0x8300 text, 0x8105 control, …) are future work; this does not block any CMD-01..04 criterion.

## Self-Check: PASSED

- All 12 key created files exist on disk (verified with `[ -f ]`).
- All 3 task commits exist in git history (`548393e`, `b726d0c`, `4a3f868`).
- Full module builds clean; `command` + `api` + `ingest` + `jt808` suites green against real Postgres.
