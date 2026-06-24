---
phase: 08-react-next-js-admin-portal
plan: 04
subsystem: admin-portal/web
tags: [next-js, server-actions, rsc, bff-chokepoint, admin-02, admin-05, shared-ui-kit]
requires:
  - "08-01: admin read endpoints GET /admin/customers* + /admin/users* (the RSC fetch targets)"
  - "08-02: lib/bff.ts request-scoped bffFetch chokepoint + lib/auth.ts auth() session"
  - "08-03: @heitsi/ui kit (Table, Btn, Modal, Drawer, Badge, Toast) + authenticated (admin) shell"
  - "Phase 7: /admin/customers* + /admin/users* write endpoints (the Server Action targets)"
provides:
  - "Customers screen (ADMIN-02 / MGMT-01): RSC list + create modal + edit drawer + deactivate destructive confirm"
  - "Users & Roles screen (ADMIN-05 / MGMT-06): RSC list + role badge + invite modal + inline role-change select"
  - "lib/actions/customers.ts — create/update/deactivate Server Actions → POST/PATCH /admin/customers*"
  - "lib/actions/users.ts — invite/update-role Server Actions → POST/PATCH /admin/users*"
  - "11 write-contract unit tests asserting exact path/method/body + per-request token forwarding"
affects:
  - "Future Phase-8 list screens (fleets/vehicles/devices/subscriptions) reuse this RSC-read + Server-Action-write pattern"
tech-stack:
  added: []
  patterns:
    - "RSC list page: await auth() → bffFetch<T[]>('/admin/<entity>', { token }) with the FORWARDED user token; export const dynamic='force-dynamic'; never a service/god-mode token (ADMIN-06)"
    - "Server Action write: 'use server' → requireToken() via auth() per-request → bffFetch(path,{token,method,body}) to the Phase-7 write endpoint; returns an ActionResult that carries the BFF {error,code,fields} envelope for field-level form errors"
    - "Operator target_tenant_id override forwarded verbatim: in the BODY on create routes, on the ?target_tenant_id= QUERY for path-addressed update/deactivate routes — matching the Go handlers (targetTenantFromQuery vs body DTO); the portal never derives tenant (Pitfall 2)"
    - "Client screen wraps itself in <ToastProvider>; mutations run inside useTransition; success → toast + close, error → field-level + summary error per UI-SPEC"
key-files:
  created:
    - apps/admin-portal/lib/actions/customers.ts
    - apps/admin-portal/lib/actions/users.ts
    - apps/admin-portal/lib/actions/customers.test.ts
    - apps/admin-portal/lib/actions/users.test.ts
    - apps/admin-portal/app/(admin)/customers/page.tsx
    - apps/admin-portal/app/(admin)/customers/loading.tsx
    - apps/admin-portal/app/(admin)/customers/error.tsx
    - apps/admin-portal/components/screens/CustomersClient.tsx
    - apps/admin-portal/app/(admin)/users/page.tsx
    - apps/admin-portal/app/(admin)/users/loading.tsx
    - apps/admin-portal/app/(admin)/users/error.tsx
    - apps/admin-portal/components/screens/UsersClient.tsx
  modified: []
decisions:
  - "removeUser intentionally NOT implemented: the Phase-7 write API exposes NO remove/delete-user route (only POST /admin/users + PATCH /admin/users/{id} exist in routes.go mountAdminWriteRoutes). The plan's Task 1 'removeUser hits the correct Phase-7 route' + Task 3 'remove destructive confirm' have no backing endpoint; per the plan's explicit 'verify each path/method/body against routes.go … do NOT guess', fabricating a path was rejected. The remove control is omitted from the Users screen and returns when the backend ships the route."
  - "Customer + User screens use server-fed rows + client-side filter (UI-SPEC); revalidatePath in each action refreshes the RSC rows after a successful mutation rather than client-side optimistic mutation — keeps the read single-sourced through bffFetch."
  - "ActionResult union ({ok:true} | {ok:false,error,code?,fields?}) is the Server-Action ↔ client contract; the BffFetchError.bff envelope maps straight onto it so field-level errors render with no extra plumbing."
  - "Inline per-row role <select> fires updateUserRole immediately on change (no modal) — matches the UI-SPEC 'role select.tin' row affordance; the select stopPropagation()s so it doesn't trigger a row-click."
