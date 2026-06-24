---
phase: 08-react-next-js-admin-portal
plan: 05
subsystem: admin-portal/web
tags: [next-js, server-actions, rsc, device-onboarding, serial-bind, subscriptions, entitlements, settings, admin-03, admin-04]
requires:
  - "08-01: admin read endpoints GET /admin/{fleets,vehicles,devices} + /entitlements (the RSC fetch targets)"
  - "08-02: lib/bff.ts request-scoped bffFetch chokepoint + lib/auth.ts auth() session"
  - "08-03: @heitsi/ui kit (Table, Btn, Modal, Drawer, Badge, Toast, ThemeToggle) + authenticated (admin) shell"
  - "08-04: the RSC-read + Server-Action-write screen pattern (CustomersClient/customers.ts) reused for consistency"
  - "Phase 7: /admin/{fleets,vehicles,devices}* + /admin/subscriptions write endpoints (the Server Action targets)"
provides:
  - "Fleets screen (ADMIN-03 / MGMT-02): RSC list + create modal + edit drawer"
  - "Vehicles screen (ADMIN-03 / MGMT-03): RSC list + fleet-assignment badge + create/edit drawer"
  - "Devices screen (ADMIN-03 / MGMT-04): RSC list (mono serials) + register modal + bind/unbind drawer + deactivate"
  - "Device Onboarding stepper (ADMIN-03 / MGMT-04): serial register → vehicle bind — THE MC105→tracking link"
  - "Subscriptions screen (ADMIN-04 / MGMT-05): /entitlements read (current plan + entitlement badges + limits) + assign-plan modal"
  - "Settings form: kit ThemeToggle ([data-theme]) + local preference toggles + Save changes"
  - "lib/actions/{fleets,vehicles,devices,subscriptions}.ts — Server Actions to the Phase-7 write API"
  - "13 write-contract unit tests (devices 9, subscriptions 4) asserting exact path/method/body + token forwarding"
affects:
  - "Completes the Phase-8 admin entity-management surface (ADMIN-01..05 now all built); Phase-9 customer portal reuses the same kit + pattern"
tech-stack:
  added: []
  patterns:
    - "RSC list page: await auth() → bffFetch<T[]>('/admin/<entity>', { token }) with the FORWARDED user token; export const dynamic='force-dynamic'; never a service/god-mode token (ADMIN-06)"
    - "Multi-read RSC: the devices + onboard pages Promise.all([bffFetch /admin/devices, bffFetch /admin/vehicles]) with the SAME forwarded token to populate the bind targets"
    - "Server Action write: 'use server' → requireToken() via auth() per-request → bffFetch(path,{token,method,body}) to the Phase-7 endpoint; returns an ActionResult carrying the BFF {error,code,fields} envelope"
    - "registerDevice returns the new device id (RegisterResult) so the onboarding stepper carries it into the bind step without a re-fetch"
    - "bind/unbind/deactivate operator override rides ?target_tenant_id= (query) — matching targetTenantFromQuery on the Go side; register/subscription override rides the body DTO"
    - "Subscriptions DISPLAY reads /entitlements (no GET /admin/subscriptions exists by design); WRITE stays POST /admin/subscriptions; the portal never writes the read model"
    - "Stepper composed from canonical .tabs/.progress/.field classes (no kit Tabs/Progress component exists) + kit Btn/Badge/Toast"
key-files:
  created:
    - apps/admin-portal/lib/actions/fleets.ts
    - apps/admin-portal/lib/actions/vehicles.ts
    - apps/admin-portal/lib/actions/devices.ts
    - apps/admin-portal/lib/actions/subscriptions.ts
    - apps/admin-portal/lib/actions/devices.test.ts
    - apps/admin-portal/lib/actions/subscriptions.test.ts
    - apps/admin-portal/app/(admin)/fleets/page.tsx
    - apps/admin-portal/app/(admin)/vehicles/page.tsx
    - apps/admin-portal/app/(admin)/devices/page.tsx
    - apps/admin-portal/app/(admin)/devices/onboard/page.tsx
    - apps/admin-portal/app/(admin)/subscriptions/page.tsx
    - apps/admin-portal/app/(admin)/settings/page.tsx
    - apps/admin-portal/components/screens/FleetsClient.tsx
    - apps/admin-portal/components/screens/VehiclesClient.tsx
    - apps/admin-portal/components/screens/DevicesClient.tsx
    - apps/admin-portal/components/screens/OnboardClient.tsx
    - apps/admin-portal/components/screens/SubscriptionsClient.tsx
    - apps/admin-portal/components/screens/SettingsClient.tsx
  modified: []
