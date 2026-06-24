# Phase 9: React (Next.js) Customer Portal + Live Updates - Pattern Map

**Mapped:** 2026-06-24
**Files analyzed:** 30 (new/modified)
**Analogs found:** 27 / 30 (3 genuinely new — SSE hub, SSE proxy route, MapLibre client component)

> Phase 9 is ~80% reuse. The Go backend additions clone existing `consumer.go` / `tracking_handler.go` / `tracking.sql` patterns 1:1; the Next.js app clones the WHOLE `apps/admin-portal` from Phase 8 with renamed env + customer screens. The only truly novel code is: (1) the in-process JetStream→SSE hub + chi SSE handler, (2) the Next.js route-handler SSE proxy, (3) the MapLibre client component. The customer UI JSX is ported 1:1 from the MCP design project (see §Customer UI Source).

## File Classification

### Layer 1 — Go backend (`services/device-gateway`)

| New/Modified File | Role | Data Flow | Closest Analog | Match Quality |
|-------------------|------|-----------|----------------|---------------|
| `<sse-pkg>/hub.go` (e.g. `sse/` or `live/`) | service | pub-sub / event-driven | `consumer/consumer.go` (Consume/Stop) | role-match (read-only fan-out, INVERTS the durable-write consumer) |
| `api/sse_handler.go` — `(*HandlerConfig).Events` | controller | streaming | `api/tracking_handler.go` `VehicleLocation` (tenant gate) + RESEARCH Pattern 2 | role-match (new streaming flow) |
| `api/tracking_handler.go` — `(*HandlerConfig).VehicleLocations` (add) | controller | CRUD (batch read) | `api/tracking_handler.go` `VehicleLocation` | exact (same file, `:many` of the same query) |
| `queries/tracking.sql` — `ListVehicleLatestLocations :many` (add) | model/query | CRUD | `queries/tracking.sql` `GetVehicleLatestLocation :one` | exact |
| `api/routes.go` — `mountCustomerRoutes` (modify) | route | request-response | `api/routes.go` existing mount funcs | exact |
| `cmd/customer-bff/config.go` (modify — add `NATSURL`) | config | — | `cmd/tracking/config.go` (`NATS_URL,required`) | exact |
| `cmd/customer-bff/main.go` (modify — dial NATS, build hub, drain) | config/composition | — | `cmd/tracking/main.go` (consumer drain) + existing `cmd/customer-bff/main.go` (server) | exact (merge of two existing mains) |
| `api/sse_isolation_test.go` — `TestSSETenantIsolation` | test | streaming | `api/bff_isolation_test.go` `TestBFFTenantIsolation` | role-match |
| `<sse-pkg>/hub_test.go` — `TestHubTenantDemux` | test | pub-sub | (new — hub unit; no direct analog) | partial |
| `api/tracking_handler_test.go` / new — `TestVehicleLocationsIsolation` | test | CRUD | `api/bff_isolation_test.go` `TestBFFTenantIsolation` | exact (clone) |
| `api/routes_test.go` — SSE-mount assertion (extend) | test | request-response | `api/routes_test.go` `TestRouteSetMounts` | exact |

### Layer 2 — Next.js app (`apps/customer-portal`) — clone of `apps/admin-portal`

