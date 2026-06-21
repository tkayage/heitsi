# Requirements: heitsi — Vehicle Telemetry SaaS

**Defined:** 2026-06-20
**Core Value:** Telemetry from a real MC105 device reliably lands in the platform — raw payload persisted, normalized into events, propagated through CDC → NATS to processing services, and reflected as the vehicle's live location and alerts.

## v1 Requirements

Backend-pipeline milestone. The bar: telemetry from a real MC105 lands, is normalized, propagates via CDC→NATS, and is reflected as correct location, alerts, device health, and notifications — queryable via read-model BFF APIs, tenant-isolated, idempotent. Each maps to roadmap phases.

### Tenancy & Access Control

- [x] **TEN-01**: Every persisted record and every query is scoped by tenant_id; no data access without tenant context
- [x] **TEN-02**: tenant_id leads the primary key / first index column on all telemetry and read-model tables
- [x] **TEN-03**: RBAC foundation assigns roles to users and gates API actions by role within a tenant
- [x] **TEN-04**: Postgres RLS enforces tenant isolation on read-model / BFF schemas as defense-in-depth
- [x] **TEN-05**: An automated isolation test proves two tenants sharing the same device_id cannot read each other's data

### Reference Data

- [x] **REF-01**: System stores tenants, customers, fleets, vehicles, and devices as tenant-scoped reference tables
- [x] **REF-02**: A device can be assigned to a vehicle, and a vehicle to a fleet, within a tenant

### Device Gateway

- [x] **GW-01**: Gateway accepts device TCP connections and decodes JT/T 808 messages across 2011/2013/2019 versions
- [x] **GW-02**: Gateway persists every inbound raw packet to device_raw_message before any processing
- [x] **GW-03**: Gateway normalizes telemetry into position / alarm / status / AI / video event tables
- [x] **GW-04**: Gateway verifies the JT808 frame checksum against the unescaped payload (not the escaped buffer)
- [x] **GW-05**: Gateway reassembles multi-packet / segmented messages correctly with bounded memory and a TTL
- [x] **GW-06**: Gateway enforces a maximum frame length to prevent unbounded buffer growth from malformed streams
- [x] **GW-07**: Gateway tracks device connection sessions and online/offline state durably (restart-safe, not in-memory only)
- [x] **GW-08**: Gateway sends protocol acknowledgements to devices promptly after persisting raw payloads
- [x] **GW-09**: Gateway codec correctness is validated against a captured real MC105 frame (negotiated version, decoded coordinates, time)
- [x] **GW-10**: Gateway converts device-local timestamps to UTC during normalization

### Device Commands

- [ ] **CMD-01**: Outbound device commands are persisted to device_command before dispatch
- [ ] **CMD-02**: Gateway dispatches persisted commands to the target device
- [ ] **CMD-03**: Device command responses are stored and correlated to the originating command
- [ ] **CMD-04**: Video commands (start/stop stream, playback, download) are written to device_command as a skeleton with no media path

### CDC & Event Pipeline

- [x] **CDC-01**: Debezium captures inserts on gateway event tables and publishes them to NATS JetStream
- [x] **CDC-02**: Events are routed to per-type subjects (telemetry.position/alarm/status/ai_event/video.created, device.command(.response).created)
- [x] **CDC-03**: Each published event carries the standard envelope (event_id, event_type, tenant_id, device_id, vehicle_id, source_table, source_record_id, occurred_at, published_at, schema_version, payload)
- [x] **CDC-04**: The Postgres replication slot is protected against WAL growth (heartbeat + slot size cap + lag monitoring)
- [ ] **CDC-05**: Consumers are idempotent — processing the same event_id twice produces exactly one effect

### Tracking

- [ ] **TRK-01**: Tracking maintains the latest location per vehicle from position events
- [ ] **TRK-02**: Tracking appends position points to per-vehicle route history
- [ ] **TRK-03**: Tracking detects trips (ignition-on motion segments) with debounce against GPS jitter
- [ ] **TRK-04**: Tracking detects stops and idle periods using configurable thresholds
- [ ] **TRK-05**: Tracking computes distance travelled, filtering GPS jumps and outliers
- [ ] **TRK-06**: Tracking exposes read APIs for latest location, route history, and trips

