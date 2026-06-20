---
phase: 01-gateway-codec-ingest-write-path
plan: 03
subsystem: gateway-ingest
tags: [jt808, ingest, tcp, multi-tenancy, write-path, bcd, testcontainers, simulator]

# Dependency graph
requires:
  - phase: 01-gateway-codec-ingest-write-path
    provides: "Plan 01-01 jt808 codec (Codec, NewCodec, Decode/DecodeLocation, FrameReader, Encode* replies); Plan 01-02 sqlc methods (GetDeviceBySerialAny, InsertDeviceRawMessage RETURNING id, InsertDevicePositionEvent) + migration 00007 global UNIQUE(serial)"
  - phase: 00-foundation
    provides: "WithTenant tx helper, pgxpool, device repository pattern, testsupport StartPostgres/Migrate, shared-logger"
provides:
  - "ingest.Service.Handle(ctx, inner, rawFrame, serverTime, remoteAddr) → (replyFrame, error): decode → resolve tenant → normalize → one-tx persist → 0x8001 ACK"
  - "ingest.Repository: ResolveTenant (GetDeviceBySerialAny → ErrUnregisteredDevice) + PersistMessage (WithTenant one-tx raw+position, raw_message_id linkage)"
  - "ingest.normalizePosition: 0x0200 → position row, BCD GMT+8 → UTC gps_time (GW-10), coord/speed scaling"
  - "tcp.Server (NewServer/Listen/Addr/Serve/ListenAndServe): JT808 TCP listener, goroutine-per-conn, 180s read deadline, MaxFrameLen frame reader, per-conn correlation-id logger, log+drop unregistered"
  - "jt808.EncodeLocationFrame/EncodeLocationBody + FrameWire + utcToBCDTime: device-side 0x0200 encoder (encode↔decode symmetry)"
  - "cmd/simulator (SIM-01): real-TCP harness, reusable SendLocation; TCP_PORT config (default 6808)"
affects: [01-04]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "One-tx tenant-scoped write: GetDeviceBySerialAny (unscoped) → WithTenant → InsertDeviceRawMessage RETURNING id → InsertDevicePositionEvent (raw_message_id linkage) → commit → ACK"
    - "TCP entrypoint wired alongside HTTP server in the composition root, sharing the shutdown context + serveErr channel"
    - "Device-side encode path reused by simulator AND e2e test (no hand-rolled frame bytes)"

key-files:
  created:
    - services/device-gateway/ingest/repository.go
    - services/device-gateway/ingest/normalize.go
    - services/device-gateway/ingest/service.go
    - services/device-gateway/ingest/normalize_test.go
    - services/device-gateway/ingest/testhelpers_test.go
    - services/device-gateway/ingest/ingest_e2e_test.go
    - services/device-gateway/tcp/server.go
    - services/device-gateway/cmd/simulator/main.go
    - services/device-gateway/internal/jt808/encode_location_test.go
  modified:
    - services/device-gateway/config.go
    - services/device-gateway/main.go
    - services/device-gateway/internal/jt808/encode.go
    - services/device-gateway/internal/jt808/bcd.go
    - services/device-gateway/internal/jt808/frame.go

key-decisions:
  - "PersistMessage takes the sqlc param structs directly (InsertDeviceRawMessageParams, InsertDevicePositionEventParams) rather than bespoke RawRow/PositionRow domain types — the normalize layer builds the params, keeping one mapping layer instead of two"
  - "Added device-side 0x0200 encoders (EncodeLocationFrame/Body) + utcToBCDTime to the jt808 codec so the simulator and e2e test reuse the proven frame-assembly path (Rule 2: required for SIM-01 'no hand-rolled bytes')"
  - "Added jt808.FrameWire to re-frame unescaped inner bytes for verbatim raw_payload persistence (the durability anchor is the exact wire frame)"
  - "tcp.Server split Listen/Serve so the e2e test binds an ephemeral :0 port and reads the bound Addr before driving the server"
  - "ErrUnsupportedForWrite: a decoded non-0x0200 frame keeps the connection OPEN (continue) rather than dropping — register/auth/heartbeat are widened in 01-04, not errors"

requirements-completed: [GW-02, GW-03, GW-08, GW-10, SIM-01]

# Metrics
duration: 7min
completed: 2026-06-20
status: complete
---

# Phase 01 Plan 03: Gateway Ingest Write-Path (Walking Slice) Summary

