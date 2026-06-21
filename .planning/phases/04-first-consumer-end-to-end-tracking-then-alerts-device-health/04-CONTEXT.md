# Phase 4: First Consumer End-to-End — Tracking, then Alerts + Device Health - Context

**Gathered:** 2026-06-21
**Status:** Ready for planning

<domain>
## Phase Boundary

Prove the full pipeline spine with an idempotent **Tracking** consumer
(device → DB → CDC → NATS → read model → API), then widen the same backbone to the
**Alert** suite and a **Device-Health** snapshot. Consumers are the only writers to
read-model tables; BFFs/read APIs read from read models only. Notification *delivery*
(email/SMS), subscriptions, commands, and AI/ADAS-DMS alarm ingestion are OUT of scope
(Phase 5 / deferred).

</domain>

<decisions>
## Implementation Decisions

### Consumer Architecture & Idempotency
- Separate consumer service per concern (tracking, alert, device-health) on one shared
  NATS backbone — matches the roadmap's "widened on the same backbone". Tracking is the
  first vertical slice that proves the spine end-to-end.
- Idempotency via a `processed_event` table keyed on `event_id` with
  `ON CONFLICT DO NOTHING`, checked/inserted in the SAME transaction as the effect, so
  delivering an event twice produces exactly one effect (success criterion #1).
- JetStream durable pull consumers with `AckExplicitPolicy` (ack only after the effect +
  dedup row commit) — at-least-once with app-level dedup.
- Each consumer binds only the subjects it needs from HEITSI_EVENTS:
  tracking ← `telemetry.position.created`; alert ← `telemetry.alarm.created` (+ derived);
  device-health ← `telemetry.status.created`.

### Tracking Semantics
- Order strictly by `received_at` (success criterion).
- GPS-jump filter: discard points implying an implausible speed (configurable, default
  ~200 km/h) or failing an accuracy/fix gate, before they affect route/trips.
- Trip/stop/idle: stop = speed ≈ 0 for ≥ N seconds (debounce, default 180s); a trip is the
  movement between stops; idle = ignition-on while stopped. Distance accumulated over
  accepted points.
- Read-model shape: separate tables — `vehicle_latest_location` (exists from Phase 0),
  an append-only `route_point` history, and a `trip` table.

### Alert Suite Scope & AI Alarms
- Alert types delivered this phase (all NON-AI): overspeed (sustained ≥ N seconds),
  ignition on/off transitions, SOS (highest priority, NEVER dropped), device-offline
  (derived via a sweep over last_seen_at, reusing the Phase-2 session model),
  GPS-lost / network-lost.
- **AI/ADAS-DMS alarm ingestion is DEFERRED** — the AI-event source is still an open
  decision (see memory `heitsi-ai-events-deferred`; `telemetry.ai_event.created` subject
  is already defined but unwired). The alert lifecycle/schema must be built so an AI-alarm
  source plugs in later without rework.
- Alert lifecycle: new → acknowledged → resolved, with an acknowledge API (success
  criterion). SOS is highest priority and never dropped/deduped away.
- Notifications: the alert service only *requests* notifications by matching
  severity → channel rules; actual email/SMS delivery is Phase 5.

### Read API Surface
- Endpoints: `GET /vehicles/:id/location`, `/route`, `/trips`; alert list + acknowledge
  API; `GET /devices/:id/health` (per success criteria).
- Tenant enforcement: RLS on every read-model table + the `WithTenant` tx helper
  (Phase-0 pattern, decision D-09) — defense in depth, not app-layer scoping alone.
- BFFs/read APIs read from read models ONLY; consumers are the sole writers (CLAUDE.md
  database-first / read-model rule).
- Pagination: cursor by `received_at` for route/history; simple list for alerts.

### Claude's Discretion
- Exact threshold defaults (GPS-jump km/h, stop debounce seconds, overspeed sustain N,
  offline cutoff) — pick sensible configurable defaults; expose via env config.
- Whether each consumer is its own Go module/binary vs one repo with multiple `cmd/`
  entrypoints — follow the established service template (services/device-gateway shape).
- Read-model table column details and index layout (tenant_id-leading per TEN-02).

</decisions>

<code_context>
## Existing Code Insights

### Reusable Assets
- `packages/shared-events/envelope.go` — the 11-field `events.Envelope` (JSON-only, D-10),
  the canonical message body consumers `json.Unmarshal` directly (bare body, no wrapper —
  confirmed in Phase 3).
- `packages/shared-config` — `WithTenant` (SET LOCAL app.tenant_id) tx helper; env config
  via caarlos0/env.
- `packages/shared-logger` — slog correlation-ID logging.
- `services/device-gateway` — the service template to mirror (composition-root main.go →
  config → slog → pgxpool → Chi → serve; health/ready split; correlation-ID middleware;
  RequireRole RBAC gate; sqlc + goose).
- Subjects already defined in `services/device-gateway/ingest/outbox.go`:
  `telemetry.position.created`, `telemetry.alarm.created`, `telemetry.status.created`
  (wired), plus `telemetry.ai_event.created` / `telemetry.video.created` (defined, deferred).
- `read_model.vehicle_latest_location` table exists (migration 00006) WITH ENABLE+FORCE
  RLS + `tenant_isolation` policy on `app.tenant_id` — the pattern for all new read models.
- `broker/provision.go` — `HEITSI_EVENTS` stream (telemetry.> + device.>); consumers create
  durable pull consumers against it. `HEITSI_CDC_CONTROL` exists for Debezium heartbeats.
- Phase-2 session/online-status model (`last_seen_at`, SweepStale) — reuse for the
  device-offline alert sweep.

### Established Patterns
- nats.go new `jetstream` package; durable pull consumers + explicit ack (stack standard).
- sqlc (pgx/v5) typed queries; goose migrations; `tenant_id` leads every PK/index (TEN-02).
- Idempotency convention (CLAUDE.md): `ON CONFLICT DO NOTHING` processed-events table keyed
  on `event_id`.

### Integration Points
- New consumers subscribe to `HEITSI_EVENTS`; new read-model tables added via goose
  migrations alongside the gateway's (or a read-model migration set).
- Read APIs are new BFF-style endpoints (Chi), reading read-model tables under RLS.

</code_context>

<specifics>
## Specific Ideas

- "Delivering the same event twice produces exactly one effect" must be proven by an
  integration test against the `processed_event` dedup (testcontainers Postgres + NATS).
- SOS is the highest-priority alert and must NEVER be dropped — call this out explicitly in
  the alert pipeline (no dedup/debounce path may discard an SOS).

</specifics>

<canonical_refs>
## Canonical References

- CLAUDE.md — idempotent consumers, `ON CONFLICT DO NOTHING` dedup, read-model-only BFFs,
  JetStream durable pull consumers, multi-tenancy (tenant_id + RLS backstop).
- Phase-0 read_model RLS pattern (migration 00006); Phase-3 envelope/subject contract
  (infrastructure/docker/debezium/application.properties WAVE-0 finding).
- Memory `heitsi-ai-events-deferred` — AI/ADAS source unsettled; AI ingestion deferred here.

</canonical_refs>