### Alerts

- [ ] **ALR-01**: Alert evaluates overspeed with sustained-over-N-seconds debounce
- [ ] **ALR-02**: Alert detects ignition on/off transitions
- [ ] **ALR-03**: Alert propagates SOS / panic alarms at highest priority and never drops them
- [ ] **ALR-04**: Alert detects device-offline via a timer/sweep (absence of events), not pure event consumption
- [ ] **ALR-05**: Alert detects GPS-lost and network/4G-disconnected conditions
- [ ] **ALR-06**: Alert ingests ADAS/DMS AI alarms and harsh-driving events and runs their lifecycle
- [ ] **ALR-07**: Alerts have a lifecycle (new → acknowledged → resolved) with an acknowledge API
- [ ] **ALR-08**: Alert matches notification rules (severity → channel) and requests notifications

### Device Health

- [ ] **DH-01**: Device Health maintains a latest per-device snapshot (online, GPS, network, recording, storage, firmware)
- [ ] **DH-02**: Device Health exposes a read API for current device health

### Subscription

- [ ] **SUB-01**: Subscription manages plans with per-plan feature entitlements and limits
- [ ] **SUB-02**: Subscription enforces feature access (gps_tracking, ai_alerts, notifications, video, api_access)
- [ ] **SUB-03**: Subscription enforces limits (max_vehicles, max_devices, retention_days, notification volume)
- [ ] **SUB-04**: Subscription exposes an entitlement-check API consumed by other services and BFFs

### Notifications

- [ ] **NTF-01**: Notification consumes alert.created and notification.requested events
- [ ] **NTF-02**: Notification delivers email and SMS messages
- [ ] **NTF-03**: Notification tracks per-message delivery status
- [ ] **NTF-04**: Notification applies subscription notification volume limits

### BFF Read APIs

- [ ] **BFF-01**: Admin, Customer, and Mobile BFF APIs read from read models only, never from raw gateway tables
- [ ] **BFF-02**: BFF APIs enforce tenant context and RBAC on every request

### Cross-Cutting

- [x] **OBS-01**: Every service exposes health (GET /health) and readiness (GET /ready) endpoints
- [x] **OBS-02**: Every service emits structured logs with correlation IDs
- [x] **SIM-01**: A JT/T 808 device simulator drives the gateway over real TCP for development and integration tests
- [x] **SIM-02**: The simulator can emit position, status, alarm, and AI-event messages

## v2 Requirements

Portal milestone. Deferred to a future release — tracked but not in the current roadmap.

### Portals & UI

- **PORTAL-01**: Real-time fleet map with live vehicle positions
- **PORTAL-02**: Route replay / trip history visualization
- **PORTAL-03**: Admin portal (customer, fleet, vehicle, device management; onboarding wizard)
- **PORTAL-04**: Customer portal (dashboard, vehicle details, alert triage, notification settings)
- **PORTAL-05**: Alert triage UI on top of the alert lifecycle APIs

### Geofencing & Rules

- **GEO-01**: Geofence zone CRUD (draw/define zones)
- **GEO-02**: Geofence enter/exit enforcement on position events
- **RULE-01**: Per-tenant notification rules editor (alarm type → channel → recipient, quiet hours, severity routing)

### Mobile & Channels

- **MOB-01**: Flutter mobile app (fleet overview, live map, alert feed)
- **MOB-02**: Push notifications with mobile device-token registration

### Operations

- **OTA-01**: OTA firmware rollout orchestration UI
- **RPT-01**: Reports & analytics (utilization, mileage, idle cost, alert summaries)
- **RPT-02**: Driver scorecards / safety scoring

## Out of Scope

Explicitly excluded for v1/v2. Documented to prevent scope creep — several are anti-features flagged in research.