decisions:
  - "deleteFleet / deleteVehicle NOT implemented: the Phase-7 write API exposes NO delete/deactivate route for fleets or vehicles (mountAdminWriteRoutes defines only POST create + PATCH update). The UI-SPEC lists delete-fleet/delete-vehicle destructive confirms, but per the plan's explicit 'verify each path/method/body against routes.go … do NOT guess' (and the 08-04 removeUser precedent), fabricating a non-existent endpoint was rejected. The destructive affordances are omitted (no dead buttons) and return when the backend ships the routes."
  - "Vehicle bind-status badge reflects FLEET-ASSIGNMENT, not device-bind: the UI-SPEC asks for a 'device-bind status .badge' on Vehicles, but GET /admin/vehicles returns {id,tenant_id,fleet_id,plate,created_at} with NO device linkage. Rather than invent a per-vehicle device join the read endpoint does not provide, the Vehicles badge shows fleet assignment (In fleet / Unassigned); the Devices screen + Onboarding own the actual bind. Gap noted."
  - "Subscriptions read source is GET /entitlements (verified to carry plan_code/display_name/status + 5 feature flags + limits — the UI-SPEC current-plan + entitlement-badge fields). No GET /admin/subscriptions endpoint exists by design (08-01 scoped it out); the write path stays POST /admin/subscriptions. /entitlements is caller-tenant-only (FORCE RLS), so the assign-plan modal offers the fixed server-side plan vocabulary (basic/pro/enterprise) rather than a (non-existent) plan-catalog endpoint."
  - "registerDevice returns {ok,id} (RegisterResult) — the onboarding stepper carries the new id into the bind step; the void-result actions (bind/unbind/deactivate/fleets/vehicles/subscriptions) return the standard ActionResult."
  - "SettingsClient added as a client component (not in the plan's files list): the [data-theme] toggle + preference toggles need client interactivity. Settings persistence is local/client this phase (theme via the existing hs-theme cookie, prefs via localStorage) — no new backend, per the plan."
metrics:
  duration: ~12min
  completed: 2026-06-24
status: complete
---

# Phase 8 Plan 05: Fleets / Vehicles / Devices + Onboarding / Subscriptions / Settings Summary

Delivered the remaining four admin entity-management surfaces — **Fleets** (ADMIN-03 / MGMT-02), **Vehicles** (ADMIN-03 / MGMT-03), **Devices + Device Onboarding** (ADMIN-03 / MGMT-04 — the serial register + bind that makes a real MC105 appear in tracking), and **Subscriptions** (ADMIN-04 / MGMT-05) — plus a supporting **Settings** screen, all through the portal UI. List rows are fetched server-side through the Plan-08-02 `bffFetch` chokepoint with the **forwarded user token** (never a service token); every mutation is a `"use server"` Server Action that resolves the token per-request via `auth()` and calls the Phase-7 `/admin/*` write endpoints. The screens compose the Plan-08-03 `@heitsi/ui` kit inside the authenticated `(admin)` shell, following the 08-04 screen/action pattern. Thirteen new unit tests assert the device-bind and subscription write contracts (exact path/method/body + token forwarding). ADMIN-03 + ADMIN-04 are delivered; the full Phase-8 admin surface (ADMIN-01..05) is now built.

## What Was Built

