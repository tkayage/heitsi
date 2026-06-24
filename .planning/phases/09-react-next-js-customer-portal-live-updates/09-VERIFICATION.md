---
phase: 09-react-next-js-customer-portal-live-updates
verified: 2026-06-24T20:00:00Z
status: human_needed
score: 5/5 must-haves verified
behavior_unverified: 0
overrides_applied: 0
behavior_unverified_items: []
human_verification:
  - test: "Log in to the customer portal against Zitadel with the customer-portal confidential OIDC client; confirm a tenant user lands on the dashboard and the access-token aud is accepted by customer-bff."
    expected: "OIDC login succeeds, server-side session established, dashboard renders; customer-bff accepts the token (no 401)."
    why_human: "Live Zitadel client-audience round-trip is deferred to the manual VALIDATION gate (T-09-13, mirrors Phase 8); cannot exercise the real IdP/JWKS path in static verification."
  - test: "Open /map with a live device emitting positions; watch markers move and the staleness pill cycle Live → Stale, and (kill SSE) → Reconnecting → Polling."
    expected: "Markers reposition in place without flicker/churn; the pill reflects the real connection state; polling fallback keeps the map fresh when SSE is down."
    why_human: "Real end-to-end marker movement, tile rendering, and SSE→polling transition require a running browser + live telemetry; the no-churn util and state machine are unit-proven, but the rendered behavior is visual/real-time."
  - test: "On /trips, select a vehicle, then select an individual trip and play the replay."
    expected: "Operator understands the replay shows the vehicle's route (not the selected trip's bounded segment) — confirm this is acceptable for v1.1 or schedule a per-trip-scoped fix."
    why_human: "WR-01 correctness finding: trip selection replays the whole-vehicle polyline (GET /vehicles/{id}/route keyed on vehicle_id, not trip.id) because the BFF exposes no per-trip route endpoint. SC3 wording is 'per-vehicle route' which IS delivered, but the UX labels it 'trip replay'. Needs a product decision on acceptability."
  - test: "Acknowledge several alerts, including Acknowledge-all, while the alarm SSE stream is active."
    expected: "Acked rows show the Ack badge and do not revert; a mid-batch Acknowledge-all failure does not leave already-acked rows shown as open."
    why_human: "WR-02/WR-03 are observable only with a live alarm stream causing refetch races; the optimistic-ack revert and bulk-ack mid-batch desync are runtime UI-consistency behaviors, not detectable statically."
---

# Phase 9: React (Next.js) Customer Portal + Live Updates Verification Report

**Phase Goal:** A tenant user can watch their fleet move on a live map and review trips, alerts, device health, and entitlements through a React (Next.js) customer portal that updates in place via SSE with graceful polling fallback.
**Verified:** 2026-06-24T20:00:00Z
**Status:** human_needed
**Re-verification:** No — initial verification

## Goal Achievement

The phase goal is **achieved in the codebase**. All five ROADMAP success criteria are supported by substantive, wired, data-flowing artifacts, and the two behavior-dependent isolation invariants (SSE tenant demux, two-tenant no-leak) are proven by passing dedicated tests. Four items route to human verification: they are either deferred-by-design (live OIDC round-trip, real-time map/SSE rendering) or known correctness findings from the code review (WR-01 trip-replay scope, WR-02/WR-03 alert-ack UI consistency) that need a product/UX decision rather than blocking the goal.

### Observable Truths (ROADMAP Success Criteria)

