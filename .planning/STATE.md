---
gsd_state_version: 1.0
milestone: v1.1
milestone_name: Integrations + Web Portals
current_phase: 09
current_phase_name: react-next-js-customer-portal-live-updates
status: executing
stopped_at: Completed 07-04-PLAN.md
last_updated: "2026-06-24T19:35:46.469Z"
last_activity: 2026-06-24
last_activity_desc: Phase 09 execution started
progress:
  total_phases: 8
  completed_phases: 3
  total_plans: 17
  completed_plans: 16
  percent: 38
---

# Project State

## Project Reference

See: .planning/PROJECT.md (updated 2026-06-23)

**Core value:** Telemetry from a real MC105 device reliably lands in the platform — raw payload persisted, normalized into events, propagated through CDC → NATS to processing services, and reflected as the vehicle's live location and alerts.
**Current focus:** Phase 09 — react-next-js-customer-portal-live-updates

## Current Position

Phase: 09 (react-next-js-customer-portal-live-updates) — EXECUTING
Plan: 1 of 5
Status: Executing Phase 09
Last activity: 2026-06-24 — Phase 09 execution started

Progress: [▱▱▱▱▱▱▱▱] 0/8 v1.1 phases

## Quick Tasks Completed

| ID | Task | Status | Date |
|----|------|--------|------|
| 260624-jam | Apply Phase-8 code review fixes from 08-REVIEW.md (CR-01 + WR-01..06); deferred WR-02 | complete | 2026-06-24 |

## v1.1 Phase Map

| Phase | Goal | Requirements | Depends on |
|-------|------|--------------|------------|
| 6. OIDC / IdP Auth | Real OIDC login; tenant+role from signed claims only | AUTH-01..05 | — (first) |
| 7. Admin Write-Path API | CRUD over `gateway.*` source tables with RLS `WITH CHECK` | MGMT-01..07 | 6 |
| 8. SvelteKit Admin Portal | Operator management UI; no SSR tenant leak | ADMIN-01..06 | 6, 7 |
| 9. Customer Portal + Live Updates | Tracking/trips/alerts/health/entitlements + SSE live map | PORTAL-01..07, SSE-01 | 6 (‖ 8) |
| 10. AI/ADAS Ingestion | Golden-frame spike → `device_ai_event` → `alert_source='ai'` | AIE-01..05 | 6 (else independent) |
| 11. Real Notification Providers | SES + Infobip (SMS/WhatsApp) + FCM push behind `Sender` | NOTIF-01..06 | 8, 9 (push token UI) |
| 12. Geofences | Per-tenant zones + enter/exit consumer + map overlay | GEO-01..03 | 7, 9 |
| 13. Operator Dashboard + Verification Debt | Cross-tenant fleet-health aggregates + Phase-02 VERIFICATION.md | DASH-01..03, VER-01 | 6, 8 |

**Parallelism:** Phases 8 and 9 parallelize once Phase 6 lands. Phase 10 is independent after its internal golden-frame spike. Phase 11 must follow the portals (push-token registration UI).

## Performance Metrics

**Velocity:**

- Total plans completed: 22 (v1.0)
- Average duration: — min
- Total execution time: — hours

**By Phase (v1.0):**

| Phase | Plans | Total | Avg/Plan |
|-------|-------|-------|----------|
| 00–05 | 22 | - | - |

*Updated after each plan completion*
| Phase 06 P01 | 8 | 2 tasks | 4 files |
| Phase 06 P02 | 38min | 3 tasks | 13 files |
| Phase 07 P01 | 30min | 3 tasks | 3 files |
| Phase Phase 07 P02 P02 | ~20min | 2 tasks tasks | 17 files files |
| Phase 07 P03 | 11min | 3 tasks | 9 files |
| Phase 07 P04 | ~12min | 2 tasks | 3 files |
| Phase 08 P01 | 25min | 3 tasks | 12 files |
| Phase 08 P02 | ~10min | 3 tasks | 21 files |
| Phase 08 P03 | 12min | 3 tasks | 24 files |
| Phase 08 P04 | ~6min | 3 tasks | 12 files |
| Phase 08 P05 | ~12min | 3 tasks tasks | 18 files files |
| Phase 09 P01 | 4min | 3 tasks | 6 files |
| Phase 09 P03 | 14min | 3 tasks | 22 files |
| Phase 09 P02 | 8min | 3 tasks | 8 files |
| Phase 09 P04 | 594 | 3 tasks | 14 files |

