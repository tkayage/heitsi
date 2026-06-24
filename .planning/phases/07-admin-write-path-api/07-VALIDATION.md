---
phase: 7
slug: admin-write-path-api
status: approved
nyquist_compliant: true
wave_0_complete: false
created: 2026-06-24
---

# Phase 7 — Validation Strategy

> Per-phase validation contract for feedback sampling during execution.

---

## Test Infrastructure

| Property | Value |
|----------|-------|
| **Framework** | go test (stdlib) + testify + testcontainers-go (Postgres) |
| **Config file** | none — Go modules; integration tests gate on Docker availability |
| **Quick run command** | `go test ./api/... ./db/...` |
| **Full suite command** | `go test ./...` |
| **Estimated runtime** | ~60–180 seconds (testcontainers spin-up dominates) |

---

## Sampling Rate

- **After every task commit:** Run `go test ./api/... ./db/...`
- **After every plan wave:** Run `go test ./...`
- **Before `/gsd-verify-work`:** Full suite must be green
- **Max feedback latency:** 180 seconds

---

## Per-Task Verification Map

| Task ID | Plan | Wave | Requirement | Threat Ref | Secure Behavior | Test Type | Automated Command | File Exists | Status |
|---------|------|------|-------------|------------|-----------------|-----------|-------------------|-------------|--------|
| TBD | — | 0 | MGMT-01..07 | T-07-RLS | Cross-tenant write rejected by DB (RLS WITH CHECK) | integration | `go test ./api/... -run RLS` | ❌ W0 | ⬜ pending |

*Per-task rows are populated by the planner/executor as plans land. Status: ⬜ pending · ✅ green · ❌ red · ⚠️ flaky*

---

## Wave 0 Requirements

- [ ] Verify FORCE RLS on `gateway.users` does not break Phase 6 JIT provisioning (`api/oidc_authenticator.go` upsert path) — highest-risk landmine from RESEARCH.md
- [ ] Cross-tenant-rejection integration test harness (testcontainers Postgres + `heitsi_app` non-owner role)
- [ ] Outbox-emission assertion fixture for subscription assignment

*Existing testcontainers infrastructure covers most phase requirements; Wave 0 adds the RLS/JIT verification and the cross-tenant rejection harness.*

---

## Manual-Only Verifications

| Behavior | Requirement | Why Manual | Test Instructions |
|----------|-------------|------------|-------------------|
| Registered+bound device telemetry surfaces in tracking end-to-end | MGMT-02 | Requires a real/simulated MC105 frame through the full pipeline | Bind serial via admin API, drive a frame, assert vehicle appears in tracking read model |

*All other phase behaviors have automated verification.*

---

## Validation Sign-Off

- [ ] All tasks have `<automated>` verify or Wave 0 dependencies
- [ ] Sampling continuity: no 3 consecutive tasks without automated verify
- [ ] Wave 0 covers all MISSING references
- [ ] No watch-mode flags
- [ ] Feedback latency < 180s
- [ ] `nyquist_compliant: true` set in frontmatter

**Approval:** pending
