---
phase: 8
slug: react-next-js-admin-portal
status: draft
nyquist_compliant: false
wave_0_complete: false
created: 2026-06-24
---

# Phase 8 — Validation Strategy

> Per-phase validation contract for feedback sampling during execution.

---

## Test Infrastructure

| Property | Value |
|----------|-------|
| **Framework** | vitest (unit/component) + Playwright (e2e/concurrent-isolation) for `apps/admin-portal`; `go test` for new admin-bff read endpoints |
| **Config file** | none — Wave 0 scaffolds `apps/admin-portal` (Next.js) + installs vitest/playwright |
| **Quick run command** | `pnpm --filter admin-portal test` (front); `go test ./services/admin-bff/...` (back) |
| **Full suite command** | `pnpm --filter admin-portal test && pnpm --filter admin-portal exec playwright test && go test ./...` |
| **Estimated runtime** | ~60 seconds |

---

## Sampling Rate

- **After every task commit:** Run the quick run command for the touched stack
- **After every plan wave:** Run the full suite command
- **Before `/gsd-verify-work`:** Full suite must be green
- **Max feedback latency:** 60 seconds

---

## Per-Task Verification Map

| Task ID | Plan | Wave | Requirement | Threat Ref | Secure Behavior | Test Type | Automated Command | File Exists | Status |
|---------|------|------|-------------|------------|-----------------|-----------|-------------------|-------------|--------|
| 8-01-01 | 01 | 1 | ADMIN-01 | — | OIDC login forwards user token only | e2e | `pnpm --filter admin-portal exec playwright test auth` | ❌ W0 | ⬜ pending |
| 8-0X-XX | — | — | ADMIN-06 | per-request leak | two-tenant concurrent SSR shows no cross-tenant rows | e2e | `pnpm --filter admin-portal exec playwright test isolation` | ❌ W0 | ⬜ pending |

*Status: ⬜ pending · ✅ green · ❌ red · ⚠️ flaky · Map finalized by planner per PLAN.md task IDs*

---

## Wave 0 Requirements

- [ ] `apps/admin-portal` Next.js scaffold + pnpm workspace wiring
- [ ] vitest config + first component test stub
- [ ] Playwright config + two-tenant concurrent-isolation e2e stub (ADMIN-06)
- [ ] admin-bff read-endpoint `go test` stubs for list/GET handlers

---

## Manual-Only Verifications

| Behavior | Requirement | Why Manual | Test Instructions |
|----------|-------------|------------|-------------------|
| Hi-Fi Prototype visual fidelity | ADMIN-01 | Pixel/UX match is subjective | Compare rendered screens against design/heitsi-hifi prototype |
| Real Zitadel token audience accepted by BFF | ADMIN-01 | Depends on live IdP client registration (Phase-6 A1/A2/A3 spike) | Log in with a real portal client; confirm a BFF call returns 200 |

*Component/isolation behaviors have automated verification; the above are inherently manual.*

---

## Validation Sign-Off

- [ ] All tasks have `<automated>` verify or Wave 0 dependencies
- [ ] Sampling continuity: no 3 consecutive tasks without automated verify
- [ ] Wave 0 covers all MISSING references
- [ ] No watch-mode flags
- [ ] Feedback latency < 60s
- [ ] `nyquist_compliant: true` set in frontmatter

**Approval:** pending
