---
phase: 08-react-next-js-admin-portal
verified: 2026-06-24T13:50:00Z
status: human_needed
score: 9/9 must-have truths verified
behavior_unverified: 0
overrides_applied: 0
human_verification:
  - test: "Register a confidential web-app client for apps/admin-portal in the same Zitadel instance as Phase 6 (redirect URI /api/auth/callback/zitadel), grant it the heitsi-bff project audience, log in through the portal, and confirm a real bffFetch returns 200 (the access-token aud is accepted by the BFF verifier)."
    expected: "Login completes; an authenticated RSC read (e.g. GET /admin/customers) returns 200, proving the portal's access-token audience matches OIDC_AUDIENCE."
    why_human: "Depends on live IdP client registration (Phase-6 A1/A2/A3 spike). The portal client is NOT yet registered in infrastructure/docker/zitadel/bootstrap.md (only the Phase-6 heitsi-bff client is documented), and tests/e2e/auth.spec.ts is skip/fixme pending live Zitadel. Login has not been exercised against a real IdP."
  - test: "Compare the rendered admin-portal screens (dashboard, customers, users, fleets, vehicles, devices, onboarding stepper, subscriptions, settings) against design/heitsi-hifi/ prototype."
    expected: "Screens match the Heitsi Hi-Fi Prototype visual/UX contract (layout, .hs classes, theme toggle, mono serials)."
    why_human: "Pixel/UX fidelity is subjective and cannot be verified programmatically."
  - test: "Optional belt-and-suspenders: a Playwright two-tenant E2E exercising the full Next.js SSR lifecycle (auth() -> RSC) to confirm no cross-tenant leak at the HTTP layer."
    expected: "Two concurrent authenticated SSR requests with different tenants' tokens never cross tenant data."
    why_human: "Full Next.js SSR lifecycle needs a running server. The library-level bff.concurrency.test.ts (Promise.all over the real bffFetch path) is the ACCEPTED automated gating proof of success criterion #3; this HTTP variant is deferred-by-design, NOT a gap."
---

# Phase 8: React (Next.js) Admin Portal Verification Report

**Phase Goal:** An operator can manage the entire customer/fleet/vehicle/device/subscription/user estate through a React (Next.js) admin portal that forwards the logged-in user's token and leaks no tenant state across concurrent SSR requests.
**Verified:** 2026-06-24T13:50:00Z
**Status:** human_needed
**Re-verification:** No — initial verification

## Goal Achievement

### Observable Truths

