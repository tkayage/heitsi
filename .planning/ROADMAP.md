# Roadmap: heitsi — Vehicle Telemetry SaaS

## Milestones

- ✅ **v1.0 MVP — Telemetry Pipeline** — Phases 0–5 (shipped 2026-06-21)
- 🚧 **v1.1 Integrations + Web Portals** — Phases 6–13 (in progress)

## Phases

<details>
<summary>✅ v1.0 MVP — Telemetry Pipeline (Phases 0–5) — SHIPPED 2026-06-21</summary>

Full detail archived in [milestones/v1.0-ROADMAP.md](./milestones/v1.0-ROADMAP.md).

- [x] Phase 0: Foundations + Tenant/Partitioned Schema (4/4 plans) — verified
- [x] Phase 1: Gateway Codec + Ingest Write-Path (4/4 plans) — verified
- [x] Phase 2: Gateway State + Sessions (3/3 plans) — executed (no phase VERIFICATION.md; functionality WIRED per milestone integration check)
- [x] Phase 3: CDC + Broker Plumbing (2/2 plans) — verified (incl. live WAL cap-breach + zero-loss + no_data e2e, 2026-06-22)
- [x] Phase 4: First Consumer E2E — Tracking, Alerts, Device-Health (5/5 plans) — verified (ALR-06 AI ingestion deferred)
- [x] Phase 5: Commands + Subscription + Notifications + BFFs (4/4 plans) — verified (OIDC/providers/video deferred)

