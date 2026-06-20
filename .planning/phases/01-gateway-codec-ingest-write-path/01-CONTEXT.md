# Phase 1: Gateway Codec + Ingest Write-Path - Context

**Gathered:** 2026-06-20
**Status:** Ready for planning

<domain>
## Phase Boundary

This phase delivers the device-facing write-path of the gateway: a fresh JT/T 808 codec
(frame reader, escape/unescape, checksum, message decoders) and the ingest path that persists
every inbound raw packet then its normalized event row in **one transaction** before ACKing the
device. It covers the TCP framing layer, codec correctness (validated against captured real MC105
frames), tenant resolution at ingest, BCD-time→UTC conversion, multi-packet reassembly, and a
JT808 simulator harness driving the gateway over real TCP.

**In scope:** GW-01..GW-06, GW-08, GW-09, GW-10, SIM-01, SIM-02.
**Out of scope (deferred):** durable session/online-offline state and restart-safety (GW-07 → Phase 2);
CDC/broker publishing (Phase 3); command dispatch and video media path (Phase 5).

The Phase-0 schema already exists — `gateway.device_raw_message` (partitioned, `raw_payload bytea`
+ `parsed_payload jsonb`) and the per-type event tables (`device_position_event`,
`device_alarm_event`, `device_status_event`, `device_ai_event`, `device_video_event`), all
tenant-leading composite PK `(tenant_id, received_at, id)`. This phase WRITES into them; it does not
alter the schema except where a column gap is found during planning.

</domain>

<decisions>
## Implementation Decisions

### Codec Scope & Version Handling
- Decode **JT808-2013-style framing as primary** — matches the captured real MC105 frames
  (6-byte BCD phone number, NO protocol-version byte after the msg attribute). Structurally support
  2019 framing (10-byte BCD phone + version byte) via the attribute version-flag bit; 2011 ≈ 2013.
- **Decode `0x0704` batch location** — the real MC105 emits it and the prior PoC rejected it
  ("Msg id is not supported"); heitsi must handle it.
- **Checksum policy: verify XOR over the UNESCAPED header+body; reject on mismatch.** A bad-checksum
  frame is persisted as raw with a parse-error marker and is NOT ACKed as valid data (GW-04).
  Explicitly cover the case where the checksum byte itself is `0x7e` (escaping).
- **Message set decoded→normalized:** `0x0100` register, `0x0102` auth, `0x0002` heartbeat,
  `0x0200` location (incl. status/alarm bitflags + additional-info items), `0x0704` batch location.
  Gateway replies with `0x8001` general response / `0x8100` register response / `0x8000` general
  ack as appropriate. Alarm/status/AI normalization derives from the `0x0200` status+alarm signs and
  additional-info TLVs.

### TCP Framing & Connection Safety
- **0x7e-delimited frame reader** over `bufio` on the raw `net.Conn`; unescape `0x7d02→0x7e` and
  `0x7d01→0x7d` AFTER splitting on the `0x7e` flags (escape applies to the inner payload only).
- **MaxFrameLen ≈ 64 KiB (GW-06):** a stream that never sends a closing flag is bounded — discard the
  oversized partial buffer and reset/close the connection; no panic, no unbounded growth, no leak.
- **Per-connection read deadline (~180s, ≈2× heartbeat):** reaps half-open connections (criterion 5).
- **ACK ordering: persist raw row FIRST, normalize in the same tx, THEN ACK** (database-first).

### Ingest Write-Path & Tenant Resolution
- **One transaction:** insert `device_raw_message` → insert the normalized event row → commit → ACK
  the device (GW-02 / GW-03 / GW-08). ACK only after commit succeeds.
- **Tenant resolution:** resolve `tenant_id` by looking up the device by its JT808 phone/serial in
  the Phase-0 reference tables. **Unregistered device → reject** (log + close the connection, as the
  PoC did) — `device_raw_message.tenant_id` is `NOT NULL`, so an unknown device cannot be persisted.
- **Device time conversion:** parse the device BCD timestamp as **Asia/Shanghai GMT+8 (no DST)**,
  convert to UTC and store as `timestamptz`, alongside the server `received_at` (criterion 4).
- **Multi-packet reassembly:** in-memory buffer keyed by (device, message serial + total-packets),
  bounded entry count + TTL (~30s) eviction; drop incomplete groups on TTL — bounded memory (GW-05).

### Simulator Harness & Validation
- **Go JT808 simulator** opening real TCP to the gateway; emits a realistic
  register→auth→location/batch/alarm/status/AI-event sequence (SIM-01 / SIM-02).
- **Codec validation via golden-vector tests** built from the captured real MC105 frames — assert
  decoded version, coordinates, and time match known-good values (GW-09).
- **Integration test:** testcontainers Postgres + the gateway + the simulator over real TCP; assert
  each message lands as a raw row PLUS a normalized event row in one transaction (criterion 1).
- **Package layout (fresh, no PoC reuse per PROJECT.md):** a new `internal/jt808` codec package
  (frame reader, escape/checksum, per-message decoders) and an `ingest` write-path package inside
  `services/device-gateway`.

