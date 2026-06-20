---
phase: 1
slug: gateway-codec-ingest-write-path
status: planned
nyquist_compliant: true
wave_0_complete: false
created: 2026-06-20
---

# Phase 1 — Validation Strategy

> Per-phase validation contract for feedback sampling during execution.
> Sample points + property edges derived from 01-RESEARCH.md "## Validation Architecture".

---

## Test Infrastructure

| Property | Value |
|----------|-------|
| **Framework** | `go test` (testify assertions; testcontainers-go for integration) |
| **Config file** | none — uses existing `internal/testsupport` pg16+pg_partman harness |
| **Quick run command** | `go test ./services/device-gateway/internal/jt808/... ./services/device-gateway/ingest/...` |
| **Full suite command** | `go test github.com/heitsi/heitsi/...` |
| **Estimated runtime** | ~5s unit (codec) · ~60–120s integration (testcontainers Postgres) |

---

## Sampling Rate

- **After every task commit:** Run the quick command for the package touched.
- **After every plan wave:** Run the full suite.
- **Before `/gsd-verify-work`:** Full suite green, including the real-TCP integration test.
- **Max feedback latency:** ~5s for codec unit tests; ~120s when integration runs.

---

## Per-Task Verification Map

> Filled by the planner per task. Golden vectors come from the captured MC105 frames
> (`/home/tonny/jt808-server-go/logs/jt808-server-go.log`).

| Task ID | Plan | Wave | Requirement | Threat Ref | Secure Behavior | Test Type | Automated Command | File Exists | Status |
|---------|------|------|-------------|------------|-----------------|-----------|-------------------|-------------|--------|
| 01-01-T1 | 01 | 1 | GW-06/04 | T-01-01/02 | bound oversized stream; reject bad-checksum (XOR over unescaped) | unit + property | `go test -short ./services/device-gateway/internal/jt808/... -run 'TestFrame\|TestEscape\|TestChecksum'` | ❌ W0 | ⬜ pending |
| 01-01-T2 | 01 | 1 | GW-01/09/10 | T-01-03/04 | length-checked decode; GMT+8→UTC; golden values | unit (golden) | `go test -short ./services/device-gateway/internal/jt808/... -run 'TestDecode\|TestBCD\|TestHeader\|Golden'` | ❌ W0 | ⬜ pending |
| 01-01-T3 | 01 | 1 | GW-08/01 | — | reply encode↔decode round-trip | unit | `go test -short ./services/device-gateway/internal/jt808/...` | ❌ W0 | ⬜ pending |
| 01-02-T1 | 02 | 1 | GW-02 | T-01-05 | global UNIQUE(serial); reversible migration | integration (container) | `go test ./services/device-gateway/internal/schema_test/... -run 'TestDeviceSerial'` | ❌ W0 | ⬜ pending |
| 01-02-T2 | 02 | 1 | GW-02/03 | T-01-06/07 | parameterized inserts; non-tenant-scoped lookup | build (sqlc gen) | `cd services/device-gateway && sqlc generate && cd ../.. && go build github.com/heitsi/heitsi/...` | ❌ W0 | ⬜ pending |
| 01-03-T1 | 03 | 2 | GW-02/03/10 | T-01-08/09 | one-tx raw+position via WithTenant; reject unregistered | unit | `go test -short ./services/device-gateway/ingest/...` | ❌ W0 | ⬜ pending |
| 01-03-T2 | 03 | 2 | SIM-01/08 | T-01-10 | read deadline; MaxFrameLen reader; alongside HTTP | build + vet | `go build github.com/heitsi/heitsi/... && go vet ./services/device-gateway/tcp/... ./services/device-gateway/cmd/simulator/...` | ❌ W0 | ⬜ pending |
| 01-03-T3 | 03 | 2 | GW-02/03/08, SIM-01 | T-01-11 | 1 raw + 1 position in one tx then ACK (criterion 1) | integration (container, real TCP) | `go test ./services/device-gateway/ingest/... -run TestIngestEndToEnd` | ❌ W0 | ⬜ pending |
| 01-04-T1 | 04 | 3 | GW-05 | T-01-13 | bounded + TTL reassembly; no leak | unit | `go test -short ./services/device-gateway/ingest/... -run 'TestReassembl'` | ❌ W0 | ⬜ pending |
| 01-04-T2 | 04 | 3 | GW-03, SIM-02 | T-01-14 | batch→N rows; alarm/status; zero AI (deferred) | unit | `go test -short ./services/device-gateway/ingest/... -run 'TestNormalize\|TestBatch\|TestAlarm\|TestStatus'` | ❌ W0 | ⬜ pending |
| 01-04-T3 | 04 | 3 | GW-06/03, crit.5 | T-01-12/15 | bounded malformed stream over TCP; bad-checksum raw parse-error | integration (real TCP) | `go test ./services/device-gateway/tcp/... -run TestFrameReaderBoundedOverTCP && go test ./services/device-gateway/ingest/... -run TestIngestSequenceEndToEnd` | ❌ W0 | ⬜ pending |

---

## Sample Points (golden vectors — known-good decodes)

- **0x0200 location** `7e0200002e017026293159015c…205513…907e` → lat `6753713`, lon `39068296`, alt `100`, dir `184`, speed `0`, time `2026-05-07T12:55:13Z`, checksum `0x90` verifies.
- **0x0100 register**, **0x0102 auth**, **0x0002 heartbeat**, **0x0704 batch** (5 items, 255/255 bytes) — additional vectors from the same capture.

## Property Edges (non-inferable — need property/held-out tests)

- **Escape roundtrip:** `escape(unescape(x)) == x` for all byte payloads incl. `0x7e`/`0x7d`.
- **Checksum invariance:** XOR over the UNESCAPED header+body; covers the checksum-byte-`0x7e` case.
- **Reassembly:** out-of-order / dropped multi-packet groups reassemble or evict on TTL — no panic, bounded memory.
- **MaxFrameLen bound:** a stream that never sends a closing `0x7e` is bounded and the reader resyncs to the next frame (NOT a permanent `bufio.Scanner` halt).

---

## Wave 0 Requirements

- [ ] `services/device-gateway/internal/jt808/*_test.go` — golden-vector + property stubs for GW-01/04/05/06.
- [ ] `services/device-gateway/ingest/*_test.go` — single-tx raw+normalized write-path stubs for GW-02/03/08.
- [ ] Integration test harness reusing `internal/testsupport` (no new framework install).

---

## Manual-Only Verifications

| Behavior | Requirement | Why Manual | Test Instructions |
|----------|-------------|------------|-------------------|
| (none expected — simulator + testcontainers automate the device→DB path) | GW-09 | — | covered by golden-vector + integration tests |

*Target: all phase behaviors have automated verification.*

---

## Validation Sign-Off

- [ ] All tasks have `<automated>` verify or Wave 0 dependencies
- [ ] Sampling continuity: no 3 consecutive tasks without automated verify
- [ ] Wave 0 covers all MISSING references
- [ ] No watch-mode flags
- [ ] Feedback latency acceptable (codec <5s)
- [ ] `nyquist_compliant: true` set in frontmatter

**Approval:** pending