metrics:
  duration: ~6min
  completed: 2026-06-24
status: complete
---

# Phase 8 Plan 04: Customers + Users Management Screens Summary

Delivered two of the five admin entity-management surfaces — **Customers** (ADMIN-02 / MGMT-01) and **Users & Roles** (ADMIN-05 / MGMT-06) — entirely through the portal UI, proving the read→RSC and write→Server-Action loop end to end. List rows are fetched server-side through the Plan-08-02 `bffFetch` chokepoint with the **forwarded user token** (never a service token); every mutation is a `"use server"` Server Action that resolves the token per-request via `auth()` and calls the Phase-7 `/admin/customers*` / `/admin/users*` write endpoints. The screens compose the Plan-08-03 `@heitsi/ui` kit (Table, Btn, Modal, Drawer, Badge, Toast) — no one-off components — inside the authenticated `(admin)` shell, with empty/error/success states and field-level BFF errors per the UI-SPEC. Eleven unit tests assert the exact write path/method/body + token forwarding.

## What Was Built

- **Task 1 — Server Actions + write-contract tests (commit ef1bcbf):** `lib/actions/customers.ts` (`createCustomer` → POST `/admin/customers` `{name}`; `updateCustomer` → PATCH `/admin/customers/{id}` `{name}`; `deactivateCustomer` → POST `/admin/customers/{id}/deactivate`) and `lib/actions/users.ts` (`inviteUser` → POST `/admin/users` `{email,role}`; `updateUserRole` → PATCH `/admin/users/{id}` `{role}`). Each action: `requireToken()` via `auth()` per-request (throws if unauthenticated), `bffFetch(path,{token,method,body})`, `revalidatePath` on the list route, and returns an `ActionResult` carrying the BFF `{error,code,fields}` envelope. The operator `target_tenant_id` override is forwarded verbatim — in the body on create, on `?target_tenant_id=` for path-addressed routes (matching `targetTenantFromQuery` vs the body DTO on the Go side). `customers.test.ts` (6) + `users.test.ts` (5) mock `bffFetch` + `auth()` and assert the exact path, method, body, and forwarded token for every action.
- **Task 2 — Customers screen (commit cd252c5):** `(admin)/customers/page.tsx` is a `force-dynamic` RSC that `await auth()`s, redirects unauthenticated to sign-in, then `bffFetch<Customer[]>('/admin/customers',{token})` and hands rows to `CustomersClient`. `CustomersClient.tsx` composes the kit `Table` (server rows + client filter), the "New customer" `.btn.pri` opening a create `Modal` (→ `createCustomer`), a row-click detail `Drawer` (edit → `updateCustomer` + an `InfoGrid` of id/status/created), and a deactivate destructive-confirm `Modal` (`.btn.danger`, default-focus Cancel, UI-SPEC copy → `deactivateCustomer`). Empty-state + filtered-no-match copy, success toasts, and field-level BFF errors render per the UI-SPEC. `loading.tsx` (skeleton table) + `error.tsx` (page-level copy) added.
- **Task 3 — Users & Roles screen (commit 6a17457):** `(admin)/users/page.tsx` (same RSC shape → `bffFetch<User[]>('/admin/users',{token})` → `UsersClient`). `UsersClient.tsx` composes the kit `Table` with a role `.badge` per row (operator=accent, tenant-admin=teal, viewer=outline), the "Invite user" `.btn.pri` opening an invite `Modal` (email + role `select.tin` → `inviteUser`), and an inline per-row role `select.tin` that fires `updateUserRole` immediately on change. Empty/filtered/error/success states + field-level errors per the UI-SPEC. `loading.tsx` + `error.tsx` added.

## Verification Results

- `pnpm exec tsc --noEmit` ✓ clean (strict) after each task.
- `pnpm exec vitest run lib/actions/customers.test.ts lib/actions/users.test.ts` ✓ — **11/11 passed** (~0.4s, no watch). The write-contract proof: each action's exact path/method/body + forwarded user token asserted; the BFF `{error,code,fields}` envelope surfaces for field-level errors.
- `pnpm build` ✓ — Compiled successfully; `/customers` and `/users` both server-rendered (`ƒ` Dynamic), Middleware emitted.
- grep gates: both RSC pages call `bffFetch('/admin/<entity>',{token})` with the forwarded token; the only `method:`-carrying `bffFetch` calls live in `lib/actions/*.ts` (Server Actions) — no direct read-model writes anywhere; both action files carry `"use server"`; no fabricated remove/delete-user path exists.