| # | Truth | Status | Evidence |
|---|-------|--------|----------|
| 1 | Admin BFF exposes tenant-scoped list+detail READ endpoints for customers/fleets/vehicles/devices/users on the admin route set only; cross-tenant 404; nil-safe empty arrays | ✓ VERIFIED | `mountAdminReadRoutes` mounts all 10 GET handlers (routes.go:130); `TestAdminRead` passes (go test green, 18s); handler uses `sqlc.New(tx).ListCustomers` with explicit TenantID under WithTenant (admin_read_handler.go:76) |
| 2 | Operator can list/create/edit/deactivate customers through the UI | ✓ VERIFIED | customers/page.tsx RSC reads `bffFetch('/admin/customers',{token})`; lib/actions/customers.ts has POST/PATCH/deactivate Server Actions matching backend routes; 6 unit tests pass |
| 3 | Operator/tenant-admin can list/invite/change-role users through the UI | ✓ VERIFIED | users/page.tsx RSC read; lib/actions/users.ts POST invite + PATCH role; 5 tests pass. (remove-user omitted — backend ships no route; see Deviations) |
| 4 | Operator can list/create/edit fleets and vehicles through the UI | ✓ VERIFIED | fleets/vehicles pages RSC reads; create+edit Server Actions match backend POST/PATCH. (delete omitted — backend ships no route; see Deviations) |
| 5 | Operator can register a device by serial and bind/unbind it to a vehicle via the Onboarding stepper | ✓ VERIFIED | OnboardClient.tsx 3-step stepper: serial entry (.tin.mono) -> registerDevice -> pick vehicle -> bindDevice; bind-conflict (409) copy at line 70; action paths POST /admin/devices, /{id}/bind, /{id}/unbind match routes.go; 9 device tests pass |
| 6 | Operator can assign/change a tenant's subscription plan; BFF emits CDC outbox, no direct read-model write | ✓ VERIFIED | subscriptions/page.tsx reads GET /entitlements (carries plan_code/display_name/status + 5 feature flags + limits — service.go:45-57); assignSubscription POSTs only to /admin/subscriptions; 4 tests pass |
| 7 | No module-scoped/global request state in server components or route handlers; two-tenant concurrent test proves no cross-tenant leak (ADMIN-06) | ✓ VERIFIED | bff.ts: token is a function argument, only module value is static ADMIN_BFF_URL string, no authed client/mutable header, cache:no-store, no X-Tenant-ID. Module-scope scan found zero request-state `let/var` (only test instrumentation). bff.concurrency.test.ts (Promise.all, 2 + 10 concurrent calls, asymmetric delays) passes — accepted automated gating proof |
| 8 | Server components/actions forward the user's session token to the BFF (never a god-mode service token) | ✓ VERIFIED | Every RSC page resolves token via `auth()` then `bffFetch(path,{token})`; every Server Action resolves token per-request via `auth()`; `Authorization: Bearer ${opts.token}` (bff.ts:62). No service-token/client_credentials usage anywhere (only prohibition comments) |
| 9 | The UI issues no direct read-model writes; every mutation is a Server Action calling the BFF write API | ✓ VERIFIED | All `method:`-carrying bffFetch calls live only in lib/actions/* (Server Actions); zero method-carrying calls in any page/screen. Subscriptions writes via POST /admin/subscriptions only |

**Score:** 9/9 truths verified (0 present, behavior-unverified)

### Required Artifacts

| Artifact | Expected | Status | Details |
|----------|----------|--------|---------|
| services/device-gateway/api/admin_read_handler.go | 5 list+detail read handlers over gateway.* | ✓ VERIFIED | exists, substantive, wired via mountAdminReadRoutes |
| services/device-gateway/api/admin_read_handler_test.go | Two-tenant isolation test | ✓ VERIFIED | TestAdminRead passes |
| apps/admin-portal/lib/bff.ts | Request-scoped chokepoint, zero module request state | ✓ VERIFIED | token=arg, no-store, no tenant header; imported by all pages+actions |
| apps/admin-portal/lib/auth.ts | Auth.js v5 Zitadel OIDC, persists access_token+expiry | ✓ VERIFIED | NextAuth Zitadel provider; jwt callback persists access_token (not id_token) + refresh |
| apps/admin-portal/lib/bff.concurrency.test.ts | Two-tenant no-leak test | ✓ VERIFIED | passes (2 tests) |
| pnpm-workspace.yaml | Workspace scoped to apps/* + packages/ui | ✓ VERIFIED | exists |
| packages/ui (index/AdminShell/Table + 12 primitives) | Shared prop-driven kit | ✓ VERIFIED | kit.test.tsx passes (6); imported via @heitsi/ui |
| apps/admin-portal/app/(admin)/layout.tsx | AdminShell + nav + ThemeToggle | ✓ VERIFIED | imports @heitsi/ui AdminShell |
| lib/actions/{customers,users,fleets,vehicles,devices,subscriptions}.ts | Server Actions to Phase-7 write endpoints | ✓ VERIFIED | all "use server", paths match routes.go |
| app/(admin)/* (11 routes) | RSC list/detail/onboard/subscriptions/settings screens | ✓ VERIFIED | build green, all 11 routes server-rendered on demand (dynamic) |

### Key Link Verification

| From | To | Via | Status | Details |
|------|----|-----|--------|---------|
| routes.go | admin_read_handler.go | mountAdminReadRoutes under RequireRole | ✓ WIRED | pattern found |
| admin_read_handler.go | sqlc admin_customer | sqlc.New(tx).ListCustomers + TenantID | ✓ WIRED | confirmed manually at admin_read_handler.go:76 (query-tool regex false-negative) |
| bff.ts | admin-bff | Bearer ${opts.token} + no-store | ✓ WIRED | confirmed manually at bff.ts:62 (query-tool regex false-negative) |
| route.ts | lib/auth.ts | re-export GET/POST from @/lib/auth | ✓ WIRED | confirmed: `import { handlers } from "@/lib/auth"; export const { GET, POST } = handlers` |
| (admin)/layout.tsx | @heitsi/ui AdminShell | import shared package | ✓ WIRED | pattern found |
| customers/page.tsx | GET /admin/customers | RSC auth()->bffFetch | ✓ WIRED | pattern found |
| lib/actions/customers.ts | POST /admin/customers | method:"POST" forward token | ✓ WIRED | confirmed manually at customers.ts:75 (query-tool regex false-negative) |
| lib/actions/devices.ts | POST /admin/devices/{id}/bind | forward token | ✓ WIRED | pattern found |
| subscriptions/page.tsx | GET /entitlements + POST /admin/subscriptions | RSC read + action write | ✓ WIRED | pattern found |

*Note: 4 key-links reported `verified:false` by `verify.key-links` due to regex-escaping artifacts in the matcher (escaped `\\.`, `\\$\\{`). Each was manually confirmed present in source — all real wiring.*

### Behavioral Spot-Checks

| Behavior | Command | Result | Status |
|----------|---------|--------|--------|
| Admin read isolation | `go test ./api/ -run TestAdminRead -count=1` | ok 18.169s | ✓ PASS |
| Front unit + concurrency suite | `pnpm --filter admin-portal exec vitest run` | 32/32 passed (incl. 2 concurrency no-leak) | ✓ PASS |
| UI kit render | `pnpm --filter @heitsi/ui exec vitest run` | 6/6 passed | ✓ PASS |
| Portal production build | `pnpm --filter admin-portal build` | Compiled successfully; 11 routes all ƒ (dynamic, server-rendered on demand) | ✓ PASS |

### Requirements Coverage

| Requirement | Source Plan | Description | Status | Evidence |
|-------------|------------|-------------|--------|----------|
| ADMIN-01 | 08-02/03 | Next.js admin portal, server-side OIDC login, talks to admin-bff | ✓ SATISFIED (login = human-needed) | Auth.js v5 Zitadel config + AdminShell + build green; live-IdP audience check pending |
| ADMIN-02 | 08-04 | Manage customers/tenants UI | ✓ SATISFIED | list/create/edit/deactivate all wired + tested |
| ADMIN-03 | 08-05 | Manage fleets/vehicles/devices UI (incl serial bind) | ✓ SATISFIED | create/edit + onboarding stepper register+bind wired + tested |
| ADMIN-04 | 08-05 | Manage subscriptions/plan assignment UI | ✓ SATISFIED | /entitlements read + assign-plan POST wired + tested |
| ADMIN-05 | 08-04 | Manage users/roles UI | ✓ SATISFIED | list/invite/role-change wired + tested |
| ADMIN-06 | 08-02 | No module request state; user token forwarded; two-tenant concurrent no-leak | ✓ SATISFIED | clean chokepoint + passing concurrency gate + token forwarding |

### Anti-Patterns Found

| File | Line | Pattern | Severity | Impact |
|------|------|---------|----------|--------|
| app/(admin)/page.tsx | 4-20 | Dashboard KPI `—` + sample ACTIVITY rows | ℹ️ Info | Non-blocking. Dashboard aggregate is explicitly Phase-13 (DASH) scope, not a Phase-8 success criterion. Layout/components are real (not a stub); honestly documented. The success-criteria entity screens all use real bffFetch reads. |

*No debt markers (TBD/FIXME/XXX) in any phase-modified source. No god-mode/service-token usage. No direct read-model writes from the UI.*

### Documented Deviations (verified real and acceptable)

| Deviation | Real? | Acceptable? | Evidence |
|-----------|-------|-------------|----------|
| `removeUser` (08-04) NOT built | ✓ Real | ✓ Acceptable | `mountAdminWriteRoutes` (routes.go) defines only POST /admin/users + PATCH /admin/users/{id} — no delete/remove route. Upstream Phase-7 backend-contract gap surfaced honestly; no dead button shipped. |
| `deleteFleet`/`deleteVehicle` (08-05) NOT built | ✓ Real | ✓ Acceptable | Backend defines only POST create + PATCH update for fleets/vehicles. Same backend-contract gap; no dead buttons. |
| Subscriptions reads GET /entitlements (no GET /admin/subscriptions) | ✓ Real | ✓ Acceptable | /entitlements (service.go:45-57) carries every rendered field: plan_code, display_name, status, 5 feature flags, 4 limits. Write stays POST /admin/subscriptions. |
| Vehicle badge shows fleet-assignment, not device-bind | ✓ Real | ✓ Acceptable | GET /admin/vehicles returns no device linkage; bind lives on Devices+Onboarding. Read-model gap documented, not fabricated. |
| True HTTP/Playwright concurrent-SSR no-leak deferred | ✓ Real | ✓ By design | Library-level bff.concurrency.test.ts is the accepted automated gating proof for ADMIN-06; HTTP variant is belt-and-suspenders (human_verification item 3). |

### Human Verification Required

1. **Live Zitadel portal-client audience check** — Register the portal as a confidential web client, grant it the heitsi-bff audience, log in, and confirm a real bffFetch returns 200. The portal client is not yet in `bootstrap.md` (only Phase-6 heitsi-bff), and the e2e auth test is skip/fixme — login has not been exercised against a real IdP.
2. **Hi-Fi Prototype visual fidelity** — Compare rendered screens against `design/heitsi-hifi/`. Subjective; cannot be verified programmatically.
3. **Optional Playwright two-tenant SSR E2E** — Belt-and-suspenders for the HTTP-layer no-leak; deferred-by-design (the library-level concurrency test is the accepted automated proof).

### Gaps Summary

No blocking gaps. All four success criteria are satisfied in the codebase: the portal is built and wired (SC#1 — pending only the live-IdP login exercise and visual sign-off), every entity is manageable through real RSC-read/Server-Action-write loops (SC#2 — delete affordances absent only where Phase-7 ships no backing route, an upstream contract gap surfaced honestly, not a silent portal gap), the bffFetch chokepoint holds zero module request state with a passing two-tenant concurrency no-leak gate (SC#3), and every call forwards the user's `auth()`-resolved token with no god-mode token and no direct read-model writes (SC#4). All four test suites and the production build are green at HEAD.

The phase moves to `human_needed` solely because three verification items are inherently manual or live-IdP-dependent: the real Zitadel token-audience login check, Hi-Fi visual fidelity, and the optional HTTP-layer concurrent-SSR E2E. None is a code gap.

---

_Verified: 2026-06-24T13:50:00Z_
_Verifier: Claude (gsd-verifier)_
