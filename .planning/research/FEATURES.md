# Feature Research

**Domain:** Multi-tenant vehicle telemetry / fleet-tracking SaaS (GPS telematics + AI dashcam/ADAS-DMS), backend pipeline first
**Researched:** 2026-06-20
**Confidence:** MEDIUM-HIGH (domain is mature and well-documented; competitor feature sets are highly convergent; HIGH for what's table stakes, MEDIUM for exact thresholds/algorithms which are implementation choices)

## Orientation

This is a **mature, convergent domain**. Geotab, Samsara, Motive, GPS Insight, Powerfleet, Fleet Complete, AddSecure, Fleetx and a long tail of JT/T-808-based Chinese-OEM platforms all expose nearly the same feature surface. There is little ambiguity about *what* a fleet telematics product must do — the differentiation is in reliability, video, AI quality, and pricing, not in the feature checklist. The README already enumerates the target feature set precisely; this document categorizes it against the industry baseline and, critically, **separates what the backend-pipeline milestone must deliver from what portal/video milestones add later.**

A milestone tag is attached to every feature:
- **[PIPELINE]** — belongs in the first (backend-pipeline) milestone: consumer logic, read models, evaluation rules, BFF read APIs.
- **[PORTAL]** — needs a UI surface (SvelteKit/Flutter) to deliver value; backend may be partially in pipeline, UX is later.
- **[VIDEO]** — deferred subsystem (live/recorded media path); v1 writes commands only.

## Feature Landscape

### Table Stakes (Users Expect These)

Missing any of these makes the product feel broken to a fleet operator. These are non-negotiable for a commercial telematics product — but note that for the *pipeline milestone* the bar is "the data exists, is correct, and is queryable," not "there's a polished screen."

| Feature | Why Expected | Complexity | Milestone | Notes |
|---------|--------------|------------|-----------|-------|
| Live vehicle location (latest position per vehicle) | The single core promise of GPS tracking; competitors push every 1-2s | LOW (backend) | [PIPELINE] | Maintain `device_latest_state` / latest-location read model from `telemetry.position.created`. Idempotent upsert keyed on device/vehicle. Map UI is [PORTAL]. |
| Route / trip history with replay | Operators verify job completion, disputes, "where was it at 2pm" | MEDIUM | [PIPELINE] for storage+API; [PORTAL] for replay UI | Append position points to route history; expose `GET /vehicles/:id/route-history`. Replay animation is portal. Retention is subscription-gated (`retention_days`). |
| Trip / stop / idle detection | Raw points are noise; operators think in trips (start→end, duration, distance, idle time) | MEDIUM-HIGH | [PIPELINE] | The genuinely non-trivial pipeline logic. Stop = speed≈0 for N minutes; idle = ignition on + stationary; trip = ignition-on motion segment. Needs hysteresis/debounce to avoid GPS-jitter false trips. Thresholds are config, not hard-coded. |
| Distance travelled | Billing, utilization, mileage reports | MEDIUM | [PIPELINE] | Accumulate haversine between consecutive valid fixes; filter GPS jumps/outliers or distance inflates badly (classic pitfall). Odometer-from-device preferred when available. |
| Overspeed alert | First safety alert every customer asks for | LOW-MEDIUM | [PIPELINE] | Threshold per vehicle/fleet (and ideally posted-limit later). Needs sustained-over-N-seconds debounce to avoid spurious single-fix spikes. |
| Ignition on/off alert | Unauthorized use, after-hours movement, shift tracking | LOW | [PIPELINE] | Edge-detect ignition transition from position/status events. |
| SOS / panic alert | Driver safety; legally/contractually critical; highest severity | LOW (eval) / HIGH (importance) | [PIPELINE] | Device-originated alarm; must propagate fast and never be dropped. Highest-priority notification path. |
| Device offline alert | "Is my tracker dead or is the van just parked?" — top support question | MEDIUM | [PIPELINE] | Derived from absence of heartbeat/position past a timeout, not from an inbound event — requires a timer/sweep, not pure event-driven. Design carefully (see pitfall). |
| GPS-lost alert | Tunnels/garages/jamming/antenna fault; distinguishes "no signal" from "offline" | LOW-MEDIUM | [PIPELINE] | From `gps_fix_status` / satellite count in position/status events. |
| Network/4G disconnected alert | Connectivity health; SIM/coverage issues | LOW | [PIPELINE] | From `network_status` in status events. |
| Geofence enter/exit alert | Site arrival/departure, theft zones, route compliance — universally expected | MEDIUM-HIGH | [PIPELINE] eval; [PORTAL] for drawing zones | Point-in-polygon/circle on each position event. Defining geofences needs UI; enforcing them is pipeline. Can be deferred within pipeline milestone if scope-pressed (it depends on zone CRUD). |
| Alert acknowledge / resolve lifecycle | Operators must triage; an alert with no state is useless at scale | LOW-MEDIUM | [PIPELINE] | `new → acknowledged → resolved` (+ optional `suppressed`). `POST /alerts/:id/acknowledge`. At-a-glance "who's handling it" is the industry norm. |
| Multi-channel notifications (email / SMS / push) | Alerts must reach humans off-platform | MEDIUM | [PIPELINE] | Consume `alert.created` / `notification.requested`; per-channel delivery with delivery-status tracking. Push needs device token registration (mobile, later) but email/SMS work day one. |
| Device health snapshot (online, GPS, network, recording, storage, firmware) | Fleet/admin must know which devices are healthy and reporting | MEDIUM | [PIPELINE] | Maintain latest health per device from status events + session state. Surfaced in admin Devices page [PORTAL]. |
| Subscription tiers with feature + limit entitlements | It's a SaaS; access control by plan is the revenue mechanism | MEDIUM | [PIPELINE] | Enforce `gps_tracking`, `ai_alerts`, `notifications`, `max_vehicles`, `max_devices`, `retention_days`, etc. Entitlement-check API consumed by other services/BFFs. |
| Multi-tenant isolation | SaaS hard requirement; a tenant leak is fatal commercially | MEDIUM-HIGH | [PIPELINE] | Every event, query, mutation tenant-scoped. Cross-cutting, not a "feature" but a gate on all of the above. |
| Vehicle/fleet/device/customer management (CRUD) | Can't track what you can't register | MEDIUM | [PORTAL] (admin) | Admin BFF + portal. Pipeline needs the reference tables to exist (tenants/customers/fleets/vehicles/devices) but the management UX is portal-era. |

### Differentiators (Competitive Advantage)

Where this product competes. These align with the README's bet on **AI dashcam + reliable pipeline** as the value proposition. Not required to launch the pipeline, but they are why a customer chooses this over a commodity tracker.

| Feature | Value Proposition | Complexity | Milestone | Notes |
|---------|-------------------|------------|-----------|-------|
| ADAS alarms (forward collision, pedestrian collision, lane departure, headway, front-vehicle-start, virtual bumper) | Active-safety; reduces accidents — the headline AI selling point | LOW for *ingest/lifecycle*, HIGH lives on device | [PIPELINE] | The AI runs **on the MC105 device**; the platform ingests `telemetry.ai_event.created` and runs alert lifecycle + notification. So in-pipeline this is "persist + alert + notify on device-originated AI events," which is genuinely achievable now. |
| DMS alarms (fatigue/drowsiness, distraction, phone use, smoking, no-seatbelt) | Driver-behavior coaching; insurance/compliance value | LOW (ingest) | [PIPELINE] | Same as ADAS — device-side detection, platform-side lifecycle. README's alarm_type enum already lists these. |
| Harsh-event detection (harsh braking/accel/cornering) | Standard driver-scorecard input; safety coaching | LOW-MEDIUM | [PIPELINE] | May arrive as device alarm or be derived from accelerometer/position deltas. Prefer device-reported. |
| Event-linked video clips (AI alarm → short clip auto-uploaded) | The "show me the footage" moment that closes deals; ties AI alarm to evidence | HIGH | [VIDEO] | Deferred. Pipeline only writes `device_video_event` metadata / video commands to `device_command`. Real clip retrieval is the deferred media subsystem. |
| Live video streaming + on-demand playback/download | Premium monetizable tier; differentiates from GPS-only competitors | HIGH | [VIDEO] | Explicitly deferred. v1 writes start/stop/playback/download commands to `device_command` as a skeleton only. JT1078 relay, stream sessions, S3 clips, subscription gating are the later milestone. |
| Driver scorecards / safety scoring | Aggregates events into coachable driver ranking | MEDIUM | [PORTAL] | Reporting layer built atop alert + trip data. Defer past pipeline. |
| Notification rules engine (per-tenant: which alarm types → which channels → which recipients, quiet hours, severity routing) | Lets customers tune signal vs noise; reduces alert fatigue | MEDIUM-HIGH | [PIPELINE] (basic) → [PORTAL] (config UX) | A minimal rule match (severity → channel) belongs in pipeline; rich per-tenant rule editing is portal. |
| OTA firmware management (version tracking + push upgrade) | Fleet-scale device fleet maintenance | MEDIUM | [PIPELINE] partial | Firmware version is tracked in device health now; `firmware_upgrade` command exists in `device_command`. Orchestrated rollout UI is later. |
| Remote device commands (reboot, take photo, remote config, set parameters) | Operational control without truck rolls | LOW-MEDIUM | [PIPELINE] | Command persisted → gateway dispatch → response stored. Several command types already enumerated. |
| Reports & analytics (utilization, mileage, idle cost, alert summaries) | Management/ROI justification for the subscription | MEDIUM | [PORTAL] | Read-model aggregation; defer past pipeline. |
| Impersonation / customer support tooling (admin views as customer) | Operational efficiency for a solo-operated SaaS | LOW-MEDIUM | [PORTAL] | Admin-era. |

### Anti-Features (Commonly Requested, Often Problematic)

Document these to prevent scope creep — especially important for a **solo developer** who must protect the pipeline-first focus.

| Feature | Why Requested | Why Problematic | Alternative |
|---------|---------------|-----------------|-------------|
| Real video streaming/playback in v1 | "It's a dashcam product, video is the point" | Most complex subsystem (JT1078 relay, stream session lifecycle, S3 clip lifecycle, bandwidth, subscription gating). Sinks the pipeline-first milestone if pulled forward. | Skeleton only: write video commands to `device_command`; defer media path to its own milestone (already decided). |
| Server-side AI/ADAS/DMS inference | "Add more AI alerts on the backend" | The MC105 already does on-device AI; re-running CV on the server needs the video, GPUs, and the deferred media path. Massive cost, no near-term payoff. | Ingest device-originated AI events; treat the device as the inference edge. |
| Real-time everything via WebSockets/push to clients in pipeline milestone | "Live map must be instant" | Adds a realtime fan-out layer (gateway, presence, backpressure) before there's a UI to consume it. Premature. | Pipeline maintains fresh read models; polling/SSE on the BFF is fine until a portal proves the need. |
| Route optimization / dispatch / ETA | Adjacent fleet-management feature competitors bundle | Different problem domain (routing engines, maps/traffic data, order management). Scope explosion away from telemetry core. | Out of scope; integrate a routing provider later only if customers demand it. |
| OBD-II / CAN engine diagnostics, fuel, fault codes | Generic telematics platforms have it | MC105 is a camera/GPS/AI device, not necessarily an OBD reader; depends on peripheral support. Don't build a diagnostics pipeline you can't feed. | Support only the `device_status_event` fields the MC105 actually emits; add OBD later if hardware supports `custom_peripherals`. |
| WhatsApp / voice-call / Telegram notifications | "Customers prefer WhatsApp here" | Each channel = provider integration, templates, opt-in/compliance. README already marks WhatsApp "later." | Email/SMS/push first; add channels behind the same notification abstraction once core delivery is proven. |
| Per-tenant custom alert-rule scripting / DSL | Power users want bespoke logic | Building a safe rule DSL/engine is a project unto itself; YAGNI for first customers | Ship a fixed, well-chosen rule set with configurable thresholds; revisit a rules engine only after real demand. |
| Hard-deleting telemetry / "unlimited retention free" | Simplicity / customer ask | Telemetry volume is huge; unbounded retention wrecks DB cost and is the thing you're supposed to *monetize* via `retention_days` | Retention enforced by subscription; partition/archive old data; soft policies. |

## Feature Dependencies

```
Multi-tenant isolation  ──gates──>  [every other feature]

Gateway raw persistence ──CDC──> NATS events
        │
        ├─ telemetry.position.created ──> Tracking (latest location)
        │                                     └──> Route history ──> Trip/Stop/Idle detection ──> Distance travelled
        │                                 └──> Overspeed / Ignition / Geofence eval (Alert)
        │
        ├─ telemetry.status.created ──> Device Health snapshot
        │                            └──> Offline / GPS-lost / Network-lost eval (Alert)
        │
        ├─ telemetry.alarm.created ───> SOS / harsh-event lifecycle (Alert)
        │
        └─ telemetry.ai_event.created ──> ADAS / DMS lifecycle (Alert)

Alert (any rule) ──alert.created──> Notification (email/SMS/push)
                                         └──requires──> Subscription entitlement check (notifications, ai_alerts)
                                         └──requires──> (push) mobile device-token registration  [PORTAL/MOBILE]

Subscription entitlements ──gate──> Tracking retention, AI alerts, notification volume, max vehicles/devices, video

Geofence eval ──requires──> Geofence zone CRUD  [PORTAL]
Notification rules engine ──requires──> rule config UX  [PORTAL] (minimal default rules OK in pipeline)

device_command (video/reboot/firmware) ──> Gateway command dispatcher ──> device  [dispatch in PIPELINE; video media path in VIDEO]
```

### Dependency Notes

- **Everything requires multi-tenant isolation first:** tenant context must thread through events and read models from day one; retrofitting it is a rewrite.
- **All consumers require the gateway → CDC → NATS spine working** before any feature logic delivers value. The pipeline itself is the foundational dependency.
- **Trip/stop/idle and distance require route history**, which requires latest-location, which requires position events. Build this chain in order.
- **Offline/GPS-lost/network alerts depend on device health + session state**, and offline detection specifically requires a **timer/sweep mechanism** (absence-of-event), not pure event consumption — a structural dependency that influences how the alert service is built.
- **Notifications depend on both Alert (source) and Subscription (entitlement + volume limits)**; push additionally depends on mobile token registration, which is a later milestone — so email/SMS are the pipeline-era channels.
- **Geofence enforcement depends on zone definitions** (portal CRUD); the evaluation is pipeline-ready but has no data without the zones. Either ship zone CRUD minimally in the admin BFF or defer geofence to the portal milestone.
- **Video commands** can be persisted/dispatched in the pipeline milestone, but they produce nothing useful until the deferred media subsystem exists — keep them as a write-only skeleton to avoid implying capability.

## MVP Definition

### Launch With (v1 — Backend Pipeline Milestone)

The bar: telemetry from a real MC105 lands, is normalized, propagates via CDC→NATS, and is reflected as correct location, alerts, device health, and notifications — queryable via read-model BFF APIs, tenant-isolated, idempotent.

- [ ] Gateway: JT/T 808 ingest, raw-first persistence, normalization, session/online-offline tracking, command persist+dispatch — *the spine; everything depends on it*
- [ ] Debezium CDC → NATS JetStream by event type — *propagation*
- [ ] Tracking: latest location + route history + trip/stop/idle + distance — *core promise*
- [ ] Alert: overspeed, ignition, SOS, offline, GPS-lost, network-lost, ADAS/DMS ingest + lifecycle (ack/resolve) — *safety value*
- [ ] Device Health: latest snapshot (online, GPS, network, recording, storage, firmware) — *operability*
- [ ] Subscription: plans + feature/limit entitlement enforcement API — *the revenue gate*
- [ ] Notification: email + SMS with delivery tracking + subscription volume limits — *alerts reach humans*
- [ ] Tenant-aware RBAC foundation — *isolation gate*
- [ ] BFF read APIs (admin/customer/mobile) reading read models only — *consumption surface*
- [ ] JT808 simulator harness — *test the real protocol path without bench hardware*

### Add After Validation (v1.x — Portal Milestone)

- [ ] Real-time map + route replay UI — *trigger: pipeline data proven correct, need a face for it*
- [ ] Geofence zone CRUD + enforcement — *trigger: customers ask for site alerts*
- [ ] Admin/customer/mobile portals (device/customer/vehicle management, alert triage UI, notification settings) — *trigger: onboard first paying tenant*
- [ ] Push notifications + mobile token registration — *trigger: mobile app exists*
- [ ] Reports/analytics, driver scorecards, notification rules editor — *trigger: operators want signal tuning + ROI reporting*
- [ ] OTA firmware rollout UX — *trigger: device fleet large enough that manual is painful*

### Future Consideration (v2+ — Video & Beyond)

- [ ] Live video streaming (JT/T 1078 relay, stream sessions) — *defer: most complex subsystem*
- [ ] Recorded playback + download + event-linked clips to S3 — *defer: media lifecycle + storage cost + subscription gating*
- [ ] Additional notification channels (WhatsApp, voice) — *defer: per-channel integration cost*
- [ ] Advanced analytics / predictive maintenance / OBD diagnostics — *defer until PMF and hardware support confirmed*

## Feature Prioritization Matrix

| Feature | User Value | Implementation Cost | Priority |
|---------|------------|---------------------|----------|
| Gateway raw-first ingest + normalization | HIGH | HIGH | P1 |
| CDC → NATS propagation | HIGH | MEDIUM | P1 |
| Latest location read model | HIGH | LOW | P1 |
| Route history + trip/stop/idle + distance | HIGH | HIGH | P1 |
| Overspeed / ignition / SOS alerts | HIGH | LOW-MEDIUM | P1 |
| Offline / GPS-lost / network alerts | HIGH | MEDIUM | P1 |
| ADAS/DMS event ingest + lifecycle | HIGH | LOW (ingest) | P1 |
| Alert ack/resolve lifecycle | HIGH | LOW-MEDIUM | P1 |
| Device health snapshot | HIGH | MEDIUM | P1 |
| Subscription entitlement enforcement | HIGH | MEDIUM | P1 |
| Email/SMS notifications + delivery tracking | HIGH | MEDIUM | P1 |
| Tenant isolation / RBAC foundation | HIGH | MEDIUM-HIGH | P1 |
| Geofence enforcement | HIGH | MEDIUM-HIGH | P2 (needs zone CRUD) |
| Notification rules engine | MEDIUM-HIGH | MEDIUM-HIGH | P2 |
| Portals (map/triage/management UI) | HIGH | HIGH | P2 |
| Push notifications | MEDIUM | MEDIUM | P2 |
| OTA firmware rollout | MEDIUM | MEDIUM | P2 |
| Reports / driver scorecards | MEDIUM | MEDIUM | P2 |
| Live video streaming | HIGH | HIGH | P3 |
| Recorded playback / event clips | HIGH | HIGH | P3 |
| WhatsApp / voice channels | LOW-MEDIUM | MEDIUM | P3 |

**Priority key:** P1 = pipeline milestone (launch). P2 = portal milestone. P3 = video/future milestone.

## Competitor Feature Analysis

| Feature | Geotab / Samsara / Motive | JT808 Chinese-OEM platforms (closest analog) | Our Approach |
|---------|---------------------------|----------------------------------------------|--------------|
| Live tracking | Real-time map, 1-2s updates | Web/app map, polling | Read-model latest location; map deferred to portal; keep update latency low in pipeline |
| Trip/stop/idle | Mature, server-derived | Often device-reported; mixed quality | Server-derived in Tracking with debounce; treat as core pipeline logic |
| AI ADAS/DMS | Premium add-on, on-edge AI | Native to MC105-class devices | Lean into device-side AI; platform = ingest + lifecycle + notify (our differentiator, cheaply) |
| Alert lifecycle | Ack/resolve, escalation, rule engine | Often basic alarm list | Ack/resolve in pipeline; escalation/rules-engine deferred to portal |
| Device health/OTA | Full health dashboard + OTA | Health + remote config/upgrade commands | Health snapshot in pipeline; OTA command persisted now, rollout UX later |
| Video | Live + cloud clips (premium tier) | JT1078 streaming, SD playback | Deferred subsystem; command skeleton only in v1 |
| Subscription gating | Tiered plans/seats | Often per-device licensing | Feature+limit entitlements enforced centrally; the monetization spine |

## Sources

- Fleet GPS/telematics table-stakes feature surveys — Geotab, Samsara, Motive, GPS Insight, Powerfleet/Fleet Complete, Radius product pages (live tracking 1-2s, geofencing, trip history/replay, driver behavior, multi-channel alerts) — MEDIUM confidence (vendor marketing, but highly convergent across vendors)
- AI dashcam / ADAS-DMS feature surveys — Geotab video telematics, AddSecure Video Plus, Fleetx, Skywonder, Ambarella (on-edge AI), Tramigo (ADAS: FCW/pedestrian/lane-departure/headway; DMS: fatigue/distraction/phone/smoking; auto-clip on event) — MEDIUM
- Device health / connectivity / OTA norms — Powerfleet, Samsara, Motive, Oxmaint commissioning checklist, GRS IoT diagnostics (online/offline, GPS fix, SIM/APN, firmware, OTA, last-seen) — MEDIUM
- Alert-management lifecycle norms — SIGNL4, OpsRamp, ManageEngine, AlertOps (acknowledge/suppress/resolve, escalation, false-alarm exclusion, notification-until-action) — MEDIUM (adjacent IT-alerting domain; lifecycle patterns transfer directly)
- Internal: `.planning/PROJECT.md`, `README.md` (service responsibilities, gateway tables, alarm_type enum, entitlements list, CDC subjects, deferral decisions) — HIGH confidence (authoritative project intent)

---
*Feature research for: multi-tenant vehicle telemetry / fleet-tracking SaaS (backend pipeline first)*
*Researched: 2026-06-20*