| New File | Role | Data Flow | Closest Analog (admin-portal) | Match Quality |
|----------|------|-----------|-------------------------------|---------------|
| `lib/auth.ts` | provider | request-response | `apps/admin-portal/lib/auth.ts` | exact (copy; only `OIDC_CLIENT_ID/SECRET` env value differs) |
| `lib/bff.ts` | service | request-response | `apps/admin-portal/lib/bff.ts` | exact (copy; rename `ADMIN_BFF_URL`→`CUSTOMER_BFF_URL`) |
| `lib/auth-session.ts` | utility | request-response | `apps/admin-portal/lib/auth-session.ts` | exact (copy) |
| `lib/actions/_shared.ts` | utility | request-response | `apps/admin-portal/lib/actions/_shared.ts` | exact (copy; `withTargetTenant`/operator-override likely dropped — customer is single-tenant) |
| `lib/bff.test.ts` | test | request-response | `apps/admin-portal/lib/bff.test.ts` | exact (copy) |
| `lib/bff.concurrency.test.ts` | test | request-response | `apps/admin-portal/lib/bff.concurrency.test.ts` | exact (copy) |
| `vitest.config.ts` | config | — | `apps/admin-portal/vitest.config.ts` | exact (copy; add jsdom project for hooks/components) |
| `app/layout.tsx` (root) | component | — | `apps/admin-portal/app/layout.tsx` | exact (copy; metadata text) |
| `app/(portal)/layout.tsx` | component | request-response | `apps/admin-portal/app/(admin)/layout.tsx` | exact (copy; `requireSession` gate + theme cookie) |
| `app/(portal)/customer-shell-client.tsx` | component | — | `apps/admin-portal/app/(admin)/admin-shell-client.tsx` | exact (copy; swap routes to `CUST_NAV`, use `CustomerShell`) |
| `app/(portal)/*/page.tsx` (map/trips/alerts/health/plan/dashboard) | component | CRUD/request-response | `apps/admin-portal/app/(admin)/customers/page.tsx` | exact (copy RSC read shape) |
| `app/(portal)/*/loading.tsx` | component | — | `apps/admin-portal/app/(admin)/customers/loading.tsx` | exact |
| `app/(portal)/*/error.tsx` | component | — | `apps/admin-portal/app/(admin)/customers/error.tsx` | exact |
| `lib/useLiveLocations.ts` (+ `.test.ts`) | hook | streaming/event-driven | (new — EventSource state machine; no direct analog) | partial |
| `lib/markers.ts` (+ `.test.ts`) | utility | transform | (new — marker mutation; no analog) | partial |

### Layer 3 — SSE proxy + map + shared kit

| New File | Role | Data Flow | Closest Analog | Match Quality |
|----------|------|-----------|----------------|---------------|
| `app/api/stream/route.ts` | route (Next handler) | streaming | `lib/bff.ts` (token-forward contract) + RESEARCH Pattern 3 | partial (NO direct analog — new; reuses `auth()` + Bearer-forward contract) |
| `app/(portal)/map/MapView.client.tsx` | component | event-driven | (new — MapLibre client-only; no analog) | none (RESEARCH Pattern 4) |
| `packages/ui/src/CustomerShell.tsx` | component | — | `packages/ui/src/AdminShell.tsx` | exact (same `.hs` frame contract, top-nav `.cnav` variant) |
| `packages/ui/src/index.ts` (modify — export `CustomerShell`) | config | — | `packages/ui/src/index.ts` (`AdminShell` export block) | exact |

---

## Pattern Assignments

### `<sse-pkg>/hub.go` (service, pub-sub) — NEW

**Analog:** `services/device-gateway/consumer/consumer.go` (`Run`/`Consume`/`Stop` + `handle` decode).

**Critical inversion:** the existing consumers are **durable + deduped** because they WRITE the read model. The hub is **read-only fan-out** — use an **ephemeral** (no `Durable`) consumer, ack immediately, no `Dedup`, no DB. See RESEARCH Pattern 1 / Assumption A1.

**JetStream bootstrap + Consume/Stop** (consumer.go:89-145):
```go
nc, err := nats.Connect(c.cfg.NATSURL, nats.Timeout(connectTimeout), nats.RetryOnFailedConnect(false))
// ...
js, err := jetstream.New(nc)
stream, err := js.Stream(ctx, "HEITSI_EVENTS")        // streamName const, consumer.go:19
cons, err := stream.CreateOrUpdateConsumer(ctx, jetstream.ConsumerConfig{
    // HUB DIFFERS: no Durable (ephemeral); FilterSubjects = position+alarm(+status)
    AckPolicy:     jetstream.AckExplicitPolicy,
    FilterSubjects: []string{"telemetry.position.created", "telemetry.alarm.created"},
})
consumeCtx, err := cons.Consume(func(msg jetstream.Msg) {
    var env events.Envelope
    if json.Unmarshal(msg.Data(), &env) == nil {
        hub.Broadcast(env)   // demux by env.TenantID
    }
    _ = msg.Ack()            // read-only tail: ack immediately (no DB effect to gate on)
})
defer consumeCtx.Stop()      // consumer.go:134 — avoids leaked goroutines
```

**Decode shape** (consumer.go:149-151): `var env events.Envelope; json.Unmarshal(msg.Data(), &env)`. Envelope carries `TenantID uuid.UUID` + `VehicleID *uuid.UUID` + `EventType string` + `Payload json.RawMessage` (`packages/shared-events/envelope.go:24-49`) — demux on `env.TenantID` directly; never trust a client-supplied tenant.

