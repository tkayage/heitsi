# Feature Research

**Domain:** Multi-tenant fleet-telematics SaaS — v1.1 web portals (SvelteKit admin + customer) + integrations (OIDC, AI/ADAS alarms, real notifications)
**Researched:** 2026-06-23
**Confidence:** MEDIUM-HIGH (domain feature landscape HIGH; per-feature backend-gap mapping HIGH from v1.0 artifacts; auth/map implementation choices MEDIUM)

> **Scope note:** v1.0 already shipped the full backend telemetry pipeline and **read** APIs across three RBAC'd BFFs (admin/customer/mobile) reading FORCE-RLS read models. v1.1 is about (a) putting SvelteKit UIs on those read APIs and (b) the integrations that make the platform production-wired. The hard, novel work here is **admin management = WRITES**, which the current BFFs almost entirely lack (only one command-write route exists on the admin BFF). Every feature below is tagged with its dependency on existing v1.0 read APIs and flagged `NEW-WRITE` / `NEW-READ` where a backend route/read-model does not yet exist.

---

## v1.0 Backend Surface (what the portals can build on today)

Confirmed-existing read/command APIs from MILESTONES.md / PROJECT.md:

| Existing API | BFF | Backs which portal feature |
|---|---|---|
| `GET /vehicles/:id/location` (latest) | customer/mobile | live map marker |
| `GET /vehicles/:id/route` (route points) | customer/mobile | route replay |
| `GET /vehicles/:id/trips` (trip/stop/idle) | customer/mobile | trip history |
| `GET /alerts` (list) | customer | alert inbox |
| `POST /alerts/:id/ack` | customer | acknowledge alert |
| `GET /devices/:id/health` | customer/mobile | device health |
| `GET /entitlements` | customer | plan/usage view |
| video command-write route (skeleton) | **admin only** | (deferred to v2.0) |
| pluggable `Authenticator` (header dev-auth seam, OIDC drop-in) | all | real login |
| Notification `Sender` (LogSender default; config-gated SMTP/Twilio) | n/a (consumer) | real email/SMS |
| `alert_source` deferred seam on alert consumer | n/a (consumer) | AI/ADAS alarm ingestion |

**Critical gap:** there is **no tenant/fleet/vehicle/device/subscription/user CRUD write API today**. The admin portal's reason-to-exist is almost entirely new write endpoints. This is the single largest backend lift in v1.1 and must be planned as backend-write phases, not "just a frontend."

---

## Feature Landscape

### Table Stakes (Users Expect These)

#### Auth (foundation — blocks both portals)

| Feature | Why Expected | Complexity | Notes / Backend dep |
|---|---|---|---|
| Real OIDC login (Keycloak/Zitadel) replacing header dev-auth | No production SaaS ships header-trust auth; both portals need real sessions | MEDIUM | `Authenticator` seam exists. Portal side: SvelteKit BFF/PKCE confidential flow, tokens server-side, browser holds HTTP-only cookie; `hooks.server.ts` validates/refreshes; `load()` guards. Backend BFFs must verify the IdP JWT (coreos/go-oidc + golang-jwt) and map `tenant_id`/role claims into the existing RLS `WithTenant` context. **NEW: JWT verification middleware replacing header reader.** |
| Logout / session expiry / token refresh | Basic session hygiene | LOW-MED | Handled in SvelteKit hooks; silent refresh on expiry |
| Role-gated UI (operator vs customer-admin vs viewer) | Admin portal and customer portal are different audiences; menus/actions differ by role | MEDIUM | Drive from JWT role claim (v1.0 RBAC table already exists). Frontend conditional render + backend authorize on every write |

#### Customer Portal (mostly READS — backed by v1.0 APIs)

