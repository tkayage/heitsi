---
phase: 8
slug: react-next-js-admin-portal
status: approved
nyquist_compliant: true
wave_0_complete: true
created: 2026-06-24
---

# Phase 8 — Validation Strategy

> Per-phase validation contract for feedback sampling during execution.
> Finalized against the 5 committed PLANs (08-01..08-05, 15 tasks across 3 waves).

---

## Test Infrastructure

| Property | Value |
|----------|-------|
| **Framework** | vitest (front unit/component, `vitest run` — no watch) + `go test` (admin read endpoints + isolation). Playwright is an artifact/manual gate only, never an automated verify command. |
| **Config file** | none at start — Wave 1 (08-02 Task 1) scaffolds `apps/admin-portal` + pnpm workspace + vitest; 08-03 Task 1 adds `packages/ui` |
| **Quick run command** | `pnpm --filter admin-portal exec vitest run` (front); `go test ./api/ -run TestAdminRead -count=1` (back) |
| **Full suite command** | `cd services/device-gateway && go test ./... && cd /home/tonny/heitsi && pnpm --filter @heitsi/ui exec vitest run && pnpm --filter admin-portal exec vitest run && pnpm --filter admin-portal build` |
| **Estimated runtime** | ~60 seconds |

---

## Sampling Rate

- **After every task commit:** Run the touched stack's quick command (the task's `<automated>` verify)
- **After every plan wave:** Run the full suite command
- **Before `/gsd-verify-work`:** Full suite must be green
- **Max feedback latency:** 60 seconds

---

## Per-Task Verification Map

| Task ID | Plan | Wave | Requirement | Threat Ref | Secure Behavior | Test Type | Automated Command | File Exists | Status |
|---------|------|------|-------------|------------|-----------------|-----------|-------------------|-------------|--------|
| 8-01-01 | 01 | 1 | ADMIN-02,03,05 | T-08-01 | tenant_id-leading SELECT over gateway.* | unit/build | `cd services/device-gateway && sqlc generate && go build ./...` | ✅ W1 | ⬜ pending |
| 8-01-02 | 01 | 1 | ADMIN-02,03,05 | T-08-02/03 | read routes mounted admin-only; role gate | build/vet | `cd services/device-gateway && go build ./... && go vet ./api/` | ✅ W1 | ⬜ pending |
| 8-01-03 | 01 | 1 | ADMIN-02,03,05 | T-08-01 | two-tenant read shows no cross-tenant rows | go test | `cd services/device-gateway && go test ./api/ -run TestAdminRead -count=1` | ✅ W1 | ⬜ pending |
| 8-02-01 | 02 | 1 | ADMIN-01 | — | Next 15 scaffold + design system | build | `cd apps/admin-portal && pnpm install --frozen-lockfile && pnpm exec tsc --noEmit && pnpm build` | ❌ W0→W1 | ⬜ pending |
| 8-02-02 | 02 | 1 | ADMIN-06 | T-08-06/07 | request-scoped bffFetch, zero module token state | tsc/grep | `cd apps/admin-portal && pnpm exec tsc --noEmit && grep no-store/Bearer lib/bff.ts` | ✅ W1 | ⬜ pending |
| 8-02-03 | 02 | 1 | ADMIN-06 | T-08-06/07 | token-forward unit + two-tenant concurrent no-leak | vitest | `cd apps/admin-portal && pnpm exec vitest run lib/bff.test.ts lib/bff.concurrency.test.ts` | ✅ W1 | ⬜ pending |
| 8-03-01 | 03 | 2 | ADMIN-01 | — | shared @heitsi/ui kit, prop-driven, no admin assumptions | tsc/grep | `pnpm --filter @heitsi/ui exec tsc --noEmit` | ✅ W2 | ⬜ pending |
| 8-03-02 | 03 | 2 | ADMIN-01 | — | admin shell + theme toggle | build | `cd apps/admin-portal && pnpm exec tsc --noEmit && pnpm build` | ✅ W2 | ⬜ pending |
| 8-03-03 | 03 | 2 | ADMIN-01 | — | dashboard + kit render | vitest/build | `pnpm --filter @heitsi/ui exec vitest run src/kit.test.tsx` | ✅ W2 | ⬜ pending |
| 8-04-01 | 04 | 3 | ADMIN-02,05 | T-08-07 | server actions forward token; path/method/body | vitest | `pnpm exec vitest run lib/actions/customers.test.ts lib/actions/users.test.ts` | ✅ W3 | ⬜ pending |
| 8-04-02 | 04 | 3 | ADMIN-02 | — | customers RSC list/create/detail/deactivate | build | `cd apps/admin-portal && pnpm exec tsc --noEmit && pnpm build` | ✅ W3 | ⬜ pending |
| 8-04-03 | 04 | 3 | ADMIN-05 | — | users & roles RSC list/invite/role/remove | build | `cd apps/admin-portal && pnpm exec tsc --noEmit && pnpm build` | ✅ W3 | ⬜ pending |
| 8-05-01 | 05 | 3 | ADMIN-03,04 | T-08-07 | device-bind + subscription action unit tests | vitest | `pnpm exec vitest run lib/actions/devices.test.ts lib/actions/subscriptions.test.ts` | ✅ W3 | ⬜ pending |
| 8-05-02 | 05 | 3 | ADMIN-03 | — | fleets/vehicles/devices list screens | build | `cd apps/admin-portal && pnpm exec tsc --noEmit && pnpm build` | ✅ W3 | ⬜ pending |
| 8-05-03 | 05 | 3 | ADMIN-03,04 | — | device onboarding stepper + subscriptions + settings | build | `cd apps/admin-portal && pnpm exec tsc --noEmit && pnpm build` | ✅ W3 | ⬜ pending |

