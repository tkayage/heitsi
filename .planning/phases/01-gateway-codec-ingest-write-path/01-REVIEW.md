---
phase: 01-gateway-codec-ingest-write-path
reviewed: 2026-06-20T00:00:00Z
depth: standard
files_reviewed: 21
files_reviewed_list:
  - services/device-gateway/internal/jt808/frame.go
  - services/device-gateway/internal/jt808/escape.go
  - services/device-gateway/internal/jt808/checksum.go
  - services/device-gateway/internal/jt808/header.go
  - services/device-gateway/internal/jt808/bcd.go
  - services/device-gateway/internal/jt808/decode.go
  - services/device-gateway/internal/jt808/encode.go
  - services/device-gateway/internal/jt808/codec.go
  - services/device-gateway/internal/jt808/testdata/golden_frames.go
  - services/device-gateway/tcp/server.go
  - services/device-gateway/ingest/service.go
  - services/device-gateway/ingest/repository.go
  - services/device-gateway/ingest/normalize.go
  - services/device-gateway/ingest/reassembly.go
  - services/device-gateway/cmd/simulator/main.go
  - services/device-gateway/main.go
  - services/device-gateway/config.go
  - services/device-gateway/migrations/00007_global_device_serial_unique.sql
  - services/device-gateway/queries/device.sql
  - services/device-gateway/queries/ingest.sql
  - services/device-gateway/db/sqlc/ingest.sql.go
findings:
  critical: 1
  warning: 6
  info: 5
  total: 12
status: issues_found
---

# Phase 1: Code Review Report

**Reviewed:** 2026-06-20
**Depth:** standard
**Files Reviewed:** 21
**Status:** issues_found

## Summary

The device-gateway codec and ingest write-path are unusually well-defended for an untrusted-input surface: every decoder length-checks before indexing (`ParseMessage`, `DecodeLocation`, `DecodeBatch`, `parseTLVs`, `unescape`, `bcdToDigits`), the frame reader is a manual bufio loop with a `MaxFrameLen` bound plus resync (not `bufio.Scanner`), checksum is verified over unescaped payload, tenant resolution precedes every write via the single sanctioned `GetDeviceBySerialAny`, and writes go through `WithTenant` (`SET LOCAL` via transaction-local `set_config`). The persist-raw + normalize + ACK ordering is atomic per `PersistMessage` and ACK only fires after commit. No SQL injection, no command/path injection, no hardcoded secrets, no `eval`-class sinks. `go vet` is clean.

One genuine memory-safety/DoS gap remains on the parse path: the multi-packet reassembler allocates a slice sized directly from the attacker-controlled 16-bit `FragTotal` field with no upper bound, which a crafted fragmented frame can weaponize. The remaining findings concern the database-first guarantee for handshake frames, an unreached reassembly-completion edge, an unused captured `source_ip`, and several robustness/quality items.

## Critical Issues

### CR-01: Unbounded per-fragment allocation driven by attacker-controlled `FragTotal`

**File:** `services/device-gateway/ingest/reassembly.go:116` (with source at `services/device-gateway/internal/jt808/header.go:89`)
**Issue:** `Add` builds the per-group buffer with `make([][]byte, int(total)+1)` where `total` is `msg.Header.FragTotal`, a raw 16-bit field read verbatim from the wire in `ParseMessage` (`h.FragTotal = binary.BigEndian.Uint16(payload[off : off+2])`) with no range validation. A single crafted multi-packet frame with `FragTotal = 0xFFFF` (65535) forces a 65536-element slice-header allocation (~1 MiB on 64-bit) for that one frame — before any second fragment ever arrives. The reassembler bounds the *number* of groups (`maxEntries = 1024`) but not the *size* of each group's index array, so an attacker opening many connections, each sending one fragment with `FragTotal = 65535` and distinct `(phone, group)` keys, drives roughly `1024 × 1 MiB ≈ 1 GiB` of resident allocation from minimal traffic — the exact DoS the `MaxFrameLen` and `maxEntries` bounds were meant to close (GW-05 / T-01-13). The `index < 1 || index > total` guard prevents an out-of-bounds write but does nothing about the oversized allocation itself.

A legitimate JT/T 808 multi-packet message never approaches 65535 fragments (the 10-bit body length saturates at 1023 bytes per fragment; even a multi-MB transfer is a few hundred fragments). Cap `FragTotal` at a sane maximum.

**Fix:**
```go
// reassembly.go — reject implausible fragment counts before allocating.
const maxFragTotal = 256 // generous: 256 * ~1KB fragments >> any real JT808 message

func (r *Reassembler) Add(phone string, group, total, index uint16, body []byte) ([]byte, bool) {
    if total == 0 || total > maxFragTotal || index < 1 || index > total {
        return nil, false // forged/degenerate metadata: ignore, never over-allocate
    }
    ...
}
```
Alternatively (or additionally) validate `FragTotal`/`FragIndex` bounds in `ParseMessage` so the codec layer rejects implausible fragment headers at the door.

## Warnings

### WR-01: Handshake frames are ACKed but never persisted raw — violates database-first

