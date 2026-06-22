# Roadmap: heitsi — Vehicle Telemetry SaaS

## Milestones

- ✅ **v1.0 MVP — Telemetry Pipeline** — Phases 0–5 (shipped 2026-06-21)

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

## Progress

| Phase | Milestone | Plans Complete | Status | Completed |
|-------|-----------|----------------|--------|-----------|
| 0. Foundations + Schema | v1.0 | 4/4 | Complete | 2026-06-21 |
| 1. Gateway Codec + Ingest | v1.0 | 4/4 | Complete | 2026-06-21 |
| 2. Gateway State + Sessions | v1.0 | 3/3 | Complete | 2026-06-21 |
| 3. CDC + Broker Plumbing | v1.0 | 2/2 | Complete | 2026-06-21 |
| 4. First Consumer E2E | v1.0 | 5/5 | Complete | 2026-06-21 |
| 5. Commands/Subscription/Notifications/BFFs | v1.0 | 4/4 | Complete | 2026-06-21 |