### Research-Surfaced Decisions (resolved 2026-06-20, post-RESEARCH)
- **Tenant resolution key:** resolve `tenant_id` by the **JT808 terminal phone number** in every
  message header (e.g. `017026293159`). Enforce a **global UNIQUE** constraint on the gateway-facing
  device identity (phone/serial) among provisioned devices via a new non-tenant-scoped lookup
  query `GetDeviceBySerialAny(serial) → (device_id, tenant_id)` — the one sanctioned tenant-unscoped
  read. Zero or multiple matches → reject the connection. Phase-0's deliberately-shared `device_id`
  in the isolation test is a separate logical column and is unaffected. (Add the unique index if the
  Phase-0 schema lacks one on the gateway connection identity.)
- **Unidentified / unregistered frames (GW-02 reconciliation):** resolve tenant from the header phone
  FIRST, then persist raw — including bad-checksum frames (flagged `parse_error`, no normalized event,
  no positive ACK). Frames from an **unregistered phone or an unparseable header are structured-logged**
  (correlation id, remote addr, hex) **and dropped — NOT persisted**. GW-02 is read as "persist every
  raw packet *from an identified device* before processing"; no sentinel tenant is invented and the
  locked Phase-0 `tenant_id NOT NULL` raw schema is preserved.

### Claude's Discretion
- Exact internal package/file decomposition within `internal/jt808` and `ingest`.
- Goroutine-per-connection vs worker-pool concurrency model (favor goroutine-per-conn + bounded
  reassembly memory).
- Precise additional-info TLV coverage beyond what the captured frames exercise.
- **GW-06 frame reader:** RESEARCH flags that `bufio.Scanner` halts permanently on an oversized token
  (`ErrTooLong`, cannot resync to next `0x7e`) — use a manual `bufio.Reader` resync loop instead.

</decisions>

<code_context>
## Existing Code Insights

### Reusable Assets
- `services/device-gateway/` already has: `config.go` (caarlos0/env), `db/pool.go` (pgxpool),
  `db/migrate.go` + embedded goose migrations, `db/sqlc/` generated queries, `queries/*.sql`,
  `device/` repository+service (tenant-param sqlc pattern), `api/` health/ready + middleware,
  composition-root `main.go`.
- `packages/shared-config` — `WithTenant` tx helper (`set_config('app.tenant_id',$1,true)` == SET LOCAL),
  the mandatory tenant-context transaction wrapper.
- `packages/shared-events` — `events.Envelope` (JSON-only) defined once.
- `packages/shared-logger` — slog correlation-ID logger + middleware.
- `internal/testsupport` — pg16 + pg_partman testcontainers harness + migrate helper.
- Captured real MC105 frames (hex + decodes) in `/home/tonny/jt808-server-go/logs/jt808-server-go.log`
  — use as golden test vectors (device phone `017026293159`).

### Established Patterns
- Tenant-scoped repositories take `tenantID` as a compile-time-mandatory sqlc parameter.
- DB writes go through `WithTenant` for `SET LOCAL app.tenant_id`.
- sqlc (`pgx/v5` mode) for typed queries; goose migrations under `migrations/` embedded.
- Module prefix `github.com/heitsi/heitsi/...`; verify via `go build github.com/heitsi/heitsi/...`.

### Integration Points
- New codec/ingest code lives in `services/device-gateway`; the TCP listener is a new entrypoint
  wired into `main.go` alongside the existing HTTP health/ready server.
- Ingest writes to the existing `gateway.*` raw + event tables via new sqlc queries.

</code_context>

<specifics>
## Specific Ideas

- Golden test vectors are the real captured frames, e.g. the location frame
  `7e0200002e017026293159015c00000000000c000700670db1025422880064000000b8260507205513010400002d48250400000000300117310112907e`
  → lat `6753713`, lon `39068296`, alt `100`, dir `184`, speed `0`, BCD time `260507205513`
  (device GMT+8 → 2026-05-07 12:55:13 UTC). The `0x0704` batch frame and `0x0100`/`0x0102` frames in
  the same log are additional vectors. Build the codec fresh; the PoC code is reference-only.

</specifics>

<deferred>
## Deferred Ideas

- **AI/ADAS event normalization — PARKED (decision held by user 2026-06-20).** No isolated AI frame
  exists in the captured MC105 data. For this phase: keep the codec/schema/write-path READY for
  `device_ai_event`, but the simulator and codec do **not** synthesize/normalize AI events yet. The
  AI-event source (ADAS/DMS additional-info TLVs vs alarm-bit subset) is an open decision to settle
  before the phase closes — surface it in the plan as an explicit assumption, do not silently drop it.
  GW-03's AI-table coverage and SIM-02's "AI-event messages" are scoped to "path ready, emission
  deferred" for now.
- Durable, restart-safe device session + online/offline state (GW-07) — Phase 2.
- CDC capture + NATS publishing of the normalized events — Phase 3.
- Command dispatch and the video media path — Phase 5.

</deferred>
