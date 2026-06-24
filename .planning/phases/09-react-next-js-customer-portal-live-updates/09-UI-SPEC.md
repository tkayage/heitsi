---
phase: 9
slug: react-next-js-customer-portal-live-updates
type: UI-SPEC
status: ready
created: 2026-06-24
design_source: "Claude Design project 82c7646b-3922-4683-9819-f9913a8f1596 (Heitsi - Hi-Fi Prototype) — pull exact JSX via DesignSync MCP get_file"
---

# Phase 9 — UI Design Contract (Customer Portal + Live Updates)

> Mirrors the Phase-8 UI-SPEC rubric. The customer portal shares the SAME design system, tokens,
> and `@heitsi/ui` kit as the admin portal — this contract specifies only what is NEW or different.
> **Canonical visual source:** the real customer screens are in the design project (MCP). The
> executor MUST pull the exact JSX (`hifi-kit.jsx`, `hifi-customer.jsx`, `hifi-customer2.jsx`,
> `hifi-customer3.jsx`) via `DesignSync get_file` and port 1:1 against `hifi-styles.css`, exactly
> as Phase 8 ported the admin screens.

## Design System (inherited — do not re-derive)

- Tokens, color, typography, spacing, light/dark theming (`[data-theme]` cookie-persisted), and the
  `@heitsi/ui` primitives (Btn, Ico, Badge, Dot, Table, Card, Stat, Drawer, Modal, Toast, SearchInput,
  HeitsiMark, ThemeToggle) are all inherited from Phase 8. Reuse them; do not fork.
- Map/chart primitives in the prototype kit (`MapCanvas`, `Marker`, `AreaChart`, `BarChart`, `Donut`,
  `Gauge`, `Stat`, `Card`) are the visual reference — but the live map is built with **MapLibre GL**
  (real tiles), not the prototype's SVG `MapCanvas` mock. Match the prototype's marker/overlay LOOK.

## New Shared Component: CustomerShell (promote into @heitsi/ui)

The prototype defines `CustomerShell` in `hifi-kit.jsx` — a **top-nav** (`.cnav`) shell (distinct from
the admin sidebar `AdminShell`): brand + horizontal nav links + search + theme toggle + notification
bell + avatar, with a `.cmain` content region. Promote it into `packages/ui` as a prop-driven,
route-agnostic component (same contract as `AdminShell`: caller passes nav items + active + a
`renderNavLink` for the host router's `<Link>`; no admin-only/route assumptions). Both portals then
consume one kit (user reusability directive).

**Customer nav (v1.1 in-scope subset):** Dashboard, Map, Vehicles, Trips, Alerts, Device Health,
Plan & Usage. (Prototype `CUST_NAV` also lists "Live Video", camera "Playback", "Drivers", "Reports"
— **omit Live Video & camera Playback: deferred video milestone**; Drivers/Reports out of PORTAL scope.)

## Screens

### 1. Live Map (PORTAL-02, SSE-01) — primary screen
Port `CustMap` (`hifi-customer.jsx`). Layout: a left **vehicle rail** (320px: search, status segmented
filter All/Moving/Idle/Stopped, scrollable vehicle list with id/driver/location/speed + status dot) and a
**map** pane.
- **Map:** MapLibre GL with free/OSM raster tiles. One marker per vehicle (truck pin, tone by status),
  **markers mutate position in place — NO churn / no re-create on each update.** Selected vehicle shows a
  floating detail card (id, status badge, speed/heading/today-distance grid, location, and Replay / Alerts
  actions — NOT "Live video").
- **Live/staleness indicator (REQUIRED):** the prototype's top-right pill `● Live · updated 4s ago`
  (pulsing `Dot tone="ok"`). This is the SSE connection + freshness surface. States to render:
  - **Live** (SSE connected, fresh): pulsing green dot, "Live · updated {n}s ago".
  - **Stale** (no event past threshold): amber dot, "Stale · last update {n}s ago".
  - **Reconnecting** (SSE dropped, retrying): amber/pulsing, "Reconnecting…".
  - **Polling fallback** (SSE unavailable): blue/neutral dot, "Polling every {n}s" — functionally live, visibly degraded.
- Initial render uses the new batch `GET /vehicles/locations`; live deltas arrive via SSE; fallback polls the same endpoint.

### 2. Trips — replay + history (PORTAL-03)
- **Trip history list** per vehicle (date, distance, duration, start/end) from `GET /vehicles/{id}/trips`.
- **GPS route replay**: replay a selected trip's path on the MapLibre map (animate a marker along the
  polyline from `GET /vehicles/{id}/route`), with a transport control (play/pause/scrub, speed 1x/2x/4x)
  and event markers along the timeline. Reuse the prototype `CustPlayback` transport/timeline LOOK, but it
  drives a **map route**, not a video frame. (No camera/video.)

