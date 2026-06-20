---
phase: 01-gateway-codec-ingest-write-path
plan: 04
subsystem: gateway-ingest
tags: [jt808, ingest, reassembly, batch, alarm, status, tcp, dos-bound, simulator, testcontainers]

# Dependency graph
requires:
  - phase: 01-gateway-codec-ingest-write-path
    provides: "Plan 01-03 ingest spine (Service.Handle, Repository.ResolveTenant/PersistMessage, tcp.Server, simulator SendLocation, e2e harness); Plan 01-01 codec (Decode*, EncodeLocationFrame, FrameReader); Plan 01-02 alarm/status/position inserts"
  - phase: 00-foundation
    provides: "WithTenant tx helper, pgxpool, testsupport StartPostgres/Migrate, shared-logger"
provides:
  - "ingest.Reassembler: bounded (max entries) + ~30s-TTL multi-packet buffer with injectable clock; Add()/Sweep()/Len() (GW-05)"
  - "ingest.Service.Handle widened: register(0x8100)/auth+heartbeat(0x8001) handshake replies, 0x0704 batch (1 raw -> N positions), 0x0200 alarm/status normalization, bit-13 reassembly routing, bad-checksum raw parse_error path"
  - "ingest.Repository.PersistMessage(raw, []positions, []alarms, []statuses): one-tx N-row persist; PersistRaw for the parse-error path"
  - "ingest.normalizeAlarm / normalizeStatus: 0x0200 alarm/status signs + TLVs -> device_alarm_event / device_status_event rows"
  - "jt808 device-side encoders: EncodeRegisterFrame/EncodeAuthFrame/EncodeHeartbeatFrame/EncodeBatchFrame/EncodeBatchBody + EncodeFragmentFrame (bit-13)"
  - "tcp.ServerConfig.ReadDeadline (configurable idle reap); TestFrameReaderBoundedOverTCP proves GW-06 crit 5 over real TCP"
  - "cmd/simulator RunSequence: full register->auth->heartbeat->location->batch->alarm->status over one TCP conn (SIM-02); emitAIEvents inert deferred seam"
affects: [02-device-session-state, 03-cdc-nats]

# Tech tracking
tech-stack:
  added: []   # stdlib + already-vendored deps only (no new external packages)
  patterns:
    - "Bounded + TTL in-memory reassembly: mutex map keyed (phone, serial-group, total), oldest-evict at capacity + lazy/Sweep TTL eviction, injectable clock for deterministic tests"
    - "One decoded message -> N normalized rows in one WithTenant tx (0x0704 batch: 1 raw -> N positions); raw_message_id threaded into every event row"
    - "Handshake = reply-only (no event row); telemetry = persist-then-ACK; bad-checksum = persist-raw-parse_error + NO ACK (GW-04)"
    - "Device-side encoders (incl. bit-13 fragment) reused by simulator AND tests to synthesize the multi-packet path the real MC105 capture lacks (RESEARCH A4)"

key-files:
  created:
    - services/device-gateway/ingest/reassembly.go
    - services/device-gateway/ingest/reassembly_test.go
    - services/device-gateway/ingest/normalize_alarm_status_test.go
    - services/device-gateway/internal/jt808/encode_messages_test.go
    - services/device-gateway/tcp/server_test.go
  modified:
    - services/device-gateway/ingest/service.go
    - services/device-gateway/ingest/repository.go
    - services/device-gateway/ingest/normalize.go
    - services/device-gateway/ingest/ingest_e2e_test.go
    - services/device-gateway/internal/jt808/encode.go
    - services/device-gateway/cmd/simulator/main.go
    - services/device-gateway/tcp/server.go

decisions:
  - "Reassembler keyed (phone, msg-serial-group, total); bound = max entry count with oldest-eviction AND ~30s TTL (lazy on touch + explicit Sweep); clock injected as now func() time.Time so TTL is tested without sleeps"
  - "PersistMessage signature widened to slices (positions/alarms/statuses) — a 0x0704 batch is 1 raw row + N position rows in one tx; alarm/status rows ride the same tx"
  - "Handshake messages (0x0100/0x0102/0x0002) are reply-only: register -> 0x8100 with auth code, auth/heartbeat -> 0x8001; no raw or event row persisted for them this phase (durable auth/session is Phase 2)"
  - "Bad-checksum raw row marks message_type='parse_error' (no dedicated column added); persisted only when the header phone resolves to a known device, else log+drop (tenant_id is NOT NULL)"
  - "device_alarm_event.raw_payload (jsonb) left NULL — the verbatim binary frame is the bytea device_raw_message.raw_payload, linked by raw_message_id; writing raw bytes into a jsonb column is invalid UTF8 (caught in e2e)"
  - "ServerConfig.ReadDeadline added so the half-open-reap test uses a short deadline; production default (180s) unchanged"

# Metrics
duration: 14min
completed: 2026-06-20
status: complete
---

# Phase 01 Plan 04: Widen the Ingest Message Surface Summary

