# heitsi — Vehicle Telemetry SaaS Platform

## What This Is

heitsi is a multi-tenant vehicle telemetry SaaS platform for fleet operators. It ingests telemetry from MC105 in-vehicle devices (GPS/location, alarms, AI/ADAS events, device health, and video) through a database-first Go gateway, processes it through an event-driven pipeline, and surfaces live tracking, alerting, subscriptions, and (later) live/recorded video to customers via React (Next.js) web portals and a Flutter mobile app. Operators manage customers, fleets, vehicles, devices, and subscriptions through a dedicated admin portal.

## Core Value

Telemetry from a real MC105 device reliably lands in the platform — raw payload persisted, normalized into events, propagated through CDC → NATS to processing services, and reflected as the vehicle's live location and alerts. If everything else fails, the ingestion-to-tracking pipeline must work.

## Business Context

- **Customer**: Fleet operators (and their drivers) who pay for vehicle tracking, alerting, and dashcam/video features; the platform is sold as a multi-tenant SaaS.
- **Revenue model**: Subscription tiers with feature/limit entitlements (gps_tracking, live_streaming, video_playback/download, ai_alerts, notifications, max_vehicles/devices, retention_days, etc.).
- **Success metric**: Number of devices reliably online and reporting telemetry across paying tenants.
- **Strategy notes**: MVP prioritizes the backend telemetry pipeline; portals and video monetization follow.

## Current Milestone: v1.1 Integrations + Web Portals

**Goal:** Make the shipped telemetry pipeline usable and production-wired — settle the v1.0 backend deferrals and put React (Next.js App Router) admin + customer portals on top of the existing BFF read APIs.

**Target features:**
- AI/ADAS-DMS alarm ingestion — wire the deferred `alert_source` seam to a settled AI-event source
- Real OIDC/IdP auth (Keycloak/Zitadel) behind the existing pluggable `Authenticator`
- Real notification providers behind the pluggable `Sender` — AWS SES (email), Infobip (SMS + WhatsApp), Firebase Cloud Messaging (push, new channel); supersedes the v1.0 go-mail/twilio-go stubs and promotes WhatsApp from its v1.0 "later" status
- React (Next.js App Router) admin portal — manage customers, fleets, vehicles, devices, subscriptions (admin BFF, command-write)
- React (Next.js App Router) customer portal — live tracking map, route/trip history, alerts + ack, device health, entitlements (customer BFF)
- Phase-02 retroactive VERIFICATION.md (close the v1.0 verification gap)

**Deferred to v2.0:** live/recorded video (JT1078 media path), Flutter mobile app, billing/payments checkout.

## Requirements

### Validated

- ✓ Device Gateway accepts JT808/JT1078 over TCP and decodes protocol messages — v1.0 (codec validated vs real MC105 golden frames)
- ✓ Gateway persists every raw inbound packet before processing (database-first) — v1.0
- ✓ Gateway normalizes telemetry into position / alarm / status event tables — v1.0 (AI/video tables ready; emission deferred)
- ✓ Gateway tracks device connection sessions and online/offline state (restart-safe) — v1.0
- ✓ Gateway persists outbound device commands and stores correlated command responses — v1.0 (video skeleton-only)
- ✓ Debezium captures gateway table changes → NATS JetStream by event type — v1.0
- ✓ Processing consumers are idempotent and tenant-aware (deliver-twice = one effect) — v1.0
- ✓ Tracking service: latest location, route history, trip/stop/idle detection — v1.0
- ✓ Alert service: overspeed, ignition, SOS (never dropped), offline, GPS/network-lost + lifecycle + ack — v1.0 (AI/ADAS ingestion deferred)
- ✓ Device Health snapshot (network/GPS/recording/storage/firmware) — v1.0
- ✓ Subscription service: plans + feature/limit entitlements + check API — v1.0
- ✓ Notification service: email/SMS delivery + status + dedup + volume limits — v1.0 (LogSender default; real providers config-gated)
- ✓ Tenant-aware RBAC + tenant isolation across services/APIs (FORCE RLS) — v1.0
- ✓ BFF APIs (admin/customer/mobile) read from read models only — v1.0 (pluggable Authenticator; OIDC IdP deferred)
- ✓ JT808 device simulator as the dev/test harness over real TCP — v1.0