| # | Truth (Success Criterion) | Status | Evidence |
|---|---------------------------|--------|----------|
| 1 | customer-portal app supports OIDC login, talks to customer-bff, implements Hi-Fi Prototype | ✓ VERIFIED | `lib/auth.ts` Auth.js v5 + Zitadel issuer + own confidential client + access-token jwt callback + refresh; `(portal)/layout.tsx` `requireSession()` per-request gate; `bff.ts` forwards user Bearer to `CUSTOMER_BFF_URL`; `CustomerShell` (.cnav) promoted to `@heitsi/ui`; build clean. Live IdP aud round-trip → human verification (deferred VALIDATION gate). |
| 2 | Live MapLibre map backed by batch `GET /vehicles/locations`, staleness indicator + no marker churn | ✓ VERIFIED | Backend: `ListVehicleLatestLocations :many` (no `WHERE tenant_id`, FORCE RLS) + `VehicleLocations` handler + customer-only route. Frontend: `MapView.client.tsx` imports maplibre-gl, seeds from `/vehicles/locations`, consumes `useLiveLocations`, `upsertMarker` mutates via `setLngLat` (never recreate), all four staleness pill states render. `TestVehicleLocationsIsolation` + `markers.dom.test.ts` pass. |
| 3 | Replay per-vehicle route, trip history, alert inbox w/ ack, device health, entitlements/plan+usage | ✓ VERIFIED | All 5 screens present + wired to real BFF reads (`/alerts`, `/vehicles/{id}/trips`, `/vehicles/{id}/route`, `/devices/{id}/health`, `/entitlements`); ack Server Action POSTs `/alerts/{id}/ack` (UUID-validated, forwarded token), `alerts.test.ts` 7/7 green. WR-01 (replay scoped to vehicle, not per-trip) → human verification; SC3 wording is "per-vehicle route" which is delivered. |
| 4 | Map receives live position/alert updates via SSE, falls back to polling when SSE unavailable | ✓ VERIFIED | `live.Hub` ephemeral JetStream tail (telemetry.position.created + telemetry.alarm.created) demuxes on `env.TenantID`; `Events` SSE handler (write-deadline exemption + 25s heartbeat + per-frame flush); same-origin `/api/stream` proxy injects Bearer server-side; `useLiveLocations` caps reconnect → polls `/api/locations`. `TestHubTenantDemux` + `TestSSETenantIsolation` pass. |
| 5 | SSR foundation: no module-scoped request state, user token forwarded, two-tenant no-leak test | ✓ VERIFIED | `bff.ts` — only module value is static `CUSTOMER_BFF_URL`; token always a per-call argument; `Authorization: Bearer ${opts.token}`. `bff.concurrency.test.ts` (Promise.all two-tenant no-leak) passes; backend `TestVehicleLocationsIsolation` + `TestSSETenantIsolation` prove FORCE-RLS / hub demux isolation. |

**Score:** 5/5 truths verified (0 present, behavior-unverified). Behavior-dependent isolation invariants (SC4, SC5) carry passing behavioral tests.

### Required Artifacts

| Artifact | Expected | Status | Details |
|----------|----------|--------|---------|
| `services/device-gateway/queries/tracking.sql` | ListVehicleLatestLocations :many | ✓ VERIFIED | Present, no explicit tenant filter; sqlc method emitted in `db/sqlc/tracking.sql.go:251` |
| `services/device-gateway/api/tracking_handler.go` | VehicleLocations batch handler | ✓ VERIFIED | TenantFromContext gate + WithTenant + nil→[] coalesce |
| `services/device-gateway/live/hub.go` | Tenant-keyed pub-sub + ephemeral JetStream consumer | ✓ VERIFIED | Broadcast/Subscribe/Unsubscribe, non-blocking send, ephemeral consumer, demux on env.TenantID |
| `services/device-gateway/api/sse_handler.go` | Events SSE handler | ✓ VERIFIED | text/event-stream, SetWriteDeadline(zero), heartbeat, per-frame flush |
| `apps/customer-portal/lib/bff.ts` | Zero-module-state token-forward chokepoint | ✓ VERIFIED | Only CUSTOMER_BFF_URL module-level; per-call token |
| `apps/customer-portal/app/api/stream/route.ts` | Same-origin SSE proxy injecting Bearer | ✓ VERIFIED | auth() per-request, 401 on no token, no token in URL |
| `apps/customer-portal/lib/markers.ts` | In-place setLngLat upsert (no churn) | ✓ VERIFIED | Known id → setLngLat only; reconcileMarkers is the sole remove path |
| `apps/customer-portal/lib/useLiveLocations.ts` | Reconnect/backoff + polling fallback state machine | ✓ VERIFIED | Live/Stale/Reconnecting/Polling, injectable deps |
| `packages/ui/src/CustomerShell.tsx` | Promoted prop-driven top-nav shell | ✓ VERIFIED | 95 lines, exported from @heitsi/ui, route/role-agnostic |
| `apps/customer-portal/lib/actions/alerts.ts` | Ack Server Action POST /alerts/{id}/ack | ✓ VERIFIED | requireToken + bffFetch POST + UUID validate + acknowledgeAll iterates per-row |
| 5 screen pages (alerts/trips/health/plan/dashboard) | RSC reads composing @heitsi/ui | ✓ VERIFIED | All present, real bffFetch reads, build emits all routes |