**File:** `services/device-gateway/ingest/service.go:99-104`
**Issue:** For `msgIDRegister` / `msgIDAuth` / `msgIDHeartbeat`, `Handle` resolves the tenant, then immediately encodes and returns a protocol reply (`return s.codec.Encode...`) without ever calling `PersistRaw` / `PersistMessage`. The device is acknowledged (a successful 0x8100/0x8001 reply is written by the TCP layer) but no `device_raw_message` row is written. CLAUDE.md states the gateway "must persist raw payloads before processing and acknowledge devices quickly," and the persist-raw-before-ACK ordering is a core durability invariant (GW-08). Acknowledging a handshake frame the platform never recorded breaks that invariant for the entire handshake class — registration and auth events leave no audit trail, and a crash between ACK and any future processing loses them with the device believing they were accepted. If this is a deliberate Phase-1 scope cut (durable auth/session state is "Phase 2" per the inline comment), the *raw* row should still be written before the ACK.
**Fix:** Persist the raw handshake frame before replying:
```go
case msgIDRegister, msgIDAuth, msgIDHeartbeat:
    raw := rawParams(rd, msg, rawFrame, serverTime)
    if err := s.repo.PersistRaw(ctx, rd.TenantID, raw); err != nil {
        return nil, err // not persisted -> do not ACK
    }
    // ... then encode and return the handshake reply
```

### WR-02: Reassembled multi-packet message bypasses raw persistence and re-checksum

**File:** `services/device-gateway/ingest/service.go:109-116`
**Issue:** When `msg.Header.Fragmented` is true and the group completes, `body = assembled` and execution falls through to the telemetry switch — but `rawParams(rd, msg, rawFrame, serverTime)` (line 121) captures `rawFrame`, which is only the wire bytes of the *final* fragment that completed the group, not the assembled message. The persisted `raw_payload` for a reassembled message is therefore a single fragment, not the durable anchor for the bytes that were actually normalized into position rows. The earlier fragments' wire bytes are discarded entirely (never persisted). For a multi-packet 0x0704 batch this means the raw audit row cannot reproduce the normalized events. The reassembled body is also never checksum-verified as a whole (each fragment's checksum was verified individually, which is correct, but the concatenation is trusted).
**Fix:** Persist each fragment's raw bytes as they arrive (raw-first, before buffering), or persist all constituent fragment frames in the completing transaction so the raw anchor is complete. At minimum, document that fragmented-message raw persistence is incomplete and gate it behind a tested path.

### WR-03: Batch with a forged/incomplete `count` persists a partial set of positions

**File:** `services/device-gateway/internal/jt808/decode.go:170-186`, `services/device-gateway/ingest/service.go:143-152`
**Issue:** `DecodeBatch` returns `ErrBatchOverrun` if the declared `count` runs past the body, which correctly rejects truncated batches. However, `DecodeBatch` does not cross-check the count against the body’s actual item population in the other direction: a batch declaring `count=5` but where item 4's embedded length points at well-formed bytes for only 3 items will already have appended 3 `Location`s to `b.Items` before the overrun is detected — but because the error is returned, `service.go` discards the whole batch (good). The real issue is the opposite skew: if a malformed item triggers `DecodeLocation` error mid-loop (line 179-181), the batch is rejected wholesale, but a batch whose declared count is *smaller* than the bytes present silently ignores trailing data. This is benign for data integrity but means a device bug under-reporting count drops positions with no signal. Recommend logging a warning when `off < len(body)` after the loop (trailing unparsed bytes) so silent data loss is observable.
**Fix:** After the loop in `DecodeBatch`, surface trailing bytes:
```go
if off != len(body) {
    // trailing bytes beyond declared count: caller should log (possible device/codec drift)
}
```

### WR-04: `received_at` uses a per-row `time.Now().UTC()` captured in the TCP layer, but each batch position reuses one timestamp while raw uses another

**File:** `services/device-gateway/tcp/server.go:167`, `services/device-gateway/ingest/service.go:121,151`
**Issue:** `serverTime` is captured once in the TCP layer (`time.Now().UTC()` at line 167) and threaded through, which is correct and consistent. However, note `received_at` is the partition key and is `NOT NULL`. For a reassembled multi-packet message, `serverTime` is the receive time of the *completing* fragment, not of the data — acceptable, but combined with WR-02 it compounds the audit mismatch. No crash risk; flagged so the partition-key semantics for fragmented and batch messages are deliberate rather than incidental. Confirm `gps_time` (also written) can never be NULL/zero in a way that violates a CHECK or partition routing on tables that route on `gps_time`.
**Fix:** Document the `received_at` semantics for batch/fragment paths; add a test asserting partition routing for a far-past/far-future `gps_time` decoded from BCD.

### WR-05: `ErrAmbiguousDevice` sentinel is declared but unreachable / never returned