### Active

<!-- v1.1 candidates — settle the v1.0 deferrals. Fresh REQ-IDs created via /gsd-new-milestone. -->

- [ ] AI/ADAS-DMS alarm ingestion — settle the AI-event source, then wire the `alert_source` seam (ALR-06 carryover)
- [ ] Real OIDC/IdP wiring (Keycloak/Zitadel) behind the existing pluggable `Authenticator`
- [ ] Real email/SMS provider credentials (SMTP/SendGrid + Twilio) — promote off the LogSender default
- [ ] Phase-03 live WAL cap-breach verification (needs ≥8 GiB free disk) + Phase-02 retroactive VERIFICATION.md
- [ ] React (Next.js) admin + customer portals on the BFF read APIs

### Out of Scope

- **Live video streaming + offline playback (real media path)** — deferred to a later milestone; v1 only writes video commands (start/stop/playback/download) to `device_command` as a skeleton. Reason: most complex subsystem (stream sessions, JT1078 relay, S3 clips, subscription gating); pipeline correctness comes first.
- **Flutter mobile app implementation** — deferred; backend-pipeline-first milestone. Mobile BFF contract considered but the app is built after the pipeline and portals stabilize.
- **Reusing the jt808-server-go PoC code in production** — PoC is reference-only; the gateway codec is built fresh to match the database-first table design. Reason: clean persistence model over inherited caching/session assumptions.
- **WhatsApp notifications** — explicitly "later" in the spec; email/SMS/push first.
- **Full reverse-engineering of an undocumented protocol** — unnecessary; MC105 speaks the JT/T 808 + JT/T 1078 standard, already validated by the PoC.

## Context

- **Devices**: Physical MC105 units are on hand but shipped without integration docs. They speak JT/T 808 (location/registration/commands) and JT/T 1078 (audio/video). The protocol is a published Chinese national telematics standard.
- **Prior work**: A working Go PoC at `/home/tonny/jt808-server-go` already implements a JT808 codec for the 2011/2013/2019 versions (registration 0x0100, location 0x0200, heartbeat, general response, batch location 0x0704, parameter set/query, multimedia 0x8800/0x8802/0x8803), JT1078 audio/video stream control with a relay and an R2/S3 uploader, a TCP server with session/device caches, a Gin HTTP API, and — importantly — a **JT808 terminal device simulator** (`test/datagen`, `test/client`). This de-risks the protocol path and provides a TCP test harness without depending on physical hardware on the desk.
- **Architecture intent**: Database-first gateway pattern — `Device → Go Device Gateway → Gateway DB → Debezium CDC → NATS JetStream → Processing Services`. The gateway never calls business services directly; all propagation is via CDC events. Customer-facing APIs use read models, not raw gateway tables.
- **Reference spec**: The original implementation plan lives in `README.md` (services, gateway table schemas, CDC subjects, portal scope, coding rules, Definition of Done).
- **Current state**: **v1.0 MVP — Telemetry Pipeline SHIPPED (2026-06-21)**, 6 phases / 22 plans / 54 tasks. The full database-first spine works and is integration-verified end-to-end: device → gateway (persist raw + normalized in one tx, ACK after commit) → Debezium CDC → NATS JetStream (`HEITSI_EVENTS`) → idempotent tenant-aware consumers (tracking, alert, device-health, notification) → FORCE-RLS read models → tenant-isolated read APIs + 3 RBAC'd BFFs, plus the command loop (persist→in-gateway-dispatch with `FOR UPDATE SKIP LOCKED` + `expires_at` → device conn → 0x0001 response correlation) and subscription entitlements gating notifications. One Go service (`services/device-gateway`) in a `go.work` monorepo; Chi/pgx/sqlc/goose/slog; nats.go jetstream pull consumers; testcontainers (PG+NATS) integration tests; `docker compose up` brings up the whole CDC loop. **Accepted deferrals → v1.1:** AI/ADAS alarm ingestion (seam built), real OIDC/IdP (seam built), real email/SMS providers (LogSender default), video media path (skeleton), Phase-03 live WAL cap-breach test (disk-gated), Phase-02 retroactive VERIFICATION.md.

