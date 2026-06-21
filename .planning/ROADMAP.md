# Roadmap: heitsi — Vehicle Telemetry SaaS (Backend-Pipeline Milestone, v1)

## Overview

This milestone builds the database-first telemetry pipeline end-to-end: a real MC105 device's
JT/T 808 frames land in Postgres (raw + normalized in one transaction), propagate via Debezium
CDC to NATS JetStream, are consumed by idempotent tenant-aware services into read models, and are
served back through BFF read APIs. The build is structured as **vertical MVP slices**: Phase 0–4
prove the entire spine on the thinnest slice (device → DB → CDC → NATS → one consumer → read API)
with tenant isolation and codec correctness baked in from the first migration; Phase 5 widens the
proven spine to commands, subscription gating, notifications, and the full BFF surface. Video is a
write-only command skeleton (no media path); portals and mobile are deferred to v2.

## Phases

**Phase Numbering:**

- Integer phases (0, 1, 2): Planned milestone work
- Decimal phases (2.1, 2.2): Urgent insertions (marked with INSERTED)

Decimal phases appear between their surrounding integers in numeric order.

- [x] **Phase 0: Foundations + Tenant/Partitioned Schema** - Monorepo skeleton, service template, tenant model, partitioned tenant-leading DDL, RLS, event envelope (completed 2026-06-20)
- [x] **Phase 1: Gateway Codec + Ingest Write-Path** - Fresh JT808/1078 codec (escape/checksum/version/BCD/time correct), TCP framing guards, raw-then-normalized in one tx, simulator harness (completed 2026-06-20)
- [x] **Phase 2: Gateway State + Sessions** - Durable, restart-safe device session and online/offline state derived from last_seen + heartbeat sweep (completed 2026-06-20)
- [x] **Phase 3: CDC + Broker Plumbing** - Debezium Server → NATS JetStream with slot/WAL safety, subject routing, durable consumers, retention sizing (completed 2026-06-21)
- [x] **Phase 4: First Consumer End-to-End — Tracking, then Alerts + Device Health** - Idempotent consumers + read models proving the full spine, then widened on the same backbone (completed 2026-06-21)
- [x] **Phase 5: Commands + Subscription + Notifications + BFFs** - Command write-path, entitlement gating, email/SMS notifications, and tenant-aware read-model BFF APIs (completed 2026-06-21)

## Phase Details

### Phase 0: Foundations + Tenant/Partitioned Schema

**Goal**: The platform has a monorepo skeleton, a reusable Go service template, and a gateway/read-model schema where tenant isolation and time-partitioning are correct from the first migration — so nothing downstream has to be retrofitted.
**Mode:** mvp
**Depends on**: Nothing (first phase)
**Requirements**: TEN-01, TEN-02, TEN-03, TEN-04, TEN-05, REF-01, REF-02, OBS-01, OBS-02
**Success Criteria** (what must be TRUE):

  1. An automated isolation test provisions two tenants sharing the same device_id and proves neither can read the other's data (RLS + tenant-leading indexes enforced)
  2. The gateway DB migrations create reference tables (tenants/customers/fleets/vehicles/devices) and all raw/event/command tables with tenant_id as the leading PK/index column and time-partitioning on raw/position tables
  3. A device can be assigned to a vehicle and a vehicle to a fleet within a tenant, and every persisted row carries a resolved tenant_id
  4. Each service built from the template exposes GET /health and GET /ready and emits structured logs with correlation IDs
  5. The shared event envelope (event_id, event_type, tenant_id, device_id, vehicle_id, source_table, source_record_id, occurred_at, published_at, schema_version, payload) is defined once in packages/shared-events

**Plans**: 4/4 plans complete
**Wave 1**

- [x] 00-01-PLAN.md — Monorepo + go.work scaffold, shared event envelope, slog correlation-ID logger, pg16+pg_partman testcontainers harness (Wave 1)

**Wave 2** *(blocked on Wave 1 completion)*

- [x] 00-02-PLAN.md — Gateway goose migrations: reference hierarchy, tenant-leading partitioned telemetry, users/RBAC, read_model FORCE RLS + schema tests (Wave 2)

**Wave 3** *(blocked on Wave 2 completion)*

- [x] 00-03-PLAN.md — WithTenant tx helper, sqlc tenant-param repository, and the TEN-05 two-tenant isolation proof (Wave 3)
- [x] 00-04-PLAN.md — Service template: /health + /ready, correlation-ID/tenant/RequireRole middleware, composition-root main.go (Wave 3)

