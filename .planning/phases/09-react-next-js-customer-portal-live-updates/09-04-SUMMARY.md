---
phase: 09-react-next-js-customer-portal-live-updates
plan: 04
subsystem: customer-portal
tags: [maplibre, sse, eventsource, live-map, polling-fallback, next-app-router, tenant-isolation]
requires:
  - "09-01: GET /vehicles/locations (batch latest-locations read)"
  - "09-02: customer-bff GET /events SSE stream + HEITSI_EVENTS hub"
  - "09-03: lib/bff.ts token-forward spine + (portal) shell + vitest jsdom project"
provides:
  - "Same-origin SSE proxy app/api/stream (auth() → forward user Bearer → pipe BFF /events)"
  - "Same-origin polling-fallback read app/api/locations"
  - "useLiveLocations hook: Live/Stale/Reconnecting/Polling state machine + polling fallback"
  - "markers util: in-place setLngLat upsert (no churn) + reconcileMarkers"
  - "Live MapLibre map screen (rail + floating card + staleness pill) at /map"
affects:
  - "Future trip-replay (09-05?) reuses the MapLibre map + markers util"
  - "Dashboard live-map preview can reuse useLiveLocations + the staleness pill"
tech-stack:
  added:
    - "maplibre-gl@5.24.0 (BSD-3, free OSM tiles, no API key)"
    - "@testing-library/react@16.3.0 + @testing-library/dom@10.4.1 (dev, hook render tests)"
  patterns:
    - "Client-only MapLibre via next/dynamic({ssr:false}) behind a 'use client' boundary (MapClient)"
    - "EventSource → same-origin route-handler proxy that injects the Bearer server-side (token never in a URL)"
    - "Injectable EventSource/fetch/timers in a hook so the connection state machine is unit-testable"
    - "In-place marker mutation (setLngLat) via an injectable MarkerFactory — no remove+recreate"
key-files:
  created:
    - "apps/customer-portal/app/api/stream/route.ts"
    - "apps/customer-portal/app/api/locations/route.ts"
    - "apps/customer-portal/lib/markers.ts"
    - "apps/customer-portal/lib/markers.dom.test.ts"
    - "apps/customer-portal/lib/useLiveLocations.ts"
    - "apps/customer-portal/lib/useLiveLocations.dom.test.ts"
    - "apps/customer-portal/app/(portal)/map/page.tsx"
    - "apps/customer-portal/app/(portal)/map/MapClient.tsx"
    - "apps/customer-portal/app/(portal)/map/MapView.client.tsx"
    - "apps/customer-portal/app/(portal)/map/MapSkeleton.tsx"
    - "apps/customer-portal/app/(portal)/map/loading.tsx"
    - "apps/customer-portal/app/(portal)/map/error.tsx"
  modified:
    - "apps/customer-portal/package.json"
    - "pnpm-lock.yaml"
decisions:
  - "Used raw maplibre-gl (not react-map-gl) for finest no-churn marker control (RESEARCH §Alternatives)"
  - "Added a same-origin /api/locations route for the polling fallback — the browser holds no token, so it cannot call the BFF directly (Rule 2: missing critical functionality)"
  - "Derived vehicle status from speed (read model has no status column): >3 km/h moving, >0 idle, else stopped"
  - "next/dynamic({ssr:false}) moved into a thin 'use client' MapClient boundary — Next 15 forbids ssr:false dynamic in a Server Component"
metrics:
  duration_seconds: 594
  completed: 2026-06-24
  tasks: 3
  files_created: 12
  files_modified: 2
  commits: 5
status: complete
---

# Phase 09 Plan 04: Live MapLibre Map + Browser SSE + Polling Fallback Summary

Live, tenant-isolated MapLibre map for the customer portal: a same-origin Next.js SSE proxy that injects the user's Bearer server-side (token never in a URL), a unit-tested `useLiveLocations` state machine that drives Live/Stale/Reconnecting/Polling and degrades to interval polling, an in-place `markers` upsert util (no churn), and the client-only map screen ported from the `CustMap` hi-fi reference.

## What Was Built

- **Task 1 — maplibre-gl + SSE proxy** (`59728a1`): `pnpm add maplibre-gl@5.24.0` (committed lockfile). `app/api/stream/route.ts` resolves `auth()` per-request, returns 401 on no/failed-refresh session, fetches `${CUSTOMER_BFF_URL}/events` with `Authorization: Bearer ${session.accessToken}` and `cache:"no-store"`, and pipes the upstream SSE `ReadableStream` back with `text/event-stream` headers. The token is forwarded only as a header — never in a URL/query (T-09-14). Aborts the upstream on browser disconnect (`request.signal`) and returns 502 on upstream failure so the client falls to polling.
- **Task 2 (TDD) — hook + markers util** (RED `a545778`, GREEN `cf79c18`): `markers.ts` `upsertMarker` mutates an existing marker via `setLngLat` and constructs once via an injectable `MarkerFactory` (plus `reconcileMarkers` as the only sanctioned remove path). `useLiveLocations.ts` opens `EventSource('/api/stream')`, parses position frames into a per-vehicle map with `lastUpdateAt`, and reports `Live | Stale | Reconnecting | Polling`; on `onerror` past `maxRetries` (or when EventSource is unavailable) it closes the stream and interval-polls the locations fetcher. All EventSource/fetch/timer deps are injectable — **10 unit tests** cover Live-on-message, Stale-past-threshold, Reconnecting-on-error, Polling-after-cap, Polling-when-unavailable, initial-seed, and the no-churn marker contract.
- **Task 3 — map screen** (`3025340`): `map/page.tsx` (RSC) reads `GET /vehicles/locations` via `bffFetch` with the forwarded token and hands the projected fleet (no token) to `MapClient`, which lazy-loads `MapView.client.tsx` via `next/dynamic({ssr:false})`. The view creates the MapLibre map once (free OSM raster style, env-swappable via `NEXT_PUBLIC_MAP_STYLE_URL`), holds markers in a `useRef(Map)`, seeds + applies live deltas through `upsertMarker` (in place), and renders the ported `CustMap` look: vehicle rail (search + All/Moving/Idle/Stopped filter + status dots), selected-vehicle floating card (speed/heading/position + Replay/Alerts — **no Live video**), and the staleness pill bound to the hook's status (aria-live, text + color). `loading.tsx`/`MapSkeleton.tsx`/`error.tsx` complete the segment states.