**The proven single-frame slice (01-03) is widened to the full Phase-1 surface: register/auth/heartbeat handshake replies, 0x0704 batch (one raw row -> N position rows in one tx), 0x0200 alarm/status normalization from the status+alarm signs and additional-info TLVs, a bounded + ~30s-TTL multi-packet reassembly buffer (GW-05), and the malformed/oversized-stream DoS bound proven over a REAL TCP connection (GW-06 criterion 5) — with the bad-checksum frame persisted raw-with-parse_error and never ACKed, AI/ADAS emission left as the explicit deferred seam, and the simulator driving the whole SIM-02 sequence end-to-end against testcontainers Postgres.**

## Performance
- **Duration:** ~14 min
- **Tasks:** 3
- **Files:** 5 created, 7 modified (12 changed; +1520/-57 lines)

## Accomplishments

### Task 1 — Bounded TTL reassembly (GW-05) — commit 3a9bafe
- `ingest.Reassembler`: mutex-guarded `map[fragKey]*partial` keyed `(phone, serial-group, total)`, a max entry count, and a ~30s TTL. `Add()` concatenates fragments 1..total in index order on completion and removes the entry; index/total are bounds-checked so forged metadata cannot panic or over-read. At capacity the OLDEST group is evicted; stale groups are dropped lazily (on key touch) and via explicit `Sweep()`. The clock is injected (`now func() time.Time`).
- Wired into `Service.Handle`: bit-13 frames buffer until the full message body assembles, then normalize+persist; `ErrFragmentBuffered` keeps the connection open with no ACK until the group completes.
- `reassembly_test.go` (under `-short -race`): in-order, out-of-order, TTL-evict, lazy-evict, bounded-map flood (100 groups, cap 4), and concurrent cases.

### Task 2 — Batch + alarm/status normalization; full simulator (GW-03, SIM-02) — commit 73734d3
- `normalize.go`: `normalizeAlarm` maps the 0x0200 alarm WORD to a `device_alarm_event` (comma-joined `alarm_type`, severity critical>warning, lat/lon/speed + BCD->UTC `event_time`); `normalizeStatus` derives `device_status_event` (`gps_status` fixed/no_fix, `ignition_status` on/off, RSSI 0x30 -> `network_status`, satellites 0x31 -> `gps_status` detail). The 0x0704 batch path maps each item to a `PositionRow`.
- jt808 device-side encoders added: `EncodeRegisterFrame`/`EncodeAuthFrame`/`EncodeHeartbeatFrame`/`EncodeBatchFrame`/`EncodeBatchBody` and `EncodeFragmentFrame` (bit-13). `encode_messages_test.go` round-trips every one through the gateway frame reader + codec.
- `cmd/simulator` `RunSequence` drives register->auth->heartbeat->location->batch(5)->alarm->status over one TCP connection; `emitAIEvents` is the labelled, inert DEFERRED AI seam (no `device_ai_event` synthesized).

### Task 3 — Malformed-stream + multi-message integration over real TCP (GW-06 crit 5; GW-03 e2e) — commit 647df82
- `tcp/server_test.go` `TestFrameReaderBoundedOverTCP`: opens a frame and streams 3x MaxFrameLen with no closing flag — the server bounds it, does not panic/hang, and the **listener survives** (a second connection is accepted and served). `TestHalfOpenConnReapedByReadDeadline` proves an idle conn is closed near the (configurable) read deadline. `TestResyncAfterOversizedFrameSameConn` proves the reader bounds an oversized partial on a live socket.
- `ingest_e2e_test.go` `TestIngestSequenceEndToEnd`: the full sequence over one TCP conn against testcontainers Postgres asserts 8 position rows (1 location + 5 batch + alarm-frame + status-frame), 1 alarm row, >=1 status row, the 5 batch positions sharing ONE `raw_message_id`, **zero `device_ai_event` rows** (deferred), and the bad-checksum frame persisting exactly one raw `parse_error` row with no event and no positive ACK (GW-04).

## Final ingest message surface (for Phase 2)
| Inbound | Reply | Persistence |
|---------|-------|-------------|
| 0x0100 register | 0x8100 (auth code) | none (reply-only; durable auth = Phase 2) |
| 0x0102 auth | 0x8001 | none |
| 0x0002 heartbeat | 0x8001 | none |
| 0x0200 location | 0x8001 (post-commit) | 1 raw + 1 position (+ alarm row if alarm bit set, + status row) in one tx |
| 0x0704 batch | 0x8001 (post-commit) | 1 raw + N position rows in one tx |
| bit-13 fragment | none until complete | buffered in Reassembler; on completion -> as the assembled message |
| bad checksum (known device) | NONE | 1 raw row marked `parse_error`, no event (GW-04) |
| unregistered / unidentifiable | NONE | none (log + drop; tenant_id is NOT NULL) |

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 1 - Bug] device_alarm_event.raw_payload must not carry binary wire bytes**
- **Found during:** Task 3 (e2e sequence — the alarm frame)
- **Issue:** `normalizeAlarm` set the alarm row's `raw_payload` (a **jsonb** column) to the verbatim binary frame, which contains 0x00 bytes — Postgres rejected it with `invalid byte sequence for encoding "UTF8": 0x00 (SQLSTATE 22021)`, dropping the connection mid-sequence.
- **Fix:** Leave the alarm row's jsonb `raw_payload` NULL; the verbatim frame already lives in `device_raw_message.raw_payload` (bytea) and is linked via `raw_message_id`. Removed the `rawFrame` param from `normalizeAlarm`; updated the unit test to assert `raw_payload` is nil.
- **Files modified:** ingest/normalize.go, ingest/service.go, ingest/normalize_alarm_status_test.go
- **Commit:** 647df82