### Phase 1: Gateway Codec + Ingest Write-Path

**Goal**: A device (driven by the JT808 simulator over real TCP) connects, and the gateway decodes its frames correctly, persists every raw packet then its normalized event in one transaction, and ACKs promptly — with codec correctness validated against a captured real MC105 frame.
**Mode:** mvp
**Depends on**: Phase 0
**Requirements**: GW-01, GW-02, GW-03, GW-04, GW-05, GW-06, GW-08, GW-09, GW-10, SIM-01, SIM-02
**Success Criteria** (what must be TRUE):

  1. The JT808 simulator drives the gateway over real TCP emitting position, status, alarm, and AI-event messages, and each lands as a raw row plus a normalized event row in one transaction before the device is ACKed
  2. The codec decodes 2011/2013/2019 frames, verifies the checksum against the unescaped payload (incl. a frame whose checksum byte is 0x7e), and reassembles out-of-order/dropped multi-packet messages with a TTL and bounded memory (no panic, no leak)
  3. Codec output is validated against a captured real MC105 frame — negotiated version, decoded coordinates, and time match known-good values
  4. Device-local GMT+8 BCD timestamps are converted to UTC at ingest and stored as timestamptz alongside server received_at
  5. A malformed stream that never sends a closing flag is bounded by MaxFrameLen and does not exhaust memory; half-open connections are reaped by read deadlines

