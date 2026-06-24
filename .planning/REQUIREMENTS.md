# Requirements — Milestone v1.1 (Integrations + Web Portals)

**Milestone goal:** Make the shipped v1.0 telemetry pipeline usable and production-wired — settle the backend deferrals (OIDC, AI/ADAS, real notifications), add the admin write path, and put React (Next.js App Router) admin + customer portals on top of the BFFs. Plus three chosen differentiators (operator dashboard, geofences, SSE live map).

**Grounding:** `.planning/research/SUMMARY.md` (+ STACK/FEATURES/ARCHITECTURE/PITFALLS). The v1.0 spine, FORCE-RLS read models, `WithTenant`, pluggable `Authenticator`/`Sender`, and the dormant `alert_source` seam + `device_ai_event` table + reserved `telemetry.ai_event.created` subject all already exist.

---

## v1.1 Requirements

### Authentication & Identity (AUTH)

- [x] **AUTH-01**: A portal user can log in through the self-hosted OIDC IdP (Zitadel) and receive a server-side session (SSR, HttpOnly cookie)
- [x] **AUTH-02**: The BFF verifies the JWT against the IdP JWKS and derives `tenant_id` + `role` from signed claims only — never from a client-set header
- [x] **AUTH-03**: A forged or unmapped tenant claim is rejected (fail closed); a two-tenant test proves no cross-tenant access through the real token path
- [x] **AUTH-04**: A user can log out, and expired/rotated tokens are handled (refresh + JWKS rotation)
- [x] **AUTH-05**: Role-gated access (operator / tenant-admin / viewer) is enforced at the BFF via `RequireRole`

### Management / Admin Write-Path API (MGMT)

- [x] **MGMT-01**: An operator can create / update / deactivate a customer (tenant)
- [x] **MGMT-02**: An operator or tenant-admin can create / update / delete fleets
- [x] **MGMT-03**: An operator or tenant-admin can create / update / delete vehicles
- [x] **MGMT-04**: An operator can register / bind / unbind a device by globally-unique serial (the link that makes a real MC105 appear in tracking)
- [x] **MGMT-05**: An operator can assign or change a tenant's subscription plan; the write also emits an `outbox_event` so CDC propagates it to the read model
- [x] **MGMT-06**: An operator or tenant-admin can manage users and their roles
- [x] **MGMT-07**: All management writes go to `gateway.*` source tables in one `WithTenant` tx with `tenant_id` as an explicit param; writable tenant tables enforce RLS `WITH CHECK` so a cross-tenant write is rejected; no writes to read-model tables

### Admin Portal (ADMIN)

> **Stack:** React / Next.js App Router (SSR, server-side OIDC session). **Design source:** the admin + customer portals must implement the **"Heitsi - Hi-Fi Prototype"** design (imported via the claude_design MCP — `https://claude.ai/design/p/82c7646b-3922-4683-9819-f9913a8f1596`; prototype is React, so its components port directly). Treat it as the visual/UX contract for the portal phases.

- [x] **ADMIN-01**: React (Next.js App Router) admin portal (`apps/admin-portal`) with server-side OIDC login, talking to admin-bff
- [x] **ADMIN-02**: Manage customers / tenants UI
- [x] **ADMIN-03**: Manage fleets / vehicles / devices UI (including device serial bind)
- [x] **ADMIN-04**: Manage subscriptions / plan assignment UI
- [x] **ADMIN-05**: Manage users / roles UI
- [x] **ADMIN-06**: No module-scoped/global request state in server components or route handlers (per-request context only); the user's token is forwarded to the BFF (no god-mode service token); a two-tenant concurrent-request test proves no cross-tenant leak

### Customer Portal (PORTAL)

- [x] **PORTAL-01**: React (Next.js App Router) customer portal (`apps/customer-portal`) with server-side OIDC login, talking to customer-bff
- [x] **PORTAL-02**: Live map of the tenant's vehicles (MapLibre GL React) backed by a new batch `GET /vehicles/locations` endpoint
- [ ] **PORTAL-03**: Per-vehicle route replay and trip history
- [ ] **PORTAL-04**: Alert inbox with acknowledge
- [ ] **PORTAL-05**: Device health view
- [ ] **PORTAL-06**: Entitlements / plan + usage view
- [x] **PORTAL-07**: Live-map staleness indicator + in-place marker updates (no marker churn)

### Live Updates (SSE) — *differentiator*

- [x] **SSE-01**: The customer portal receives live position/alert updates via Server-Sent Events, with graceful fallback to polling

### AI/ADAS Ingestion (AIE) — *settles the ALR-06 carryover*

- [ ] **AIE-01**: Settle the AI-event source via a golden-frame spike against a real MC105 ADAS/DMS frame; record the decision (closes the open AI-source decision in project memory)
- [ ] **AIE-02**: The gateway decodes 0x64 (ADAS) / 0x65 (DSM) additional-info blocks and persists `device_ai_event`
- [ ] **AIE-03**: The gateway emits `telemetry.ai_event.created` via the existing outbox
- [ ] **AIE-04**: The alert consumer evaluates AI events and raises alerts with `alert_source='ai'`, surfaced in the existing alert inbox
- [ ] **AIE-05**: Unknown alarm-type codes are logged (not defaulted); no JT1078 attachment dependency (nullable `media_ref` placeholder for v2.0)

### Notifications — Real Providers (NOTIF)