**A single 0x0200 location frame over real TCP lands as exactly one device_raw_message row plus one device_position_event row in ONE WithTenant transaction (sharing raw_message_id), with the 0x8001 ACK sent only after commit — tenant resolved by phone before the tx, BCD GMT+8 stored as UTC gps_time, unregistered devices logged+dropped — proven end-to-end against testcontainers Postgres.**

## Performance
- **Duration:** ~7 min
- **Started:** 2026-06-20T15:13:57Z
- **Completed:** 2026-06-20T15:21:00Z
- **Tasks:** 3
- **Files:** 9 created, 5 modified

## Accomplishments
- `ingest.Repository.ResolveTenant` resolves `serial → (device, tenant, vehicle)` via the single sanctioned tenant-unscoped read `GetDeviceBySerialAny`; `pgx.ErrNoRows → ErrUnregisteredDevice` (no persist).
- `ingest.Repository.PersistMessage` composes `WithTenant(ctx, pool, tenantID, fn)` with `q.WithTx(tx)`: `InsertDeviceRawMessage` first (RETURNING bigint id), that id threaded into the position row's `raw_message_id`, then `InsertDevicePositionEvent` — one atomic tx (GW-02/GW-03/GW-08). No session-level SET (grep-verified).
- `ingest.normalizePosition` maps the decoded 0x0200 into the position row: BCD GMT+8 device time → UTC `gps_time` (GW-10), server time → `received_at`, coordinate (÷1e6 → degrees) / speed (÷10 → km/h) / altitude / heading scaling.
- `ingest.Service.Handle` orchestrates decode → resolve (reject-if-unregistered) → normalize → persist → encode 0x8001 ACK (only after commit).
- `tcp.Server` runs a goroutine-per-connection accept loop with a 180s per-conn read deadline (T-01-10), the MaxFrameLen-bounded codec frame reader, a per-conn correlation-id child logger, and the log+drop path for unregistered/unparseable frames. Wired into `main.go` alongside the HTTP health/ready server, sharing the shutdown context.
- `cmd/simulator` is the SIM-01 real-TCP harness (reusable `SendLocation`); `jt808.EncodeLocationFrame` was added so it (and the e2e test) reuse the proven encode path with no hand-rolled bytes.
- `TestIngestEndToEnd` proves criterion 1 over real TCP: 1 raw + 1 position row, matching `raw_message_id`, `gps_time == 2026-05-07T12:55:13Z`, and a decodable 0x8001 ACK addressed to the device.

## ingest.Service.Handle signature (for Plan 01-04)
```go
func (s *Service) Handle(ctx context.Context, inner, rawFrame []byte, serverTime time.Time, remoteAddr string) (reply []byte, err error)
```
- `inner`: unescaped frame bytes from `jt808.FrameReader.ReadFrame()`.
- `rawFrame`: the exact wire bytes (`jt808.FrameWire(inner)`), persisted verbatim as `raw_payload`.
- Returns the 0x8001 ACK wire frame on success; `(nil, err)` means do NOT ACK.
- Sentinels: `ErrUnregisteredDevice` (log+drop+close), `ErrUnsupportedForWrite` (keep conn open; no write-path this slice), plus codec/DB errors.

## tcp.Server API (for Plan 01-04)
```go
func NewServer(cfg *ServerConfig) *Server          // ServerConfig{Logger, Ingest *ingest.Service, Addr}
func (s *Server) Listen() error                     // bind only (split for ephemeral :0 in tests)
func (s *Server) Addr() net.Addr                    // bound address after Listen
func (s *Server) Serve(ctx context.Context) error   // accept loop on a bound listener
func (s *Server) ListenAndServe(ctx context.Context) error // bind + serve, nil on ctx-cancel
```

## Simulator frame-send entry points (for Plan 01-04)
```go
func SendLocation(addr, phone string, tz *time.Location, l *jt808.Location, serial uint16, timeout time.Duration) ([]byte, error)
// reuses: jt808.EncodeLocationFrame(phone, serial, *Location, *time.Location) ([]byte, error)
```
Flags/env: `-addr`/`GATEWAY_ADDR` (default 127.0.0.1:6808), `-phone`/`DEVICE_PHONE` (default 017026293159).

## Config
- `TCP_PORT` (default `6808`) on the gateway `Config` struct — the JT/T 808 device listener address.