## Constraints

- **Tech stack**: Backend in Go (Chi or Gin), PostgreSQL with pgx + sqlc, Debezium for CDC, NATS JetStream as broker, S3-compatible object storage, OIDC/JWT auth, RBAC + tenant isolation, Docker, Kubernetes-ready. Frontends in React / Next.js App Router (admin + customer portals) and Flutter (mobile). — Frontend stack changed from SvelteKit → React on 2026-06-23 (matches the imported Hi-Fi Prototype, which is React).
- **Architecture**: Database-first gateway with CDC → NATS; gateway must persist raw payloads before processing and acknowledge devices quickly; processing consumers must be idempotent. — Core design principle; ensures durability and decoupling.
- **Multi-tenancy**: Every service must be tenant-aware; no query or mutation without tenant context. — Hard SaaS isolation requirement.
- **Protocol**: Must interoperate with real MC105 hardware over JT/T 808 + JT/T 1078. — Devices are fixed; platform adapts to them.
- **Team**: Solo developer building a real commercial product. — Favor working vertical depth in the pipeline over broad shallow scaffolding.
- **Definition of Done** (per feature): migrations where needed, API handlers where needed, tenant isolation enforced, basic validation, structured logs with correlation IDs, error handling, unit tests for business logic, integration tests where applicable, visible in the relevant frontend, documented in the service README.

## Key Decisions

| Decision | Rationale | Outcome |
|----------|-----------|---------|
| First milestone = backend pipeline first | Get gateway → CDC → NATS → tracking/alert consumers solid before building UIs; pipeline is the core value | ✓ Good (v1.0) |
| Defer real video streaming/playback to a later milestone | Most complex subsystem; v1 writes commands to `device_command` only | ✓ Good (v1.0) |
| Build the gateway codec fresh; PoC is reference-only | Clean database-first persistence model over inherited PoC caching/session assumptions | ✓ Good (v1.0) |
| Reuse the PoC's JT808 TCP simulator as the dev/test harness | Exercises the real protocol path from day one without depending on bench hardware | ✓ Good (v1.0) |
| Treat MC105 as JT/T 808 + JT/T 1078 standard | PoC validated this; avoids reverse-engineering an "undocumented" protocol | ✓ Good (v1.0) |
| Database-first gateway, CDC → NATS, no direct service calls | Durability (raw stored first), decoupling, idempotent consumers | ✓ Good (v1.0) |
| Monorepo (apps / services / packages / infrastructure) | Single coordinated codebase for solo development across Go services and frontends | ✓ Good (v1.0) |

## Evolution

This document evolves at phase transitions and milestone boundaries.

**After each phase transition** (via `/gsd-transition`):
1. Requirements invalidated? → Move to Out of Scope with reason
2. Requirements validated? → Move to Validated with phase reference
3. New requirements emerged? → Add to Active
4. Decisions to log? → Add to Key Decisions
5. "What This Is" still accurate? → Update if drifted

**After each milestone** (via `/gsd-complete-milestone`):
1. Full review of all sections
2. Core Value check — still the right priority?
3. Audit Out of Scope — reasons still valid?
4. Update Context with current state

---
*Last updated: 2026-06-23 — started milestone v1.1 (Integrations + Web Portals)*
