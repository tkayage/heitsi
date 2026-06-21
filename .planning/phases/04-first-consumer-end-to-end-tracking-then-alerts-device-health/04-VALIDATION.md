---
phase: 4
slug: first-consumer-end-to-end-tracking-then-alerts-device-health
status: draft
nyquist_compliant: false
wave_0_complete: false
created: 2026-06-21
---

# Phase 4 — Validation Strategy

> Per-phase validation contract for feedback sampling during execution.

---

## Test Infrastructure

| Property | Value |
|----------|-------|
| **Framework** | go test (+ testcontainers-go: Postgres + NATS) |
| **Config file** | none — Wave 0 adds `testcontainers-go/modules/nats@v0.43.0` to go.mod |
| **Quick run command** | `go test ./...` (per affected service module) |
| **Full suite command** | `go build github.com/heitsi/heitsi/... && go test github.com/heitsi/heitsi/...` |
| **Estimated runtime** | ~depends (testcontainers spin-up) |

---

## Sampling Rate

- **After every task commit:** Run `go test ./...` for the touched module
- **After every plan wave:** Run the full suite
- **Before `/gsd-verify-work`:** Full suite must be green
- **Max feedback latency:** integration tests gate on container startup

---

## Per-Task Verification Map

*Planner fills this from RESEARCH.md's Validation Architecture section (per-requirement test commands, Wave 0 gaps).*

| Task ID | Plan | Wave | Requirement | Threat Ref | Secure Behavior | Test Type | Automated Command | File Exists | Status |
|---------|------|------|-------------|------------|-----------------|-----------|-------------------|-------------|--------|
| TBD | | | | | | | | | ⬜ pending |

---

## Wave 0 Requirements

- [ ] Add `github.com/testcontainers/testcontainers-go/modules/nats@v0.43.0` to go.mod (CDC-05 dedup proof needs a real NATS)

*Planner refines from RESEARCH.md.*

---

## Manual-Only Verifications

*Planner fills.*

---

## Validation Sign-Off

- [ ] All tasks have `<automated>` verify or Wave 0 dependencies
- [ ] Sampling continuity: no 3 consecutive tasks without automated verify
- [ ] Wave 0 covers all MISSING references
- [ ] No watch-mode flags
- [ ] Feedback latency acceptable
- [ ] `nyquist_compliant: true` set in frontmatter

**Approval:** pending