### Key Link Verification

| From | To | Via | Status |
|------|-----|-----|--------|
| VehicleLocations handler | tracking.sql | sqlc.New(tx).ListVehicleLatestLocations under WithTenant | ✓ WIRED |
| mountCustomerRoutes | VehicleLocations / Events | customer-only RequireRole group, /vehicles/locations + /events | ✓ WIRED |
| sse_handler | hub | Hub.Subscribe under TenantFromContext | ✓ WIRED |
| hub | shared-events Envelope | jetstream Consume → env.TenantID demux | ✓ WIRED |
| customer-bff main | hub | dial NATS, build hub, run, dual drain | ✓ WIRED |
| MapView.client | useLiveLocations + markers | consumes hook for deltas, upsertMarker in place | ✓ WIRED |
| useLiveLocations | /api/stream | new EventSource('/api/stream') | ✓ WIRED |
| /api/stream | customer-bff /events | fetch with Bearer, pipe ReadableStream | ✓ WIRED |
| alerts-client | acknowledgeAlert/All | per-row + bulk ack buttons | ✓ WIRED |
| alerts action | /alerts/{id}/ack | bffFetch POST forwarded token | ✓ WIRED |
| trips-client | /vehicles/{id}/route | fetch polyline for replay (keyed on vehicle_id — WR-01) | ⚠️ WIRED but per-vehicle, not per-trip |

### Behavioral Spot-Checks

| Behavior | Command | Result | Status |
|----------|---------|--------|--------|
| Hub tenant demux | `go test ./live/ -run TestHubTenantDemux` | ok 0.203s | ✓ PASS |
| SSE two-tenant isolation + route mounts | `go test ./api/ -run 'TestSSETenantIsolation\|TestRouteSetMounts'` | ok 0.544s | ✓ PASS |
| customer-portal full suite | `pnpm exec vitest run` | 25/25 passed (5 files) | ✓ PASS |
| TypeScript | `pnpm exec tsc --noEmit` | exit 0 | ✓ PASS |
| Production build | `pnpm build` | clean, all routes emitted | ✓ PASS |

### Requirements Coverage

