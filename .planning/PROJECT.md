# heitsi — Vehicle Telemetry SaaS Platform

## What This Is

heitsi is a multi-tenant vehicle telemetry SaaS platform for fleet operators. It ingests telemetry from MC105 in-vehicle devices (GPS/location, alarms, AI/ADAS events, device health, and video) through a database-first Go gateway, processes it through an event-driven pipeline, and surfaces live tracking, alerting, subscriptions, and (later) live/recorded video to customers via SvelteKit web portals and a Flutter mobile app. Operators manage customers, fleets, vehicles, devices, and subscriptions through a dedicated admin portal.

## Core Value

Telemetry from a real MC105 device reliably lands in the platform — raw payload persisted, normalized into events, propagated through CDC → NATS to processing services, and reflected as the vehicle's live location and alerts. If everything else fails, the ingestion-to-tracking pipeline must work.

## Business Context

- **Customer**: Fleet operators (and their drivers) who pay for vehicle tracking, alerting, and dashcam/video features; the platform is sold as a multi-tenant SaaS.
- **Revenue model**: Subscription tiers with feature/limit entitlements (gps_tracking, live_streaming, video_playback/download, ai_alerts, notifications, max_vehicles/devices, retention_days, etc.).
- **Success metric**: Number of devices reliably online and reporting telemetry across paying tenants.
- **Strategy notes**: MVP prioritizes the backend telemetry pipeline; portals and video monetization follow.

## Requirements

### Validated

(None yet — ship to validate)

### Active

<!-- v1 = backend pipeline first. Detailed REQ-IDs live in REQUIREMENTS.md. -->

- [ ] Device Gateway accepts JT808/JT1078 device connections over TCP and decodes protocol messages
- [ ] Gateway persists every raw inbound packet before processing (database-first)
- [ ] Gateway normalizes telemetry into position / alarm / status / AI / video event tables
- [ ] Gateway tracks device connection sessions and online/offline state
- [ ] Gateway persists outbound device commands and stores command responses
- [ ] Debezium captures gateway table changes and publishes to NATS JetStream by event type
- [ ] Processing service consumers are idempotent and tenant-aware
- [ ] Tracking service maintains latest vehicle location, route history, and trip/stop detection
- [ ] Alert service evaluates overspeed, ignition, SOS, offline, GPS-lost and AI/ADAS alarm rules with alert lifecycle
- [ ] Device Health service maintains latest device health snapshot (network, GPS, recording, storage, firmware)
- [ ] Subscription service manages plans and enforces feature/limit entitlements
- [ ] Notification service delivers alerts via email/SMS/push with delivery tracking and subscription limits
- [ ] Tenant-aware RBAC foundation enforces tenant isolation across all services and APIs
- [ ] BFF APIs (admin / customer / mobile) read from read models, never directly from gateway raw tables
- [ ] JT808 device simulator drives the gateway over real TCP as the development/test harness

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
- **Current state**: Phase 0 (Foundations + Tenant/Partitioned Schema) complete — `go.work` monorepo, reusable Go service template (Chi/pgx/sqlc/slog, health/ready, correlation-ID logging), and the gateway + read-model schema with tenant-leading composite PKs, time-partitioned telemetry (pg_partman), and fail-closed read-model RLS, proven by a container-backed two-tenant isolation test (TEN-05). Validated: TEN-01..05, REF-01/02, OBS-01/02. Next: Phase 1 — Gateway Codec + Ingest Write-Path.

## Constraints

- **Tech stack**: Backend in Go (Chi or Gin), PostgreSQL with pgx + sqlc, Debezium for CDC, NATS JetStream as broker, S3-compatible object storage, OIDC/JWT auth, RBAC + tenant isolation, Docker, Kubernetes-ready. Frontends in SvelteKit (admin + customer portals) and Flutter (mobile). — Set by the implementation plan and existing ecosystem familiarity.
- **Architecture**: Database-first gateway with CDC → NATS; gateway must persist raw payloads before processing and acknowledge devices quickly; processing consumers must be idempotent. — Core design principle; ensures durability and decoupling.
- **Multi-tenancy**: Every service must be tenant-aware; no query or mutation without tenant context. — Hard SaaS isolation requirement.
- **Protocol**: Must interoperate with real MC105 hardware over JT/T 808 + JT/T 1078. — Devices are fixed; platform adapts to them.
- **Team**: Solo developer building a real commercial product. — Favor working vertical depth in the pipeline over broad shallow scaffolding.
- **Definition of Done** (per feature): migrations where needed, API handlers where needed, tenant isolation enforced, basic validation, structured logs with correlation IDs, error handling, unit tests for business logic, integration tests where applicable, visible in the relevant frontend, documented in the service README.

## Key Decisions

| Decision | Rationale | Outcome |
|----------|-----------|---------|
| First milestone = backend pipeline first | Get gateway → CDC → NATS → tracking/alert consumers solid before building UIs; pipeline is the core value | — Pending |
| Defer real video streaming/playback to a later milestone | Most complex subsystem; v1 writes commands to `device_command` only | — Pending |
| Build the gateway codec fresh; PoC is reference-only | Clean database-first persistence model over inherited PoC caching/session assumptions | — Pending |
| Reuse the PoC's JT808 TCP simulator as the dev/test harness | Exercises the real protocol path from day one without depending on bench hardware | — Pending |
| Treat MC105 as JT/T 808 + JT/T 1078 standard | PoC validated this; avoids reverse-engineering an "undocumented" protocol | — Pending |
| Database-first gateway, CDC → NATS, no direct service calls | Durability (raw stored first), decoupling, idempotent consumers | — Pending |
| Monorepo (apps / services / packages / infrastructure) | Single coordinated codebase for solo development across Go services and frontends | — Pending |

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
*Last updated: 2026-06-20 after Phase 0 completion*