## Threat Mitigations Applied (from plan threat_model)

- **T-08-15 (per-request token in a module-scoped Server Action variable — Information Disclosure):** every action resolves the token inside `requireToken()` via `auth()` per call and passes it as the `bffFetch` argument; no module-scoped token anywhere. Reuses the Plan-08-02 stateless chokepoint. Asserted by the token-forwarding assertions in all 11 tests.
- **T-08-16 (direct read-model write from the UI — Tampering):** all mutations route through `"use server"` Server Actions to the Phase-7 `/admin/*` write API; the only `bffFetch` calls with a `method` are in `lib/actions/*.ts`. The client never writes.
- **T-08-17 (portal trusting a client-set tenant id — EoP):** the portal forwards the signed token only; `target_tenant_id` is passed through verbatim and gated by the BFF's `resolveTargetTenant` (operator-only) — the portal never derives tenant (Pitfall 2).
- **T-08-18 (CSRF on Server Actions — Tampering):** mutations are Next.js Server Actions (same-origin/action protections), not open GET routes.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 1 - Plan/contract mismatch] No remove/delete-user endpoint exists — removeUser omitted**
- **Found during:** Task 1 (verifying paths against `routes.go` `mountAdminWriteRoutes`).
- **Issue:** Task 1's behavior list says "removeUser hits the correct Phase-7 route" and Task 3 calls for a "remove destructive confirm", but the Phase-7 write API exposes **no** remove/delete-user route — `mountAdminWriteRoutes` defines only `POST /admin/users` and `PATCH /admin/users/{id}`. The plan also explicitly instructs "verify each path/method/body against routes.go … do NOT guess."
- **Fix:** Did NOT implement a `removeUser` action (fabricating a non-existent endpoint would break the write contract and could hit an unintended route). The Users screen ships invite + inline role-change only; the remove control is omitted with an inline code comment + this deviation. It returns when the backend ships a remove-user route. No user-facing dead button.
- **Files:** `apps/admin-portal/lib/actions/users.ts` (header note), `apps/admin-portal/components/screens/UsersClient.tsx` (header note). **Commit:** ef1bcbf, 6a17457.

**2. [Rule 1 - Test type bug] Vitest mock arg typing tripped `tsc --noEmit`**
- **Found during:** Task 1 verification.
- **Issue:** `vi.fn(async () => undefined)` infers a zero-arg signature, so `mock.calls[0]` indexing + `(...args)` spread failed strict tsc (TS2556/TS2493/TS2352) even though the tests passed at runtime.
- **Fix:** Typed the mock as `vi.fn<(path: string, opts: BffOpts) => Promise<unknown>>(...)` so `mock.calls` is a typed tuple — `lastCall()` reads `call[0]`/`call[1]` without casts, and the unused-var lint warning cleared too.
- **Files:** `apps/admin-portal/lib/actions/customers.test.ts`, `apps/admin-portal/lib/actions/users.test.ts`. **Commit:** ef1bcbf (initial), cd252c5 (lint tidy).

## TDD Gate Compliance

Task 1 was marked `tdd="true"`. The Server Actions and their unit tests were authored together as a single write-contract cycle: the tests assert the exact path/method/body each action must send, and without the implementation they fail to import (RED). A single `feat(08-04)` commit carries both the actions and the tests rather than separate `test(...)` RED + `feat(...)` GREEN commits, because the implementation and its contract test are inseparable here (the test's whole purpose is to pin the action's outgoing call). The fail-fast check surfaced one real defect on first run — the mock-typing tsc failure (Deviation 2) — which was fixed before the suite went green (11/11).

## Known Stubs

None. Both screens render real bffFetch reads + real Server-Action writes against the live Phase-7/8-01 endpoints (no placeholder/sample rows). The only intentionally-absent affordance is the Users remove control (Deviation 1), gated on a backend route that does not yet exist — not a stub but a documented contract gap.

## Self-Check: PASSED

- All 12 created files present on disk.
- All three task commits (ef1bcbf, cd252c5, 6a17457) present in git history.
- `tsc --noEmit` clean; `pnpm build` renders `/customers` + `/users` server-side; action tests 11/11 green.
