---
phase: 5
slug: commands-subscription-notifications-bffs
status: draft
nyquist_compliant: false
wave_0_complete: false
created: 2026-06-21
---

# Phase 5 — Validation Strategy

> Per-phase validation contract for feedback sampling during execution.

---

## Test Infrastructure

| Property | Value |
|----------|-------|
| **Framework** | go test (+ testcontainers-go: Postgres + NATS) |
| **Config file** | none — reuses Phase-4 testsupport (Postgres + NATS helpers) |
| **Quick run command** | `go test -short ./...` (touched module) |
| **Full suite command** | `go build github.com/heitsi/heitsi/... && go test github.com/heitsi/heitsi/...` |
| **Estimated runtime** | ~depends (testcontainers spin-up) |

---

## Sampling Rate

- **After every task commit:** `go test -short ./...` for the touched package
- **After every plan wave:** full suite
- **Before `/gsd-verify-work`:** full suite green
- **Max feedback latency:** integration tests gate on container startup

---

## Per-Task Verification Map

*Planner fills from RESEARCH.md §Validation Architecture (per-requirement test commands + Wave 0).*

| Task ID | Plan | Wave | Requirement | Threat Ref | Secure Behavior | Test Type | Automated Command | File Exists | Status |
|---------|------|------|-------------|------------|-----------------|-----------|-------------------|-------------|--------|
| TBD | | | | | | | | | ⬜ pending |

---

## Wave 0 Requirements

- [ ] go-mail (SMTP) + twilio-go behind a config-gated Sender interface; dev LOG sender default (no creds)
- [ ] command-dispatch no-double-dispatch test (two concurrent claimers, FOR UPDATE SKIP LOCKED)
- [ ] notification dedup test (deliver twice = one send, UNIQUE(tenant_id, alert_id, channel))

*Planner refines.*

---

## Manual-Only Verifications

*Planner fills.*

---

## Validation Sign-Off

- [ ] All tasks have `<automated>` verify or Wave 0 dependencies
- [ ] Sampling continuity: no 3 consecutive tasks without automated verify
- [ ] Wave 0 covers all MISSING references
- [ ] No watch-mode flags
- [ ] `nyquist_compliant: true` set in frontmatter

**Approval:** pending