**2. [Rule 2 - Missing Critical] Device-side message encoders for the SIM-02 sequence**
- **Found during:** Task 2 (simulator)
- **Issue:** SIM-02 requires the simulator to send register/auth/heartbeat/batch over real TCP "reusing jt808 Encode*", but 01-01/01-03 only exposed a 0x0200 device-side encoder (`EncodeLocationFrame`) and reply encoders.
- **Fix:** Added `EncodeRegisterFrame`/`EncodeAuthFrame`/`EncodeHeartbeatFrame`/`EncodeBatchFrame`/`EncodeBatchBody` (inverses of the decoders) plus `EncodeFragmentFrame` (bit-13) so the simulator/tests synthesize the multi-packet path absent from the MC105 capture (RESEARCH A4). All round-trip-tested.
- **Files modified:** internal/jt808/encode.go, internal/jt808/encode_messages_test.go
- **Commit:** 73734d3

**3. [Rule 3 - Blocking] Configurable read deadline for the half-open-reap test**
- **Found during:** Task 3 (tcp/server_test.go)
- **Issue:** The half-open reap test (GW-06 crit 5) needs a short read deadline; the deadline was a hard-coded 180s const.
- **Fix:** Added `ServerConfig.ReadDeadline` (zero = production default 180s); the test sets 300ms. Production wiring unchanged.
- **Files modified:** tcp/server.go
- **Commit:** 647df82

**Total deviations:** 3 auto-fixed (1 bug, 1 missing-critical, 1 blocking) — all within the plan's file set; no scope creep.

## Threat Mitigations Verified
- **T-01-12** (DoS, frame reader): `TestFrameReaderBoundedOverTCP` — no-closing-flag/oversized stream bounded by MaxFrameLen over real TCP; listener survives; half-open conn reaped by the read deadline.
- **T-01-13** (DoS, reassembly flood): `Reassembler` bounded by max entry count + ~30s TTL; `TestReassemblyBoundedMap` floods 100 groups against a cap of 4 and the map never exceeds the bound.
- **T-01-14** (DoS, forged 0x0704 count): batch decoded by count + per-item length bounded against the real body extent (`jt808.DecodeBatch`, Pitfall 5); the e2e batch lands exactly 5 rows.
- **T-01-15** (Tampering, bad checksum): `TestIngestSequenceEndToEnd` proves a bad-checksum frame persists one raw `parse_error` row, no event, and no positive ACK.

## Known Stubs
None. `emitAIEvents` in the simulator and the AI seam in `normalize.go` are the documented DEFERRED (PARKED) AI/ADAS emission path — intentionally inert, not silent placeholders. Position/alarm/status normalization IS delivered and tested.

## OPEN ITEM TO SETTLE BEFORE THE PHASE CLOSES — AI/ADAS event source (RESEARCH Q2)
AI/ADAS event emission is the one explicit deferral of this phase. The codec/schema/write-path are READY for `device_ai_event` (the table exists from Phase 0; `DecodeLocation` exposes `Alarm`, `Status`, and the additional-info TLV map), but neither the normalizer nor the simulator synthesizes any AI event. **Before the phase is considered closed, decide the AI-event source:** an alarm-bit subset of 0x0200 vs dedicated ADAS/DMS additional-info TLVs vs a separate vendor message id (the 0x0802/0x8802 multimedia frames in the PoC capture hint at event-triggered media but were not decoded). Once chosen, wire `normalizeAI` + a `device_ai_event` insert and have the simulator emit exactly that shape. This is surfaced, not silently dropped.

## Next Phase Readiness
- The full Phase-1 ingest surface is integration-tested over real TCP. Phase 2 (device session/online state, GW-07) consumes `Service.Handle`, `tcp.Server`, the `Reassembler`, and the simulator `RunSequence` documented above.
- Carry-forward open item: AI/ADAS event-source mapping (above) — the only thing between this surface and a complete GW-03.

## Self-Check: PASSED
- FOUND: ingest/reassembly.go, reassembly_test.go, normalize_alarm_status_test.go; jt808/encode_messages_test.go; tcp/server_test.go
- FOUND commits: 3a9bafe (Task 1), 73734d3 (Task 2), 647df82 (Task 3)
- `go build github.com/heitsi/heitsi/...` exit 0; `go test -short ./services/device-gateway/...` green; `go test ./services/device-gateway/ingest/... ./services/device-gateway/tcp/...` (full, testcontainers) green; AI insert/emit grep returns only the e2e zero-row assertion (no insert/emit path).

---
*Phase: 01-gateway-codec-ingest-write-path*
*Completed: 2026-06-20*
