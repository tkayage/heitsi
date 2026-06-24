# Phase 9: React (Next.js) Customer Portal + Live Updates — Research

**Researched:** 2026-06-24
**Domain:** Real-time fleet UI — Go JetStream→SSE fan-out, batch tenant-scoped reads, MapLibre GL live map, Next.js App Router SSE consumption with the Phase-8 token-forward security spine
**Confidence:** HIGH (backend grounded 1:1 in the codebase; frontend MEDIUM, verified against current npm + official docs)

## Summary

Almost all of the SSR/auth/kit/security foundation needed for Phase 9 already shipped in Phase 8 and is reused verbatim: `lib/auth.ts` (Auth.js v5 generic OIDC against Zitadel, forwarding the user's **access token**), `lib/bff.ts` (`bffFetch(path,{token})` — the stateless, zero-module-state chokepoint), the two-tenant concurrent no-leak test shape, the `@heitsi/ui` kit, and `hifi-styles.css`. The customer BFF binary (`cmd/customer-bff`) and its route set (`RouteSetCustomer` → `mountCustomerRoutes`) already mount every read this phase needs **except** the batch locations endpoint and the SSE stream. The position/alert pipeline (`telemetry.position.created`, `telemetry.alarm.created`, `telemetry.status.created` on stream `HEITSI_EVENTS`) and the read-model tables (`read_model.vehicle_latest_location`, `read_model.alert`, all FORCE-RLS, tenant-scoped via `WithTenant` + `set_config('app.tenant_id', …, true)`) are all in place.

The genuinely NEW work is four-cornered: (1) a Go **SSE endpoint on the customer BFF** fed by an **in-process NATS JetStream hub** that fans one consumer out to that tenant's connected browsers, tenant-filtered from the verified token's claim — the customer-bff currently has **no NATS dependency at all** (its config deliberately omits `NATS_URL`), so this is real new wiring; (2) a **batch `GET /vehicles/locations`** read returning every vehicle's latest position for the caller's tenant in one RLS-scoped query; (3) a **MapLibre GL** live map in a client-only component with in-place marker mutation and free/OSM tiles; (4) **browser SSE consumption** — and because `EventSource` cannot send an `Authorization` header, the token-forward contract is preserved by proxying SSE through a **same-origin Next.js route handler** that resolves the session server-side and pipes the BFF's stream back to the browser.

**Primary recommendation:** Build the SSE path as a tenant-scoped **in-process hub** in the customer-bff (one JetStream consumer per running process, demuxed to per-tenant subscriber sets keyed on the verified `tenant_id`); expose it at `GET /events` on `RouteSetCustomer` only; consume it from the browser via a Next.js **route-handler proxy** (`app/api/stream/route.ts`) that calls `auth()` and forwards the user's Bearer to the BFF, so the existing zero-module-state token-forward guarantee extends unbroken to the streaming path. Render the map with `react-map-gl/maplibre` (or raw `maplibre-gl`) inside a `next/dynamic(..., { ssr:false })` client component, mutating markers in place with `marker.setLngLat(...)`.

## User Constraints (from CONTEXT.md)

### Locked Decisions

**Live-Update Transport (SSE)**
- customer-bff subscribes to NATS JetStream (position + alert subjects) with a **tenant-filtered** consumer and streams events to the browser over **SSE** (`text/event-stream`). Matches the CDC→NATS→customer-bff principle.
- New SSE endpoint(s) on the customer BFF (e.g. `GET /events` / `GET /stream`) resolve the per-request user token → tenant claim and emit **only that tenant's** events. No cross-tenant events on the stream (extends the Phase-8 isolation contract to the streaming path; needs its own concurrent/isolation check).
- **Graceful fallback:** when SSE is unavailable, the client auto-falls-back to interval polling of the batch locations endpoint + `GET /alerts`.
- NATS client: the project-mandated `nats.go` `jetstream` package with a durable/ephemeral pull or push consumer; idempotent handling. The SSE hub fans one tenant-scoped subscription out to that tenant's connected browsers.

**Live Map**
- **MapLibre GL JS**.
- **Tile source: MapLibre free demo style / OpenStreetMap raster tiles — no API key, no billing.** Swappable to a keyed provider later via env (`NEXT_PUBLIC_MAP_STYLE_URL`) without code changes.
- **Markers update in place** (mutate lat/lng; no re-render, no churn) + a **staleness indicator** (last-update age per vehicle / global "stale" badge past a threshold).

**Backend Additions (device-gateway, RouteSetCustomer)**
- **New batch `GET /vehicles/locations`** — latest known position for every vehicle in the caller's tenant in one call (backs initial map render + polling fallback). Tenant-scoped read over the read model, same `WithTenant` + token-forward contract as existing customer reads.
- Reuse existing customer-BFF reads already mounted: `GET /vehicles/{id}/location`, `/vehicles/{id}/route` (trip replay), `/vehicles/{id}/trips`, `GET /alerts` + `POST /alerts/{id}/ack`, `GET /devices/{id}/health`, `GET /entitlements`.
- The new SSE endpoint(s) mount ONLY on `RouteSetCustomer` (and optionally mobile later) — not on admin/gateway sets.

**Frontend Reuse & Structure**
- New `apps/customer-portal` Next.js 15 (pinned, same as admin) under the existing root pnpm workspace.
- **Reuse `@heitsi/ui`**; promote `CustomerShell` into `packages/ui` so both portals consume the same shell + primitives. Add new shared primitives only if genuinely reusable.
- **Reuse the Phase-8 auth/`bffFetch` foundation 1:1**: per-request `auth()` token resolution, the stateless `bffFetch(path,{token})` chokepoint (zero module-scoped request state), Auth.js v5 generic OIDC against the same Zitadel issuer — but the customer portal needs its **OWN confidential client** whose token `aud` the customer-bff accepts (same live-IdP audience caveat as Phase 8, deferred to a manual VALIDATION gate).
- Same SSR isolation proof: a **two-tenant concurrent-request test** (covering both the request path AND the SSE stream) proves no cross-tenant leak.

**Phase Scope**
- **All six surfaces this phase:** live map (+SSE), per-vehicle trip replay, trip history, alert inbox with acknowledge, device health, entitlements/plan+usage. Delivers PORTAL-01..07 + SSE-01 in one phase.

### Claude's Discretion
- SSE event envelope shape, reconnect/backoff strategy, polling interval, staleness threshold value, NATS consumer durability mode, marker clustering, and exact screen layout within the Hi-Fi design contract — all at Claude's discretion, guided by the UI-SPEC and Phase-8 conventions.

### Deferred Ideas (OUT OF SCOPE)
- Prototype "Live Video" + camera "Playback" screens (`CustLiveVideo`, video `CustPlayback`) — JT/T 1078 video milestone, NOT Phase 9. "Trip replay" means **GPS ROUTE replay on the map** (the `CustMap` route trail), not camera playback. Prototype "Drivers"/"Reports" screens also out of Phase-9 scope.
- Keyed map-tile provider (MapTiler/Mapbox) — free tiles for v1.1, swap via env later.
- Mobile-BFF SSE / Flutter live updates — out of scope.
- Live Zitadel customer-portal client registration + token-audience check — implementation lands here but live verification is a deferred human-validation item (mirrors Phase 8).

## Phase Requirements

| ID | Description | Research Support |
|----|-------------|------------------|
| PORTAL-01 | Next.js App Router customer portal (`apps/customer-portal`) with SSR OIDC login → customer-bff | Reuse Phase-8 `lib/auth.ts` + `lib/bff.ts` 1:1 against the SAME Zitadel issuer; new confidential client. Architecture Patterns §Portal Scaffold |
| PORTAL-02 | Live map of tenant vehicles (MapLibre GL) backed by batch `GET /vehicles/locations` | New batch read over `read_model.vehicle_latest_location` (§Batch Locations); MapLibre client-only component (§Live Map) |
| PORTAL-03 | Per-vehicle route replay + trip history | Existing `GET /vehicles/{id}/route` (cursor-paginated `route_point`) + `GET /vehicles/{id}/trips`; replay animates a marker along the polyline (§Route Replay) |
| PORTAL-04 | Alert inbox with acknowledge | Existing `GET /alerts` + `POST /alerts/{id}/ack`; live prepend via SSE alarm events (§SSE) |
| PORTAL-05 | Device health view | Existing `GET /devices/{id}/health` (`read_model.device_health`) |
| PORTAL-06 | Entitlements / plan + usage | Existing `GET /entitlements` |
| PORTAL-07 | Staleness indicator + in-place marker updates (no churn) | `marker.setLngLat()` mutation + per-vehicle last-update age; staleness pill states (§Live Map, §Staleness) |
| SSE-01 | Live position/alert updates via SSE with graceful polling fallback | In-process JetStream hub → tenant-filtered SSE on customer-bff; browser proxied via Next.js route handler; fallback polls `GET /vehicles/locations` + `GET /alerts` (§SSE, §Fallback) |

## Architectural Responsibility Map

| Capability | Primary Tier | Secondary Tier | Rationale |
|------------|-------------|----------------|-----------|
| JetStream subscribe + tenant fan-out | API/Backend (customer-bff) | NATS broker | Tenant filtering must happen on the **verified** token claim server-side; the browser never sees other tenants' events |
| SSE stream emission (`text/event-stream`) | API/Backend (customer-bff, chi) | — | Long-lived HTTP response with `http.Flusher`; lives where the token is verified and tenant is resolved |
| Batch latest-locations read | API/Backend (customer-bff) | Database (read_model RLS) | One RLS-scoped query over `read_model.vehicle_latest_location`; tenant scoping by FORCE RLS |
| SSE auth proxy (inject user Bearer) | Frontend Server (Next.js route handler) | — | `EventSource` can't set headers; the route handler resolves `auth()` and forwards the Bearer — preserves the zero-module-state token-forward contract |
| Live map render + marker mutation | Browser/Client (MapLibre) | — | `maplibre-gl` needs `window`; must be client-only (`ssr:false`) |
| EventSource consumption + reconnect/backoff/fallback | Browser/Client | — | Connection lifecycle, staleness timing, and polling fallback are client concerns |
| Initial data fetch (RSC) | Frontend Server (RSC via `bffFetch`) | API/Backend | First map render + trip/alert/health/entitlement reads are server components forwarding the token |

## Standard Stack

### Core (NEW for this phase)
| Library | Version | Purpose | Why Standard |
|---------|---------|---------|--------------|
| `maplibre-gl` | 5.24.0 | The map engine (free, BSD-3, MapLibre fork of Mapbox GL JS v1) | [VERIFIED: npm registry] 3.1M weekly downloads, official `maplibre/maplibre-gl-js` repo; the locked map choice; no API key required |
| `react-map-gl` | 8.1.1 | React wrapper; import from `react-map-gl/maplibre` (mapLib defaults to `maplibre-gl`) | [VERIFIED: npm registry] 2M weekly downloads, official visgl repo; idiomatic declarative `<Map>`/`<Marker>`/`<Source>`/`<Layer>` for React. **Optional** — raw `maplibre-gl` in a `useRef`/`useEffect` is equally valid and gives finer no-churn control |
| `github.com/nats-io/nats.go` (`/jetstream` subpkg) | v1.52.0 (already a dep) | JetStream consumer for the SSE hub | [VERIFIED: codebase] mandated by CLAUDE.md; the `jetstream` package + `cons.Consume` callback pattern is already used by `services/device-gateway/consumer/consumer.go` |

### Supporting (REUSED — already shipped)
| Library | Version | Purpose | When to Use |
|---------|---------|---------|-------------|
| `next` | 15.5.19 (pin, match admin) | App Router portal | All of `apps/customer-portal` |
| `next-auth` | 5.0.0-beta.31 (+ `@auth/core` 0.41.2) | Auth.js v5 OIDC session | `lib/auth.ts` copied 1:1; only the client id/secret env differs |
| `react` / `react-dom` | 19.2.7 | UI | — |
| `vitest` | 3.2.6 (+ `@vitejs/plugin-react` 5.2.0, `jsdom` 29.1.1) | Client logic + component tests | Reconnect/backoff/fallback unit tests; the jsdom env is already installed for component tests |
| `github.com/go-chi/chi/v5` | v5.3.0 | BFF router | The SSE endpoint mounts as a chi `r.Get` |
| `github.com/coreos/go-oidc/v3` | v3.19.0 | Token verify in `OIDCAuthenticator` | The SSE handler reuses the SAME `TenantContext(authenticator)` middleware for tenant resolution |
| `github.com/jackc/pgx/v5` + sqlc | (existing) | Batch locations query | New sqlc query in `queries/tracking.sql` |

### Alternatives Considered
| Instead of | Could Use | Tradeoff |
|------------|-----------|----------|
| `react-map-gl/maplibre` | Raw `maplibre-gl` in `useEffect`/`useRef` | Raw gives the cleanest "mutate the existing marker, never re-create" control (PORTAL-07) and no extra dep; react-map-gl is more declarative but you fight React reconciliation to avoid marker churn. **Recommend raw `maplibre-gl` for the live-marker layer**; react-map-gl only if the team prefers JSX map composition |
| In-process JetStream **pull** consumer (hub) | JetStream **push** consumer | Pull is recommended (backpressure/slow-consumer control) and matches the existing `consumer.go` pattern. For a live tail an **ephemeral** consumer (no durable name) is appropriate — no replay needed; the browser already gets initial state from `GET /vehicles/locations` |
| One shared hub consumer + in-proc tenant demux | One JetStream consumer **per connected browser**, filtered by tenant subject | Per-connection consumers are simpler to reason about for isolation but cost a NATS consumer per open tab (does not scale); the shared-hub + verified-tenant demux is the standard fan-out. **Recommend shared hub** |
| SSE | WebSockets | SSE is one-directional (server→client), auto-reconnects, rides plain HTTP/1.1+HTTP/2, and is the locked choice. No bidirectional need here |

**Installation (frontend, in `apps/customer-portal`):**
```bash
pnpm --filter customer-portal add maplibre-gl@5.24.0
# optional declarative wrapper:
pnpm --filter customer-portal add react-map-gl@8.1.1
```
No Go deps to add — `nats.go` is already in `services/device-gateway/go.mod` (v1.52.0).

**Version verification:** `npm view maplibre-gl version` → `5.24.0` (published 2026-06-24); `npm view react-map-gl version` → `8.1.1`. Both confirmed against the official repos. `grep -E "^go |nats.go" services/device-gateway/go.mod` → `go 1.26.0`, `nats.go v1.52.0`.

## Package Legitimacy Audit

| Package | Registry | Age | Downloads | Source Repo | Verdict | Disposition |
|---------|----------|-----|-----------|-------------|---------|-------------|
| `maplibre-gl` | npm | created 2020-12 (5+ yrs) | 3,154,064/wk | github.com/maplibre/maplibre-gl-js | OK | Approved |
| `react-map-gl` | npm | mature (visgl) | 2,035,852/wk | github.com/visgl/react-map-gl | OK | Approved |
| `github.com/nats-io/nats.go` | Go (existing) | mature | — | github.com/nats-io/nats.go | OK | Already a dependency |

**Packages removed due to [SLOP] verdict:** none.
**Packages flagged as suspicious [SUS]:** none. (Neither package declares a `postinstall` script; both verified via `gsd-tools query package-legitimacy check --ecosystem npm`.)

All reused frontend packages (`next`, `next-auth`, `react`, `vitest`, etc.) were already audited and pinned in Phase 8 (08-RESEARCH Package Legitimacy Audit) and ship with `pnpm-lock.yaml` committed.

## Architecture Patterns

### System Architecture Diagram

```
  MC105 device ──JT808──► gateway ──persist raw──► Postgres gateway.*
                                                      │ (CDC / Debezium)
                                                      ▼
                                          NATS JetStream  HEITSI_EVENTS
                                          telemetry.position.created
                                          telemetry.alarm.created
                                          telemetry.status.created
                            ┌─────────────────────┴───────────────────────┐
                            ▼ (existing consumers, unchanged)              ▼ (NEW)
           tracking/alert consumers                          customer-bff SSE HUB
           write read_model.* (RLS)                          (1 ephemeral JS consumer)
                            │                                       │ demux by tenant_id
                            ▼                                       │ (in-proc Go channels)
              read_model.vehicle_latest_location      ┌────────────┴───────────┐
              read_model.alert / route_point / trip   ▼ tenant A subs   ▼ tenant B subs
                            │                          (only A's events) (only B's events)
                            │                                  │
        GET /vehicles/locations (NEW, batch, RLS)              │ text/event-stream
        GET /vehicles/{id}/location|route|trips                │
        GET /alerts  POST /alerts/{id}/ack                     │
        GET /devices/{id}/health   GET /entitlements           │
                            │                                  │
   ═══════ customer-bff (RouteSetCustomer, chi, TenantContext+RLS) ═══════
                            ▲                                  ▲
                            │ Bearer (user access token)       │ Bearer (proxied)
                            │                                  │
   ┌────────────────────────┴──────────────────────────────────┴──────────────┐
   │  apps/customer-portal (Next.js App Router)                                │
   │   RSC reads ──► lib/bffFetch(path,{token from auth()})  [initial render]  │
   │   app/api/stream/route.ts ──► auth() ──► fetch(BFF /events, Bearer)       │
   │                               └─ pipe upstream ReadableStream ───────────┐│
   └────────────────────────────────────────────────────────────────────────┼┘
                                                                              ▼
                            Browser (client component, ssr:false)
                            EventSource('/api/stream')  ──► MapLibre markers
                            on error / unsupported ──► poll GET /vehicles/locations
```

### Component Responsibilities
| Component | File (new / existing) | Responsibility |
|-----------|----------------------|----------------|
| SSE hub | NEW `services/device-gateway/<pkg>/hub.go` (e.g. `sse` or `live`) | One JetStream `Consume` callback decodes the envelope, demuxes to per-tenant subscriber channels |
| SSE handler | NEW method on `*HandlerConfig` (e.g. `config.Events`) | `text/event-stream`, registers the caller's channel for `TenantFromContext`, flushes events, heartbeats, deregisters on `r.Context().Done()` |
| Batch locations | NEW `config.VehicleLocations` + `queries/tracking.sql` `ListVehicleLatestLocations` | One RLS-scoped `SELECT … FROM read_model.vehicle_latest_location` (no explicit tenant filter) under `WithTenant` |
| customer-bff main/config | MODIFY `cmd/customer-bff/{main.go,config.go}` | Add `NATS_URL`; build + start the hub; pass it into `HandlerConfig` |
| SSE proxy | NEW `apps/customer-portal/app/api/stream/route.ts` | `auth()` → fetch BFF `/events` with the user Bearer → pipe `ReadableStream` back |
| Live map | NEW client component under `apps/customer-portal/app/(portal)/map/` | `next/dynamic(ssr:false)`; MapLibre; in-place marker mutation; EventSource + fallback |
| CustomerShell | NEW `packages/ui/src/CustomerShell.tsx` | Promoted top-nav shell (prop-driven, route-agnostic, same contract as `AdminShell`) |

### Pattern 1: In-process JetStream → tenant-demuxed SSE hub
**What:** A single long-lived `Consume` per BFF process, broadcasting each decoded `events.Envelope` only to the subscriber set whose `tenant_id` matches `env.TenantID`.
**When to use:** The SSE backend for SSE-01.
**Key points (grounded in the existing `consumer.go`):**
- Use the `jetstream` package (`jetstream.New(nc)`, `stream.CreateOrUpdateConsumer`, `cons.Consume(cb)`); always `defer consumeCtx.Stop()` (avoids leaked goroutines).
- Use an **ephemeral** consumer (no `Durable`) filtered on `telemetry.position.created`, `telemetry.alarm.created` (and optionally `telemetry.status.created`) — a live tail needs no replay/dedup, since initial state comes from `GET /vehicles/locations`. This INVERTS the tracking/alert consumers, which are durable + deduped because they WRITE; the hub only READS-and-forwards.
- The envelope already carries `TenantID uuid.UUID` (`packages/shared-events/envelope.go`) — demux on it directly. **Never** trust a client-supplied tenant; the subscriber's tenant is the one resolved by `TenantContext`/`OIDCAuthenticator` from the verified token.
- Each connected client = one buffered Go channel registered under its `tenant_id`. Hub broadcast does a **non-blocking** send (`select { case ch <- ev: default: /* drop or mark stale */ }`) so one slow browser can't stall the hub.
```go
// Source: existing pattern, services/device-gateway/consumer/consumer.go (Consume + Stop)
consumeCtx, err := cons.Consume(func(msg jetstream.Msg) {
    var env events.Envelope
    if json.Unmarshal(msg.Data(), &env) == nil {
        hub.Broadcast(env) // demux by env.TenantID to that tenant's SSE channels
    }
    _ = msg.Ack() // read-only tail: ack immediately (no DB effect to gate on)
})
defer consumeCtx.Stop()
```

### Pattern 2: chi SSE endpoint (Go)
**What:** A long-lived handler streaming `text/event-stream`.
**Example:**
```go
// Source: WebSearch (Go SSE patterns) + chi uses stdlib w/r so this applies directly
func (h *HandlerConfig) Events(w http.ResponseWriter, r *http.Request) {
    tenantID, ok := TenantFromContext(r.Context()) // verified-token tenant — the isolation gate
    if !ok { forbidden(w); return }
    w.Header().Set("Content-Type", "text/event-stream")
    w.Header().Set("Cache-Control", "no-cache")
    w.Header().Set("Connection", "keep-alive")
    rc := http.NewResponseController(w)

    ch := h.Hub.Subscribe(tenantID) // registers a buffered chan under tenantID
    defer h.Hub.Unsubscribe(tenantID, ch)

    heartbeat := time.NewTicker(25 * time.Second)
    defer heartbeat.Stop()
    for {
        select {
        case <-r.Context().Done(): // client disconnected
            return
        case ev := <-ch:
            // SSE frame: event: <type>\n data: <json>\n\n
            if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.EventType, ev.JSON); err != nil {
                return // combine ctx.Done with write-error: abrupt drops may not trigger Done
            }
            _ = rc.Flush()
        case <-heartbeat.C:
            if _, err := io.WriteString(w, ": hb\n\n"); err != nil { return }
            _ = rc.Flush()
        }
    }
}
```
- The handler runs INSIDE the existing global middleware chain (`correlationMiddleware` → `TenantContext`). Tenant is resolved exactly as for every other customer read — **no new tenant code path**.
- Mount it on `RouteSetCustomer` only (under the existing `RequireRole("tenant-admin","operator")` group), never on admin/gateway/mobile.

### Pattern 3: Next.js route-handler SSE proxy (preserves the token-forward contract)
**What:** `EventSource` cannot set an `Authorization` header. Rather than putting tokens in query strings (they leak to logs), proxy the stream through a same-origin Next.js route handler that resolves the session server-side.
**Example:**
```ts
// Source: WebSearch (EventSource header limitation; fetch+ReadableStream proxy)
// apps/customer-portal/app/api/stream/route.ts
export const dynamic = "force-dynamic";
export async function GET() {
  const session = await auth();            // per-request, server-only (same as bffFetch)
  if (!session?.accessToken) return new Response("unauthorized", { status: 401 });
  const upstream = await fetch(`${process.env.CUSTOMER_BFF_URL}/events`, {
    headers: { Authorization: `Bearer ${session.accessToken}` }, // user token — never god-mode
    cache: "no-store",
  });
  return new Response(upstream.body, {       // pipe the SSE stream straight through
    headers: { "Content-Type": "text/event-stream", "Cache-Control": "no-cache", Connection: "keep-alive" },
  });
}
```
- The browser does `new EventSource('/api/stream')` (same-origin, no headers needed). The token stays server-side; the zero-module-state guarantee holds because `auth()` is per-request and the token is never a module variable (identical structural property to `bffFetch`).
- **Isolation note:** this proxy is part of the streaming token-forward path the two-tenant test must cover (CONTEXT requires the no-leak test to cover the SSE stream).

### Pattern 4: MapLibre live map (client-only, no marker churn)
**What:** A client component that creates the map once and **mutates** markers in place.
**Example:**
```ts
// Source: WebSearch (MapLibre setLngLat no-churn) + maplibre-gl docs
// app/(portal)/map/MapView.client.tsx  (loaded via next/dynamic(..., { ssr:false }))
const markers = useRef(new Map<string, maplibregl.Marker>());
function applyUpdate(v: { vehicleId: string; lng: number; lat: number }) {
  const existing = markers.current.get(v.vehicleId);
  if (existing) { existing.setLngLat([v.lng, v.lat]); }   // MUTATE — no remove/recreate
  else { markers.current.set(v.vehicleId, new maplibregl.Marker(el).setLngLat([v.lng, v.lat]).addTo(map)); }
}
```
```ts
// app/(portal)/map/page.tsx  (or a wrapper) — SSR-safe import
const MapView = dynamic(() => import("./MapView.client"), { ssr: false, loading: () => <MapSkeleton /> });
```
- Style: `process.env.NEXT_PUBLIC_MAP_STYLE_URL ?? '<MapLibre demo / OSM raster style>'` (swappable to a keyed provider later, no code change — matches the locked decision).
- Import `maplibre-gl/dist/maplibre-gl.css`.
- For very large fleets, prefer a single GeoJSON `Source` + symbol `Layer` with `source.setData(...)` over N DOM `Marker`s (one update call, GPU-rendered). DOM markers are fine for the v1.1 scale; note this as a future optimization.

### Pattern 5: Browser SSE consumption with backoff + polling fallback
- `EventSource` auto-reconnects, but cap it: on repeated `onerror` (or if `EventSource` is unavailable / proxy strips the stream), switch to **interval polling** of `GET /vehicles/locations` (+ `GET /alerts`). Surface the four staleness states from the UI-SPEC: Live / Stale / Reconnecting / Polling.
- Track a per-vehicle `lastUpdateAt`; if no event arrives past the threshold, flip the pill to **Stale** (amber). Respect `prefers-reduced-motion` for the pulsing dot.
- Keep all SSE/fetch logic in a small testable hook (e.g. `useLiveLocations`) so the reconnect/backoff/fallback state machine is unit-testable in vitest without a real network.

### Anti-Patterns to Avoid
- **One JetStream consumer per browser tab** — does not scale; use the shared hub + verified-tenant demux.
- **Putting the access token in the SSE URL query string** — leaks into BFF/proxy logs, browser history, referrer. Use the same-origin route-handler proxy.
- **Trusting any client-supplied tenant on the stream** — tenant comes ONLY from the verified token via `TenantContext`, exactly like every other read.
- **Re-creating markers each tick** — violates PORTAL-07; mutate with `setLngLat`.
- **Blocking the hub on a slow subscriber** — broadcast must be non-blocking (drop/mark-stale on a full channel).
- **Importing `maplibre-gl` in a server component** — it touches `window`; must be `ssr:false`.
- **Adding RLS-bypassing tenant filters in the batch query** — follow the no-explicit-tenant-filter convention (FORCE RLS is the gate; `tenant_id` is still the leading param/PK).

## Don't Hand-Roll

| Problem | Don't Build | Use Instead | Why |
|---------|-------------|-------------|-----|
| Map rendering / tiles / pan-zoom | A custom canvas/SVG map | `maplibre-gl` | Tile loading, projection, gestures, GPU rendering, accessibility all solved |
| SSE reconnect | A manual XHR poll loop with custom backoff for the happy path | Browser `EventSource` (auto-reconnect) + a thin fallback only when SSE truly fails | EventSource already does Last-Event-ID reconnect; only the fallback needs authoring |
| OIDC session / refresh / token forward | New auth code | Copy Phase-8 `lib/auth.ts` + `lib/bff.ts` verbatim | The security spine + its no-leak test already exist and passed |
| Tenant scoping on reads | Manual `WHERE tenant_id=` in every query | `WithTenant(...)` + FORCE RLS (existing convention) | Compile-time-ish + DB-enforced; a context-less query sees zero rows |
| JetStream consume loop | A bespoke NATS subscription | `consumer.go`'s `jetstream.Consume` + `Stop()` shape | Backpressure, ack, goroutine cleanup already worked out |
| Flushing SSE | Manual `http.Flusher` type assertions | `http.NewResponseController(w).Flush()` | The current idiom (Go 1.20+); avoids interface-assert boilerplate |

**Key insight:** Phase 9 is ~80% reuse. The only truly novel code is the JetStream→SSE hub (a few hundred lines of Go), one batch SQL query + handler, the Next.js SSE proxy route, and the MapLibre client component. Everything else is a copy-with-renamed-env of Phase 8.

## Common Pitfalls

### Pitfall 1: customer-bff has NO NATS dependency today
**What goes wrong:** Plans assume the customer-bff already connects to NATS; it does not.
**Why:** `cmd/customer-bff/config.go` deliberately omits `NATS_URL` ("BFFs never consume events — BFF-01"). The SSE hub is the first NATS consumer in a BFF process.
**How to avoid:** The plan MUST add `NATS_URL` to `Config`, dial NATS in `main.go`, build the hub, and thread it into `HandlerConfig`. Treat the hub as a long-lived component with graceful shutdown (mirror the consumer mains' drain). Note this breaks the prior "BFFs never touch NATS" invariant — call it out explicitly.

### Pitfall 2: SSE breaks tenant isolation if the demux trusts the wrong tenant
**What goes wrong:** A subscriber receives another tenant's positions/alerts.
**Why:** The hub fans out by `tenant_id`; if the subscriber is keyed on anything other than the verified-token tenant, isolation leaks.
**How to avoid:** Key the SSE channel on `TenantFromContext(r.Context())` only (resolved by `OIDCAuthenticator` from the signed claim). Broadcast matches `env.TenantID == subscriberTenant`. The two-tenant concurrent test MUST drive the SSE path (two clients, two tenants, assert no cross-tenant event) — this is an explicit CONTEXT requirement.

### Pitfall 3: EventSource + Authorization header
**What goes wrong:** Developers try to pass the Bearer to `new EventSource(url, {headers})` — unsupported; or they put the token in the query string (leaks to logs).
**How to avoid:** Same-origin Next.js route-handler proxy (Pattern 3). The browser hits `/api/stream` with no headers; the server forwards the user's Bearer.

### Pitfall 4: Marker churn / map re-init on every render
**What goes wrong:** Markers flicker / map re-creates on each state update; CPU spikes; PORTAL-07 fails.
**How to avoid:** Create the map once in a `useEffect([])`; hold markers in a `useRef(Map)`; mutate with `setLngLat`. Never key markers off React state that re-renders the map.

### Pitfall 5: Idle-connection proxy timeouts kill the SSE stream
**What goes wrong:** A reverse proxy / load balancer closes an "idle" SSE connection after ~30–60s with no bytes.
**How to avoid:** Heartbeat comment frames (`: hb\n\n`) every ~25s from the single SSE select loop; set `WriteTimeout` appropriately on the customer-bff `http.Server` (the current 15s `WriteTimeout` would KILL an SSE stream — the plan MUST exempt the SSE route or raise/disable WriteTimeout for it, e.g. via a per-route server or `ResponseController.SetWriteDeadline`).

### Pitfall 6: Buffered SSE output (no flush) batches events
**What goes wrong:** Events arrive in bursts, not real-time.
**How to avoid:** `rc.Flush()` after every frame.

### Pitfall 7: Slow subscriber stalls the hub
**What goes wrong:** One stuck browser blocks the broadcast goroutine; all tenants' streams freeze.
**How to avoid:** Non-blocking send to each subscriber channel; drop (and let the client fall to Stale) on a full buffer.

## Code Examples

### Batch latest-locations query (new, follows the no-tenant-filter RLS convention)
```sql
-- Source: queries/tracking.sql convention (GetVehicleLatestLocation) — add:
-- name: ListVehicleLatestLocations :many
-- Read API: GET /vehicles/locations. Every vehicle's latest position for the caller's
-- tenant in one call. RLS scopes it (NO explicit tenant filter); the
-- vehicle_latest_location_tenant_idx (tenant_id, vehicle_id) serves it.
SELECT tenant_id, vehicle_id, device_id, latitude, longitude, speed, heading, last_position_at, updated_at
FROM read_model.vehicle_latest_location
ORDER BY vehicle_id;
```
```go
// Handler (mirrors VehicleLocation in api/tracking_handler.go, but :many, no 404)
func (h *HandlerConfig) VehicleLocations(w http.ResponseWriter, r *http.Request) {
    tenantID, ok := TenantFromContext(r.Context())
    if !ok { forbidden(w); return }
    var rows []sqlc.ReadModelVehicleLatestLocation
    rerr := sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
        out, qerr := sqlc.New(tx).ListVehicleLatestLocations(r.Context())
        if qerr != nil { return qerr }
        rows = out
        return nil
    })
    if rerr != nil { writeJSON(w, http.StatusInternalServerError, map[string]string{"error":"internal error"}); return }
    if rows == nil { rows = []sqlc.ReadModelVehicleLatestLocation{} }
    writeJSON(w, http.StatusOK, rows)
}
```
Mount in `mountCustomerRoutes` (and reuse on the existing tracking group, gated `RequireRole("tenant-admin","operator")`):
```go
r.Get("/vehicles/locations", config.VehicleLocations) // NB: route must be registered BEFORE /vehicles/{id}/... to avoid chi treating "locations" as an {id}
```
**Routing gotcha:** chi matches `/vehicles/{id}/...` patterns; `/vehicles/locations` is a sibling static path. Register the static `/vehicles/locations` route so it doesn't collide with `/vehicles/{id}/location`. (They differ — `/locations` vs `/{id}/location` — but verify ordering during planning.)

## Runtime State Inventory

Phase 9 is greenfield-additive (new app, new endpoints, new hub) — not a rename/refactor/migration. No existing stored data, OS-registered state, or build artifacts are being renamed. **One new piece of live config** is introduced and must be tracked:

| Category | Items Found | Action Required |
|----------|-------------|------------------|
| Stored data | None — no key/collection/id is being renamed. New rows are reads only | None |
| Live service config | **customer-bff gains a `NATS_URL` env** (new). Customer-portal gains `CUSTOMER_BFF_URL`, `OIDC_CLIENT_ID/SECRET`, `AUTH_SECRET`, `AUTH_URL`, `NEXT_PUBLIC_MAP_STYLE_URL` | Provision env in deploy + `.env.example`; document in the portal README + Zitadel bootstrap |
| OS-registered state | None | None |
| Secrets/env vars | **New Zitadel confidential client** for `apps/customer-portal` (distinct from the admin client); its `aud` must be accepted by customer-bff's `OIDC_AUDIENCE` | Register client (manual VALIDATION gate, mirrors Phase 8); customer-bff `OIDC_AUDIENCE` unchanged if same project audience is granted |
| Build artifacts | New `apps/customer-portal` + `packages/ui/CustomerShell` — additive; `pnpm-lock.yaml` updates | `pnpm install`; commit lockfile |

## Common Pitfalls (cross-reference) — see §Common Pitfalls above for the full set.

## State of the Art

| Old Approach | Current Approach | When Changed | Impact |
|--------------|------------------|--------------|--------|
| `http.Flusher` type assertion | `http.NewResponseController(w).Flush()` / `.SetWriteDeadline()` | Go 1.20 | Cleaner flush + per-response write-deadline control (needed to exempt SSE from the server WriteTimeout) |
| Mapbox GL JS (proprietary, keyed) | MapLibre GL JS (BSD-3, free tiles) | fork 2020+ | No API key/billing for v1.1 (locked) |
| `react-map-gl` mapbox-only | `react-map-gl/maplibre` subpath (mapLib defaults to maplibre-gl) | react-map-gl v7+ | No `mapLib` prop wiring needed |
| Legacy `nc.JetStream()` | `nats.go/jetstream` package | nats.go ≥1.x | Already adopted in `consumer.go`; use it for the hub |

**Deprecated/outdated:** Do not use the legacy `nc.JetStream()` API (CLAUDE.md "What NOT to Use"); use the `jetstream` subpackage as the existing consumers do.

## Assumptions Log

| # | Claim | Section | Risk if Wrong |
|---|-------|---------|---------------|
| A1 | An **ephemeral** (non-durable) hub consumer is correct for a live tail (no replay/dedup needed because initial state comes from the batch endpoint) | Pattern 1 | If missed events between connect and first batch matter, a short-lived durable or a "catch-up" replay window might be wanted. Low risk for live tracking; Claude's-discretion per CONTEXT (consumer durability mode) |
| A2 | The SSE event envelope shape is Claude's discretion; recommend reusing `events.Envelope` fields (`event_type`, `tenant_id`, `vehicle_id`, `payload`) projected to a minimal client JSON | Pattern 2/5 | Explicitly Claude's discretion in CONTEXT — no user confirmation needed |
| A3 | The customer-portal's Zitadel client can be granted the SAME BFF project audience as admin, so customer-bff's existing `OIDC_AUDIENCE` need not change | Runtime State Inventory | If a separate audience is required, customer-bff config changes. Deferred to the manual VALIDATION gate (mirrors Phase 8) |
| A4 | Free MapLibre demo / OSM raster style is usable without a key for v1.1 dev/demo | Pattern 4 | OSM tile usage policy may rate-limit production traffic; the env-swappable style URL mitigates (swap to a keyed provider later, per deferred decision) |
| A5 | DOM `Marker` + `setLngLat` is adequate at v1.1 fleet sizes; GeoJSON-source layer is a future optimization | Pattern 4 | If a tenant has thousands of vehicles, DOM markers degrade — note as a known scaling boundary |

**These are LOW-risk and mostly fall under explicitly-granted Claude's-discretion areas. A3 is the one that touches a deferred human-validation gate.**

## Open Questions (RESOLVED)

> All three resolved during planning (2026-06-24) and wired into the plans: Q1 → per-route `SetWriteDeadline(time.Time{})` on the SSE handler (plan 09-02). Q2 → register `/vehicles/locations` before the `{id}` param route + a `routes_test.go` assertion (plan 09-01). Q3 → emit a lightweight "alert changed for vehicle X" SSE event and let the client refetch `/alerts` (no DB read in the hub) (plans 09-02/09-05).

1. **customer-bff `http.Server` WriteTimeout vs long-lived SSE** — RESOLVED: per-route `SetWriteDeadline(zero)` (09-02).
   - What we know: the current server sets `WriteTimeout: 15s`, which would kill an SSE stream.
   - What's unclear: whether to run the SSE route on a separate server/listener, exempt it via `ResponseController.SetWriteDeadline(time.Time{})`, or relax the global timeout.
   - Recommendation: per-route `SetWriteDeadline(zero)` on the SSE handler (keeps the slow-loris protection on all other routes). Decide in planning.

2. **Static `/vehicles/locations` vs `/vehicles/{id}/location` route ordering in chi**
   - What we know: both live under the tracking group; the paths are distinct.
   - What's unclear: chi pattern precedence with a static segment alongside a param segment at the same depth.
   - Recommendation: register and add a `routes_test.go` assertion that `GET /vehicles/locations` resolves to `VehicleLocations` (not a `{id}` 400). Low effort, removes ambiguity.

3. **Alert SSE payload completeness**
   - What we know: `telemetry.alarm.created` carries the raw alarm; the read-model `alert` row (id, severity, status) is written by the alert consumer slightly later.
   - What's unclear: whether the SSE alert event should carry the read-model alert row (requires a read) or just signal "refresh alerts."
   - Recommendation: emit a lightweight "alert changed for vehicle X" SSE event and let the client refetch `GET /alerts` (or its delta), avoiding a DB read inside the hub. Claude's discretion.

## Environment Availability

| Dependency | Required By | Available | Version | Fallback |
|------------|------------|-----------|---------|----------|
| NATS JetStream (`HEITSI_EVENTS`) | SSE hub | ✓ (existing broker) | 2.11.x line | — |
| `nats.go` `/jetstream` | SSE hub | ✓ | v1.52.0 | — |
| Go toolchain | customer-bff build | ✓ | go 1.26.0 / toolchain 1.26.4 | — |
| pnpm workspace | customer-portal | ✓ | pnpm 10.33.0 | — |
| MapLibre demo / OSM raster tiles | live map | ✓ (public, no key) | — | Env-swappable keyed provider (deferred) |
| Zitadel issuer | portal login | ✓ (Phase 6) | — | header-auth dev seam for local tests |

**Missing dependencies with no fallback:** none.
**Missing dependencies with fallback:** map tiles (free → keyed provider, deferred).

## Validation Architecture

### Test Framework
| Property | Value |
|----------|-------|
| Frontend framework | vitest 3.2.6 + @vitejs/plugin-react 5.2.0 (+ jsdom 29.1.1 for component tests) |
| Frontend config | `apps/customer-portal/vitest.config.ts` (clone admin's; add a jsdom project for component/hook tests) — **Wave 0** |
| Backend framework | Go `testing` + `stretchr/testify` + `testcontainers-go` (Postgres/NATS) |
| Frontend quick run | `pnpm --filter customer-portal exec vitest run lib/**/*.test.ts` |
| Backend quick run | `go test ./services/device-gateway/api/... -run <name> -short` |
| Full suite | `pnpm -r exec vitest run` + `go test ./...` |

### Phase Requirements → Test Map
| Req ID | Behavior | Test Type | Automated Command | File Exists? |
|--------|----------|-----------|-------------------|-------------|
| SSE-01 | JetStream event for tenant A reaches A's SSE channel, NOT B's | unit (Go, hub-level) | `go test ./services/device-gateway/<sse-pkg>/ -run TestHubTenantDemux` | ❌ Wave 0 |
| SSE-01 / PORTAL-07 | Two-tenant concurrent SSE: A's stream never carries B's events (full handler stack) | integration (Go, httptest + 2 tenants) | `go test ./services/device-gateway/api/ -run TestSSETenantIsolation` | ❌ Wave 0 (extend `bff_isolation_test.go` shape) |
| PORTAL-02 | `GET /vehicles/locations` returns only the caller tenant's rows (RLS) | integration (Go, testcontainers, 2 tenants) | `go test ./services/device-gateway/api/ -run TestVehicleLocationsIsolation` | ❌ Wave 0 (clone `TestBFFTenantIsolation`) |
| SSE-01 | Client reconnect/backoff + fallback-to-polling state machine | unit (vitest, hook, mocked EventSource/fetch) | `pnpm --filter customer-portal exec vitest run lib/useLiveLocations.test.ts` | ❌ Wave 0 |
| PORTAL-07 | Marker updates in place (setLngLat called, marker NOT recreated) | unit (vitest, mocked maplibre Marker) | `pnpm --filter customer-portal exec vitest run lib/markers.test.ts` | ❌ Wave 0 |
| PORTAL-01 / ADMIN-06 analog | bffFetch forwards the user token verbatim, zero module state, two-tenant concurrent no-leak | unit (vitest) | `pnpm --filter customer-portal exec vitest run lib/bff.test.ts lib/bff.concurrency.test.ts` | ❌ Wave 0 (copy from admin-portal) |
| PORTAL-03 | Route replay reads `/vehicles/{id}/route` + `/trips` (existing endpoints) | covered by existing tracking_handler_test.go | `go test ./services/device-gateway/api/ -run TestRoute` | ✅ (backend) |
| SSE route mount | `/events` mounts on customer set, NOT admin/gateway/mobile | unit (Go) | `go test ./services/device-gateway/api/ -run TestRouteSet` | ❌ Wave 0 (extend `routes_test.go`) |

### Sampling Rate
- **Per task commit:** the relevant quick command (Go `-run <name> -short`, or the single vitest file).
- **Per wave merge:** `go test ./services/device-gateway/... -short` + `pnpm --filter customer-portal exec vitest run`.
- **Phase gate:** full `go test ./...` (testcontainers up) + `pnpm -r exec vitest run` green before `/gsd-verify-work`.

### Wave 0 Gaps
- [ ] `apps/customer-portal/vitest.config.ts` (+ a jsdom test project for hooks/components) — clone admin's.
- [ ] `apps/customer-portal/lib/{auth.ts,bff.ts}` + `bff.test.ts` + `bff.concurrency.test.ts` — copy from admin-portal (PORTAL-01 spine).
- [ ] `lib/useLiveLocations.test.ts` (reconnect/backoff/fallback) + `lib/markers.test.ts` (no-churn) — new.
- [ ] Go: `TestHubTenantDemux` (hub unit), `TestSSETenantIsolation` (two-tenant SSE handler), `TestVehicleLocationsIsolation` (batch read RLS), `routes_test.go` SSE-mount assertion — new, cloning `bff_isolation_test.go` / `routes_test.go`.
- [ ] testcontainers NATS fixture for the SSE integration test (Postgres fixture already exists in `internal/testsupport`; add NATS if not present).

## Security Domain

`security_enforcement: true`, ASVS level 1. The SSE stream EXTENDS the Phase-8 isolation surface to a long-lived connection — the central new threat is cross-tenant event leakage on the stream.

### Applicable ASVS Categories
| ASVS Category | Applies | Standard Control |
|---------------|---------|-----------------|
| V2 Authentication | yes | Reuse `OIDCAuthenticator` (verify sig/iss/aud/exp before any claim); customer portal forwards the user's access token only |
| V3 Session Management | yes | Auth.js v5 HttpOnly encrypted cookie; access token server-only (never `NEXT_PUBLIC_`, never client prop); SSE proxy reads it via `auth()` per-request |
| V4 Access Control | yes | `RequireRole("tenant-admin","operator")` on the SSE + batch routes; tenant from verified claim only; SSE demux keyed on verified `tenant_id` |
| V5 Input Validation | yes | Vehicle ids parsed as UUID; query limits clamped (existing `parseLimit`); no client-supplied tenant accepted anywhere |
| V6 Cryptography | no (none authored) | All crypto is go-oidc / Auth.js; never hand-rolled |
| V8 Logging | yes | Never log the Bearer/token (existing discipline); correlation-id middleware already wraps the SSE route |

### Known Threat Patterns for {Go SSE hub + Next.js SSE proxy + MapLibre}
| Pattern | STRIDE | Standard Mitigation |
|---------|--------|---------------------|
| Cross-tenant event on the SSE stream | Information Disclosure | Demux on verified-token `tenant_id`; broadcast match `env.TenantID == subscriber`; two-tenant SSE no-leak test |
| Token in SSE URL query string leaking to logs | Information Disclosure | Same-origin route-handler proxy injects the Bearer server-side; no token in URL |
| Client-supplied tenant header on the stream | Spoofing / EoP | Tenant resolved ONLY from the signed claim (`TenantContext`); portal sets no tenant header |
| Slow/abandoned SSE client exhausting hub | DoS | Non-blocking broadcast + bounded per-client buffers; `MaxAckPending`/`Stop()` discipline on the consumer; idle heartbeat + disconnect cleanup |
| Unbounded connections per tenant | DoS | Consider a per-tenant connection cap; bounded subscriber buffers; server read/idle timeouts (SSE write-deadline exempted, others kept) |
| Map style URL injection | Tampering | `NEXT_PUBLIC_MAP_STYLE_URL` is operator-set env, not user input |

## Project Constraints (from CLAUDE.md)
- **NATS JetStream + `nats.go/jetstream` package** mandated; no legacy `nc.JetStream()`; no new broker.
- **Chi v5** router; **pgx v5 + sqlc**; **goose** migrations (a new sqlc query, no new migration needed — `vehicle_latest_location` exists).
- **Next.js App Router** (RSC reads via `bffFetch`, Server Actions for writes).
- **Token-forwarding, never god-mode**; **tenant isolation on every read AND on the SSE stream**; tenant from signed claim only.
- **Multi-tenancy**: every service tenant-aware; `WithTenant` + FORCE RLS on read_model.
- **slog** structured logs with correlation IDs (the SSE route inherits the correlation middleware).
- **DoD**: tenant isolation enforced, basic validation, structured logs, error handling, unit tests for business logic, integration tests where applicable, visible in the frontend, documented in the service README.

## Sources

### Primary (HIGH confidence — codebase ground truth)
- `services/device-gateway/api/routes.go`, `tracking_handler.go`, `oidc_authenticator.go` — existing customer routes, read-model handler shape, tenant resolution.
- `services/device-gateway/consumer/consumer.go` — the `jetstream` Consume/Stop pattern to clone for the hub.
- `services/device-gateway/cmd/{customer-bff,tracking,alert}/{main.go,config.go}` — BFF composition root; customer-bff has NO NATS today; consumer mains' subjects + drain.
- `packages/shared-events/envelope.go` — the `events.Envelope` (`tenant_id`, `vehicle_id`, `event_type`, `payload`).
- `packages/shared-config/tenant_tx.go` — `WithTenant` / `set_config('app.tenant_id', …, true)`.
- `services/device-gateway/migrations/00006_…` + `00011_…`, `queries/tracking.sql` — `vehicle_latest_location` schema + the no-tenant-filter RLS query convention.
- `apps/admin-portal/lib/{auth.ts,bff.ts}` + `08-02-SUMMARY.md` + `bff_isolation_test.go` — the exact reuse + test shapes.

### Secondary (MEDIUM confidence — current docs/registry, web-verified)
- npm registry: `maplibre-gl` 5.24.0, `react-map-gl` 8.1.1 (versions + downloads + repos verified via `npm view` and `gsd-tools package-legitimacy`).
- [react-map-gl upgrade guide / maplibre subpath](https://visgl.github.io/react-map-gl/docs/upgrade-guide) — `react-map-gl/maplibre`, mapLib default.
- [MapLibre GL JS docs](https://maplibre.org/maplibre-gl-js/docs/) — map engine, styles.
- [Go SSE patterns](https://packagemain.tech/p/implementing-server-sent-events-in-go) + [oneuptime SSE in Go](https://oneuptime.com/blog/post/2026-01-25-server-sent-events-streaming-go/view) — Flusher/ResponseController, ctx.Done + write-error, heartbeat.
- [EventSource header limitation / proxy](https://dev.to/napster_rj/what-are-server-sent-events-sse-a-developers-guide-for-2026-4jb6) — fetch+ReadableStream proxy, cookie/query tradeoffs.
- [NATS JetStream consumers](https://docs.nats.io/nats-concepts/jetstream/consumers) + [jetstream pkg](https://pkg.go.dev/github.com/nats-io/nats.go/jetstream) — ephemeral vs durable, pull vs push, fan-out, Stop().
- [Mapbox/Next.js dynamic ssr:false](https://medium.com/@timothyde/making-next-js-and-mapbox-gl-js-get-along-a99608667e67) — client-only map pattern.

## Metadata

**Confidence breakdown:**
- Backend (SSE hub, batch read, routing, isolation): HIGH — every pattern grounded in existing codebase files; only the WriteTimeout/route-ordering details are open questions.
- Frontend stack (MapLibre, react-map-gl, Next dynamic): MEDIUM — versions verified against npm today; integration patterns from current docs/community.
- SSE auth proxy: MEDIUM — pattern is well-established; the exact streaming-proxy wiring in Next 15 route handlers should be smoke-tested early.
- Pitfalls: HIGH — derived from codebase invariants (no-NATS BFF, RLS convention, server WriteTimeout) + verified SSE/MapLibre gotchas.

**Research date:** 2026-06-24
**Valid until:** 2026-07-24 (frontend packages move fast — re-verify maplibre-gl/react-map-gl versions if planning slips >30 days; backend grounding is stable).