> Note: AI/ADAS event normalization is PARKED for this phase (no isolated AI frame in the captured MC105 data). The codec/schema/write-path stay AI-ready; the simulator and normalizer do not synthesize/normalize AI events yet (criterion 1's AI-event coverage is "path ready, emission deferred"). The AI-event source mapping is an open decision to settle before the phase closes.

**Plans**: 4/4 plans complete

Plans:

- [x] 01-01-PLAN.md — Fresh internal/jt808 codec: frame reader (GW-06), escape/checksum (GW-04), header/version (GW-01), BCD→UTC (GW-10), decoders + reply encoders, golden-vector tests (GW-09) (Wave 1)
- [x] 01-02-PLAN.md — Migration 00007 global UNIQUE(serial), GetDeviceBySerialAny lookup, raw + position/alarm/status insert queries, sqlc regenerate (Wave 1)
- [x] 01-03-PLAN.md — Thinnest e2e slice: single 0x0200 → resolve tenant → one-tx raw+position → ACK over real TCP; TCP listener + simulator + main.go wiring (GW-02/03/08/10, SIM-01) (Wave 2)
- [x] 01-04-PLAN.md — Widen: handshake replies, 0x0704 batch + alarm/status normalization (GW-03), bounded TTL reassembly (GW-05), malformed-stream safety over TCP (GW-06), full simulator sequence (SIM-02; AI deferred) (Wave 3)

### Phase 2: Gateway State + Sessions

**Goal**: Device connection sessions and online/offline state are durable and restart-safe — surviving a gateway restart without losing command routing or firing false offline alerts.
**Mode:** mvp
**Depends on**: Phase 1
**Requirements**: GW-07
**Success Criteria** (what must be TRUE):

  1. Device online/offline state is derived from last_seen plus a heartbeat-timeout sweep stored in Postgres, not from a volatile in-memory map
  2. Restarting the gateway mid-session does not produce false offline alerts and does not lose the device→session mapping needed to route commands once the device reconnects
  3. Per-pod live-socket routing is ephemeral but rediscoverable on device reconnect, so the design supports more than one gateway replica

**Plans**: 3/3 plans complete

Plans:
**Wave 1**

- [x] 02-01-PLAN.md — Durable session slice: migration 00008 (gateway_instance_id + partial indexes), session.sql queries, session repository/service, online_status derived from last_seen + persisted in Postgres, wired into ingest+tcp+main (Wave 1)

**Wave 2** *(blocked on Wave 1 completion)*

- [x] 02-02-PLAN.md — Restart-safety + heartbeat-timeout sweep: idempotent SweepStale, ticker Sweeper, no boot mass-offline, restart no-false-offline test (Wave 2)

**Wave 3** *(blocked on Wave 2 completion)*

- [x] 02-03-PLAN.md — Multi-replica rediscoverable routing: per-pod Registry, GetActiveSession, gateway_instance_id rediscovery, SIM-02 e2e extension, README (Wave 3)

### Phase 3: CDC + Broker Plumbing

**Goal**: Inserts on gateway event tables are captured by Debezium Server and published to NATS JetStream on per-type subjects, with the replication slot protected against WAL growth and streams sized so a consumer can be down for a deploy without losing data.
**Mode:** mvp
**Depends on**: Phase 2
**Requirements**: CDC-01, CDC-02, CDC-03, CDC-04
**Success Criteria** (what must be TRUE):

  1. An insert into a gateway event table appears on the correct per-type NATS subject (telemetry.position/alarm/status/ai_event/video.created, device.command(.response).created) carrying the full standard envelope
  2. Stopping the Debezium connector keeps WAL bounded (heartbeat + max_slot_wal_keep_size) and slot lag + disk free are monitored as first-class alerts — the slot drops rather than filling the disk
  3. A durable consumer that was down for a deploy window comes back and loses no events (Limits-retention streams sized to consumer-downtime tolerance, independent durable consumers per service)
  4. snapshot.mode is chosen deliberately so a connector restart does not replay all historical telemetry as fresh events

**Plans**: 2/2 plans complete

Plans:
**Wave 1**

- [x] 03-01-PLAN.md — Transactional-outbox CDC spine end-to-end: outbox+heartbeat migration, envelope/subject helper + outbox INSERT in the ingest tx, docker-compose nats+debezium, Debezium Outbox Router SMT, Go JetStream provisioner; an insert lands on the correct per-type subject with the full envelope (CDC-01/02/03) (Wave 1)

**Wave 2** *(blocked on Wave 1 completion)*

- [x] 03-02-PLAN.md — WAL/slot safety + durability: slot/disk monitor ticker (pg_replication_slots probe), max_slot_wal_keep_size proof (slot drops not disk-full), no_data no-replay, and down-consumer zero-loss e2e (CDC-04) (Wave 2)

### Phase 4: First Consumer End-to-End — Tracking, then Alerts + Device Health

**Goal**: The full spine is proven by an idempotent Tracking consumer (device → DB → CDC → NATS → read model → API), then widened on the same backbone to the Alert suite and the Device-Health snapshot.
**Mode:** mvp
**Depends on**: Phase 3
**Requirements**: CDC-05, TRK-01, TRK-02, TRK-03, TRK-04, TRK-05, TRK-06, ALR-01, ALR-02, ALR-03, ALR-04, ALR-05, ALR-06, ALR-07, ALR-08, DH-01, DH-02
**Success Criteria** (what must be TRUE):

  1. Delivering the same event twice produces exactly one effect (one route point, one alert) — proven by an integration test against the processed_event dedup
  2. Tracking maintains latest location, appends route history, and computes trips/stops/idle and distance with debounce and GPS-jump filtering ordered by received_at, exposed via GET /vehicles/:id/location|route|trips
  3. The Alert service detects overspeed (sustained-N-seconds), ignition transitions, SOS (never dropped, highest priority), device-offline via a sweep, GPS-lost/network-lost, and ingests ADAS/DMS AI alarms — each running a new→acknowledged→resolved lifecycle with an acknowledge API
  4. Alerts match notification rules (severity → channel) and request notifications
  5. Device Health maintains a latest per-device snapshot (online, GPS, network, recording, storage, firmware) exposed via a read API

> Note: ALR-06 (AI/ADAS-DMS alarm ingestion) is DEFERRED per the locked phase decision — the AI-event source is an open decision. The alert schema carries an `alert_source` seam so an AI source plugs in later without rework, but NO AI ingestion is built this phase. Success criterion #3's "ingests ADAS/DMS AI alarms" clause is therefore intentionally only partially met (AI clause deferred, user-accepted); ALR-06 stays Pending.

**Plans**: 5/5 plans complete

**Wave 1**

- [x] 04-01-PLAN.md — Idempotent consumer spine + Tracking ingest: processed_event + tracking migrations, NATS testcontainer, durable-pull consumer + dedup tx, CDC-05 deliver-twice proof, position → latest-location + route_point (CDC-05, TRK-01, TRK-02) (Wave 1)

**Wave 2** *(blocked on Wave 1)*

- [x] 04-02-PLAN.md — Tracking semantics + read APIs: trip/stop/idle/distance state machine, GPS-jump filter, haversine, trip migration, GET /vehicles/:id/location|route|trips on cmd/bff (TRK-03, TRK-04, TRK-05, TRK-06) (Wave 2)
- [x] 04-03-PLAN.md — Alert detection + lifecycle: alert + notification_request migrations (alert_source AI seam), overspeed/ignition/SOS detectors, new→ack→resolved lifecycle, severity→channel notification requests, cmd/alert consumer; SOS-never-dropped proof (ALR-01, ALR-02, ALR-03, ALR-06 seam, ALR-07, ALR-08) (Wave 2)

**Wave 3** *(blocked on Wave 2)*

- [x] 04-04-PLAN.md — Alert sweep + acknowledge API: OfflineSweeper (offline + gps/net-lost backstop), GET /alerts + POST /alerts/:id/ack on cmd/bff (ALR-04, ALR-05, ALR-07 API) (Wave 3)

**Wave 4** *(blocked on Wave 3)*

- [x] 04-05-PLAN.md — Device-Health snapshot + read API: device_health migration, status → snapshot consumer (cmd/device-health), GET /devices/:id/health on cmd/bff (DH-01, DH-02) (Wave 4)

### Phase 5: Commands + Subscription + Notifications + BFFs

**Goal**: The commercial loop closes — commands are persisted-then-dispatched, subscription entitlements gate features and limits, alerts reach humans via email/SMS, and tenant-aware BFFs serve everything from read models only.
**Mode:** mvp
**Depends on**: Phase 4
**Requirements**: CMD-01, CMD-02, CMD-03, CMD-04, SUB-01, SUB-02, SUB-03, SUB-04, NTF-01, NTF-02, NTF-03, NTF-04, BFF-01, BFF-02
**Success Criteria** (what must be TRUE):

  1. An outbound command is persisted to device_command before dispatch, delivered CDC-driven with FOR UPDATE SKIP LOCKED + expires_at (no double-dispatch), and its response is stored and correlated to the originating command via correlation_id; video commands (start/stop/playback/download) are written as a skeleton with no media path
  2. The Subscription service manages plans with feature entitlements (gps_tracking, ai_alerts, notifications, video, api_access) and limits (max_vehicles/devices, retention_days, notification volume), exposed via an entitlement-check API consumed by other services and BFFs
  3. The Notification service consumes alert.created / notification.requested, delivers email and SMS, tracks per-message delivery status, dedups on (alert_id, channel), and applies subscription volume limits
  4. Admin, Customer, and Mobile BFF APIs read from read models only (never raw gateway tables) and enforce tenant context and RBAC on every request

**Plans**: 4/4 plans complete

Plans:
**Wave 1**

- [x] 05-01-PLAN.md — Commands slice: command write API (one-tx device_command+outbox) → IN-GATEWAY dispatcher goroutine (guarded SKIP-LOCKED claim + expires_at, no double-dispatch) → registry conn write → response correlation; video skeleton (CMD-01/02/03/04) (Wave 1)

**Wave 2** *(blocked on Wave 1)*

- [x] 05-02-PLAN.md — Subscription slice: migration 00016 subscription_plan catalog + tenant_subscription FORCE-RLS + Basic/Pro/Enterprise seed; qtx-scoped Check/limit shared lib; GET /entitlements thin HTTP (SUB-01/02/03/04) (Wave 2)

**Wave 3** *(blocked on Wave 2 — needs the subscription volume-limit lib)*

- [x] 05-03-PLAN.md — Notifications slice: migration 00017 notification_delivery FORCE-RLS + (alert_id,channel) dedup; pluggable Sender (LogSender default, go-mail/twilio config-gated); 5th consumer (dedup→volume→record-before-send→status) (NTF-01/02/03/04) (Wave 3)

**Wave 4** *(blocked on Wave 1/2/3 — mounts command-write + entitlement + read-model routes)*

- [x] 05-04-PLAN.md — BFFs slice: pluggable Authenticator (OIDC drop-in seam, IdP deferred) wrapping the X-* seam; 3 cmd/{admin,customer,mobile}-bff binaries, read-model-only, RequireRole + WithTenant+RLS every request; two-tenant isolation proof (BFF-01/02) (Wave 4)

## Progress

**Execution Order:**
Phases execute in numeric order: 0 → 1 → 2 → 3 → 4 → 5

| Phase | Plans Complete | Status | Completed |
|-------|----------------|--------|-----------|
| 0. Foundations + Tenant/Partitioned Schema | 4/4 | Complete    | 2026-06-20 |
| 1. Gateway Codec + Ingest Write-Path | 4/4 | Complete   | 2026-06-20 |
| 2. Gateway State + Sessions | 3/3 | Complete   | 2026-06-20 |
| 3. CDC + Broker Plumbing | 2/2 | Complete   | 2026-06-21 |
| 4. Tracking + Alerts + Device Health | 5/5 | Complete   | 2026-06-21 |
| 5. Commands + Subscription + Notifications + BFFs | 4/4 | Complete   | 2026-06-21 |