### 3. Alert inbox (PORTAL-04)
Port `CustAlerts` feed. Alert feed (icon by severity crit/warn/accent, title, vehicle+driver, relative time)
with a per-row **Acknowledge** button → `POST /alerts/{id}/ack`, an **Acknowledge all** action, and an
`All / Critical / Open` segmented filter. Acknowledged rows show an "Ack" badge. New alerts arrive live via
SSE and prepend to the feed (announce via an aria-live region). Open-count badge in the header.

### 4. Device health (PORTAL-05)
Per-vehicle/device health from `GET /devices/{id}/health` (GPS fix, signal, battery/power, last-seen,
SD/storage). Compose `Card` + `Stat` + `Dot` status tiles; surface offline/stale-device state clearly.

### 5. Plan & Usage / Entitlements (PORTAL-06, PORTAL-07)
No dedicated prototype screen — derive from the kit: current plan/tier + entitlement badges + usage
(vehicles used vs limit, feature flags) from `GET /entitlements`. Use `Card`/`Stat`/`Badge`/progress.

### 6. Dashboard (PORTAL-01) — landing
Port `CustDashboard`: KPI `Stat` row (vehicles, distance today, active, open alerts), an embedded live-map
preview card (with the same staleness pill), distance/trips chart, most-active list, recent-alerts list.
KPI aggregate values may be stubbed where no backend aggregate exists yet (note in SUMMARY).

## States (every data screen)
- **Loading:** per-segment `loading.tsx` skeletons (Phase-8 pattern).
- **Empty:** centered `.card` empty state with copy + CTA (match Phase-8 voice).
- **Error:** `error.tsx` boundary with retry; field-level BFF `{error,code,fields}` surfacing on actions.
- **Live states:** the map/dashboard staleness pill must visibly distinguish Live / Stale / Reconnecting / Polling.

## Accessibility
- Map: keyboard-operable controls, `aria-label`s on markers/controls, focus-visible.
- Live updates: new alerts announced via an `aria-live="polite"` region; the staleness/connection state is
  text, not color-only.
- Respect `prefers-reduced-motion` for the pulsing live dot and route-replay animation.
- Maintain the Phase-8 contrast/theming baseline in both light and dark.

## Reuse / consistency requirements (graded)
- CustomerShell + every primitive come from `@heitsi/ui` (no one-off re-implementations) — explicit acceptance criterion.
- Copy/CTAs consistent with Phase 8 (verbatim where equivalent: empty/error/toast voice).
- Theming via the shared cookie `[data-theme]` mechanism.

## Out of scope (deferred — do not build)
- **Live Video** and **camera Playback** screens (JT/T 1078 video milestone).
- Drivers and Reports screens (no PORTAL requirement).
- Keyed map-tile provider (free tiles for v1.1).

## Grading rubric (mirror Phase 8): Copywriting · Visuals · Color · Typography · Spacing · Experience Design (1–4 each; ≥3 to pass per pillar).