## Verification

- `pnpm install --frozen-lockfile` — clean (4 workspace projects).
- `pnpm exec tsc --noEmit` — clean (exit 0).
- `pnpm exec vitest run` — **18 passed** (6 bff + 2 bff.concurrency + 7 useLiveLocations + 3 markers).
- `pnpm build` — clean; `/map`, `/api/stream`, `/api/locations` all render as dynamic (ƒ); maplibre-gl lazy-loaded (not in SSR bundle).
- grep guards: `app/api/stream/route.ts` forwards a `Bearer` header and contains **no** token in any URL/query; `MapView.client.tsx` imports `maplibre-gl` and is loaded via `dynamic(..., { ssr:false })`; `markers.ts` mutates via `setLngLat`.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 2 - Missing critical functionality] Added `app/api/locations` for the polling fallback**
- **Found during:** Task 3 (wiring `useLiveLocations`'s `fetchLocations`).
- **Issue:** The hook's polling fallback must re-read `GET /vehicles/locations`, but the browser holds no access token (T-09-15), so it cannot call the BFF directly. The plan named the proxy SSE route but no same-origin locations read for the fallback.
- **Fix:** Added `app/api/locations/route.ts` mirroring the SSE proxy contract — `auth()` per-request → `bffFetch("/vehicles/locations", {token})` → projected JSON. Token forwarded server-side only.
- **Files modified:** `apps/customer-portal/app/api/locations/route.ts` (new).
- **Commit:** `3025340`.

**2. [Rule 3 - Blocking issue] Added @testing-library/react to customer-portal**
- **Found during:** Task 2 (the hook render test needs `renderHook`).
- **Issue:** `@testing-library/react` was a devDependency of `packages/ui` only, not `customer-portal`.
- **Fix:** Added the already-vetted, monorepo-pinned `@testing-library/react@16.3.0` + its peer `@testing-library/dom@10.4.1` as customer-portal devDependencies (not a new external/unvetted package).
- **Commit:** `a545778`.

**3. [Rule 3 - Blocking issue] next/dynamic ssr:false from a Server Component**
- **Found during:** Task 3 (build).
- **Issue:** Next 15 forbids `next/dynamic({ssr:false})` inside a Server Component (`page.tsx`).
- **Fix:** Introduced a thin `"use client"` `MapClient.tsx` boundary that owns the dynamic import; `page.tsx` stays an RSC.
- **Commit:** `3025340`.

**4. [Rule 1 - Test bug] vitest `vi.fn` generic + setup return**
- Fixed the RED test's `vi.fn<[], T>` two-arg generic to the single function-type form, and made `setup()` return the actually-wired fetcher (the override) so the polling assertion targets the right spy. Committed with the GREEN impl (`cf79c18`).

## Threat Mitigations Applied

- **T-09-14 (token in SSE URL → log leak):** the proxy injects the Bearer as a request header in `app/api/stream/route.ts`; grep-confirmed no token in any URL/query.
- **T-09-15 (client token exposure):** both `page.tsx` and `MapClient`/`MapView` receive only projected location data — no access token is serialized to a client prop or `NEXT_PUBLIC_` var. The polling fallback reads the same-origin `/api/locations`, never the BFF directly.
- **T-09-16 (runaway reconnect DoS):** `useLiveLocations` caps EventSource retries (`maxRetries`) and, past the cap, closes the stream and switches to bounded-interval polling rather than hammering the proxy.

## Known Stubs

- **Vehicle `status` derived from speed** (`MapView.client.tsx`): the read model has no explicit status column, so status is inferred (>3 km/h moving / >0 idle / else stopped). Intentional — a richer status would come from a future read-model column; the marker tone + rail still reflect live movement correctly.
- The floating card's **Replay / Alerts** buttons are present (UI-SPEC look) but not yet wired to routes — trip replay is PORTAL-03 (a later plan); alert inbox is PORTAL-04. No data stub flows to a misleading UI.

## Notes for Downstream

- The `event:/data:` SSE frame the client parses: `event: telemetry.position.created`, `data: {"event_type","vehicle_id","payload":{"latitude","longitude","speed","heading"}}`; `: hb` heartbeats and the `: connected` open frame are comments and never reach `onmessage`.
- `useLiveLocations` + `markers` are reusable for the dashboard live-map preview and trip-replay map; the staleness pill mapping lives in `MapView.client.tsx` (`PILL`) and can be promoted if a second screen needs it.
- Manual end-to-end (real tiles render + marker movement in a browser) is deferred to the phase VALIDATION gate per the plan.

## Self-Check: PASSED

All 8 spot-checked created files exist on disk; all 4 task commits (59728a1, a545778, cf79c18, 3025340) are present in git history.
