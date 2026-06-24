---
phase: 9
slug: react-next-js-customer-portal-live-updates
status: approved
nyquist_compliant: true
wave_0_complete: true
created: 2026-06-24
---

# Phase 9 — Validation Strategy

> Per-phase validation contract. Finalized against RESEARCH.md's Validation Architecture.

---

## Test Infrastructure

| Property | Value |
|----------|-------|
| **Framework** | `go test` (SSE hub demux, two-tenant SSE no-leak, batch-read RLS, route ordering) + vitest (customer-portal client: SSE reconnect/fallback, no-churn marker logic, copied bffFetch concurrency spine) |
| **Config file** | reuse root pnpm workspace + admin-portal vitest config as the template for `apps/customer-portal` |
| **Quick run command** | `go test ./services/device-gateway/... -short`; `pnpm --filter customer-portal exec vitest run` |
| **Full suite command** | `go test ./... && pnpm -r exec vitest run && pnpm --filter customer-portal build` |
| **Estimated runtime** | ~70 seconds |

---

## Sampling Rate

- **After every task commit:** run the touched stack's `<automated>` verify
- **After every plan wave:** run the full suite command
- **Before `/gsd-verify-work`:** full suite green
- **Max feedback latency:** 70 seconds

---

## Per-Task Verification Map (finalized by planner against PLAN task IDs)

| Area | Requirement | Test Type | Automated Command (representative) |
|------|-------------|-----------|-------------------|
| Batch `GET /vehicles/locations` tenant-scoped read | PORTAL-02 | go test | `go test ./services/device-gateway/api/ -run TestVehicleLocations` |
| chi route ordering (`/vehicles/locations` vs `/vehicles/{id}/location`) | PORTAL-02 | go test | `go test ./services/device-gateway/api/ -run TestRoutes` |
| SSE hub demux on tenant_id from JetStream envelope | SSE-01 | go test | `go test ./services/device-gateway/... -run TestSSEHub` |
| Two-tenant SSE no-leak (tenant A never sees tenant B events) | SSE-01 | go test | `go test ./services/device-gateway/... -run TestSSEIsolation` |
| Client SSE reconnect + polling fallback | SSE-01 | vitest | `pnpm --filter customer-portal exec vitest run lib/live` |
| In-place marker update (no churn) | PORTAL-07/02 | vitest | `pnpm --filter customer-portal exec vitest run components/map` |
| Token-forward + two-tenant concurrent no-leak (copied spine) | PORTAL-01 | vitest | `pnpm --filter customer-portal exec vitest run lib/bff.concurrency.test.ts` |
| Alert ack / inbox actions | PORTAL-04 | vitest | `pnpm --filter customer-portal exec vitest run lib/actions/alerts` |

*Planner replaces rows with concrete PLAN task IDs/commands.*

---

## Wave 0 Requirements

- [ ] `apps/customer-portal` Next.js scaffold + pnpm workspace wiring + vitest config (mirror admin-portal)
- [ ] Copy the Phase-8 auth/bff/auth-session/_shared spine + its concurrency test into the customer portal
- [ ] Go SSE hub test scaffolding (`TestSSEHub`, `TestSSEIsolation`) + batch-read test stub
- [ ] customer-bff NATS wiring (the first BFF NATS consumer — break the "BFFs never consume events" invariant explicitly)

---

## Manual-Only Verifications

| Behavior | Requirement | Why Manual |
|----------|-------------|------------|
| Live SSE updates visibly move markers end-to-end | SSE-01/PORTAL-02 | Needs a running gateway+NATS+browser; the automated tests cover the units (hub demux, client fallback) but the full visual loop is manual |
| Real Zitadel customer-portal client token-audience | PORTAL-01 | Needs live IdP (mirrors Phase 8 deferred item) |
| Hi-Fi visual fidelity vs the design prototype | PORTAL-01 | Subjective |
| MapLibre tiles render with the free/OSM style | PORTAL-02 | Needs a browser + network |

---

## Validation Sign-Off

- [x] All tasks have `<automated>` verify or Wave 0 dependencies
- [x] Sampling continuity maintained
- [x] Wave 0 covers MISSING references
- [x] No watch-mode flags (`vitest run`, not `vitest`)
- [x] Feedback latency < 70s
- [x] `nyquist_compliant: true`

**Approval:** approved 2026-06-24