| Feature | Why Expected | Complexity | Notes / Backend dep |
|---|---|---|---|
| Live map with vehicle markers + status | The #1 reason a fleet customer logs in; "where are my vehicles" | MEDIUM | `GET /vehicles/:id/location`. Leaflet or MapLibre GL; marker per vehicle colored by status (moving/idle/stopped/offline). **NEW-READ likely:** a fleet-wide "all my vehicles latest location" list endpoint — today's API is per-`:id`; polling N vehicles individually won't scale. Add `GET /vehicles/locations` (tenant-scoped batch). |
| Vehicle status (moving / idle / stopped / offline) | Map is useless without state; users distinguish "parked" from "dead device" | LOW | Derivable from latest location + `vehicle_track_state` + device online_status (all exist in v1.0). May need to surface in the batch endpoint above |
| Route replay / history | Verify routes, settle disputes, confirm jobs; ~90-day playback is the industry norm | MEDIUM | `GET /vehicles/:id/route` exists. Frontend: render GeoJSON LineString/polyline, scrub/animate marker along keyframes ordered by time |
| Trip history list (trips/stops/idle) | Operational summaries, timesheet/job verification | LOW-MED | `GET /vehicles/:id/trips` exists; table + map-link UI |
| Alert inbox + acknowledge | Customers must see and clear overspeed/SOS/ignition/offline alerts | LOW-MED | `GET /alerts` + `POST /alerts/:id/ack` exist. UI: filter by severity/vehicle/status; ack flips lifecycle (RLS WITH CHECK already makes cross-tenant ack a 404) |
| Device health view | "Is my tracker working?" — GPS/network/recording/storage/firmware | LOW | `GET /devices/:id/health` exists; per-vehicle health badge + detail panel |
| Plan / entitlements / usage view | Customers want to see their tier and limits (e.g. vehicles used vs max) | LOW | `GET /entitlements` exists. **Possible NEW-READ:** current *usage counts* (vehicles/devices in use) to render "7 of 10 vehicles" — confirm entitlements API returns live counts or add them |
| Vehicle/fleet picker & search | Even small fleets need to filter; large ones require it | LOW | List/filter UI over the batch locations endpoint |

#### Admin / Operator Portal (mostly WRITES — almost all NEW backend)

| Feature | Why Expected | Complexity | Notes / Backend dep |
|---|---|---|---|
| Customer (tenant) CRUD | Operators onboard/edit/suspend paying customers; this is the SaaS control plane | MEDIUM-HIGH | **NEW-WRITE.** No tenant-management write API exists. Create tenant → provision RLS context, seed default plan. Tenant is the root of multi-tenancy; get this right first |
| Vehicle CRUD + assign to fleet/customer | Operators register vehicles per customer | MEDIUM | **NEW-WRITE.** v1.0 has DB-level composite-FK cross-tenant assignment guards already — writes must honor them. Tenant-scoped |
| Device CRUD + bind device↔vehicle | Register MC105 serials, bind to a vehicle/tenant; serial is globally unique (per memory) | MEDIUM-HIGH | **NEW-WRITE.** Gateway resolves tenant from globally-unique serial (per MEMORY tenant-resolution model) — device registration must populate that mapping or the gateway drops unregistered devices. This is the link between admin portal and the live pipeline |
| Fleet/group CRUD | Customers organize vehicles into fleets/depots | LOW-MED | **NEW-WRITE.** Simple tenant-scoped grouping table + CRUD |
| Subscription / plan assignment | Assign Basic/Pro/Enterprise to a tenant; entitlements gate features | MEDIUM | **NEW-WRITE.** v1.0 has the plan catalog + FORCE-RLS tenant assignment + Check lib (read side). Need a write route to assign/change a tenant's plan. No billing/payment — just plan assignment |
| User & role management (within a tenant) | Tenant admins invite users and set roles; operators manage operator staff | MEDIUM | **NEW-WRITE.** v1.0 has a thin users+role RBAC table (read). Need invite/create-user, set-role, deactivate. Tenant-scoped; cross-tenant leak here is the worst-case bug |
| List/search views for all of the above | Operators need to find a customer/device/vehicle fast | LOW-MED | **NEW-READ** admin list endpoints (operator-scoped, can read across tenants for support) — distinct from customer tenant-scoped reads |
| Device/vehicle status overview (operator-wide) | Operators monitor "how many devices online across all tenants" — the stated success metric | MEDIUM | **NEW-READ.** Operator-scoped aggregate over `device_latest_state`. Ties directly to PROJECT.md success metric (devices reliably online) |

#### Integrations (operational concerns)

