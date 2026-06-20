---
phase: 02
slug: gateway-state-sessions
status: draft
nyquist_compliant: false
wave_0_complete: false
created: 2026-06-20
---

# Phase 02 — Validation Strategy

> Per-phase validation contract for feedback sampling during execution.

---

## Test Infrastructure

| Property | Value |
|----------|-------|
| **Framework** | go test (stdlib) + testcontainers-go (Postgres) + testify |
| **Config file** | none — per-module `go test`; testcontainers spins ephemeral Postgres |
| **Quick run command** | `go test ./services/device-gateway/...` |
| **Full suite command** | `go test github.com/heitsi/heitsi/...` |
| **Estimated runtime** | ~60–120 seconds (testcontainers Postgres startup dominates) |

---

## Sampling Rate

- **After every task commit:** Run `go test ./services/device-gateway/session/...`
- **After every plan wave:** Run `go test github.com/heitsi/heitsi/...`
- **Before `/gsd-verify-work`:** Full suite must be green
- **Max feedback latency:** 120 seconds

---

## Per-Task Verification Map

| Task ID | Plan | Wave | Requirement | Threat Ref | Secure Behavior | Test Type | Automated Command | File Exists | Status |
|---------|------|------|-------------|------------|-----------------|-----------|-------------------|-------------|--------|
| 02-01-01 | 01 | 1 | GW-07 | — | session writes are tenant-scoped via WithTenant | integration | `go test ./services/device-gateway/session/...` | ❌ W0 | ⬜ pending |

*The planner populates the full per-task map. Status: ⬜ pending · ✅ green · ❌ red · ⚠️ flaky*

---

## Wave 0 Requirements

- [ ] `services/device-gateway/session/*_test.go` — testcontainers proofs: (1) restart → no false offline, (2) two-instance rediscoverable routing, (3) idempotent sweep
- [ ] Reuse existing testcontainers Postgres harness from Phase 0/1 (do not re-scaffold)

*Existing testcontainers + testify infrastructure from Phase 0/1 covers the framework; new test files are session-specific.*

---

## Manual-Only Verifications

| Behavior | Requirement | Why Manual | Test Instructions |
|----------|-------------|------------|-------------------|
| *(none)* | | | |

*All phase behaviors target automated verification via testcontainers (restart-safety simulated by re-instantiating the session service against the same Postgres container).*

---

## Validation Sign-Off

- [ ] All tasks have `<automated>` verify or Wave 0 dependencies
- [ ] Sampling continuity: no 3 consecutive tasks without automated verify
- [ ] Wave 0 covers all MISSING references
- [ ] No watch-mode flags
- [ ] Feedback latency < 120s
- [ ] `nyquist_compliant: true` set in frontmatter

**Approval:** pending