## Task Commits
1. **Task 1: Ingest write-path (resolve tenant, one-tx raw+position, BCD→UTC)** — `00cfb4f` (feat)
2. **Task 2: TCP listener + simulator + main.go/config wiring** — `8b96931` (feat)
3. **Task 3: End-to-end integration test (criterion 1)** — `9f586b5` (test)

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 2 - Missing Critical] Device-side 0x0200 encoders added to the codec**
- **Found during:** Task 2 (simulator)
- **Issue:** SIM-01 requires the simulator to send a real 0x0200 frame "reusing the jt808 encode path, no hand-rolled bytes", but Plan 01-01's codec only exposed reply encoders (0x8001/0x8100/0x8000), not an inbound 0x0200 device-side encoder.
- **Fix:** Added `EncodeLocationBody`/`EncodeLocationFrame` (inverse of `DecodeLocation`) and `utcToBCDTime`/`digitsToBCD` (inverse of `bcdTimeToUTC`) to the jt808 package, reusing the existing `frameReply` assembly. Added `TestEncodeLocationFrameRoundTrip` proving encode↔decode symmetry.
- **Files modified:** internal/jt808/encode.go, internal/jt808/bcd.go, internal/jt808/encode_location_test.go
- **Commit:** 8b96931

**2. [Rule 3 - Blocking] FrameWire helper for verbatim raw persistence**
- **Found during:** Task 2 (tcp/server.go)
- **Issue:** `ReadFrame` returns unescaped inner bytes, but the durability anchor (`raw_payload`) must be the exact wire frame; the escape/flag-wrap path was unexported.
- **Fix:** Added exported `jt808.FrameWire(inner)` (re-escape + 0x7e wrap), the inverse of ReadFrame's unescape step.
- **Files modified:** internal/jt808/frame.go
- **Commit:** 8b96931

**3. [Rule 2 - Missing Critical] Graceful-shutdown race guard in main.go**
- **Found during:** Task 2 (main.go wiring)
- **Issue:** Adding the TCP listener's nil-on-clean-shutdown write to the shared `serveErr` channel introduced a select race: a nil from clean TCP shutdown could be selected over `shutdownCtx.Done()` and skip the HTTP server drain.
- **Fix:** The `serveErr` fatal-exit branch now also checks `shutdownCtx.Err() == nil`, so a listener return during shutdown is ignored and the `shutdownCtx.Done()` branch deterministically drains the HTTP server. Channel buffer widened to 2.
- **Files modified:** main.go
- **Commit:** 8b96931

**Total deviations:** 3 auto-fixed (2 missing-critical, 1 blocking) — all within the plan's `<files_modified>` set; no scope creep.

## Threat Mitigations Verified
- **T-01-08 / T-01-09** (spoofing / cross-tenant write): tenant resolved via `GetDeviceBySerialAny` (global UNIQUE → exactly one tenant); unregistered serial → log+drop+close, never persisted (`tenant_id NOT NULL`); all writes through `WithTenant` SET LOCAL only (grep: no session-level set_config in ingest).
- **T-01-10** (DoS): 180s per-connection read deadline reaps half-open conns; MaxFrameLen-bounded frame reader caps per-conn memory; goroutine-per-conn.
- **T-01-11** (ACK ordering): the 0x8001 ACK in `Service.Handle` is reachable only after `PersistMessage` returns nil (commit succeeded) — a rollback yields no ACK (GW-08).

## Known Stubs
None. AI/ADAS emission is the documented deferred phase assumption (PARKED, CONTEXT Deferred Ideas) — the simulator does not synthesize AI events; register/auth/heartbeat/batch normalization and full bad-frame handling are widened in Plan 01-04, not silently stubbed.

## Next Phase Readiness
- The ingestion-to-persistence spine works: a real MC105 location frame would land correctly today.
- Plan 01-04 widens it: register/auth/heartbeat handshake, 0x0704 batch persistence, alarm/status normalization, multi-packet reassembly, malformed-stream safety, and the full simulator sequence — all consuming `ingest.Service.Handle`, `tcp.Server`, and the simulator's `SendLocation` documented above.
- Open item carried forward (unchanged): the AI/ADAS event-source mapping must be settled before the phase closes (TLV hook ready, emission deferred).

## Self-Check: PASSED
- FOUND: ingest/{repository,normalize,service}.go + normalize_test.go + ingest_e2e_test.go
- FOUND: tcp/server.go, cmd/simulator/main.go
- FOUND commits: 00cfb4f (Task 1), 8b96931 (Task 2), 9f586b5 (Task 3)
- `go build github.com/heitsi/heitsi/...` exit 0; `go test -short ./services/device-gateway/ingest/...` green; `TestIngestEndToEnd` PASS (19.0s, real testcontainers Postgres); grep for session-level set_config in ingest/ returns nothing.

---
*Phase: 01-gateway-codec-ingest-write-path*
*Completed: 2026-06-20*
