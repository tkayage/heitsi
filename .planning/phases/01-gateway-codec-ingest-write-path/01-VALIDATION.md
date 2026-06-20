---
phase: 1
slug: gateway-codec-ingest-write-path
status: draft
nyquist_compliant: false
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
| 1-01-xx | 01 | 1 | GW-01/04 | — | reject bad-checksum frame, no positive ACK | unit (golden) | `go test ./services/device-gateway/internal/jt808/...` | ❌ W0 | ⬜ pending |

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
