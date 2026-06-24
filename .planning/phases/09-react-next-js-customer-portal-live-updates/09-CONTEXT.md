# Phase 9: React (Next.js) Customer Portal + Live Updates - Context

**Gathered:** 2026-06-24
**Status:** Ready for planning
**Mode:** Smart discuss (autonomous) — user accepted all recommended resolutions

<domain>
## Phase Boundary

Deliver `apps/customer-portal` — a React (Next.js App Router) portal where a tenant user logs in via OIDC, watches their fleet move on a live MapLibre GL map, and reviews trips, alerts (with acknowledge), device health, and entitlements. Live position/alert updates arrive via Server-Sent Events with a graceful polling fallback. The portal reuses the Phase-8 SSR security foundation (per-request token forwarding, zero module-scoped request state, two-tenant concurrent no-leak test) and the shared `@heitsi/ui` kit. New backend work lands in the existing `device-gateway` customer BFF route set (`RouteSetCustomer`).

Covers PORTAL-01..07 + SSE-01.

</domain>

<decisions>
## Implementation Decisions

### Live-Update Transport (SSE)
- **customer-bff subscribes to NATS JetStream** (position + alert subjects) with a **tenant-filtered** consumer and streams events to the browser over **SSE** (`text/event-stream`). This matches the project's event-driven CDC→NATS principle (telemetry → gateway → CDC → NATS → customer-bff SSE).
- New SSE endpoint(s) on the customer BFF (e.g. `GET /events` / `GET /stream`) that resolve the per-request user token → tenant claim and only emit that tenant's events. No cross-tenant events on the stream (extends the Phase-8 isolation contract to the streaming path; needs its own concurrent/isolation check).
- **Graceful fallback:** when SSE is unavailable (proxy strips it, connection fails, EventSource error), the client auto-falls-back to interval polling of the batch locations endpoint + `GET /alerts`.
- NATS client: the project-mandated `nats.go` `jetstream` package with a durable/ephemeral pull or push consumer; idempotent handling. The SSE hub fans one tenant-scoped subscription out to that tenant's connected browsers.

### Live Map
- **MapLibre GL JS** for the map (roadmap success criterion 2).
- **Tile source: MapLibre free demo style / OpenStreetMap raster tiles — no API key, no billing.** Swappable to a keyed provider later via env (`NEXT_PUBLIC_MAP_STYLE_URL` or similar) without code changes.
- **Markers update in place** (mutate existing marker lat/lng; no full re-render, no marker churn) and the map carries a **staleness indicator** (e.g. last-update age per vehicle / global "stale" badge when the stream goes quiet past a threshold).

### Backend Additions (device-gateway, RouteSetCustomer)
- **New batch `GET /vehicles/locations`** — returns the latest known position for every vehicle in the caller's tenant in one call (backs the initial map render + the polling fallback). Tenant-scoped read over the read model, same `WithTenant` + token-forward contract as the existing customer reads.
- Reuse existing customer-BFF reads already mounted in `mountCustomerRoutes`/tracking/alerts/health/subscription: `GET /vehicles/{id}/location`, `/vehicles/{id}/route` (trip replay), `/vehicles/{id}/trips`, `GET /alerts` + `POST /alerts/{id}/ack`, `GET /devices/{id}/health`, `GET /entitlements`.
- The new SSE endpoint(s) mount ONLY on `RouteSetCustomer` (and optionally mobile later) — not on admin/gateway sets.

### Frontend Reuse & Structure
- New `apps/customer-portal` Next.js 15 (pinned, same as admin) under the existing root pnpm workspace.
- **Reuse the shared `@heitsi/ui` kit**; promote `CustomerShell` (the prototype ships it alongside `AdminShell`) into `packages/ui` so both portals consume the same shell + primitives (user directive: reusable components). Add new shared primitives only if genuinely reusable.
- **Reuse the Phase-8 auth/`bffFetch` foundation 1:1**: per-request `auth()` token resolution, the stateless `bffFetch(path, {token})` chokepoint (zero module-scoped request state), Auth.js v5 generic OIDC against the same Zitadel issuer (but the customer portal needs its OWN confidential client whose token `aud` the customer-bff accepts — same live-IdP audience caveat as Phase 8, deferred to a manual VALIDATION gate).
- Same SSR isolation proof: a **two-tenant concurrent-request test** (covering both the request path AND the SSE stream) proves no cross-tenant leak.

### Phase Scope
- **All six surfaces this phase:** live map (+SSE), per-vehicle trip replay, trip history, alert inbox with acknowledge, device health, entitlements/plan+usage. Delivers PORTAL-01..07 + SSE-01 in one phase.