| Feature | Reason |
|---------|--------|
| Live video streaming (JT/T 1078 relay, stream sessions) | Most complex subsystem; deferred to its own milestone. v1 writes commands only (CMD-04). |
| Recorded playback / download / event-linked S3 clips | Media lifecycle + storage cost + subscription gating; future milestone after video. |
| Server-side AI / ADAS / DMS inference | MC105 does on-device AI; re-running CV server-side needs video + GPUs. Ingest device events instead. |
| Real-time WebSocket fan-out to clients in pipeline milestone | Premature before a UI consumes it; read models + polling/SSE suffice until proven. |
| Route optimization / dispatch / ETA | Different problem domain (routing engines, maps/traffic); scope explosion. |
| OBD-II / CAN engine diagnostics, fuel, fault codes | MC105 is a camera/GPS/AI device; only ingest status fields it actually emits. |
| WhatsApp / voice / Telegram notifications | Per-channel integration + compliance cost; email/SMS first (README marks WhatsApp "later"). |
| Per-tenant custom alert-rule scripting / DSL | A safe rule engine is a project unto itself; ship fixed rules with configurable thresholds. |
| Unlimited / free telemetry retention | Telemetry volume wrecks DB cost; retention is monetized via subscription (SUB-03). |
| Reusing jt808-server-go PoC code in production | PoC is reference-only; gateway codec built fresh for the database-first design. |

## Traceability

Each v1 requirement maps to exactly one phase.

| Requirement | Phase | Status |
|-------------|-------|--------|
| TEN-01 | Phase 0 | Complete |
| TEN-02 | Phase 0 | Complete |
| TEN-03 | Phase 0 | Complete |
| TEN-04 | Phase 0 | Complete |
| TEN-05 | Phase 0 | Complete |
| REF-01 | Phase 0 | Complete |
| REF-02 | Phase 0 | Complete |
| OBS-01 | Phase 0 | Complete |
| OBS-02 | Phase 0 | Complete |
| GW-01 | Phase 1 | Complete |
| GW-02 | Phase 1 | Complete |
| GW-03 | Phase 1 | Complete |
| GW-04 | Phase 1 | Complete |
| GW-05 | Phase 1 | Complete |
| GW-06 | Phase 1 | Complete |
| GW-08 | Phase 1 | Complete |
| GW-09 | Phase 1 | Complete |
| GW-10 | Phase 1 | Complete |
| SIM-01 | Phase 1 | Complete |
| SIM-02 | Phase 1 | Complete |
| GW-07 | Phase 2 | Complete |
| CDC-01 | Phase 3 | Complete |
| CDC-02 | Phase 3 | Complete |
| CDC-03 | Phase 3 | Complete |
| CDC-04 | Phase 3 | Complete |
| CDC-05 | Phase 4 | Pending |
| TRK-01 | Phase 4 | Pending |
| TRK-02 | Phase 4 | Pending |
| TRK-03 | Phase 4 | Pending |
| TRK-04 | Phase 4 | Pending |
| TRK-05 | Phase 4 | Pending |
| TRK-06 | Phase 4 | Pending |
| ALR-01 | Phase 4 | Pending |
| ALR-02 | Phase 4 | Pending |
| ALR-03 | Phase 4 | Pending |
| ALR-04 | Phase 4 | Pending |
| ALR-05 | Phase 4 | Pending |
| ALR-06 | Phase 4 | Pending |
| ALR-07 | Phase 4 | Pending |
| ALR-08 | Phase 4 | Pending |
| DH-01 | Phase 4 | Pending |
| DH-02 | Phase 4 | Pending |
| CMD-01 | Phase 5 | Pending |
| CMD-02 | Phase 5 | Pending |
| CMD-03 | Phase 5 | Pending |
| CMD-04 | Phase 5 | Pending |
| SUB-01 | Phase 5 | Pending |
| SUB-02 | Phase 5 | Pending |
| SUB-03 | Phase 5 | Pending |
| SUB-04 | Phase 5 | Pending |
| NTF-01 | Phase 5 | Pending |
| NTF-02 | Phase 5 | Pending |
| NTF-03 | Phase 5 | Pending |
| NTF-04 | Phase 5 | Pending |
| BFF-01 | Phase 5 | Pending |
| BFF-02 | Phase 5 | Pending |

**Coverage:**

- v1 requirements: 56 total
- Mapped to phases: 56 ✓
- Unmapped: 0 ✓

Per-phase distribution: Phase 0 = 9, Phase 1 = 11, Phase 2 = 1, Phase 3 = 4, Phase 4 = 17, Phase 5 = 14.

---
*Requirements defined: 2026-06-20*
*Last updated: 2026-06-20 after roadmap creation (traceability populated)*