**Hub internals (new, no analog):** `map[uuid.UUID]map[chan Event]struct{}` keyed on tenant; `sync.RWMutex`; `Subscribe(tenantID) chan`, `Unsubscribe`, `Broadcast(env)` with **non-blocking** send: `select { case ch <- ev: default: /* drop/mark stale */ }` (RESEARCH Pitfall 7).

---

### `api/sse_handler.go` — `(*HandlerConfig).Events` (controller, streaming) — NEW

**Analog:** `api/tracking_handler.go` `VehicleLocation` (tenant gate, lines 31-36) + RESEARCH Pattern 2.

**Tenant gate (identical to every read — tracking_handler.go:32-36):**
```go
tenantID, ok := TenantFromContext(r.Context())   // middleware.go:35 — verified-token tenant
if !ok { forbidden(w); return }                  // middleware.go:118
```

**Stream loop (RESEARCH Pattern 2, lines 206-236):** set `Content-Type: text/event-stream`, `Cache-Control: no-cache`; `rc := http.NewResponseController(w)`; `ch := h.Hub.Subscribe(tenantID)` / `defer h.Hub.Unsubscribe(...)`; `select` on `r.Context().Done()` / `ch` / a 25s heartbeat ticker; `fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ...)` then `rc.Flush()` after **every** frame (Pitfall 6).

**WriteTimeout exemption (Pitfall 5 / Open Q1):** the customer-bff `http.Server` sets `WriteTimeout: 15s` (`cmd/customer-bff/main.go:113`) — this WILL kill an SSE stream. The handler MUST call `rc.SetWriteDeadline(time.Time{})` to disable the deadline for this route only (keeps slow-loris protection on all other routes).

**Mount:** ONLY on `RouteSetCustomer`, under `RequireRole("tenant-admin","operator")` (never admin/gateway/mobile).

---

### `api/tracking_handler.go` — `(*HandlerConfig).VehicleLocations` (controller, batch CRUD) — ADD

**Analog:** `api/tracking_handler.go` `VehicleLocation` (lines 31-66) — SAME file, `:many` variant, NO 404.

**Pattern (clone of lines 43-65, batch shape from RESEARCH Code Examples lines 358-371):**
```go
func (h *HandlerConfig) VehicleLocations(w http.ResponseWriter, r *http.Request) {
    tenantID, ok := TenantFromContext(r.Context())
    if !ok { forbidden(w); return }
    var rows []sqlc.ReadModelVehicleLatestLocation
    rerr := sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
        out, qerr := sqlc.New(tx).ListVehicleLatestLocations(r.Context())  // no params — RLS scopes
        if qerr != nil { return qerr }
        rows = out
        return nil
    })
    if rerr != nil { writeJSON(w, http.StatusInternalServerError, map[string]string{"error":"internal error"}); return }
    if rows == nil { rows = []sqlc.ReadModelVehicleLatestLocation{} }   // never nil → [] (tracking_handler.go:112-113 convention)
    writeJSON(w, http.StatusOK, rows)
}
```

`WithTenant` wraps the read in a `set_config('app.tenant_id', …, true)` tx so FORCE RLS scopes it — **no explicit `WHERE tenant_id=`** (RESEARCH Anti-Pattern; `tenant_tx.go:34-52`).

---

### `queries/tracking.sql` — `ListVehicleLatestLocations :many` (query, CRUD) — ADD

**Analog:** `queries/tracking.sql` `GetVehicleLatestLocation :one` (lines 85-89).

```sql
-- name: ListVehicleLatestLocations :many
-- Read API: GET /vehicles/locations. Every vehicle's latest position for the caller's
-- tenant in one call. RLS scopes it (NO explicit tenant filter — clone of the
-- GetVehicleLatestLocation no-tenant-filter convention, lines 85-89).
SELECT tenant_id, vehicle_id, device_id, latitude, longitude, speed, heading, last_position_at, updated_at
FROM read_model.vehicle_latest_location
ORDER BY vehicle_id;
```
No new migration — `read_model.vehicle_latest_location` already exists (migration `00006_read_model_rls.sql`). Run `sqlc generate` after adding. Note: query lives in `services/device-gateway/queries/tracking.sql` (the sqlc source dir), NOT `db/queries/`.

---

### `api/routes.go` — `mountCustomerRoutes` (route) — MODIFY