## Accumulated Context

### Decisions

Decisions are logged in PROJECT.md Key Decisions table.
Recent decisions affecting current work:

- [Roadmap v1.1]: Phase numbering CONTINUES from v1.0 — v1.1 starts at Phase 6 (v1.0 ended at Phase 5). Phases 0–5 preserved as shipped.
- [Roadmap v1.1]: OIDC (Phase 6) goes FIRST — it blocks both portals and fixes the highest-severity forgeable-tenant pitfall.
- [Roadmap v1.1]: Admin write-path API (Phase 7) precedes the admin portal (Phase 8) — the UI has nothing to call without it. Largest backend lift.
- [Roadmap v1.1]: Portals (8, 9) parallelize after auth. Customer portal needs one NEW-READ batch endpoint `GET /vehicles/locations`.
- [Roadmap v1.1]: NOTIF is a substantial integration phase (SES + Infobip SMS/WhatsApp + FCM push, push is a NEW channel) — sequenced after portals because push needs per-user/device token registration UI.
- [Roadmap v1.1]: AI/ADAS (Phase 10) is gated on a golden-frame spike against a real MC105 ADAS/DSM frame before wiring `normalize.go`.
- [Roadmap v1.1]: Geofences (Phase 12) is a full new write-path + consumer + portal-overlay slice; depends on the Phase 7 write-path pattern and the Phase 9 portal.
- [Roadmap v1.1]: VER-01 (Phase-02 retroactive VERIFICATION.md) folded into Phase 13 alongside the operator dashboard (light carryover).
- [Phase 06]: [06-01] email for UpsertUserBySub deferred to Plan 02: gateway.users.email is NOT NULL, caller must pass claim-derived email or sub fallback
- [Phase 06]: [06-01] sqlc emits query methods on the concrete *Queries type; this project does not generate querier.go (no emit_interface in sqlc.yaml)
- [Phase ?]: 06-02: OIDC_AUDIENCE = Zitadel app/project client id; verifier built with ClientID set so aud is enforced (SkipClientIDCheck never set). Plan 03 sets OIDC_AUDIENCE to match.
- [Phase ?]: 06-02: mapRole precedence operator > tenant-admin > viewer; Zitadel admin/owner fold to tenant-admin; no match returns empty so RequireRole denies.
- [Phase ?]: 06-02: migration 00020 grants heitsi_app SELECT on idp_org_map + SELECT/INSERT/UPDATE on gateway.users; the BFF pool (heitsi_app) needs these or the authenticator 403s every valid token.
- [Phase ?]: Pinned Zitadel IdP image v4.15.3 (T-06-SC gate approved); A1/A2/A3 token spike deferred to pre-deploy verification
- [Phase ?]: [Phase 07]: 07-01 D-09 re-scoped — RLS-free is now the hot ingest path only; writable gateway management tables get FORCE RLS WITH CHECK (migration 00021)
- [Phase ?]: [Phase 07]: 07-01 gateway.tenants/customers are grant-only (no RLS) — operator-managed tenancy roots avoid the WITH-CHECK paradox; FK to tenants is the DB backstop
- [Phase ?]: [Phase 07]: 07-01 jitProvision upsert on gateway.users now runs inside WithTenant(tenantID) — makes gateway.users FORCE RLS safe for Phase-6 OIDC JIT login
- [Phase Phase 07]: 07-02: admin device-by-serial + subscription upsert renamed (GetAdminDeviceBySerial / UpsertGatewayTenantSubscription) to avoid sqlc duplicate-query-name collisions with existing GetDeviceBySerial and read_model UpsertTenantSubscription
- [Phase Phase 07]: 07-02: existing device.sql queries now SELECT the 00021 status column so the regenerated return type stays the full sqlc.GatewayDevice model (toDomain) rather than a narrower *Row struct
- [Phase Phase 07]: 07-02: subscription outbox subject is the server-side const subjectSubscriptionAssigned; BuildSubscriptionOutboxParams takes no subject arg (outbox-injection T-07-06); falls under broker telemetry.> stream, no EnsureStream change
- [Phase ?]: [Phase 07]: 07-04 AssignSubscription returns 200 for both new-assign and re-assign (upsert :one cannot distinguish insert vs update); correctness point is the atomic source+outbox write, not the 200/201 split
- [Phase ?]: [Phase 07]: 07-04 outbox round-trip tests read gateway.outbox_event via the OWNER pool (heitsi_app has INSERT but not SELECT, 00009); source + read_model reads stay under WithTenant+FORCE RLS
- [Phase 08]: 08-02: bffFetch chokepoint holds zero module request state — token is always a per-call argument; only module value is the static ADMIN_BFF_URL. Two-tenant Promise.all concurrency test (lib-level, real bffFetch path) is the accepted automated ADMIN-06 no-leak gate
- [Phase 08]: 08-02: pinned Next 15.5.19 (not 16), React 19.2.7, next-auth 5.0.0-beta.31; @vitejs/plugin-react pinned 5.2.0 (6.x needs vite8, vitest3 brings vite7); added @auth/core 0.41.2 devDep so @auth/core/jwt augmentation resolves under pnpm strict isolation
- [Phase 08]: 08-02: theme persisted via server-readable cookie (hs-theme) read in root layout — correct data-theme on first paint, no light-flash (Q4)
- [Phase ?]: Phase 8: rebuilt the Hi-Fi kit 1:1 against hifi-styles.css in a shared packages/ui (@heitsi/ui) workspace package; kit is prop-driven and portable to the Phase-9 customer portal
- [Phase ?]: Phase 8: @heitsi/ui ships as TS source consumed via Next transpilePackages (no separate build); root layout wraps .hs (theme), AdminShell adds .app; theme persists via the hs-theme cookie (SSR, no flash)
- [Phase ?]: 08-04: Customers + Users screens — RSC reads via bffFetch(forwarded token), writes via Server Actions to Phase-7 /admin/*; composed @heitsi/ui kit
- [Phase ?]: 08-04: removeUser omitted — no remove/delete-user route in Phase-7 write API (verified vs routes.go); not fabricated
- [Phase ?]: [Phase 08]: 08-05 Fleets/Vehicles/Devices/Onboarding/Subscriptions/Settings screens delivered — RSC bffFetch(forwarded token) reads, Server-Action writes to Phase-7 /admin/*; ADMIN-03+ADMIN-04 done
- [Phase ?]: [Phase 08]: 08-05 deleteFleet/deleteVehicle omitted — no Phase-7 delete route (verified vs routes.go); Subscriptions reads GET /entitlements (no GET /admin/subscriptions by design), write stays POST /admin/subscriptions
- [Phase ?]: [Phase 09]: 09-01 batch GET /vehicles/locations mounted customer-set-only
- [Phase ?]: [Phase 09]: 09-01 ListVehicleLatestLocations :many has NO WHERE tenant_id (FORCE RLS + WithTenant is the gate); route in customer-only group inside mountCustomerRoutes, before mountTrackingRoutes, so chi resolves static /vehicles/locations ahead of /vehicles/{id}
- [Phase ?]: Customer portal cloned the Phase-8 security spine 1:1 (CUSTOMER_BFF_URL, zero-module-state bffFetch); operator cross-tenant helpers dropped (customer single-tenant)
- [Phase ?]: CustomerShell promoted into @heitsi/ui as a prop-driven .cnav top-nav over the AdminShell contract; ported from canonical hifi-styles.css .cnav (DesignSync MCP unavailable)
- [Phase ?]: SSE hub is the FIRST NATS consumer in a BFF (deliberate BFF-01 inversion); ephemeral ack-immediately read-only tail
- [Phase ?]: customer-bff NATS_URL is OPTIONAL — empty disables SSE (/events 503), keeping header-mode dev/tests unchanged

### Critical Pitfalls to Encode (from PITFALLS.md)

- No module-scoped tenant state in SvelteKit `*.server.ts` (two-tenant concurrent-SSR no-leak test) — Phases 8, 9.
- SSR forwards the user's token, never a god-mode service token — Phases 8, 9.
- `tenant_id` only from a JWKS-verified claim; forged/unmapped claim rejected, fail closed — Phase 6.
- Admin writes go to source tables not read models, with RLS `WITH CHECK` (cross-tenant write rejected by the DB) — Phase 7.

### Design Constraint

- Admin + customer portals must implement the "Heitsi - Hi-Fi Prototype" design (imported separately via the claude_design MCP — `https://claude.ai/design/p/82c7646b-3922-4683-9819-f9913a8f1596`). Visual/UX contract on the portal phases (8, 9); does not block planning.

### Pending Todos

None yet.

### Blockers/Concerns

- [Phase 6 — RESOLVED 2026-06-23]: OIDC claim mapping pinned via `gateway.idp_org_map` (authoritative Zitadel-org→`tenant_id` binding, fail-closed on miss). Forged/expired/unmapped-claim rejection proven by passing tests (`TestOIDCAuthenticator_ForgedSig/_Expiry/_Rotation`, `TestBFFTenantIsolation_OIDC`). Deferred: one-real-token A1/A2/A3 spike against a live Zitadel (tracked in 06-UAT.md) before flipping `AUTH_MODE=oidc` in prod.
- [Phase 10]: AI-event *source* is an OPEN product decision (per memory) and active-safety byte layout (0x64/0x65) is MEDIUM confidence — front-load a golden-frame spike against a real MC105 ADAS/DSM frame before any wiring (research flag).
- [Phase 9]: Confirm whether the entitlements API already returns live usage counts or needs them added for the entitlements/usage view.

## Deferred Items

Items acknowledged and deferred at v1.0 milestone close on 2026-06-21 (now mostly addressed by the v1.1 roadmap):

| Category | Item | v1.1 Disposition |
|----------|------|------------------|
| scope | ALR-06 AI/ADAS alarm ingestion — pluggable alert_source seam only | → Phase 10 (AIE) |
| scope | OIDC/IdP wiring — pluggable Authenticator built | → Phase 6 (AUTH) |
| scope | Email/SMS providers — LogSender default | → Phase 11 (NOTIF, now SES/Infobip/FCM) |
| process | Phase 02 — no phase-level VERIFICATION.md | → Phase 13 (VER-01) |
| scope | Video media path — commands skeleton-only | Still deferred → v2.0 |

## Session Continuity

Last session: 2026-06-24T18:20:00.000Z
Stopped at: Resumed — 09-05 incomplete. Task 1 partial (ack action + green write-contract test + inbox page/client done; alerts loading.tsx/error.tsx missing; unplanned app/api/alerts/route.ts present). Task 2 (trips) + Task 3 (health/plan/dashboard/root states) not started.
Resume file: None
Note: Two stale parallel Claude sessions (PIDs 2628951, 2854250) killed 2026-06-24 to consolidate Phase 09 work in this single session.

## Operator Next Steps

- Plan the first v1.1 phase: `/gsd-plan-phase 6`
- Phase 6 (OIDC) and Phase 10 (AI/ADAS) are flagged for `--research-phase` during planning.
