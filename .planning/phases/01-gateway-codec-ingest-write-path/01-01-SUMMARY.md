---
phase: 01-gateway-codec-ingest-write-path
plan: 01
subsystem: api
tags: [jt808, codec, go, tcp-framing, bcd, golden-vectors, mc105]

# Dependency graph
requires:
  - phase: 00-foundation
    provides: device-gateway Go module, go.mod deps (testify, google/uuid), package conventions
provides:
  - "internal/jt808 byte-level codec: frame reader (MaxFrameLen + resync), escape/unescape, XOR checksum"
  - "header/version detection (2013 primary, 2019 structural) + ParseMessage"
  - "BCD phone + BCD-GMT+8->UTC time conversion (Asia/Shanghai)"
  - "decoders: 0x0100 register, 0x0102 auth, 0x0002 heartbeat, 0x0200 location, 0x0704 batch"
  - "reply encoders: 0x8001 general response, 0x8100 register response, 0x8000 ack"
  - "Codec / NewCodec() entry type + committed MC105 golden frame fixtures"
affects: [01-02, 01-03, 01-04, ingest-write-path, simulator]

# Tech tracking
tech-stack:
  added: []   # stdlib + already-vendored deps only (no new external packages)
  patterns:
    - "Manual bufio.Reader frame reader with discard-and-resync (NOT bufio.Scanner) for GW-06"
    - "Length-checked reads on every protocol field (V5 input validation)"
    - "Golden-vector tests from committed hex fixtures (no external file dependency)"
    - "Symmetric encode<->decode: replies framed via the same escape+checksum+flag path"

key-files:
  created:
    - services/device-gateway/internal/jt808/frame.go
    - services/device-gateway/internal/jt808/escape.go
    - services/device-gateway/internal/jt808/checksum.go
    - services/device-gateway/internal/jt808/bcd.go
    - services/device-gateway/internal/jt808/header.go
    - services/device-gateway/internal/jt808/decode.go
    - services/device-gateway/internal/jt808/encode.go
    - services/device-gateway/internal/jt808/codec.go
    - services/device-gateway/internal/jt808/testdata/golden_frames.go
  modified: []

key-decisions:
  - "0x0102 auth decoded generically as the body ASCII string; golden frame is bodyLen 10 / authCode '1147794261' (the actual captured value), correcting the plan's stated bodyLen 12 / '017026293159'"
  - "Additional-info TLVs parsed into a map[byte][]byte hook; AI/ADAS emission deferred this phase (path ready, nothing emitted)"
  - "Package-level Decode*/Encode* functions plus a thin Codec wrapper that binds Asia/Shanghai once"

patterns-established:
  - "GW-06 frame reader: manual bufio.Reader loop, MaxFrameLen 64 KiB, discard partial + unread flag to resync"
  - "Checksum (GW-04): XOR over UNESCAPED header+body; ErrChecksum on mismatch"
  - "BCD time (GW-10): time.ParseInLocation in Asia/Shanghai then .UTC(), never manual +8h"

requirements-completed: [GW-01, GW-04, GW-06, GW-09, GW-10]

# Metrics
duration: 18min
completed: 2026-06-20
status: complete
---

# Phase 1 Plan 01: Gateway JT/T 808 Codec Summary

**Fresh `internal/jt808` byte-level codec — manual bufio.Reader frame reader (MaxFrameLen+resync), XOR-over-unescaped checksum, 2013/2019 version detection, BCD-GMT+8→UTC, the 0x0100/0102/0002/0200/0704 decoders and 0x8001/8100/8000 reply encoders — all proven against committed real-MC105 golden frames.**

## Performance

- **Duration:** ~18 min
- **Tasks:** 3
- **Files created:** 9 source + 7 test = 16 files
- **Tests:** 33 passing under `go test -short`

## Accomplishments
- Manual `bufio.Reader` frame reader bounded by `MaxFrameLen` (64 KiB) that discards oversized partials and resyncs to the next `0x7e` — no `bufio.Scanner` anywhere (GW-06).
- XOR checksum verified over the UNESCAPED header+body; golden 0x0200 frame computes `0x90` and verifies; flipped-byte rejected; checksum-byte==0x7e escape case round-trips (GW-04).
- All five inbound message decoders proven against the captured MC105 golden vectors: 0x0200 location → lat 6753713 / lon 39068296 / alt 100 / dir 184 / speed 0 / status 0x000c0007 / time 2026-05-07T12:55:13Z, version 2013; 0x0100 register (terminalID "1702629"); 0x0102 auth; 0x0002 heartbeat; 0x0704 batch (count 5, consumes 255/255 via per-item length) (GW-01, GW-09).
- BCD GMT+8 → UTC via `Asia/Shanghai` `ParseInLocation` (GW-10).
- Reply encoders for 0x8001/0x8100/0x8000 produce framed wire messages that round-trip back through the decoder (encode↔decode symmetry, reused by the simulator in 01-03/01-04).