**Analog:** existing `mountCustomerRoutes` (lines 186-195) + `mountTrackingRoutes` group shape (lines 257-266).

Current body delegates to `mountTrackingRoutes/Alert/DeviceHealth/Subscription`. Add the batch route + SSE route in a `RequireRole("tenant-admin","operator")` group:
```go
r.Group(func(r chi.Router) {
    r.Use(RequireRole("tenant-admin", "operator"))
    r.Get("/vehicles/locations", config.VehicleLocations) // register BEFORE /vehicles/{id}/... (chi precedence — RESEARCH Open Q2)
    r.Get("/events", config.Events)                        // SSE — customer set ONLY
})
```
**Routing gotcha (RESEARCH Open Q2, line 375-377):** `/vehicles/locations` is a sibling static path to `/vehicles/{id}/location` — register the static route and add a `routes_test.go` assertion that `GET /vehicles/locations` resolves to `VehicleLocations` (not a `{id}` 400).

---

### `cmd/customer-bff/config.go` (config) — MODIFY

**Analog:** `cmd/tracking/config.go:15` — `NATSURL string \`env:"NATS_URL,required"\``.

Add `NATSURL string \`env:"NATS_URL,required"\`` to the customer-bff `Config` struct. **This breaks the prior "BFFs never touch NATS / config omits NATS_URL" invariant** (current `cmd/customer-bff/config.go:7-9` explicitly states "NO NATS_URL — BFFs never consume events"). Call this inversion out explicitly in the plan (RESEARCH Pitfall 1). Consider making it non-required (`env:"NATS_URL"`) so header-mode dev/tests run without NATS, with a startup guard if SSE is enabled.

---

### `cmd/customer-bff/main.go` (composition) — MODIFY

**Analogs:** existing `cmd/customer-bff/main.go` (server + `buildAuthenticator` + graceful HTTP drain, lines 76-144) **merged with** `cmd/tracking/main.go` (NATS consumer lifecycle + drain, lines 31-94).

- Keep the existing config→logger→pool→authenticator→HandlerConfig→hardened `http.Server`→`srv.Shutdown` spine (main.go:76-144).
- ADD between pool and HandlerConfig: dial NATS, build the hub, `go hub.Run(shutdownCtx)` (clone tracking/main.go:64-93 `runErr` + drain-select pattern), thread `Hub` into `HandlerConfig` (extend the struct in `api/routes.go`).
- On shutdown: drain the hub (stop the Consume ctx) alongside `srv.Shutdown`. Hub is a long-lived component — mirror the consumer main's gated drain.

---

### `api/sse_isolation_test.go` — `TestSSETenantIsolation` (test, streaming) — NEW

**Analog:** `api/bff_isolation_test.go` `TestBFFTenantIsolation` (lines 36-95) + `TestBFFTenantIsolation_OIDC` (lines 105-176).

Clone the two-tenant testcontainers scaffold: `StartPostgres` → `Migrate` → owner pool seeds, app pool drives `Handler(RouteSetCustomer)`. For SSE: open two concurrent `httptest`/real-server SSE connections (tenant A header/token + tenant B), publish an event for A into the hub, assert A's stream receives it and **B's never does** (the explicit CONTEXT requirement that the no-leak test cover the SSE stream). Reuse `seedBFFLocation` (lines 181-213) + `newMockIDP`/`mintToken` for the OIDC variant. Needs a testcontainers NATS fixture (add to `internal/testsupport` if absent).

---

### `<sse-pkg>/hub_test.go` — `TestHubTenantDemux` (test, pub-sub) — NEW (no analog)

Pure unit test, no containers: register a tenant-A channel + tenant-B channel on the hub, `Broadcast` an envelope with `TenantID=A`, assert only A's channel receives it. Tests the demux in isolation (RESEARCH Validation map).

---

### `api/routes_test.go` — SSE-mount assertion (test) — EXTEND

**Analog:** `api/routes_test.go` `TestRouteSetMounts` (line 19). Extend to assert `GET /events` mounts on `RouteSetCustomer` and 404s on `RouteSetAdmin`/`RouteSetGateway`/`RouteSetMobile`; assert `GET /vehicles/locations` resolves to `VehicleLocations` (not `{id}`).

---

## Layer 2: Next.js app — clone of `apps/admin-portal`

### Security spine (copy these four 1:1)

