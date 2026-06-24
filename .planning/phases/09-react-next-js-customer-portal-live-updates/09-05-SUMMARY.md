---
phase: 09-react-next-js-customer-portal-live-updates
plan: 05
subsystem: ui
tags: [react, nextjs, app-router, maplibre, sse, server-actions, bff, customer-portal, heitsi-ui]

# Dependency graph
requires:
  - phase: 09-01
    provides: customer-bff batch /vehicles/locations read + SSE /events hub
  - phase: 09-02
    provides: customer-portal security spine (lib/bff.ts, auth-session, actions/_shared) + entitlements read
  - phase: 09-03
    provides: CustomerShell + (portal) layout + shared @heitsi/ui kit + RSC read/loading/error pattern
  - phase: 09-04
    provides: MapView.client.tsx + useLiveLocations SSE state machine + /api/stream + /api/locations proxies
provides:
  - Alert inbox (PORTAL-04) — ack Server Action (POST /alerts/{id}/ack) + write-contract test + live SSE prepend + filters + Ack badge
  - Trips (PORTAL-03) — history list + GPS route replay animated along /vehicles/{id}/route on MapLibre with transport controls
  - Device Health (PORTAL-05) — per-device snapshot tiles from /devices/{id}/health
  - Plan & Usage (PORTAL-06) — entitlements + limits + feature badges from /entitlements
  - Dashboard landing (PORTAL-01) — KPI row + embedded live-map preview + recent-alerts list
  - Same-origin token-forward proxies for /vehicles/{id}/trips, /vehicles/{id}/route, /devices/{id}/health
affects: [phase-13-dashboard-aggregates, video-milestone, customer-portal-validation]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "GPS route replay: MapLibre line layer + in-place marker along a 0..1 progress cursor (no churn), parent owns the rAF transport loop"
    - "Same-origin token-forward proxy per dynamic id route: UUID-validate the path segment before interpolating into the BFF URL (SSRF/path-injection guard)"
    - "prefers-reduced-motion: animation loop refuses to auto-advance; manual scrub still works"

key-files:
  created:
    - apps/customer-portal/app/(portal)/alerts/loading.tsx
    - apps/customer-portal/app/(portal)/alerts/error.tsx
    - apps/customer-portal/app/(portal)/trips/page.tsx
    - apps/customer-portal/app/(portal)/trips/trips-client.tsx
    - apps/customer-portal/app/(portal)/trips/RouteReplayMap.client.tsx
    - apps/customer-portal/app/(portal)/trips/loading.tsx
    - apps/customer-portal/app/(portal)/trips/error.tsx
    - apps/customer-portal/app/(portal)/health/page.tsx
    - apps/customer-portal/app/(portal)/health/health-client.tsx
    - apps/customer-portal/app/(portal)/health/loading.tsx
    - apps/customer-portal/app/(portal)/health/error.tsx
    - apps/customer-portal/app/(portal)/plan/page.tsx
    - apps/customer-portal/app/(portal)/plan/loading.tsx
    - apps/customer-portal/app/(portal)/plan/error.tsx
    - apps/customer-portal/app/(portal)/page.tsx
    - apps/customer-portal/app/(portal)/loading.tsx
    - apps/customer-portal/app/(portal)/error.tsx
    - apps/customer-portal/app/api/vehicles/[id]/trips/route.ts
    - apps/customer-portal/app/api/vehicles/[id]/route/route.ts
    - apps/customer-portal/app/api/devices/[id]/health/route.ts
  modified:
    - apps/customer-portal/app/(portal)/alerts/alerts-client.tsx

key-decisions:
  - "acknowledgeAll iterates per-row POST /alerts/{id}/ack — confirmed against routes.go that NO bulk-ack route exists (mountAlertRoutes:305)"
  - "Fleet roster is the latest-location read model (/vehicles/locations) — the customer-bff has no standalone vehicle-list endpoint, so trips/health/dashboard derive vehicle+device ids from it"
  - "Added three same-origin proxies (/api/vehicles/[id]/trips, /api/vehicles/[id]/route, /api/devices/[id]/health) mirroring the existing /api/locations + /api/alerts precedent — the browser holds no token, so client-side re-reads must hop through a server-side Bearer-forward"
  - "Dashboard KPIs: vehicle/active/open-alert counts derived from real reads; distance-today stubbed (no backend aggregate — Phase 13 DASH)"
  - "Plan usage: limits are real from /entitlements; vehicles-used/devices-used stubbed (no per-tenant usage-count aggregate yet)"