| Feature | Why Expected | Complexity | Notes / Backend dep |
|---|---|---|---|
| Real email/SMS delivery (SMTP/SendGrid + Twilio) | Alerts that only log are not alerts; production needs real channels | LOW-MED | Providers already coded + config-gated in v1.0; this is **credentials + config + delivery verification**, not new code. Validate dedup/volume-limit behavior with real providers |
| AI/ADAS-DMS alarm ingestion into alert stream | Safety alarms (fatigue/distraction/FCW/LDW) are a core telematics value driver; backend seam was explicitly deferred | MEDIUM-HIGH | **Settle the AI-event source first** (open decision per MEMORY ai-events-deferred), then wire the `alert_source` seam on the alert consumer. Then surface AI alerts in the same inbox + map. Frontend cost is low once they flow through the existing alert path |

---

### Differentiators (Competitive Advantage)

| Feature | Value Proposition | Complexity | Notes / Backend dep |
|---|---|---|---|
| Geofences + enter/exit alerts | Most-requested telematics feature after live tracking; arrival/departure/unauthorized-movement alerts | HIGH | **NEW-WRITE + NEW consumer logic.** Define zones (polygon/radius) per tenant; evaluate position events against zones to emit alerts. New read-model table + admin/customer CRUD UI + alert-consumer geofence rule. Real new backend work — treat as its own phase; strong candidate to **defer past v1.1** given the write-API backlog already loaded |
| AI/ADAS event detail in portal (severity, snapshot if available) | Differentiates on safety; raw AI alarms → actionable safety view | MEDIUM | Depends on AI ingestion landing first. v1.0 has AI tables ready but emission deferred; media/snapshot path is v2.0 video work |
| Operator-wide fleet-health dashboard (devices online, alert volume, ingestion lag) | Operators care about platform health = the success metric; a real differentiator for ops | MEDIUM | **NEW-READ** aggregates. Pairs with the operator status overview above |
| Live-ish map updates (short-poll or SSE) | Map that updates without manual refresh feels "real-time" | MEDIUM | Start with simple polling of the batch locations endpoint (5–15s). WebSocket/SSE is an enhancement, not table stakes; avoid over-engineering for v1.1 |
| Shareable live-tracking link (tokenized, time-boxed) | Common telematics feature for sharing an asset's location with a third party | MEDIUM | Defer; needs a tokened public read path — nice-to-have, not v1.1 |

---

### Anti-Features (Commonly Requested, Often Problematic)

| Feature | Why Requested | Why Problematic | Alternative |
|---|---|---|---|
| Billing / payment checkout in the portal | "Subscriptions" implies paying online | Explicitly out of scope for v1.1 (deferred to v2.0); payment compliance + provider integration is a milestone of its own | Plan **assignment** only (operator sets tier); no money movement |
| Live/recorded video in the portals | MC105 has JT1078 video; customers will ask | The most complex subsystem (stream sessions, JT1078 relay, S3 clips, gating); explicitly v2.0. v1.0 only writes command skeletons | Leave video UI out; keep the command-write route dormant |
| WebSocket-everything real-time map | "Real-time" sounds mandatory | Adds connection-state, scaling, reconnect, and backpressure complexity for marginal UX gain at fleet sizes here | Poll the batch latest-location endpoint; add SSE later only if needed |
| Per-tenant custom roles / fine-grained permission editor | Enterprise buyers ask for it | v1.0 RBAC is a thin role table; a full permission matrix UI is large scope and premature for first portals | Ship a small fixed role set (operator / tenant-admin / viewer); expand later |
| Flutter mobile app | "We need mobile" | Explicitly deferred to v2.0; mobile BFF contract considered but app built after portals stabilize | Responsive SvelteKit customer portal covers mobile-web for v1.1 |
| Reports/CSV export, scheduled reports, fuel/ELD/compliance modules | Mature telematics platforms have them | Deep verticals; massive scope creep on a solo build before the portals even exist | Defer; the read models can feed exports later |
| Map heatmaps / advanced analytics | Looks impressive in demos | No clear v1.1 user need; analytics layer is premature optimization | Defer to post-PMF analytics milestone |

---

## Feature Dependencies