## Task Commits

Each task committed atomically (TDD: tests + implementation per task):

1. **Task 1: Frame reader, escape/unescape, XOR checksum** - `be56a07` (feat)
2. **Task 2: Header/version detect, BCD helpers, message decoders** - `f0235e6` (feat)
3. **Task 3: Reply encoders and Codec entry type** - `a1673d3` (feat)

## Exported Codec API (for downstream plans 01-03, 01-04)

Import path: `github.com/heitsi/heitsi/services/device-gateway/internal/jt808`

**Framing & constants**
- `const MaxFrameLen = 64 * 1024`
- `type FrameReader`, `func NewFrameReader(r io.Reader) *FrameReader`
- `(*FrameReader).ReadFrame() ([]byte, error)` — returns UNESCAPED inner bytes (no flags)
- Errors: `ErrFrameTooLong`, `ErrBadEscape`

**Codec entry type**
- `type Codec`, `func NewCodec() (*Codec, error)`
- `(*Codec).Decode(inner []byte) (*Message, error)` — verifies checksum then parses header; `ErrChecksum` on mismatch
- `(*Codec).Location() *time.Location`
- `(*Codec).EncodeGeneralResponse / EncodeRegisterResponse / EncodeGeneralAck`

**Header / message**
- `type Version` (`Version2013`, `Version2019`); `type Header`; `type Message{ Header; Body []byte }`
- `func ParseMessage(payload []byte) (*Message, error)`

**Decoders** (operate on `Message.Body`)
- `func DecodeLocation(body []byte) (*Location, error)` — `Location{ Alarm, Status, Latitude, Longitude, Altitude, Speed, Direction uint/int; GpsTime time.Time; AdditionalInfo map[byte][]byte }`
- `func DecodeRegister(body []byte) (*Register, error)`
- `func DecodeAuth(body []byte) (*Auth, error)`
- `func DecodeHeartbeat(body []byte) error`
- `func DecodeBatch(body []byte) (*Batch, error)` — `Batch{ Count int; Type byte; Items []Location }`
- Errors: `ErrChecksum`, `ErrShortHeader`, `ErrShortBody`, `ErrBatchOverrun`, `ErrBadBCD`

**Reply encoders** (return full 0x7e-framed wire bytes)
- `func EncodeGeneralResponse(phone string, serial, ackSerial, ackMsgID uint16, result byte) ([]byte, error)`
- `func EncodeRegisterResponse(phone string, serial, ackSerial uint16, result byte, authCode string) ([]byte, error)`
- `func EncodeGeneralAck(phone string, serial uint16) ([]byte, error)`

## Files Created/Modified
- `internal/jt808/frame.go` - Manual bufio.Reader frame reader, MaxFrameLen, discard+resync (GW-06)
- `internal/jt808/escape.go` - Package doc + escape/unescape on inner payload (0x7e↔0x7d02, 0x7d↔0x7d01)
- `internal/jt808/checksum.go` - verifyChecksum / computeChecksum (XOR over unescaped, GW-04)
- `internal/jt808/bcd.go` - BCD phone decode + bcdTimeToUTC via Asia/Shanghai (GW-10)
- `internal/jt808/header.go` - Version/fragment/body-length detect, phone+serial, ParseMessage (GW-01)
- `internal/jt808/decode.go` - 0x0100/0102/0002/0200/0704 decoders + TLV hook
- `internal/jt808/encode.go` - 0x8001/0x8100/0x8000 reply encoders (framed)
- `internal/jt808/codec.go` - Codec/NewCodec entry type, Decode (ErrChecksum), Encode* methods
- `internal/jt808/testdata/golden_frames.go` - Committed MC105 hex fixtures (no external dependency)
- `internal/jt808/*_test.go` (frame, escape, checksum, bcd, golden, encode, codec) - 33 unit/golden/property tests