**Delivered:** the full database-first telemetry spine — device → gateway (persist raw + normalized in one tx) → Debezium CDC → NATS JetStream → idempotent tenant-aware consumers → FORCE-RLS read models → tenant-isolated read APIs/BFFs, plus the commercial loop (persist-then-dispatch commands with response correlation, subscription entitlements + limits, notification delivery, 3 RBAC'd BFFs). 22 plans, 54 tasks. All 6 cross-phase E2E flows verified WIRED.

**Accepted deferrals → v1.1 backlog:** AI/ADAS alarm ingestion (ALR-06, pluggable `alert_source` seam built); real OIDC/IdP (pluggable `Authenticator` built); real email/SMS providers (LogSender default); video media path (skeleton commands only); Phase-02 retroactive VERIFICATION.md. _(Phase-03 live WAL cap-breach verification — completed 2026-06-22, no longer deferred.)_

</details>

### 🚧 v1.1 Integrations + Web Portals (Phases 6–13)

- [x] **Phase 6: OIDC / IdP Auth** - Real OIDC login behind the existing `Authenticator`; `tenant_id`/`role` from JWKS-verified claims only (completed 2026-06-23)
- [x] **Phase 7: Admin Write-Path API** - Tenant/fleet/vehicle/device/user/subscription CRUD writing `gateway.*` source tables with RLS `WITH CHECK` (completed 2026-06-24)
- [x] **Phase 8: React (Next.js) Admin Portal** - Operator management UI over the write-path API; Hi-Fi Prototype design (completed 2026-06-24)
- [x] **Phase 9: React (Next.js) Customer Portal + Live Updates** - Tenant tracking/trips/alerts/health/entitlements UI with MapLibre + SSE live map (completed 2026-06-24)
- [ ] **Phase 10: AI/ADAS Ingestion** - Golden-frame spike, decode 0x64/0x65, emit `device_ai_event`, raise `alert_source='ai'` alerts
- [ ] **Phase 11: Real Notification Providers** - AWS SES (email), Infobip (SMS + WhatsApp), Firebase (push) behind the `Sender`, with token registration
- [ ] **Phase 12: Geofences** - Per-tenant geofence write-path + enter/exit consumer + portal map overlay
- [ ] **Phase 13: Operator Dashboard + Verification Debt** - Cross-tenant fleet-health aggregates + Phase-02 retroactive VERIFICATION.md

## Phase Details

### Phase 6: OIDC / IdP Auth

**Goal**: A portal user can log in through a real self-hosted OIDC IdP and the BFF derives tenant + role from signed claims only — closing the highest-severity forgeable-tenant pitfall before any portal exists.
**Depends on**: Nothing (first v1.1 phase; builds on the shipped pluggable `Authenticator` seam)
**Requirements**: AUTH-01, AUTH-02, AUTH-03, AUTH-04, AUTH-05
**Success Criteria** (what must be TRUE):

  1. A user can log in through the self-hosted OIDC IdP (Zitadel) and receive a server-side SSR session backed by an HttpOnly cookie
  2. The BFF verifies the JWT against the IdP JWKS and derives `tenant_id` + `role` exclusively from signed claims — a client-set `X-Tenant-ID` header is ignored in deployed BFFs
  3. A forged or unmapped tenant claim is rejected and fails closed; a two-tenant test proves no cross-tenant access through the real token path
  4. A user can log out, and expired/rotated tokens are handled (refresh + JWKS rotation) without a re-login storm
  5. Role-gated access (operator / tenant-admin / viewer) is enforced at the BFF via `RequireRole`

**Plans**: 3/3 plans complete
**Wave 1**

- [x] 06-01-PLAN.md — Schema foundation: idp_org_map table, role-vocab reconciliation (00019), idp.sql queries + sqlc regen

**Wave 2** *(blocked on Wave 1 completion)*

- [x] 06-02-PLAN.md — OIDCAuthenticator (verify-then-map, fail closed) + HandlerConfig seam + role reconciliation in routes/tests + mock-JWKS & two-tenant real-token tests

**Wave 3** *(blocked on Wave 2 completion)*

- [x] 06-03-PLAN.md — BFF AUTH_MODE wiring (3 BFFs) + Zitadel compose service + reproducible bootstrap + one-real-token spike + README

### Phase 7: Admin Write-Path API

**Goal**: An operator can create and manage customers, fleets, vehicles, devices, users, and subscription assignments through a new command-write API that writes only `gateway.*` source tables under tenant isolation — the link that makes a real MC105 appear in tracking.
**Depends on**: Phase 6 (role-gated, JWKS-verified tenant context drives every write)
**Requirements**: MGMT-01, MGMT-02, MGMT-03, MGMT-04, MGMT-05, MGMT-06, MGMT-07
**Success Criteria** (what must be TRUE):

  1. An operator can create / update / deactivate a customer (tenant), and an operator or tenant-admin can CRUD fleets and vehicles
  2. An operator can register / bind / unbind a device by globally-unique serial, after which that device's telemetry surfaces in tracking
  3. Assigning or changing a tenant's subscription plan emits an `outbox_event` so CDC propagates it to `read_model.tenant_subscription` (no direct read-model write)
  4. An operator or tenant-admin can manage users and their roles
  5. Every management write goes to `gateway.*` source tables in one `WithTenant` tx with `tenant_id` as an explicit param; writable tenant tables enforce RLS `WITH CHECK` so a cross-tenant write is rejected by the database

**Plans**: 4/4 plans complete

**Wave 1**

- [x] 07-01-PLAN.md — Migration 00021 (RLS WITH CHECK + grants + status cols + gateway.tenant_subscription source) + JIT-RLS landmine fix + cross-tenant rejection isolation test

**Wave 2** *(blocked on Wave 1)*

- [x] 07-02-PLAN.md — Six sqlc admin query sets (tenant-leading, ON CONFLICT idempotency) + subscription outbox subject const + BuildSubscriptionOutboxParams

**Wave 3** *(blocked on Wave 2)*

- [x] 07-03-PLAN.md — Entity write handlers (customers/fleets/vehicles/devices/users) + role-gated /admin write routes + handler tests

**Wave 4** *(blocked on Wave 3)*

- [x] 07-04-PLAN.md — AssignSubscription handler (source write + outbox emit in one tx, no read-model write) + outbox round-trip test

### Phase 8: React (Next.js) Admin Portal

**Goal**: An operator can manage the entire customer/fleet/vehicle/device/subscription/user estate through a React (Next.js) admin portal that forwards the logged-in user's token and leaks no tenant state across concurrent SSR requests.
**Depends on**: Phase 6 (login), Phase 7 (write endpoints to call)
**Requirements**: ADMIN-01, ADMIN-02, ADMIN-03, ADMIN-04, ADMIN-05, ADMIN-06
**Success Criteria** (what must be TRUE):

  1. The `apps/admin-portal` React (Next.js) app supports OIDC login and talks to admin-bff, implementing the "Heitsi - Hi-Fi Prototype" design (visual/UX contract)
  2. An operator can manage customers/tenants, fleets/vehicles/devices (including device serial bind), subscriptions/plan assignment, and users/roles entirely through the UI
  3. No module-scoped/global request state in server components or route handlers (per-request context only); a two-tenant concurrent-request test proves no cross-tenant leak
  4. Server components / server actions / route handlers forward the user's session token to the BFF (never a god-mode service token); the UI issues no direct read-model writes

**Plans**: 5/5 plans complete
**UI hint**: yes

**Wave 1**

- [x] 08-01-PLAN.md — Backend admin READ endpoints (list+detail for customers/fleets/vehicles/devices/users over gateway.* with tenant_id-leading predicate) + two-tenant Go isolation test
- [x] 08-02-PLAN.md — pnpm workspace + Next.js 15 scaffold + Auth.js v5 OIDC + request-scoped bffFetch chokepoint + ADMIN-06 token-forwarding & two-tenant concurrent no-leak tests

**Wave 2** *(blocked on Wave 1)*

- [x] 08-03-PLAN.md — Shared reusable UI kit (packages/ui) + AdminShell layout + theme toggle + Dashboard + kit render test

**Wave 3** *(blocked on Wave 2)*

- [x] 08-04-PLAN.md — Customers + Users & Roles screens (RSC reads + Server Action writes) with write-contract unit tests
- [x] 08-05-PLAN.md — Fleets/Vehicles/Devices + Device Onboarding (serial register+bind) + Subscriptions + Settings screens

### Phase 9: React (Next.js) Customer Portal + Live Updates

**Goal**: A tenant user can watch their fleet move on a live map and review trips, alerts, device health, and entitlements through a React (Next.js) customer portal that updates in place via SSE with graceful polling fallback.
**Depends on**: Phase 6 (login) — parallelizable with Phase 8 once auth lands
**Requirements**: PORTAL-01, PORTAL-02, PORTAL-03, PORTAL-04, PORTAL-05, PORTAL-06, PORTAL-07, SSE-01
**Success Criteria** (what must be TRUE):

  1. The `apps/customer-portal` React (Next.js) app supports OIDC login and talks to customer-bff, implementing the "Heitsi - Hi-Fi Prototype" design
  2. A tenant user sees a live MapLibre GL map of their vehicles backed by a new batch `GET /vehicles/locations` endpoint, with a staleness indicator and in-place marker updates (no marker churn)
  3. A tenant user can replay a per-vehicle route, review trip history, work an alert inbox with acknowledge, view device health, and see entitlements / plan + usage
  4. The map receives live position/alert updates via Server-Sent Events and falls back gracefully to polling when SSE is unavailable
  5. The same SSR foundation holds: no module-scoped/global request state on the server, the user's token is forwarded, and a concurrent two-tenant test proves no leak

**Plans**: 5/5 plans complete
**UI hint**: yes

**Wave 1**

- [x] 09-01-PLAN.md — Batch `GET /vehicles/locations` (sqlc :many over read_model.vehicle_latest_location + handler + chi route ordering + two-tenant RLS isolation test)
- [x] 09-03-PLAN.md — `apps/customer-portal` scaffold + Phase-8 auth/bff spine copy (CUSTOMER_BFF_URL) + two-tenant concurrent no-leak test + CustomerShell promoted into @heitsi/ui + authenticated (portal) shell

**Wave 2** *(blocked on Wave 1)*

- [x] 09-02-PLAN.md — In-process JetStream→SSE hub + `GET /events` handler (WriteTimeout exemption + heartbeats) + customer-bff NATS wiring (first BFF consumer) + hub demux + two-tenant SSE no-leak tests

**Wave 3** *(blocked on Wave 2)*

- [x] 09-04-PLAN.md — Same-origin SSE proxy route + useLiveLocations reconnect/backoff/polling-fallback hook + no-churn markers util + client-only MapLibre live map with Live/Stale/Reconnecting/Polling pill

**Wave 4** *(blocked on Wave 3)*

- [x] 09-05-PLAN.md — Alert inbox + ack Server Action (+ live prepend) + GPS route replay/trip history + device health + plan/usage + dashboard landing

### Phase 10: AI/ADAS Ingestion

**Goal**: ADAS/DSM alarm metadata from a real MC105 lands as `device_ai_event` and surfaces as `alert_source='ai'` alerts in the existing inbox — activating the dormant seam without any JT1078 media dependency.
**Depends on**: Phase 6 (so AI alerts surface in an authenticated portal inbox); independent of Phases 7–9 otherwise; internally gated on the golden-frame spike
**Requirements**: AIE-01, AIE-02, AIE-03, AIE-04, AIE-05
**Success Criteria** (what must be TRUE):

  1. The AI-event source is settled via a golden-frame spike against a real MC105 ADAS/DSM frame, and the decision is recorded (closes the open AI-source decision in project memory)
  2. The gateway decodes 0x64 (ADAS) / 0x65 (DSM) additional-info blocks and persists `device_ai_event`, then emits `telemetry.ai_event.created` via the existing outbox
  3. The alert consumer evaluates AI events and raises alerts with `alert_source='ai'`, visible in the existing alert inbox
  4. Unknown alarm-type codes are logged (not defaulted), and ingestion has no JT1078 attachment dependency (nullable `media_ref` placeholder reserved for v2.0)

**Plans**: TBD

### Phase 11: Real Notification Providers

**Goal**: Alerts reach users over real email, SMS, WhatsApp, and push channels through new `Sender` provider integrations, with push-token registration surfaced in the portals and all v1.0 dedup/volume/entitlement guarantees preserved.
**Depends on**: Phases 8 and 9 (push requires per-user/device token registration UI in the portals); builds on the shipped pluggable `Sender` + dedup/volume/entitlement seams
**Requirements**: NOTIF-01, NOTIF-02, NOTIF-03, NOTIF-04, NOTIF-05, NOTIF-06
**Success Criteria** (what must be TRUE):

  1. Real email delivers via the AWS SES API behind the pluggable `Sender` (replacing the LogSender default); SMS and WhatsApp deliver via Infobip, including WhatsApp template/opt-in handling
  2. Push notifications deliver via Firebase Cloud Messaging, with per-user/device push-token registration + storage exposed through a portal registration endpoint
  3. Per-alert channel routing (email / SMS / WhatsApp / push) by severity + rule works, and existing dedup + per-tenant volume caps + subscription-entitlement gating are preserved across all channels
  4. Provider secrets (AWS SES, Infobip, Firebase) are sourced from env/secret store; email domain auth (SPF/DKIM/DMARC) and WhatsApp sender verification are documented

**Plans**: TBD
**UI hint**: yes

### Phase 12: Geofences

**Goal**: An operator or tenant-admin can define per-tenant geofence zones and receive enter/exit alerts, managed and visualized as a map overlay in the portals.
**Depends on**: Phase 7 (write-path + RLS `WITH CHECK` pattern), Phase 9 (portal map overlay), Phase 4 alert spine (shipped)
**Requirements**: GEO-01, GEO-02, GEO-03
**Success Criteria** (what must be TRUE):

  1. An operator or tenant-admin can define per-tenant geofence zones through the write-path, with RLS `WITH CHECK` rejecting cross-tenant writes
  2. A consumer evaluates vehicle positions against geofences and raises enter/exit alerts that are idempotent and tenant-aware (deliver-twice = one alert)
  3. Geofences and their enter/exit alerts are visible and manageable in the portals as a map overlay

**Plans**: TBD
**UI hint**: yes

### Phase 13: Operator Dashboard + Verification Debt

**Goal**: An operator sees cross-tenant fleet health, alert trends, and pipeline health at a glance, and the v1.0 Phase-02 verification gap is retroactively closed.
**Depends on**: Phase 6 (auth) + Phase 8 (admin portal foundation for the dashboard UI)
**Requirements**: DASH-01, DASH-02, DASH-03, VER-01
**Success Criteria** (what must be TRUE):

  1. An operator sees a fleet-health dashboard with devices online/offline counts across tenants (NEW-READ aggregate)
  2. An operator sees alert volume + recent alert trends and an ingestion-lag / pipeline-health indicator
  3. A retroactive Phase-02 (gateway state + sessions) `VERIFICATION.md` is authored and passing, closing the v1.0 verification debt

**Plans**: TBD
**UI hint**: yes

## Progress

| Phase | Milestone | Plans Complete | Status | Completed |
|-------|-----------|----------------|--------|-----------|
| 0. Foundations + Schema | v1.0 | 4/4 | Complete | 2026-06-21 |
| 1. Gateway Codec + Ingest | v1.0 | 4/4 | Complete | 2026-06-21 |
| 2. Gateway State + Sessions | v1.0 | 3/3 | Complete | 2026-06-21 |
| 3. CDC + Broker Plumbing | v1.0 | 2/2 | Complete | 2026-06-21 |
| 4. First Consumer E2E | v1.0 | 5/5 | Complete | 2026-06-21 |
| 5. Commands/Subscription/Notifications/BFFs | v1.0 | 4/4 | Complete | 2026-06-21 |
| 6. OIDC / IdP Auth | v1.1 | 3/3 | Complete   | 2026-06-23 |
| 7. Admin Write-Path API | v1.1 | 4/4 | Complete   | 2026-06-24 |
| 8. React (Next.js) Admin Portal | v1.1 | 5/5 | Complete   | 2026-06-24 |
| 9. Customer Portal + Live Updates | v1.1 | 5/5 | Complete   | 2026-06-24 |
| 10. AI/ADAS Ingestion | v1.1 | 0/? | Not started | - |
| 11. Real Notification Providers | v1.1 | 0/? | Not started | - |
| 12. Geofences | v1.1 | 0/? | Not started | - |
| 13. Operator Dashboard + Verification Debt | v1.1 | 0/? | Not started | - |