```
Real OIDC auth (Authenticator → JWT verify + claim→tenant mapping)
    └──blocks──> ALL Customer Portal features (no real session, no portal)
    └──blocks──> ALL Admin Portal features

Admin: Tenant (customer) CRUD            [NEW-WRITE — root of everything]
    └──requires──> Subscription/plan assignment   (tenant must exist to assign a plan)
    └──requires──> User & role management         (users belong to a tenant)
    └──requires──> Vehicle CRUD
                       └──requires──> Device CRUD + serial bind  [gateway tenant-resolution depends on this]
                       └──requires──> Fleet/group CRUD

Customer: Live map
    └──requires──> Fleet-wide batch latest-location endpoint  [NEW-READ — per-:id won't scale]
    └──enhances──> Vehicle status, vehicle picker

AI/ADAS ingestion
    └──requires──> Settle AI-event source decision (open per MEMORY)
    └──then──> wire alert_source seam
                  └──then──> AI alerts appear in existing Alert Inbox (low extra cost)

Geofences (differentiator)
    └──requires──> position event stream (exists) + new zone read-model + alert-consumer rule + CRUD UI
    └──independent of──> the core CRUD/auth work (can slip to a later milestone)

Real email/SMS  ──independent──> (config + creds only; can land any time)
```

### Dependency Notes

- **OIDC blocks everything:** both portals are gated on replacing the header dev-auth with real JWT-verifying middleware. Plan auth as the first v1.1 phase.
- **Tenant CRUD is the root write:** plan assignment, users, vehicles, and devices all hang off a tenant existing. Sequence admin writes tenant → plan/users → vehicles → devices.
- **Device registration links portal to pipeline:** the gateway drops telemetry from unregistered serials (per MEMORY tenant-resolution model). Device CRUD is what makes a real MC105 actually appear on the customer map — it is the load-bearing admin feature for end-to-end value, not a back-office nicety.
- **Batch latest-location is a real new read:** the live map cannot be built on the per-`:id` endpoint alone; flag `GET /vehicles/locations` (tenant-scoped) as required NEW-READ.
- **AI ingestion is gated on a product decision, not code:** the `alert_source` seam exists; the blocker is choosing the AI-event source. Resolve that before scheduling the wiring.

---

## MVP Definition

### Launch With (v1.1)

The minimum to make the shipped pipeline *usable and production-wired*:

- [ ] **Real OIDC auth** (both portals + backend JWT verify, claim→tenant mapping) — blocks all portal work
- [ ] **Customer portal core reads:** live map (needs batch latest-location NEW-READ), route replay, trip history, alert inbox + ack, device health, entitlements — all on existing v1.0 APIs
- [ ] **Admin portal core writes:** tenant CRUD, device CRUD + serial bind, vehicle CRUD, plan assignment, user/role management — all **NEW-WRITE**; device-bind is the link that makes a real device appear on the map
- [ ] **Real email/SMS delivery** — creds/config + verify (code exists)
- [ ] **AI/ADAS ingestion** — *if* the source decision is settled in time; else defer the wiring (frontend already covered by the alert inbox)

### Add After Validation (v1.x)

- [ ] **Geofences + zone alerts** — high-value differentiator but a full new write+consumer+UI slice; add once core CRUD/portals are proven
- [ ] **Operator-wide fleet-health dashboard** (devices online, alert volume, ingestion lag) — ties to the success metric; NEW-READ aggregates
- [ ] **Live-ish map updates via SSE** — only if polling proves insufficient
- [ ] **Fleet/group hierarchy & richer filtering** beyond a flat list

### Future Consideration (v2.0+)

- [ ] **Live/recorded video** (JT1078 media path) — already out of scope, most complex subsystem
- [ ] **Flutter mobile app** — deferred; responsive web covers v1.1
- [ ] **Billing/payment checkout** — deferred; plan assignment only in v1.1
- [ ] **Custom role / permission-matrix editor** — fixed role set first
- [ ] **Reports/exports, analytics, compliance/ELD modules** — post-PMF
- [ ] **Shareable tokenized tracking links** — nice-to-have

---

## Feature Prioritization Matrix