- **Task 1 — Server Actions + write-contract tests (commit acb1c42):** `lib/actions/fleets.ts` (`createFleet` → POST `/admin/fleets` `{customer_id,name}`; `updateFleet` → PATCH `/admin/fleets/{id}` `{name}`), `vehicles.ts` (`createVehicle`/`updateVehicle` → POST/PATCH `/admin/vehicles*` with optional `fleet_id`/`plate` sent only when present), `devices.ts` (`registerDevice` → POST `/admin/devices` `{serial}` returning the new id; `bindDevice` → POST `/admin/devices/{id}/bind` `{vehicle_id}`; `unbindDevice` → POST `/unbind` no body; `deactivateDevice` → POST `/deactivate`), and `subscriptions.ts` (`assignSubscription` → POST **only** `/admin/subscriptions` `{plan_code}`). Each action resolves the token per-request via `auth()`, forwards via `bffFetch`, `revalidatePath`s, and returns the BFF `{error,code,fields}` envelope. The operator `target_tenant_id` override rides the body on create/subscription and `?target_tenant_id=` on the path-addressed bind/unbind/deactivate routes — matching `targetTenantFromQuery` vs the body DTO on the Go side. `devices.test.ts` (9) + `subscriptions.test.ts` (4) mock `bffFetch`+`auth()` and assert the exact path/method/body + forwarded token for every action, including the bind-conflict (409) and unknown-plan (400) envelopes, and that `assignSubscription` makes **exactly one** POST (no read-model write).
- **Task 2 — Fleets/Vehicles/Devices list screens (commit 94fe4a4):** three `force-dynamic` RSC pages that `await auth()`, redirect unauthenticated, then `bffFetch<T[]>` the Plan-08-01 read endpoints with the forwarded token (the devices page `Promise.all`s `/admin/devices` + `/admin/vehicles` for the bind targets). `FleetsClient` (Table + create Modal + edit Drawer → fleets actions), `VehiclesClient` (Table + fleet-assignment Badge + create/edit Drawer → vehicles actions), `DevicesClient` (Table with `.mono` serials + register Modal + bind/unbind Drawer + deactivate → devices actions, with the bind-conflict copy from the BFF envelope). UI-SPEC empty states, copy, and destructive confirms; success toasts; field-level BFF errors.
- **Task 3 — Onboarding stepper + Subscriptions + Settings (commit ce57be9):** `OnboardClient` is a 3-step stepper (`.tabs`/`.progress`) — step 1 serial entry (`.tin.mono`) → `registerDevice` (carries the new id) → step 2 pick a vehicle (fetched via `/admin/vehicles`) → `bindDevice` with the "Bind device" CTA and bind-conflict handling → step 3 "Device is live" confirmation; this is the MC105→tracking link. `SubscriptionsClient` reads `/entitlements` (current plan card + entitlement feature badges + a limits table) and an assign-plan Modal → `assignSubscription` ("Assign plan" CTA, "Plan updated" accent toast). `SettingsClient` is a `.field`/`.toggle` form with the kit `ThemeToggle` (`[data-theme]` + `hs-theme` cookie) + local preference toggles + a "Save changes" action (localStorage, no backend).

## Verification Results

- `pnpm exec tsc --noEmit` ✓ clean (strict) after each task.
- `pnpm exec vitest run lib/actions/devices.test.ts lib/actions/subscriptions.test.ts` ✓ — **13/13 passed**; the full `lib/actions/` suite is **24/24** (no regressions to customers/users).
- `pnpm build` ✓ — Compiled successfully; `/fleets`, `/vehicles`, `/devices`, `/devices/onboard`, `/subscriptions`, `/settings` all server-rendered (`ƒ` Dynamic); Middleware emitted.
- grep gates: every `method:`-carrying `bffFetch` lives in `lib/actions/*.ts` (writes) — none in any screen/page (no direct read-model writes, T-08-20); all `(admin)` RSC pages call `bffFetch` with the forwarded token; no module-scoped/god-mode token anywhere; subscriptions reads `/entitlements`; onboard does register-then-bind.

## Threat Mitigations Applied (from plan threat_model)

- **T-08-19 (per-request token in a module-scoped action variable — Information Disclosure):** every action resolves the token inside `requireToken()` via `auth()` per call and passes it as the `bffFetch` argument; no module-scoped token. Asserted by the token-forwarding assertions in all 13 new tests.
- **T-08-20 (portal writing the subscription read model directly — Tampering):** `assignSubscription` POSTs **only** `/admin/subscriptions`; the BFF writes the source table + CDC outbox in one tx. A dedicated test asserts exactly one POST and no other call. More broadly, the only `bffFetch` calls with a `method` are in `lib/actions/*.ts`.
- **T-08-21 (tenant-admin attempting operator-only device register / subscription assign — EoP, disposition: accept):** the admin-bff route gate (operator-only) is authoritative and 403s; the portal renders chrome only and never self-authorizes.
- **T-08-22 (binding a device to a foreign tenant's vehicle — Spoofing):** the portal forwards the signed token only; the BFF's `resolveTargetTenant` + tenant-scoped bind enforce isolation; the portal never derives tenant (the `target_tenant_id` override is passed through verbatim, gated server-side).

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 1 - Plan/contract mismatch] No delete-fleet / delete-vehicle endpoint exists — delete affordances omitted**
- **Found during:** Task 1 + Task 2 (verifying paths against `routes.go` `mountAdminWriteRoutes`).
- **Issue:** The plan's `must_haves` ("create/edit/delete fleets and vehicles") and the UI-SPEC delete-fleet/delete-vehicle destructive confirms imply DELETE routes, but the Phase-7 write API defines **only** `POST` create + `PATCH` update for fleets and vehicles (no delete/deactivate). The plan also explicitly instructs "verify each path/method/body against routes.go … do NOT guess."
- **Fix:** Did NOT implement `deleteFleet`/`deleteVehicle` actions or destructive buttons (fabricating a non-existent endpoint would break the write contract and could hit an unintended route). FleetsClient/VehiclesClient ship create + edit only; no dead buttons. Returns when the backend ships delete routes. Mirrors the 08-04 `removeUser` precedent.
- **Files:** `lib/actions/fleets.ts`, `lib/actions/vehicles.ts` (header notes), `components/screens/FleetsClient.tsx`, `components/screens/VehiclesClient.tsx` (header notes). **Commits:** acb1c42, 94fe4a4.