| Requirement | Source Plan | Description | Status | Evidence |
|-------------|-------------|-------------|--------|----------|
| PORTAL-01 | 09-03, 09-05 | Next.js customer portal w/ OIDC, talks to customer-bff | ✓ SATISFIED | auth.ts + (portal) gate + dashboard landing; REQUIREMENTS.md already marks Complete |
| PORTAL-02 | 09-01, 09-04 | Live map backed by batch GET /vehicles/locations | ✓ SATISFIED | query+handler+route+MapView; REQUIREMENTS.md Complete |
| PORTAL-03 | 09-05 | Per-vehicle route replay + trip history | ✓ SATISFIED | trips screen reads /trips + /route; replay works (WR-01 scope caveat → human). REQUIREMENTS.md still marks Pending — TRACEABILITY OUT OF DATE |
| PORTAL-04 | 09-05 | Alert inbox with acknowledge | ✓ SATISFIED | ack action + inbox + write-contract test. REQUIREMENTS.md still Pending — TRACEABILITY OUT OF DATE |
| PORTAL-05 | 09-05 | Device health view | ✓ SATISFIED | health screen reads /devices/{id}/health. REQUIREMENTS.md still Pending — TRACEABILITY OUT OF DATE |
| PORTAL-06 | 09-05 | Entitlements / plan + usage view | ✓ SATISFIED | plan screen reads /entitlements. REQUIREMENTS.md still Pending — TRACEABILITY OUT OF DATE |
| PORTAL-07 | 09-04 | Staleness indicator + no marker churn | ✓ SATISFIED | upsertMarker setLngLat + 4 pill states; REQUIREMENTS.md Complete |
| SSE-01 | 09-02, 09-04 | Live SSE updates w/ polling fallback | ✓ SATISFIED | hub + Events + /api/stream + useLiveLocations fallback; REQUIREMENTS.md Complete |

All 8 requirement IDs from the plan frontmatters are accounted for and satisfied in the codebase. No orphaned requirements.

### Anti-Patterns Found

| File | Pattern | Severity | Impact |
|------|---------|----------|--------|
| (phase-modified files) | TBD/FIXME/XXX debt markers | — | NONE found |
| `alerts.ts`, `alerts/page.tsx` | Header comments label alert inbox "(PORTAL-03)" | ℹ️ Info | Cosmetic mislabel — alert inbox is PORTAL-04; functionality correct |
| `trips-client.tsx:168` | Route fetch keyed on vehicle_id, not trip.id (WR-01) | ⚠️ Warning | Replay shows vehicle route, not selected-trip segment — see human verification |
| `alerts-client.tsx` | Bulk-ack mid-batch desync + optimistic-ack revert (WR-02/WR-03) | ⚠️ Warning | UI-consistency under live stream — see human verification |
| `page.tsx`, `health-client.tsx` | Hardcoded KPI delta / unclamped storage % / magic number (IN-01..06) | ℹ️ Info | Minor robustness; dashboard aggregates deferred to Phase 13 by design |

**Stub assessment:** Dashboard KPI aggregates (distance-today, vehicles/devices-used) render "—" by design, explicitly deferred to Phase 13 DASH (no backend aggregate exists). The screens, layout, and components are real and data-flowing; only individual aggregate values are placeholders. This is an acceptable deferral that does NOT undermine the phase goal — the core "watch fleet move + review trips/alerts/health/entitlements" capability is fully delivered.

### Human Verification Required

4 items (see frontmatter `human_verification`): (1) live Zitadel OIDC aud round-trip [deferred VALIDATION gate], (2) real-time map marker movement + SSE→polling transition [visual/real-time], (3) WR-01 trip-replay scope acceptability [product decision], (4) WR-02/WR-03 alert-ack UI consistency under live stream [runtime race]. None block goal achievement; all are runtime/visual/product-decision items.

### Gaps Summary

No blocking gaps. All 5 success criteria and all 8 requirement IDs are satisfied with substantive, wired, data-flowing code, and the two tenant-isolation invariants are proven by passing tests. The verification gates (vitest 25/25, tsc clean, build clean, Go isolation/demux tests green) all pass.

**Action item (non-blocking):** `.planning/REQUIREMENTS.md` traceability is stale — PORTAL-03, PORTAL-04, PORTAL-05, PORTAL-06 are still marked **Pending** but are implemented and satisfied in the codebase. Update the traceability table to **Complete** to reflect actual state.

The four human-verification items are deferred-by-design (live IdP, real-time rendering) or known code-review findings (WR-01/WR-02/WR-03) requiring a product/UX decision, not goal-blocking defects.

---

_Verified: 2026-06-24T20:00:00Z_
_Verifier: Claude (gsd-verifier)_