## Decisions Made
- **0x0102 auth values follow ground truth, not the plan's must_have.** The plan stated 0x0102 auth as "bodyLen 12, authCode '017026293159'". The ACTUAL captured MC105 auth frame (`7e0102000a...`) is bodyLen 10 with authCode `"1147794261"` — the same code echoed in the verified 0x8100 register response (RESEARCH line 444). Per CLAUDE.md / key_reminders ("golden vectors are the ACTUAL captured frames"), `DecodeAuth` returns the body as an ASCII string of whatever length, and the golden test asserts `"1147794261"`. See Deviations (Rule 1).
- **TLV hook ready, AI emission deferred.** `DecodeLocation` exposes `Status`, `Alarm`, and an `AdditionalInfo map[byte][]byte`; no AI/ADAS rows are derived this phase (explicit phase assumption, CONTEXT Deferred Ideas).
- **Both a package-function API and a thin `Codec` wrapper** are exported so the ingest service can inject an explicit `Codec` (with a once-loaded location) while tests/simulator may call the package functions directly.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 1 - Bug] 0x0102 auth golden values corrected to match the captured frame**
- **Found during:** Task 2 (message decoders)
- **Issue:** The plan's must_have / behavior listed 0x0102 auth as "bodyLen 12" with authCode "017026293159". The real captured MC105 auth frame is bodyLen 10 with authCode "1147794261". Asserting the plan's stated value would have contradicted ground truth and the 0x8100 response in RESEARCH.
- **Fix:** `DecodeAuth` returns the entire body trimmed to an ASCII string (length-agnostic); `TestDecodeAuth0102Golden` asserts the actual `"1147794261"`. Documented in `testdata/golden_frames.go`.
- **Files modified:** internal/jt808/decode.go, internal/jt808/golden_test.go, internal/jt808/testdata/golden_frames.go
- **Verification:** `go test -short ./services/device-gateway/internal/jt808/...` green; value cross-checked against the captured frame and the 0x8100 echo.
- **Committed in:** f0235e6 (Task 2 commit)

**2. [Rule 2 - Missing Critical] Length-bounded TLV / batch parsing against forged input**
- **Found during:** Task 2 (location + batch decoders)
- **Issue:** Threat register T-01-03 requires every field read to be bounded so a truncated/forged body cannot cause a slice-bounds panic. The plan described the happy-path layouts but the mitigation must be present in code.
- **Fix:** `parseTLVs` stops on a truncated trailing item; `DecodeBatch` bounds each per-item length against the real body extent and returns `ErrBatchOverrun`; `DecodeLocation` rejects short bodies. Added `TestDecodeBatchRejectsTruncated` and `TestDecodeLocationRejectsShortBody`.
- **Files modified:** internal/jt808/decode.go, internal/jt808/golden_test.go
- **Verification:** new reject tests pass; no panics on truncated input.
- **Committed in:** f0235e6 (Task 2 commit)

---

**Total deviations:** 2 auto-fixed (1 bug correcting plan-vs-ground-truth, 1 missing-critical input validation per threat register)
**Impact on plan:** Both align the implementation with ground-truth golden vectors and the plan's own threat model. No scope creep; the codec surface matches the plan's `<output>` exactly.

## Issues Encountered
- The frame-reader resync after an oversized frame initially consumed the next frame's opening `0x7e`. Fixed `discardToFlag` to `UnreadByte` the flag so the subsequent `ReadFrame` treats it as the opening delimiter (covered by `TestFrameResyncAfterOversizedFrame`).

## Known Stubs
None. The `AdditionalInfo` TLV map and the `Alarm`/`Status` fields are deliberate decode hooks (populated from real frame bytes), not stubs; AI-event derivation is an explicitly deferred phase assumption, not a silent placeholder.

## User Setup Required
None - no external service configuration required. (Note for the Dockerfile step in a later plan: a scratch/distroless runtime image must blank-import `time/tzdata` so `LoadLocation("Asia/Shanghai")` works in-container — RESEARCH Environment Availability.)

## Next Phase Readiness
- Codec is compiling, fully unit-tested, and not yet wired into `main.go` (as planned).
- Plans 01-03 (ingest write-path) and 01-04 (simulator) can consume `jt808.Codec`, the `Decode*` functions, and the `Encode*` reply helpers directly.
- Open item carried forward (unchanged from RESEARCH): the AI/ADAS event source mapping (alarm-bit subset vs ADAS TLV) must be settled before the phase closes; the TLV hook is ready.

## Self-Check: PASSED
- All 9 source files + golden fixtures present on disk (verified).
- Commits be56a07, f0235e6, a1673d3 exist in git log (verified).
- `go build github.com/heitsi/heitsi/...` exit 0; `go vet` clean; `grep bufio.Scanner` (non-test) returns nothing; `go test -short` green (33 tests).

---
*Phase: 01-gateway-codec-ingest-write-path*
*Completed: 2026-06-20*