| Feature | User Value | Implementation Cost | Priority |
|---|---|---|---|
| Real OIDC auth (portals + backend) | HIGH | MEDIUM | P1 |
| Customer live map (+ batch latest-location NEW-READ) | HIGH | MEDIUM | P1 |
| Alert inbox + ack | HIGH | LOW-MED | P1 |
| Admin: tenant CRUD (NEW-WRITE) | HIGH | MED-HIGH | P1 |
| Admin: device CRUD + serial bind (NEW-WRITE) | HIGH | MED-HIGH | P1 |
| Admin: vehicle CRUD (NEW-WRITE) | HIGH | MEDIUM | P1 |
| Admin: plan assignment (NEW-WRITE) | MEDIUM | MEDIUM | P1 |
| Admin: user/role management (NEW-WRITE) | HIGH | MEDIUM | P1 |
| Route replay / trip history | HIGH | MEDIUM | P1 |
| Device health view | MEDIUM | LOW | P1 |
| Entitlements/usage view | MEDIUM | LOW | P1 |
| Real email/SMS delivery | HIGH | LOW-MED | P1 |
| AI/ADAS ingestion + portal surfacing | HIGH | MED-HIGH (gated on source decision) | P1/P2 |
| Geofences + zone alerts | HIGH | HIGH | P2 |
| Operator fleet-health dashboard | MEDIUM | MEDIUM | P2 |
| Live-ish map (SSE) | MEDIUM | MEDIUM | P3 |
| Video / mobile / billing | HIGH | HIGH | P3 (v2.0) |

**Priority key:** P1 = must have for v1.1 launch · P2 = add after core validated · P3 = future/deferred.

---

## Competitor Feature Analysis

| Feature | Samsara / Motive | Geotab / Wialon / Fleetio | Our Approach (v1.1) |
|---|---|---|---|
| Live map + status | Real-time map, status colors, clustering | Same; Wialon/Traccar open-stack equivalents | Leaflet/MapLibre + batch latest-location endpoint, poll 5–15s |
| Route replay | ~90-day playback, speed/stops | 90-day history standard | Render route polyline + scrub from existing `GET /route` |
| Alerts | Real-time push, configurable rules | Rule engine + geofence alerts | v1.0 alert types in an inbox + ack; rule config deferred |
| Geofences | Core feature, unlimited zones | Core feature | Differentiator — defer to v1.x as a dedicated slice |
| RBAC / multi-tenant | Custom roles, record sets (Fleetio) | Tenant-scoped roles | Fixed role set (operator/tenant-admin/viewer) over v1.0 RBAC table |
| Subscriptions/billing | In-app billing | In-app billing | Plan **assignment** only; no payments (v2.0) |
| AI/ADAS dashcam | Major selling point (DMS/ADAS) | Add-on / integrations | Ingest AI alarms into existing alert path; video deferred to v2.0 |

---

## Sources

- Fleet telematics customer-portal feature norms (live map, ~90-day route replay, real-time alerts, geofencing, diagnostics dashboard) — Samsara, Motive, MeTel, eFleets, GTS Fleet. Confidence: MEDIUM-HIGH (consistent across vendors)
  - https://www.samsara.com/products/telematics
  - https://helpcenter.gomotive.com/hc/en-us/articles/30921412359581-Fleet-View-Live-Tracking
  - https://gomotive.com/products/features/fleet-telematics/
- Multi-tenant RBAC + tenant-admin management patterns (tenant-scoped authz, owner/admin/billing/member roles, custom roles, record sets) — Fleetio, WorkOS, EnterpriseReady, LoginRadius. Confidence: HIGH
  - https://www.fleetio.com/blog/new-roles-permissions-system
  - https://workos.com/blog/how-to-design-multi-tenant-rbac-saas
  - https://www.enterpriseready.io/features/role-based-access-control/
- SvelteKit OIDC BFF pattern (PKCE, HTTP-only cookies, hooks.server.ts middleware, route guards, Keycloak) — phasetwo.io, authjs.dev, sveltekit-oidc. Confidence: MEDIUM
  - https://phasetwo.io/docs/securing-applications/sveltekit/
  - https://authjs.dev/reference/sveltekit
  - https://github.com/tushar10sh/sveltekit-oidc
- Web live-map tech (Leaflet/MapLibre, marker clustering, polling vs WebSocket, polyline/replay) — leaflet-realtime, PubNub, Radar. Confidence: MEDIUM
  - https://github.com/perliedman/leaflet-realtime
  - https://www.pubnub.com/blog/tracking-streaming-realtime-vehicle-location-map/
- heitsi v1.0 artifacts (existing read/command APIs, BFF split, RLS, RBAC table, alert_source seam, Notification Sender) — `.planning/PROJECT.md`, `.planning/MILESTONES.md`. Confidence: HIGH (ground truth)
- heitsi MEMORY (globally-unique serial → tenant resolution; AI-event source open decision) — auto-memory. Confidence: HIGH

---
*Feature research for: fleet-telematics SaaS web portals + integrations (heitsi v1.1)*
*Researched: 2026-06-23*