### Claude's Discretion
- SSE event envelope shape, reconnect/backoff strategy, polling interval, staleness threshold value, NATS consumer durability mode, marker clustering, and exact screen layout within the Hi-Fi design contract — all at Claude's discretion, guided by the UI-SPEC and Phase-8 conventions.

</decisions>

<code_context>
## Existing Code Insights

### Reusable Assets
- `packages/ui` (`@heitsi/ui`) — shared kit from Phase 8: Btn, Ico, Badge, Table, Drawer, Modal, Stat, Toast, AdminShell, HeitsiMark, ThemeToggle, SearchInput. `AdminShell` is already prop-driven/route-agnostic (takes nav + brand + renderNavLink), so a `CustomerShell` follows the same pattern. `design/heitsi-hifi/hifi-styles.css` is the design-token stylesheet.
- **CANONICAL CUSTOMER UI SOURCE (MCP):** the real customer-portal screens live in the Claude Design project `82c7646b-3922-4683-9819-f9913a8f1596` ("Heitsi - Hi-Fi Prototype"). Pull exact JSX on demand via the DesignSync MCP (`get_file`): `hifi-kit.jsx` (defines `CustomerShell` — a TOP-NAV `.cnav` shell with `CUST_NAV`, plus `MapCanvas`, `Marker`, `Card`, `Stat`, charts), `hifi-customer.jsx` (`CustMap` — vehicle rail + map markers + selected-vehicle floating card + the "Live · updated 4s ago" staleness pill with a pulsing dot), `hifi-customer2.jsx` (`CustDashboard`, `CustVehicles`), `hifi-customer3.jsx` (`CustPlayback`, `CustAlerts` — alert feed with per-row Acknowledge + "Acknowledge all"). Port these 1:1 against `hifi-styles.css`, the same way Phase 8 ported the admin screens.
- Phase-8 `apps/admin-portal/lib/{auth.ts,bff.ts,auth-session.ts,actions/_shared.ts}` — copy the token-forwarding + per-request-session pattern (the security spine) into the customer portal.
- `apps/admin-portal/lib/bff.concurrency.test.ts` — the two-tenant concurrent no-leak test shape to replicate.

### Established Patterns
- BFFs are one `device-gateway` binary switched by `HandlerConfig.RouteSet` (`RouteSetCustomer`); `mountCustomerRoutes` wires the customer subset. Reads go through `WithTenant` + per-request tenant context (no RLS on gateway.* source tables; read_model.* has RLS).
- Go stack: Chi router, pgx+sqlc, goose migrations, `nats.go` jetstream package (NATS is already a dependency; the alert/processing consumers show the consumer pattern under `cmd/`).
- Next.js App Router with RSC reads via `bffFetch` + Server Actions for writes; cookie-persisted `[data-theme]`.

### Integration Points
- `services/device-gateway/api/routes.go` — add `GET /vehicles/locations` and the SSE endpoint to `mountCustomerRoutes` / the customer tracking subset.
- `cmd/customer-bff/` — the customer BFF binary (config already references NATS).
- `packages/ui/src/CustomerShell.tsx` + `index.ts` export; `apps/customer-portal/*` new app; root `pnpm-workspace.yaml`.

</code_context>

<specifics>
## Specific Ideas

- "Heitsi - Hi-Fi Prototype" is the visual contract; the prototype includes the customer/map view to match.
- Live map must not churn markers and must show staleness — explicit roadmap success criterion.
- SSE must degrade gracefully to polling — explicit roadmap success criterion.

</specifics>

<deferred>
## Deferred Ideas

- **Prototype "Live Video" + camera "Playback" screens (`CustLiveVideo`, video `CustPlayback`)** — these are the JT/T 1078 video milestone, NOT Phase 9. The customer nav drops "Live Video" for v1.1, and Phase-9 "trip replay" means **GPS ROUTE replay on the map** (the `CustMap` route trail), not camera playback. Prototype "Drivers"/"Reports" screens are also out of Phase-9 scope (no PORTAL requirement) — defer unless trivially derivable from existing reads.
- Keyed map-tile provider (MapTiler/Mapbox) — deferred; free tiles for v1.1, swap via env later.
- Mobile-BFF SSE / Flutter live updates — out of scope (mobile app is a separate track).
- The live Zitadel customer-portal client registration + token-audience check — implementation lands here but the live verification is a deferred human-validation item (mirrors Phase 8).

</deferred>