| Customer file | Admin analog | Change |
|---------------|--------------|--------|
| `lib/auth.ts` | `apps/admin-portal/lib/auth.ts` (full, 1-212) | Only env values differ (own confidential client). Keep the SAME Zitadel issuer, the `accessToken` (NOT id_token) jwt callback, `refreshAccessToken`, `RefreshConfigError`, session callback exposing `accessToken` server-only. |
| `lib/bff.ts` | `apps/admin-portal/lib/bff.ts` (full, 1-74) | Rename `ADMIN_BFF_URL`→`CUSTOMER_BFF_URL` (line 19). Keep: token ALWAYS an argument, `cache:"no-store"`, `Authorization: Bearer ${opts.token}`, no tenant header, zero module request state. |
| `lib/auth-session.ts` | `apps/admin-portal/lib/auth-session.ts` (full, 1-44) | Copy verbatim — `requireSessionToken` / `requireSession` (error-aware gate). |
| `lib/actions/_shared.ts` | `apps/admin-portal/lib/actions/_shared.ts` (1-81) | Copy `requireToken`/`toActionError`/`ActionResult`. DROP `withTargetTenant`/`validateTargetTenant` (operator cross-tenant override is admin-only; customer is single-tenant). |

**`lib/bff.ts` chokepoint contract** (bff.ts:55-74) — the exact shape `app/api/stream/route.ts` must honor for its Bearer forward:
```ts
const res = await fetch(`${BFF}${path}`, {
  method: opts.method ?? "GET",
  headers: { Authorization: `Bearer ${opts.token}`, "Content-Type": "application/json" },
  cache: "no-store",   // never cache tenant-scoped responses
});
```

### Shell + chrome

| Customer file | Admin analog | Change |
|---------------|--------------|--------|
| `app/layout.tsx` (root) | `apps/admin-portal/app/layout.tsx` | Copy; import `hifi-styles.css` + `globals.css`; `.hs` wrapper with `data-theme` from `hs-theme` cookie; metadata "Heitsi". |
| `app/(portal)/layout.tsx` | `apps/admin-portal/app/(admin)/layout.tsx` (1-33) | Copy; `await requireSession()` gate + theme cookie → render `<CustomerShellClient initialTheme={...}>`. |
| `app/(portal)/customer-shell-client.tsx` | `apps/admin-portal/app/(admin)/admin-shell-client.tsx` (1-101) | Copy; swap `ROUTES` for the customer nav (Dashboard, Map, Vehicles, Trips, Alerts, Device Health, Plan & Usage — UI-SPEC §New Shared Component); render `CustomerShell` (top-nav) instead of `AdminShell`; keep `usePathname` active-route + Next `<Link>` injection. |

### Screens (RSC read + states)

**RSC read pattern** (`app/(admin)/customers/page.tsx:13-23`) — every customer page page.tsx clones this:
```ts
export const dynamic = "force-dynamic";
export default async function Page() {
  const token = await requireSessionToken();                  // redirects on missing/stale token
  const data = await bffFetch<T>("/<endpoint>", { token });   // forwarded user token
  return <ScreenClient initial={data} />;
}
```
- Map → `bffFetch("/vehicles/locations")` ; Trips → `/vehicles/{id}/trips` + `/vehicles/{id}/route` ; Alerts → `/alerts` ; Health → `/devices/{id}/health` ; Plan → `/entitlements`.
- `loading.tsx` analog: `app/(admin)/customers/loading.tsx` (`.hs-spin` + `.skel` skeletons, reduced-motion aware).
- `error.tsx` analog: `app/(admin)/customers/error.tsx` (`"use client"`, `reset()` retry, `Btn variant="pri"`, UI-SPEC error copy verbatim).

### Tests

| Customer file | Admin analog | Change |
|---------------|--------------|--------|
| `lib/bff.test.ts` | `apps/admin-portal/lib/bff.test.ts` | Copy; set `CUSTOMER_BFF_URL`. |
| `lib/bff.concurrency.test.ts` | `apps/admin-portal/lib/bff.concurrency.test.ts` (1-95) | Copy the two-tenant `Promise.all` no-leak proof verbatim; swap the path to a customer endpoint (e.g. `/vehicles/locations`). The CONTEXT two-tenant concurrent test requirement. |
| `vitest.config.ts` | `apps/admin-portal/vitest.config.ts` | Copy; add a jsdom project for the new hook/component tests. |
| `lib/useLiveLocations.test.ts` | (new) | Unit-test the reconnect/backoff/fallback state machine with mocked `EventSource`/`fetch` (RESEARCH Pattern 5). |
| `lib/markers.test.ts` | (new) | Assert `setLngLat` mutation, marker NOT recreated (PORTAL-07). |