patterns-established:
  - "Route-replay map: pure projection of (points, progress); transport state and rAF loop live in the parent client, the .client map just draws the line + moves one marker in place"
  - "Per-id same-origin proxy: UUID-validate the dynamic segment before the upstream bffFetch call"

requirements-completed: [PORTAL-03, PORTAL-04, PORTAL-05, PORTAL-06, PORTAL-01]

# Metrics
duration: 11min
completed: 2026-06-24
status: complete
---

# Phase 9 Plan 05: Customer surfaces (alerts/trips/health/plan/dashboard) Summary

**Completed the six PORTAL customer surfaces — alert inbox with live ack, MapLibre GPS route replay, device health, plan/usage, and the dashboard landing — all reading via the forwarded user token through the shared @heitsi/ui kit.**

## Performance

- **Duration:** ~11 min (resumed from a partially-completed plan)
- **Tasks:** 3 (Task 1 was largely recovered; finished its leftover + a blocking fix)
- **Files modified:** 21 (20 created, 1 modified)

## Accomplishments
- Finished the alert inbox (Task 1 leftover: loading/error states) and fixed a blocking Toast-API tsc error in the recovered client
- Built Trips: a history list + a GPS route replay that animates a marker along the `/vehicles/{id}/route` polyline on MapLibre, with play/pause/scrub + 1x/2x/4x transport, prefers-reduced-motion honored, and NO video path
- Built Device Health, Plan & Usage, and the Dashboard landing from their existing BFF reads, composing the shared kit
- Added three same-origin token-forward proxies so client-side re-reads never expose the token

## Task Commits

1. **Task 1 leftover: alert inbox loading/error + Toast fix** — `1278517` (feat)
2. **Task 2: trips history + GPS route replay** — `d1af1c5` (feat)
3. **Task 3: health + plan + dashboard + root states** — `07a845c` (feat)

Pre-existing recovered commits for Task 1 (before this session): `1994d4c` (test, RED→GREEN), `8c23c12` (feat, ack action + RSC inbox + SSE refetch route).

## Files Created/Modified
- `app/(portal)/alerts/{loading,error}.tsx` — Task-1 leftover segment states
- `app/(portal)/alerts/alerts-client.tsx` — fixed `toast.push({...})` → `toast.toast(msg, {...})`
- `app/(portal)/trips/page.tsx` — RSC: fleet roster + first vehicle's trip history
- `app/(portal)/trips/trips-client.tsx` — history list + transport controls + dynamic-loaded replay map
- `app/(portal)/trips/RouteReplayMap.client.tsx` — MapLibre route line + in-place replay marker
- `app/(portal)/health/{page,health-client}.tsx` — device-health snapshot tiles + device selector
- `app/(portal)/plan/page.tsx` — entitlements + limits + feature badges (pure RSC)
- `app/(portal)/page.tsx` — dashboard KPI row + live-map preview + recent alerts
- `app/(portal)/{loading,error}.tsx` + `health/{loading,error}.tsx` + `plan/{loading,error}.tsx` + `trips/{loading,error}.tsx` — per-segment states
- `app/api/vehicles/[id]/trips/route.ts`, `app/api/vehicles/[id]/route/route.ts`, `app/api/devices/[id]/health/route.ts` — same-origin Bearer-forward proxies

## Decisions Made
See `key-decisions` frontmatter. Summary: per-row ack iteration (no bulk route), fleet roster sourced from `/vehicles/locations`, three new proxies mirroring the `/api/locations` precedent, dashboard/plan aggregates stubbed pending Phase 13.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 1 - Bug] Toast API mismatch in recovered alerts-client**
- **Found during:** Task 1 (verification of the recovered files)
- **Issue:** The recovered `alerts-client.tsx` called `toast.push({ message, variant })`, but `@heitsi/ui`'s `useToast()` exposes `toast.toast(message, { variant })`. `pnpm exec tsc --noEmit` failed with 4× TS2339 — the Task-1 verification gate could not pass.
- **Fix:** Rewrote the four call sites to `toast.toast(res.error, { variant: "crit" })` / `toast.toast("…", { variant: "ok" })`.
- **Files modified:** `app/(portal)/alerts/alerts-client.tsx`
- **Verification:** tsc clean; alerts write-contract test still 7/7 green.
- **Committed in:** `1278517`