**File:** `services/device-gateway/ingest/service.go:21-22`, `services/device-gateway/ingest/repository.go:52-69`
**Issue:** `ErrAmbiguousDevice` is documented as a "defensive sentinel for the resolution contract," but `ResolveTenant` uses `GetDeviceBySerialAny` (`:one`), which returns at most one row by construction and maps only `pgx.ErrNoRows` → `ErrUnregisteredDevice`; nothing in the code path can ever return `ErrAmbiguousDevice`. The global `UNIQUE(serial)` constraint (migration 00007) does make multiplicity impossible at the DB layer, so the sentinel is genuinely dead. That is defensible as documentation, but a reviewer cannot distinguish "intentional defensive dead code" from "the multi-row guard was forgotten." If the constraint were ever dropped, `:one` would return the *first* arbitrary row (a silent cross-tenant resolution), not an error.
**Fix:** Either remove the unreachable sentinel, or convert `GetDeviceBySerialAny` to a `:many` query and explicitly reject `len(rows) > 1` with `ErrAmbiguousDevice`, so the defense is real rather than relying solely on the constraint.

### WR-06: TCP accept-loop goroutines are not tracked; shutdown does not wait for in-flight connections

**File:** `services/device-gateway/tcp/server.go:115-127`, `services/device-gateway/main.go:131-143`
**Issue:** `Serve` spawns `go s.handleConn(ctx, conn)` per connection but keeps no `sync.WaitGroup`. On shutdown the listener is closed and `Serve` returns, but in-flight `handleConn` goroutines (each possibly mid-`ingest.Handle`, i.e. mid-transaction) are not awaited. The HTTP server gets a 15s `srv.Shutdown` drain; the TCP path gets none — `main` proceeds to `pool.Close()` (deferred) while device transactions may still be running, which can abort in-flight commits and, worse, ACK decisions race the pool teardown. Each `handleConn` does honor `ctx.Err()` at the top of its loop, but a goroutine blocked in `ReadFrame` only unblocks via the read deadline (up to 180s) or a closed conn — the listener close does not close accepted conns.
**Fix:** Track connections in a `sync.WaitGroup`, close accepted conns on ctx cancel (keep a registry or set a short read deadline on shutdown), and have `Serve` wait for the group before returning so `main` can drain the TCP side before `pool.Close()`.

## Info

### IN-01: Captured `remoteAddr` is never persisted to `source_ip`

**File:** `services/device-gateway/tcp/server.go:167`, `services/device-gateway/ingest/normalize.go:175-187`
**Issue:** `remoteAddr` is passed into `Handle` and used only for logging; `rawParams` never sets `SourceIp`, so `device_raw_message.source_ip` is always NULL despite the column existing and the address being in hand. Forensic value (per-device source tracking) is lost.
**Fix:** Parse `remoteAddr` host into a `netip.Addr` and set `raw.SourceIp` in `rawParams`.

### IN-02: Parse-error path re-parses a header whose body still contains the checksum byte

**File:** `services/device-gateway/ingest/service.go:176-195`
**Issue:** `persistParseError` calls `ParseMessage(inner)` where `inner` still includes the trailing checksum byte (it was not stripped because the checksum failed). The comment correctly notes `ParseMessage` only reads header fields, so this is safe today — but it relies on `Message.Body` (which would include the stray checksum byte) never being used on this path. It currently isn't. Brittle if the path is extended.
**Fix:** Add a short comment at the use site, or slice off the last byte before re-parsing to keep `Body` semantically clean.

### IN-03: `copyPadded` ignores documented truncation behavior

**File:** `services/device-gateway/internal/jt808/encode.go:194-198`
**Issue:** The doc comment says `copyPadded` truncates when `s` is too long, but the body is just `copy(dst, s)` — which already truncates to `len(dst)`, so behavior is correct, yet the function adds nothing over an inline `copy`. Minor: it’s a one-line wrapper whose name suggests padding logic it does not perform (padding comes from the pre-zeroed `dst`).
**Fix:** Inline `copy(dst, s)` at call sites or rename to reflect it is a plain truncating copy.

### IN-04: `severity` selection comment vs. code can mislead on multi-bit alarms

**File:** `services/device-gateway/ingest/normalize.go:97-104`
**Issue:** The severity escalation `if severity == "" || (m.sev == "critical" && severity != "critical")` only ever promotes to "critical"; it never distinguishes among multiple "warning" bits, which matches intent, but the comment "severity is the highest set bit's severity (critical > warning)" implies an ordering that the two-level scheme doesn’t generalize. Fine for the current two-tier set; will need revisiting if a third tier is added.
**Fix:** Note in the comment that only the critical/warning two-tier promotion is implemented.

### IN-05: Magic numbers for status/alarm bits and TLV ids are defined but heading uses raw `float64(loc.Direction)`

**File:** `services/device-gateway/ingest/normalize.go:35`
**Issue:** `heading := float64(loc.Direction)` stores direction in whole degrees with no validation that the wire value is in `[0,360)`; a device emitting an out-of-range direction is persisted verbatim. Low risk (read-model consumers can clamp), but inconsistent with the otherwise-strict validation elsewhere.
**Fix:** Optionally clamp/validate heading to `[0,360)` or document that out-of-range headings are passed through.

---

_Reviewed: 2026-06-20_
_Reviewer: Claude (gsd-code-reviewer)_
_Depth: standard_