---

## Layer 3: SSE proxy, map, shared shell

### `app/api/stream/route.ts` (Next route handler, streaming) — NEW, no direct analog

**Reference contract:** `lib/bff.ts` token-forward (Bearer from `auth()`, server-only, `cache:"no-store"`) + RESEARCH Pattern 3 (lines 244-261).
```ts
export const dynamic = "force-dynamic";
export async function GET() {
  const session = await auth();                              // per-request, server-only (same as bffFetch)
  if (!session?.accessToken) return new Response("unauthorized", { status: 401 });
  const upstream = await fetch(`${process.env.CUSTOMER_BFF_URL}/events`, {
    headers: { Authorization: `Bearer ${session.accessToken}` },  // user token — never god-mode
    cache: "no-store",
  });
  return new Response(upstream.body, {                       // pipe the SSE stream straight through
    headers: { "Content-Type": "text/event-stream", "Cache-Control": "no-cache", Connection: "keep-alive" },
  });
}
```
Browser does `new EventSource('/api/stream')` (same-origin, no headers). Token stays server-side; this proxy is part of the streaming path the two-tenant no-leak test must cover (RESEARCH Isolation note).

### `app/(portal)/map/MapView.client.tsx` (component, event-driven) — NEW, no analog

**Reference:** RESEARCH Pattern 4 (lines 263-282). Client-only (`next/dynamic(() => import("./MapView.client"), { ssr:false })` — Pitfall 4/anti-pattern: never import `maplibre-gl` in a server component). Create the map ONCE in `useEffect([])`; hold markers in `useRef(new Map<string, maplibregl.Marker>())`; mutate with `existing.setLngLat([lng, lat])` — never remove/recreate (PORTAL-07). Style from `process.env.NEXT_PUBLIC_MAP_STYLE_URL ?? '<OSM/MapLibre demo>'`. Import `maplibre-gl/dist/maplibre-gl.css`. Consume the `useLiveLocations` hook (EventSource + polling fallback). Staleness pill: Live / Stale / Reconnecting / Polling (UI-SPEC §1).

### `packages/ui/src/CustomerShell.tsx` (component) — NEW

**Analog:** `packages/ui/src/AdminShell.tsx` (full, 1-121) — SAME prop-driven contract.

AdminShell renders the `.hs.app` sidebar frame; **CustomerShell renders the top-nav `.cnav` variant** (UI-SPEC §New Shared Component). Reuse the prop contract verbatim: `NavItem[]` (key/label/href/icon/count/active), `brand`/`brandName`/`brandTag`, `topbarActions`, `renderNavLink` (host injects Next `<Link>`), `children`. NO admin-only routes/role copy baked in (AdminShell.tsx:30-54 prop interface is the template). Pull the exact `.cnav` JSX structure from the MCP `hifi-kit.jsx` `CustomerShell` and render it through this prop contract.

### `packages/ui/src/index.ts` — MODIFY

**Analog:** the `AdminShell` export block (`index.ts`, the `export { AdminShell } ... export type { AdminShellProps, NavItem }` lines). Add `export { CustomerShell } from "./CustomerShell"` + its props type. `NavItem` is already exported (shared).

---

## Customer UI Source (MCP — port 1:1, like Phase 8 ported admin)

The customer screen JSX is NOT in the repo — pull it on demand from the Claude Design project
`82c7646b-3922-4683-9819-f9913a8f1596` ("Heitsi - Hi-Fi Prototype") via the DesignSync MCP `get_file`, and port 1:1 against `design/heitsi-hifi/hifi-styles.css` (the same way Phase 8 ported admin screens):

| MCP file | Defines | Ports to |
|----------|---------|----------|
| `hifi-kit.jsx` | `CustomerShell` (top-nav `.cnav` + `CUST_NAV`), `MapCanvas`, `Marker`, `Card`, `Stat`, charts | `packages/ui/src/CustomerShell.tsx` (shell); map markers inform `MapView.client.tsx` LOOK (real tiles, NOT the SVG `MapCanvas` mock) |
| `hifi-customer.jsx` | `CustMap` — vehicle rail + map markers + selected-vehicle floating card + "Live · updated 4s ago" staleness pill (pulsing dot) | `app/(portal)/map/page.tsx` + `MapView.client.tsx` |
| `hifi-customer2.jsx` | `CustDashboard`, `CustVehicles` | `app/(portal)/page.tsx` (dashboard), `app/(portal)/vehicles/page.tsx` |
| `hifi-customer3.jsx` | `CustPlayback` (transport/timeline LOOK → GPS route replay, NOT video), `CustAlerts` (feed + per-row Acknowledge + "Acknowledge all") | `app/(portal)/trips/page.tsx`, `app/(portal)/alerts/page.tsx` |