**2. [Rule 2 - Read-model gap] Vehicle bind-status badge reflects fleet assignment, not device-bind**
- **Found during:** Task 2.
- **Issue:** The UI-SPEC asks for a "device-bind status .badge" on the Vehicles list, but `GET /admin/vehicles` returns `{id,tenant_id,fleet_id,plate,created_at}` with no device linkage; deriving true device-bind status would need a per-vehicle device join the read endpoint does not provide.
- **Fix:** The Vehicles badge surfaces the fleet assignment the row DOES carry (In fleet / Unassigned). The actual device-bind lives on the Devices screen + Onboarding (which own the bind). Documented; a follow-up could add a `device_count`/`bound` field to the vehicle read model.
- **Files:** `components/screens/VehiclesClient.tsx`. **Commit:** 94fe4a4.

**3. [Rule 3 - Blocking] Settings needs client interactivity — added SettingsClient component**
- **Found during:** Task 3.
- **Issue:** The plan's files list named `settings/page.tsx` but no client component, yet the `[data-theme]` toggle + preference toggles + "Save changes" require client state.
- **Fix:** Added `components/screens/SettingsClient.tsx` (a `"use client"` form) wrapping the kit `ThemeToggle` + local toggles; the server `settings/page.tsx` resolves the SSR theme from the `hs-theme` cookie (no flash) and renders it. Settings persistence is local/client this phase (cookie + localStorage), no new backend, per the plan.
- **Files:** `components/screens/SettingsClient.tsx`, `app/(admin)/settings/page.tsx`. **Commit:** ce57be9.

## ADMIN-04 Read-Source Verification (per plan critical constraint)

Per the plan's `read_first` for Task 3, I verified `GET /entitlements` (served by `subscription.Service.GetEntitlements` over `read_model.tenant_subscription JOIN subscription_plan`) returns the UI-SPEC Subscriptions fields **before** building the screen: `plan_code`, `display_name`, `status` (the current-plan display) + five resolved feature flags (`gps_tracking`, `ai_alerts`, `notifications`, `video`, `api_access` → the entitlement badges) + limits (`max_vehicles`, `max_devices`, `retention_days`, `notification_volume_limit`/`window`). This carries everything the screen renders, so `/entitlements` is used as the accepted read source; the write path stays `POST /admin/subscriptions`. **No field was left uncovered** — the screen renders exactly what `/entitlements` returns. The only descope is the assign-plan modal's option list: `/entitlements` is caller-tenant-only (FORCE RLS) and does not enumerate available plans, so the modal offers the fixed server-side plan vocabulary (`basic`/`pro`/`enterprise`, matching `admin_subscription_handler.go allowedSubscriptionPlanCodes`) rather than a non-existent plan-catalog endpoint.

## Known Stubs

None. Every screen renders real `bffFetch` reads + real Server-Action writes against the live Phase-7 / 08-01 endpoints (no placeholder rows). The only intentionally-absent affordances are the fleet/vehicle delete controls (Deviation 1), gated on backend routes that do not yet exist — documented contract gaps, not stubs. Settings preference persistence is deliberately local/client this phase (no backend), per the plan.

## Self-Check: PASSED

- All 18 created files present on disk.
- All three task commits (acb1c42, 94fe4a4, ce57be9) present in git history.
- `tsc --noEmit` clean; `pnpm build` renders all six new routes server-side; action tests 24/24 green (13 new).