> **Provider change (overrides research):** v1.0's go-mail (SMTP) + twilio-go are **not** carried forward. v1.1 implements new `Sender` providers — **AWS SES** (email), **Infobip** (SMS + WhatsApp), **Firebase Cloud Messaging** (push). This is real new integration code per channel, not just credentialing. Push is a **new channel** the v1.0 system did not have.

- [ ] **NOTIF-01**: Real email delivery via the **AWS SES** API behind the existing pluggable `Sender` (replaces the LogSender default)
- [ ] **NOTIF-02**: Real SMS delivery via **Infobip** behind the `Sender`
- [ ] **NOTIF-03**: **WhatsApp** delivery via **Infobip** (WhatsApp Business API) behind the `Sender`, including template/opt-in handling
- [ ] **NOTIF-04**: **Push** notifications via **Firebase Cloud Messaging (FCM)**, including per-user/device push-token registration + storage (registration endpoint surfaced in the portals)
- [ ] **NOTIF-05**: Per-alert channel routing (email / SMS / WhatsApp / push) by severity+rule; existing dedup + per-tenant volume caps + subscription-entitlement gating preserved across all channels
- [ ] **NOTIF-06**: Provider secrets (AWS SES, Infobip, Firebase) sourced from env/secret store; email domain auth (SPF/DKIM/DMARC) + WhatsApp sender verification documented

### Geofences (GEO) — *differentiator*

- [ ] **GEO-01**: An operator or tenant-admin can define per-tenant geofence zones (write-path + RLS `WITH CHECK`)
- [ ] **GEO-02**: A consumer evaluates vehicle positions against geofences and raises enter/exit alerts (idempotent, tenant-aware)
- [ ] **GEO-03**: Geofences and their enter/exit alerts are visible and manageable in the portals (map overlay)

### Operator Dashboard (DASH) — *differentiator*

- [ ] **DASH-01**: Operator fleet-health dashboard: devices online/offline counts across tenants (NEW-READ aggregate)
- [ ] **DASH-02**: Alert volume + recent alert trends
- [ ] **DASH-03**: Ingestion lag / pipeline-health indicator

### Verification Debt (VER)

- [ ] **VER-01**: Phase-02 (gateway state + sessions) retroactive `VERIFICATION.md` authored and passing

---

## Future Requirements (deferred past v1.1)

- Custom role / permission-matrix editor (v1.1 ships a fixed role set: operator / tenant-admin / viewer)
- Reports / CSV export, analytics, ELD / compliance, shareable tracking links
- Self-hosted vector tiles (Protomaps PMTiles) — v1.1 starts on MapTiler hosted tiles

## Out of Scope (v1.1 — explicit exclusions)

- **Live/recorded video (JT1078 media path)** — most complex subsystem; deferred to v2.0. AI/ADAS in v1.1 ingests alarm *metadata* over JT808 only (nullable `media_ref` placeholder).
- **Flutter mobile app** — responsive web portals cover v1.1; mobile app is v2.0.
- **Billing / payment checkout** — v1.1 does plan *assignment* only; no money movement.
- **New message broker / Node API layer / second auth system** — the v1.0 backend already owns these; v1.1 must not re-introduce them.

## Traceability

| REQ-ID | Phase | Status |
|--------|-------|--------|
| AUTH-01 | Phase 6 | Complete |
| AUTH-02 | Phase 6 | Complete |
| AUTH-03 | Phase 6 | Complete |
| AUTH-04 | Phase 6 | Complete |
| AUTH-05 | Phase 6 | Complete |
| MGMT-01 | Phase 7 | Complete |
| MGMT-02 | Phase 7 | Complete |
| MGMT-03 | Phase 7 | Complete |
| MGMT-04 | Phase 7 | Complete |
| MGMT-05 | Phase 7 | Complete |
| MGMT-06 | Phase 7 | Complete |
| MGMT-07 | Phase 7 | Complete |
| ADMIN-01 | Phase 8 | Complete |
| ADMIN-02 | Phase 8 | Complete |
| ADMIN-03 | Phase 8 | Complete |
| ADMIN-04 | Phase 8 | Complete |
| ADMIN-05 | Phase 8 | Complete |
| ADMIN-06 | Phase 8 | Complete |
| PORTAL-01 | Phase 9 | Complete |
| PORTAL-02 | Phase 9 | Complete |
| PORTAL-03 | Phase 9 | Pending |
| PORTAL-04 | Phase 9 | Pending |
| PORTAL-05 | Phase 9 | Pending |
| PORTAL-06 | Phase 9 | Pending |
| PORTAL-07 | Phase 9 | Complete |
| SSE-01 | Phase 9 | Complete |
| AIE-01 | Phase 10 | Pending |
| AIE-02 | Phase 10 | Pending |
| AIE-03 | Phase 10 | Pending |
| AIE-04 | Phase 10 | Pending |
| AIE-05 | Phase 10 | Pending |
| NOTIF-01 | Phase 11 | Pending |
| NOTIF-02 | Phase 11 | Pending |
| NOTIF-03 | Phase 11 | Pending |
| NOTIF-04 | Phase 11 | Pending |
| NOTIF-05 | Phase 11 | Pending |
| NOTIF-06 | Phase 11 | Pending |
| GEO-01 | Phase 12 | Pending |
| GEO-02 | Phase 12 | Pending |
| GEO-03 | Phase 12 | Pending |
| DASH-01 | Phase 13 | Pending |
| DASH-02 | Phase 13 | Pending |
| DASH-03 | Phase 13 | Pending |
| VER-01 | Phase 13 | Pending |