**Omit (deferred):** `CustLiveVideo`, camera `CustPlayback`, `Drivers`, `Reports` screens, and the "Live Video"/"Playback" nav items (UI-SPEC §Out of scope).

---

## Shared Patterns

### Tenant isolation on every read (and the SSE stream)
**Source:** `packages/shared-config/tenant_tx.go:34-52` (`WithTenant`) + `api/middleware.go:35` (`TenantFromContext`).
**Apply to:** `VehicleLocations`, `Events` (SSE), and every customer-bff read.
- Resolve tenant ONLY from the verified token via `TenantFromContext(r.Context())`; `forbidden(w)` if absent.
- Wrap DB reads in `WithTenant(ctx, pool, tenantID, fn)` — sets `set_config('app.tenant_id', $1, true)` (tx-local), FORCE RLS scopes every row. **No explicit `WHERE tenant_id=`** in the query.
- SSE: demux on `env.TenantID == subscriberTenant` where `subscriberTenant = TenantFromContext`. NEVER a client-supplied tenant.

### Token-forward, never god-mode
**Source:** `apps/admin-portal/lib/bff.ts:55-74` + `lib/auth-session.ts:23-31`.
**Apply to:** every RSC read, Server Action, AND `app/api/stream/route.ts`.
- `requireSessionToken()` redirects on missing/`error`/stale token; the user's access token is ALWAYS a function argument, never module scope; `cache:"no-store"`; no tenant header.

### Role gate
**Source:** `api/routes.go` `RequireRole("tenant-admin","operator")` groups (lines 258-265, etc.).
**Apply to:** the new `/vehicles/locations` + `/events` group — customer set only.

### Graceful shutdown (Go composition root)
**Source:** `cmd/customer-bff/main.go:116-143` (HTTP drain) + `cmd/tracking/main.go:64-93` (NATS run-loop drain).
**Apply to:** the modified `customer-bff/main.go` — drain BOTH the `http.Server` and the hub on SIGINT/SIGTERM.

### Per-segment loading/error + theme cookie
**Source:** `app/(admin)/customers/loading.tsx`, `error.tsx`, `app/layout.tsx` (`hs-theme` cookie, no-flash).
**Apply to:** every customer screen segment + the customer root layout.

---

## No Analog Found

Files the planner should build from RESEARCH patterns (no close codebase match):

| File | Role | Data Flow | Reason / Reference |
|------|------|-----------|--------------------|
| `app/api/stream/route.ts` | route | streaming | First Next route-handler SSE proxy; reuse `lib/bff.ts` Bearer-forward contract + RESEARCH Pattern 3 |
| `app/(portal)/map/MapView.client.tsx` | component | event-driven | First MapLibre client component; RESEARCH Pattern 4 (no-churn `setLngLat`) |
| `lib/useLiveLocations.ts` | hook | streaming | First EventSource reconnect/backoff/polling-fallback hook; RESEARCH Pattern 5 |
| `<sse-pkg>/hub.go` (hub internals) | service | pub-sub | JetStream bootstrap clones `consumer.go`, but the tenant-keyed fan-out map + non-blocking broadcast is new |

---

## Metadata

**Analog search scope:**
- `services/device-gateway/{consumer,api,cmd,queries}/`
- `packages/{shared-events,shared-config,ui}/`
- `apps/admin-portal/{lib,app}/`

**Files scanned:** ~25 (consumer.go, routes.go, tracking_handler.go, tracking.sql, customer-bff main/config, tracking main/config, envelope.go, tenant_tx.go, AdminShell.tsx, index.ts, admin lib/auth.ts, bff.ts, auth-session.ts, actions/_shared.ts, bff.concurrency.test.ts, (admin) layout/page/loading/error/shell-client, bff_isolation_test.go, routes_test.go, root layout)

**Pattern extraction date:** 2026-06-24
