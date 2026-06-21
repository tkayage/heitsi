---
gsd_state_version: 1.0
milestone: v1.0
milestone_name: milestone
current_phase: 0
status: Awaiting next milestone
stopped_at: Completed 03-01-PLAN.md
last_updated: "2026-06-21T17:21:56.787Z"
last_activity: 2026-06-21
last_activity_desc: Milestone v1.0 completed and archived
progress:
  total_phases: 6
  completed_phases: 6
  total_plans: 22
  completed_plans: 22
  percent: 100
current_phase_name: commands-subscription-notifications-bffs
---

# Project State

## Project Reference

See: .planning/PROJECT.md (updated 2026-06-20)

**Core value:** Telemetry from a real MC105 device reliably lands in the platform — raw payload persisted, normalized into events, propagated through CDC → NATS to processing services, and reflected as the vehicle's live location and alerts.
**Current focus:** Phase 05 — commands-subscription-notifications-bffs

## Current Position

Phase: Milestone v1.0 complete
Plan: —
Status: Awaiting next milestone
Last activity: 2026-06-21 — Milestone v1.0 completed and archived

## Performance Metrics

**Velocity:**

- Total plans completed: 4
- Average duration: — min
- Total execution time: 0.0 hours

**By Phase:**

| Phase | Plans | Total | Avg/Plan |
|-------|-------|-------|----------|
| 00 | 4 | - | - |

**Recent Trend:**

- Last 5 plans: —
- Trend: —

*Updated after each plan completion*
| Phase 00 P01 | 9min | 3 tasks | 23 files |
| Phase 00 P02 | 16min | 3 tasks | 16 files |
| Phase 00 P03 | 8min | 2 tasks | 18 files |
| Phase 00 P04 | 7 | 3 tasks | 11 files |
| Phase 01 P01 | 18min | 3 tasks | 16 files |
| Phase 01 P02 | 3min | 2 tasks | 6 files |
| Phase 01 P03 | 7min | 3 tasks | 14 files |
| Phase 01 P04 | 14min | 3 tasks | 12 files |
| Phase 02 P01 | 10min | 5 tasks | 11 files |
| Phase 02 P02 | 5 | 4 tasks | 7 files |
| Phase 02 P03 | 6min | 4 tasks | 10 files |
| Phase 03 P01 | 23 | 4 tasks | 14 files |
| Phase 03 P02 | 10 | 3 tasks | 12 files |

## Accumulated Context

### Decisions

Decisions are logged in PROJECT.md Key Decisions table.
Recent decisions affecting current work:

- [Roadmap]: Vertical MVP slices — Phase 0–4 prove the full spine on the thinnest slice (device → DB → CDC → NATS → one consumer → read API); Phase 5 widens.
- [Roadmap]: Tenant isolation + time-partitioning land in the FIRST migration (Phase 0); retrofitting is a rewrite.
- [Roadmap]: Codec correctness gated against a captured real MC105 frame in Phase 1; the simulator can mask 2019-vs-2013 and escaped-checksum bugs.
- [Roadmap]: Debezium slot/WAL safety + at-least-once idempotency are acceptance criteria (Phases 3 and 4), not afterthoughts.
- [Phase ?]: Module prefix github.com/heitsi/heitsi/... used across all workspace modules; build verified via 'go build github.com/heitsi/heitsi/...' since the workspace root is not a module under Go 1.26.
- [Phase ?]: events.Envelope is JSON-only (D-10), defined once in packages/shared-events; source_record_id typed as string to hold bigint or uuid PKs uniformly.
- [Phase ?]: Accepted pgx v5.9.2 (transitively required by testcontainers postgres module v0.43.0) over the RESEARCH-listed v5.7.6.
- [Phase ?]: Gateway schema authored as 6 reversible goose migrations; tenant_id leads every PK/index (TEN-02)
- [Phase ?]: Partitioned telemetry uses composite PK (tenant_id, received_at, id) + explicit sequence (PG16-safe), pg_partman monthly RANGE premake 4
- [Phase ?]: read_model gets ENABLE+FORCE RLS + tenant_isolation policy on app.tenant_id; gateway schema stays tenant_id-scoping only (D-09)
- [Phase ?]: Cross-tenant assignment blocked at DB via UNIQUE(id,tenant_id) parents + composite child FKs (REF-02)
- [Phase ?]: WithTenant (set_config app.tenant_id,true == SET LOCAL) is the mandatory tenant-context tx helper in packages/shared-config (00-03)
- [Phase ?]: Tenant-scoped repositories take tenantID as a compile-time-mandatory sqlc param; uuid.NewV7 minting lives in the service layer (00-03)
- [Phase ?]: Cross-module shared packages resolved via go.work only; verification command is go build github.com/heitsi/heitsi/... (00-03)
- [Phase ?]: Phase-0 tenant/role context is a header seam (X-Tenant-ID/X-Role), NOT authenticated; OIDC claim-to-tenant validation deferred to Phase 5 (T-00-09 accepted) (00-04)
- [Phase ?]: Service template locked: composition-root main.go (config to slog to pgxpool to api.HandlerConfig to Chi to serve), Chi v5, health/ready split, correlation-ID-first middleware, RequireRole RBAC gate (00-04)
- [Phase ?]: jt808 codec: manual bufio.Reader frame reader (not Scanner), MaxFrameLen 64KiB + resync (GW-06)
- [Phase ?]: 0x0102 auth decoded as body ASCII string; golden frame bodyLen 10 authCode '1147794261' (ground truth over plan's stated bodyLen 12)
- [Phase ?]: Global UNIQUE(serial) added alongside kept UNIQUE(tenant_id,serial); GetDeviceBySerialAny is the one tenant-unscoped read (tenant is the output)
- [Phase ?]: 01-03: PersistMessage takes sqlc param structs directly; normalize builds them (one mapping layer)
- [Phase ?]: 01-03: device-side 0x0200 encoders added to jt808 so simulator + e2e reuse the proven encode path
- [Phase ?]: 01-03: tcp.Server runs alongside HTTP server sharing the shutdown context; ACK only after WithTenant commit (GW-08)
- [Phase ?]: [02-01]: online_status DERIVED from last_seen_at + persisted in Postgres (GW-07 crit 1); no in-memory liveness map
- [Phase ?]: [02-01]: ingest.Handle returns HandleResult{Resolved,TenantID,DeviceID,TouchErr} so tcp.handleConn opens a session on first resolvable frame, closes on disconnect (best-effort, never suppresses ACK)
- [Phase ?]: [02-01]: session toucher injected via optional interface-typed WithSession setter (no import cycle); session.Close uses context.WithoutCancel
- [Phase ?]: [02-01]: migration 00008 adds device_connection_session_lastseen_idx — the one sanctioned non-tenant-leading partial index for the all-tenant sweep (cf. UNIQUE(serial) in 00007)
- [Phase ?]: [02-02]: SweepStale is the one sanctioned tenant-UNSCOPED maintenance write (mirrors ResolveTenant); runs on the pool outside WithTenant
- [Phase ?]: [02-02]: restart-safety = do nothing on boot; offline derives purely from last_seen_at + Go-computed cutoff, never a boot-time mass-offline (GW-07 crit 2)
- [Phase ?]: [02-02]: idempotent set-UPDATE sweep safe to run from every replica — no SKIP LOCKED / advisory lock / leader election; pool.Close gated on sweepDone
- [Phase 02]: [02-03]: Registry is process-local ephemeral routing cache (RWMutex); net.Conn never persisted — only gateway_instance_id is the durable cross-pod indirection (GW-07 crit 3)
- [Phase 02]: [02-03]: GetActiveSession is tenant-scoped via WithTenant (returns a device's session), distinct from the sanctioned unscoped SweepStale* path; ErrNoRows -> found=false
- [Phase ?]: Bare envelope body requires debezium.format.value.schemas.enable=false
- [Phase ?]: Escape route.topic.replacement as double-dollar routedByValue so Quarkus does not eval it to null (Debezium startup NPE)
- [Phase ?]: Go owns the HEITSI_EVENTS JetStream stream; Debezium sink create-stream=false to avoid subject-overlap

### Pending Todos

None yet.

### Blockers/Concerns

- [Phase 1]: Needs a captured real MC105 frame to validate codec (research flag — version negotiation, escaping/checksum, reassembly).
- [Phase 3]: Subject-routing mechanism (Outbox + Outbox Event Router SMT vs SMT topic-rewrite) is a MEDIUM-confidence decision — spike before committing schema.
- [Phase 5]: OIDC/JWKS + claim-to-tenant mapping depends on the chosen IdP — verify during BFF/auth planning.
- [Phase 3 — RESOLVED 2026-06-21]: Debezium died ~10s after start (idle stack) on a `503 No Responders`. Root cause was NOT the heartbeat table (red herring) but Debezium's INTERNAL heartbeat MESSAGE published to `__debezium-heartbeat.heitsi`, which no stream captured. Fixed by adding the `HEITSI_CDC_CONTROL` stream (`__debezium-heartbeat.>`) in `broker.EnsureStream` + the dev provisioner (commit d49ee31). Verified: Debezium stable idle, slot LSN advances, no regression. See `.planning/debug/resolved/debezium-heartbeat-503.md`. NOTE follow-up: 03-VERIFICATION.md / WAL-safety story still reflect the old (incorrect) "heartbeat table must be in table.include.list" claim — update on next phase-verification pass.

### Quick Tasks Completed

| # | Description | Date | Commit | Directory |
|---|-------------|------|--------|-----------|
| 260621-cr3 | Fix docker-compose so migrations run before Debezium starts (one-shot migrate service; debezium depends_on service_completed_successfully) | 2026-06-21 | bba1c8b | [260621-cr3-fix-docker-compose-so-migrations-run-bef](./quick/260621-cr3-fix-docker-compose-so-migrations-run-bef/) |
| 260621-ekz | Add one-shot nats-box provision-stream service (creates HEITSI_EVENTS before Debezium) + correct NATS readiness gating (distroless image has no healthcheck; poll `nats stream ls`) | 2026-06-21 | 8daf3d6 | [260621-ekz-add-a-one-shot-nats-box-service-to-compo](./quick/260621-ekz-add-a-one-shot-nats-box-service-to-compo/) |

## Deferred Items

Items acknowledged and deferred at v1.0 milestone close on 2026-06-21:

| Category | Item | Status | Deferred At |
|----------|------|--------|-------------|
| uat | Phase 03 03-UAT.md — 3 pending scenarios (WAL-safety, consumer zero-loss, no-data snapshot) | testing — needs ≥8 GiB free disk to run e2e scripts | 2026-06-21 |
| verification | Phase 03 03-VERIFICATION.md — WAL cap-breach behavior unverified-live (disk-gated) | human_needed | 2026-06-21 |
| process | Phase 02 — no phase-level VERIFICATION.md (functionality confirmed WIRED by milestone integration check) | accepted process gap | 2026-06-21 |
| scope | ALR-06 AI/ADAS alarm ingestion — pluggable alert_source seam only | deferred to v1.1 (settle AI-event source) | 2026-06-21 |
| scope | OIDC/IdP wiring — pluggable Authenticator built, dev header seam in use | deferred to v1.1 | 2026-06-21 |
| scope | Email/SMS providers — LogSender default; SMTP/Twilio config-gated, uncredentialed | deferred to v1.1 | 2026-06-21 |
| scope | Video media path — commands skeleton-only | deferred (later milestone) | 2026-06-21 |

> Note: the audit-open "debug_sessions: knowledge-base [unknown]" entry is a false-positive — it is the debug knowledge-base file (.planning/debug/knowledge-base.md), not an open session; the only debug session (debezium-heartbeat-503) is resolved + archived.

## Session Continuity

Last session: 2026-06-21T07:51:00.957Z
Stopped at: Completed 03-01-PLAN.md
Resume file: None

## Operator Next Steps

- Start the next milestone with /gsd-new-milestone