**2. [Rule 3 - Blocking] Added same-origin proxies for client-side re-reads**
- **Found during:** Tasks 2 & 3
- **Issue:** Trips (vehicle/trip change) and Health (device change) re-read the BFF client-side, but the browser holds no token (T-09-15) and there were no proxies for `/vehicles/{id}/trips`, `/vehicles/{id}/route`, `/devices/{id}/health`.
- **Fix:** Added three same-origin route handlers that resolve the session server-side and forward the Bearer, UUID-validating the path segment before the upstream call. Direct clone of the existing `/api/locations` + `/api/alerts` precedent.
- **Files modified:** `app/api/vehicles/[id]/trips/route.ts`, `app/api/vehicles/[id]/route/route.ts`, `app/api/devices/[id]/health/route.ts`
- **Verification:** `pnpm build` clean; all three routes appear in the route table.
- **Committed in:** `d1af1c5` (trips/route), `07a845c` (health)

**3. [Rule 1 - Bug] GeoJSON namespace unavailable**
- **Found during:** Task 2
- **Issue:** `RouteReplayMap.client.tsx` typed the line feature as `GeoJSON.Feature<GeoJSON.LineString>`, but `@types/geojson` is not installed → TS2503.
- **Fix:** Inlined the feature literal with `as const` discriminants instead of the namespace.
- **Committed in:** `d1af1c5`

---

**Total deviations:** 3 auto-fixed (2 bug, 1 blocking). **Pre-present justified deviation:** `app/api/alerts/route.ts` (already committed in `8c23c12`) — the alerts SSE-refetch proxy, mirroring `app/api/locations/route.ts`; necessary for the live-prepend and consistent with the established proxy precedent.
**Impact on plan:** No scope creep. The proxies are the only structural addition and follow an existing pattern.

## Issues Encountered
- The `play`/`pause`/`route` Ico names the prototype implies do not exist in `@heitsi/ui`'s `IcoName` union — used `activity` with text labels instead (the kit's icon set is fixed; no new icons added).
- `/api/vehicles/[id]/route` shows `0 B` in the Next build route table (a listing quirk for a `route/route.ts` nested segment); it compiled without error.

## Endpoint verification (against services/device-gateway/api/routes.go)
All assumed endpoints exist as the plan stated — none fabricated:
- `POST /alerts/{id}/ack` (routes.go:305) — confirmed, NO bulk-ack route
- `GET /vehicles/{id}/route` (routes.go:288), `GET /vehicles/{id}/trips` (routes.go:289)
- `GET /devices/{id}/health` (routes.go:321), `GET /entitlements` (routes.go:351)
- `GET /vehicles/locations` (09-01) used as the fleet roster

## Known Stubs
Intentional, documented; Phase 13 DASH owns the aggregates:
- Dashboard `Distance today` → `"—"` (no per-tenant distance aggregate).
- Plan & Usage `Vehicles`/`Devices` *used* counts → `"—"` (no usage-count aggregate; the *limit* half is real from `/entitlements`).
The screens and their components are real (not stubbed); only those specific KPI values are placeholders.

## Verification Results
- `pnpm exec vitest run lib/actions/alerts.test.ts` → 7/7 green
- `pnpm exec tsc --noEmit` → clean
- `pnpm build` → clean (all 5 screens + 3 new API proxies in the route table)

## Next Phase Readiness
- All six PORTAL surfaces are implemented; the customer portal is feature-complete for v1.1 (minus deferred video).
- Phase 13 (DASH) should wire the real distance-today and usage-count aggregates into the dashboard and Plan & Usage stubs.
- Manual visual-fidelity + live-prepend end-to-end checks remain for VALIDATION.

## Self-Check: PASSED

All 12 spot-checked created files exist on disk; all 3 task commits (`1278517`, `d1af1c5`, `07a845c`) are present in git history.

---
*Phase: 09-react-next-js-customer-portal-live-updates*
*Completed: 2026-06-24*