*Status: ⬜ pending · ✅ green · ❌ red · ⚠️ flaky. "File Exists" W0→W1 = scaffolded in the Wave-1 setup task before later waves consume it.*

---

## Wave 0 Requirements

Wave 0 work is folded into the Wave-1 setup tasks (no separate wave needed):
- [x] `apps/admin-portal` Next.js 15 scaffold + pnpm workspace + vitest — 08-02 Task 1
- [x] request-scoped `bffFetch` chokepoint test files (`lib/bff.test.ts`, `lib/bff.concurrency.test.ts`) — 08-02 Task 3
- [x] `packages/ui` shared kit + `src/kit.test.tsx` — 08-03 Task 1/3
- [x] admin read-endpoint Go isolation test (`TestAdminRead`) — 08-01 Task 3

Every Wave-3 screen's automated verify depends only on test files created in Wave 1 / Wave 2.

---

## Manual-Only Verifications

| Behavior | Requirement | Why Manual | Test Instructions |
|----------|-------------|------------|-------------------|
| Hi-Fi Prototype visual fidelity | ADMIN-01 | Pixel/UX match is subjective | Compare rendered screens against `design/heitsi-hifi/` prototype |
| Real Zitadel token `aud` accepted by BFF | ADMIN-01/06 | Depends on live IdP client registration (Phase-6 A1/A2/A3 spike) | Register portal confidential client; log in; confirm a real `bffFetch` returns 200 (audience match) |
| True concurrent-SSR no-leak (HTTP layer) | ADMIN-06 | Full Next.js SSR lifecycle needs a running server | Optional Playwright two-tenant E2E; the library-level `bff.concurrency.test.ts` is the accepted automated proof of the module-state failure mode |

*Component/isolation failure modes have automated verification; the above are inherently manual or deferred-by-design.*

---

## Validation Sign-Off

- [x] All tasks have `<automated>` verify or Wave 0 dependencies
- [x] Sampling continuity: no 3 consecutive tasks without automated verify
- [x] Wave 0 covers all MISSING references (folded into Wave-1 setup tasks)
- [x] No watch-mode flags (`vitest run`, not `vitest`)
- [x] Feedback latency < 60s
- [x] `nyquist_compliant: true` set in frontmatter

**Approval:** approved 2026-06-24
