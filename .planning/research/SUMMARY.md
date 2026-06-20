# Project Research Summary

**Project:** heitsi — Vehicle Telemetry SaaS Platform
**Domain:** Multi-tenant vehicle telemetry / fleet-tracking SaaS (JT/T 808 + JT/T 1078 ingestion, database-first gateway, CDC → NATS event pipeline)
**Researched:** 2026-06-20
**Confidence:** HIGH (core pipeline + architecture), MEDIUM (auth specifics, a few peripheral library picks, exact alert thresholds)

## Executive Summary

heitsi is a backend-pipeline-first build of a mature, convergent product category: GPS/AI-dashcam fleet telematics. The expert consensus is unambiguous about *what* the product does (live location, trips/idle, overspeed/SOS/geofence alerts, device health, subscription gating, multi-channel notifications) — competitors (Geotab, Samsara, Motive, and the JT808 Chinese-OEM platforms) expose nearly identical feature surfaces. Differentiation lives in reliability, AI quality, and video, not the feature checklist. The strategic bet is correct and well-supported: lean on **on-device AI (MC105)** for ADAS/DMS detection and make the platform's job ingest + lifecycle + notify, which is cheaply achievable in the pipeline milestone.

The recommended approach is a **database-first, CDC-fed, event-driven pipeline** with one strict rule: the Go gateway is the *only* writer of raw telemetry, and customer-facing APIs read *only* from per-service read models. The spine is `MC105 → JT808/1078 codec → Postgres (raw-then-normalized in one tx) → Debezium Server → NATS JetStream → idempotent durable consumers → BFF read models`. The single most important architectural decision is using **Debezium Server with its native `nats-jetstream` sink** (not Kafka + Kafka Connect) — this eliminates a Kafka cluster and any custom bridge code. The stack is deliberately stdlib-leaning and low-operational-surface for a solo developer: Go 1.24+, Chi, pgx v5 + sqlc, goose, Postgres 16, NATS JetStream, slog, env-based config. A PoC at `/home/tonny/jt808-server-go` proves the protocol path but its in-memory/session model must NOT be carried forward verbatim.

The risks are concrete and mostly known. The codec carries **live bugs in the PoC** (escaped-checksum off-by-one, segment-reassembly nil-deref/false-complete/no-TTL) that must be fixed forward, not inherited. The CDC layer's classic failure mode — a Debezium replication slot growing WAL until Postgres fills its disk and takes down the whole platform — must be mitigated from day one with heartbeat + `max_slot_wal_keep_size` + slot-lag monitoring. Because both Debezium→NATS and JetStream are **at-least-once**, every consumer must be idempotent on a stable `event_id` or duplicate alerts/SMS and corrupted aggregates are guaranteed. And in a multi-tenant SaaS, a single query/index missing `tenant_id` is the worst-case incident (cross-tenant location leak) — mitigated with tenant-leading indexes, a required-tenant repository layer, and RLS as a backstop. High-volume position inserts demand time-partitioning in the *first* migration; retrofitting it later is painful.

## Key Findings

### Recommended Stack

The stack favors boring, well-documented, stdlib-adjacent choices to minimize operational surface for a solo developer building a real commercial product. The non-trivial decision — bridging Postgres CDC to NATS — is solved by Debezium Server's first-party NATS JetStream sink, avoiding Kafka entirely. The native sink derives subjects from the table (`{prefix}.{schema}.{table}`) and does not split by operation, so the desired business subjects (`telemetry.position.created`) are produced via either an **Outbox table + Outbox Event Router SMT** (recommended for the rich event envelope and exact subjects) or **SMT topic-rewrite** on the normalized tables — both keep zero custom bridge code. See STACK.md.

**Core technologies:**
- **Go 1.24+**: gateway + all services — spec mandate; great concurrency for a TCP gateway fanning thousands of device sockets; static binaries.
- **Chi v5 + net/http**: BFF/health/readiness routing — zero framework lock-in; BFFs serve read models so Gin's binding adds no value.
- **PostgreSQL 16 + pgx v5 + sqlc**: gateway DB, read models, all state — logical replication enables CDC; sqlc gives compile-checked SQL with no ORM cost on the hot path; `pgx COPY` for batch inserts.
- **goose v3**: plain-SQL embeddable migrations — simplest mental model for solo ops.
- **Debezium Server 3.5.x (`nats-jetstream` sink)**: CDC from gateway tables — native NATS sink, no Kafka, no custom bridge (the big de-risk).
- **NATS Server 2.11.x + JetStream (nats.go `jetstream` pkg)**: durable, replayable transport — pull consumers + explicit ack = foundation for idempotent at-least-once processing.
- **slog / caarlos0/env / coreos/go-oidc + golang-jwt v5**: logging / config / auth — converged stdlib defaults; standard OIDC discovery + JWT claim → tenant context.

### Expected Features

This is a mature domain; the README already enumerates the target features precisely. The key synthesis is the **milestone split**: for the pipeline milestone the bar is "data exists, is correct, and is queryable," not "there's a polished screen." See FEATURES.md.

**Must have (table stakes — [PIPELINE] milestone):**
- Live latest-location read model — the single core promise of GPS tracking.
- Route history + trip/stop/idle detection + distance travelled — the genuinely non-trivial pipeline logic (needs hysteresis/debounce, GPS-jump filtering).
- Alerts: overspeed, ignition, SOS/panic, offline, GPS-lost, network-lost, plus ADAS/DMS ingest — with ack/resolve lifecycle.
- Device health snapshot (online, GPS, network, recording, storage, firmware).
- Subscription tiers with feature + limit entitlement enforcement — the revenue gate.
- Email/SMS notifications with delivery tracking + subscription volume limits.
- Multi-tenant isolation + tenant-aware RBAC — a gate on everything, not a feature.

**Should have (competitive — mostly [PIPELINE] ingest, UX later):**
- ADAS/DMS alarm ingest + lifecycle (device does the AI; platform persists + alerts + notifies) — the headline differentiator, cheaply achievable now.
- Remote device commands (reboot, photo, config) via persist-then-dispatch.
- Geofence enforcement (eval is pipeline-ready; needs zone CRUD UI → P2).
- Notification rules engine (minimal severity→channel default in pipeline; rich config → portal).

**Defer (v2+):**
- Live video streaming + recorded playback + event-linked clips (JT1078 relay, stream sessions, S3 lifecycle) — most complex subsystem; v1 writes video commands as a write-only skeleton.
- Portals/map/replay UI, push notifications, reports/scorecards, OTA rollout UX — portal milestone.
- WhatsApp/voice channels, OBD diagnostics, route optimization, server-side AI inference — explicit anti-features for the pipeline-first focus.

### Architecture Approach

A strict one-way, CDC-fed event pipeline with a hard CQRS boundary: the gateway is the sole writer of gateway tables; each processing service owns its read-model store; BFFs read read models only and never touch gateway raw/event tables. Six patterns govern it: (1) database-first raw-then-normalized in one transaction before device ACK; (2) CDC via Debezium Server → NATS (no Kafka); (3) idempotent durable consumers with a `processed_event` dedup table; (4) a versioned event envelope in `packages/shared-events`; (5) command persist-then-dispatch (no service ever calls a device directly); (6) CQRS read-model separation. See ARCHITECTURE.md.

**Major components:**
1. **Device Gateway (Go)** — decode JT808/1078, persist raw then normalized in one tx, track sessions/online-state, fast-ACK, dispatch persisted commands. Sole writer of gateway DB.
2. **Gateway DB (Postgres, `wal_level=logical`)** — durable source of truth; append-only event tables acting as the CDC source; one logical replication slot.
3. **Debezium Server + NATS JetStream** — tail WAL, emit per-row events to subjects; durable streams (TELEMETRY, DEVICE_COMMANDS, ALERTS, …) with explicit-ack pull consumers.
4. **Processing services** (Tracking, Alert, Device-Health, Subscription, Notification, Video-skeleton) — idempotent consumers, each owning a read model; tenant-aware.
5. **BFF layer** (Admin / Customer / Mobile APIs) — OIDC/JWT + RBAC + tenant context; serve portals/mobile from read models only.

### Critical Pitfalls

1. **Debezium replication slot fills WAL → whole Postgres dies** — the #1 way a CDC pipeline takes out production. Enable Debezium heartbeat, set `max_slot_wal_keep_size` as a hard safety net, monitor `pg_replication_slots` lag + disk free, never leave orphaned slots. (Phase: CDC.)
2. **Non-idempotent consumers + at-least-once redelivery → duplicate alerts/SMS + corrupt aggregates** — duplicates *will* happen (slot resets re-snapshot, JetStream redelivers on `AckWait`). Dedup on stable `event_id` (or `source_table`+`source_record_id`) via `INSERT ... ON CONFLICT DO NOTHING` in the same tx as the read-model write; dedup notifications on `(alert_id, channel)`; size `AckWait` > worst-case latency. (Phase: consumers.)
3. **Missing `tenant_id` in a query/index/consumer → cross-tenant location leak** — the worst-case commercial incident. Resolve `tenant_id` at device registration and stamp every row; make `tenant_id` the leading column of every index/PK; required-tenant repository layer; RLS backstop; ship a "two tenants, same device_id" isolation test before any consumer. (Phase: schema + every phase.)
4. **PoC codec bugs carried forward** — escaped-checksum off-by-one (XOR read from escaped buffer) and segment reassembly (nil-deref on first fragment, false-complete on out-of-order, rune-key collision, no TTL eviction). Unescape the whole frame first; key reassembly by `(device_id,msgId,total)` with a received-index bitset + TTL. Validate against a captured *real* MC105 frame. (Phase: codec.)
5. **High-frequency position inserts → write amplification + raw-table explosion** — partition `device_raw_message` / `device_position_event` by time in the *first* migration (retention = `DROP PARTITION`); only CDC-capture tables with real downstream consumers (every captured table doubles WAL); tune autovacuum for the hot `device_latest_state` row. (Phase: schema/DDL.)

Additional must-handle pitfalls: GMT+8 BCD time → UTC conversion at ingest (else everything is 8h off); JT808 2013 vs 2019 header differences (BCD length + protocol-version byte); Postgres-as-queue command dispatch (use `SELECT ... FOR UPDATE SKIP LOCKED` + CDC-driven dispatch + `expires_at`); NATS stream retention sizing (Limits retention + independent durable consumers per service, not a shared work-queue).

## Implications for Roadmap

Based on combined research, the suggested phase structure builds the thinnest end-to-end vertical slice first (device → DB → CDC → NATS → read model → API), then widens on the proven backbone. Phase numbering below maps to the pitfall-to-phase mapping in PITFALLS.md.

### Phase 0: Foundations + Tenant/Schema Model
**Rationale:** Tenant isolation and the partitioned schema gate *everything*; retrofitting either is a rewrite (PITFALLS #3, #5; ARCHITECTURE build-order step 1–2).
**Delivers:** Monorepo skeleton, Go service template (health/ready, env config, slog + correlation IDs, pgx), `packages/shared-events` (envelope + `schema_version`), `packages/shared-tenant`; gateway DB migrations for reference tables + all event/command tables with **time-partitioning** and **tenant-leading indexes** from the first DDL; required-tenant repository layer; RLS on read-model schemas.
**Addresses:** Multi-tenant isolation (table stakes); subscription/reference tables exist.
**Avoids:** Cross-tenant leak (#3), unpartitioned raw-table explosion (#5). Ship the "two tenants, same device_id" isolation test here.

### Phase 1: Device Gateway — Codec + Ingest Write-Path
**Rationale:** The gateway produces the data CDC needs; nothing downstream delivers value without it (ARCHITECTURE step 3). The codec is the highest-risk area because of live PoC bugs.
**Delivers:** JT808/1078 codec built fresh (escape/checksum/version/BCD/time correct), TCP server with framing guards + `MaxFrameLen` + read deadlines, raw-then-normalized in one tx, session/online tracking, fast ACK. Drive with the PoC simulator.
**Uses:** Go raw `net` + bufio, pgx + sqlc, `pgx COPY` for batch inserts.
**Avoids:** Escaped-checksum + reassembly bugs (#4), version/BCD/time bugs (#9–11), TCP framing DoS (#12), in-memory-as-truth (#3). Gate: validate against a captured real MC105 frame.

### Phase 2: Gateway State + Sessions (online/offline)
**Rationale:** Restart-safe, multi-replica-ready state must be designed in, not retrofitted (#3). Online/offline derivation needs a timer/sweep, not pure event consumption.
**Delivers:** Durable device state in Postgres (`device_latest_state`), ephemeral-but-rediscoverable per-pod routing, online/offline derived from `last_seen` + heartbeat timeout sweep.
**Avoids:** False offline alerts after restart, inability to scale gateway (#3), per-device-timer cardinality blowup (#16).

### Phase 3: CDC + Broker Plumbing (Debezium Server → NATS JetStream)
**Rationale:** Connects write side to read side; the slot/WAL safety work here is non-negotiable infrastructure (#1).
**Delivers:** Postgres logical replication + publication + `REPLICA IDENTITY`; Debezium Server with `nats-jetstream` sink; subject routing (Outbox-SMT or topic-rewrite — **spike to decide**); NATS streams + durable consumers; heartbeat + `max_slot_wal_keep_size` + slot-lag monitoring; deliberate `snapshot.mode`; Limits-retention streams sized to consumer-downtime tolerance.
**Uses:** Debezium Server 3.5.x, NATS 2.11.x, nats.go `jetstream` pkg.
**Avoids:** WAL-fills-disk (#1), snapshot storms (#14), NATS retention mis-sizing → silent loss (#15).

### Phase 4: First Consumer End-to-End — Tracking (then widen)
**Rationale:** Tracking is the smallest full pipeline proof (device → DB → CDC → NATS → read model → API); validate before widening (ARCHITECTURE step 5). Idempotency is proven here and reused everywhere.
**Delivers:** Idempotent durable consumer (`processed_event` dedup), latest-location + route-history read model, trip/stop/idle + distance (debounced, GPS-jump filtered, ordered by `received_at`), `GET /vehicles/:id/location`. Then Alert service (overspeed/ignition/SOS/offline/GPS-lost/ADAS-DMS + ack/resolve) and Device-Health snapshot on the same pattern.
**Addresses:** Live location, route/trip/distance, the alert suite, device health (table stakes).
**Avoids:** Duplicate points/alerts from non-idempotency (#7), GMT+8/clock-ordering errors (#11). Gate: "deliver same event twice → one effect" integration test.

### Phase 5: Command Write-Path + Subscription + Notification + BFFs
**Rationale:** Command dispatch, entitlement gating, and human-reachable alerts complete the commercial loop; BFF contracts close the pipeline for the future portal.
**Delivers:** Gateway dispatcher (CDC-driven on `device.command.created`, `FOR UPDATE SKIP LOCKED`, `expires_at` sweep, correlation_id), `device_command_response` storage, Video-service skeleton (writes commands only); Subscription entitlement-check API; Notification email/SMS with delivery tracking + volume limits; Admin/Customer/Mobile BFFs (read models only, OIDC/JWT + tenant context).
**Addresses:** Remote commands, subscription gating, notifications, BFF read APIs (table stakes).
**Avoids:** Postgres-as-queue double-dispatch (#6), command/response correlation races + perpetual-pending (#13), duplicate notifications (#7 on `(alert_id, channel)`).

### Phase Ordering Rationale

- **Dependencies discovered:** Multi-tenant isolation + partitioned schema gate everything → Phase 0. The gateway produces all data → Phase 1 before any consumer. Trip/distance require route history require latest-location require position events → built as a chain inside Phase 4. Notifications require both Alert (source) and Subscription (entitlement) → Phase 5. Offline detection requires a sweep mechanism → designed in Phase 2.
- **Architecture grouping:** The "thinnest end-to-end slice first" principle (steps 1→5 in ARCHITECTURE.md) means Tracking is proven end-to-end (Phase 4) before widening to Alert/Health/Notification on the same idempotent-consumer backbone.
- **Pitfall avoidance baked into ordering:** Partitioning + tenant-leading indexes land in the *first* migration (Phase 0); codec validation against a real frame gates Phase 1; WAL/slot safety gates Phase 3; idempotency is proven in Phase 4 and reused.

### Research Flags

Phases likely needing deeper research during planning (`/gsd-plan-phase --research-phase <N>`):
- **Phase 1 (codec):** JT808/1078 against a *real* MC105 — version negotiation (2013 vs 2019), escaping/checksum edge cases, segment reassembly. The PoC is reference-and-bug-source, not spec; needs a captured real frame.
- **Phase 3 (CDC):** Outbox-vs-SMT subject-routing choice is a MEDIUM-confidence decision needing a short spike before committing schema; slot/heartbeat/retention sizing needs tuning against expected fleet rate.
- **Phase 5 (auth/BFF):** OIDC/JWKS + claim-to-tenant mapping depends on the chosen IdP (Keycloak/Zitadel/Auth0); command/response correlation has real-device edge cases.

Phases with standard patterns (can skip research-phase):
- **Phase 0 (foundations/schema):** Well-documented Go monorepo + Postgres partitioning + RLS patterns; design is already specified in README/PROJECT.
- **Phase 4 (idempotent consumer):** The dedup pattern is well-established and explicitly specified; the work is application logic, not novel research (trip-detection thresholds are config/tuning, not research).

## Confidence Assessment

| Area | Confidence | Notes |
|------|------------|-------|
| Stack | HIGH | Core picks (Go/Chi/pgx/sqlc/goose/Postgres/NATS/Debezium Server NATS sink) verified against current official docs/releases; MEDIUM only for auth exact versions and Outbox-vs-SMT final choice. |
| Features | MEDIUM-HIGH | Domain is mature and competitor feature sets highly convergent; HIGH for what's table stakes, MEDIUM for exact thresholds/algorithms (implementation choices, not unknowns). |
| Architecture | HIGH | Design already specified in README/PROJECT; external research confirms patterns (database-first, CDC, idempotent consumers, CQRS) and surfaces concrete trade-offs. |
| Pitfalls | HIGH | Protocol pitfalls verified against the working PoC (bugs are live in that code); infra pitfalls verified against Debezium/NATS docs + field reports. |

**Overall confidence:** HIGH for the pipeline milestone.

### Gaps to Address

- **Subject-routing mechanism (Outbox table + Outbox Event Router SMT vs SMT topic-rewrite):** both viable; resolve with a short spike in Phase 3 before committing schema. Outbox is recommended if the rich README event envelope and exact `telemetry.position.created`-style subjects are wanted.
- **Real MC105 frame validation:** the simulator can mask version/checksum/reassembly bugs. Capture and assert against a real device frame as a Phase 1 gate before trusting the codec.
- **Auth/IdP specifics:** JWKS handling + `tenant_id`/role claim mapping depend on the chosen IdP; verify during the BFF/auth phase.
- **Multi-tenancy RLS performance:** RLS-as-backstop is sound and standard but policy specifics need a focused perf-test on read models.
- **Alert thresholds/debounce constants:** overspeed sustained-N-seconds, stop/idle hysteresis, GPS-jump outlier filtering — config, not hard-coded; tune against real telemetry, don't block on research.

## Sources

### Primary (HIGH confidence)
- Working PoC at `/home/tonny/jt808-server-go` — direct inspection of real JT808 framing, escaping, version, BCD, segment-reassembly code (bugs 1, 2, 3, 12 are live there); `go.mod` grounds stack reference picks.
- README.md / PROJECT.md (this repo) — authoritative gateway schema, CDC subjects, event envelope, coding rules, deferral decisions.
- Debezium 3.5.x docs + release notes (native NATS JetStream sink, config, async/auth/header features, configurable stream name).
- NATS docs: nats.go `jetstream` package README, JetStream model deep dive (durable consumers, explicit ack, redelivery), deduplication (`Nats-Msg-Id`); nats-server releases.
- pgx v5 / sqlc / goose / Chi official docs and releases (current versions + compatibility).
- AWS Prescriptive Guidance — transactional outbox / dual-write avoidance.

### Secondary (MEDIUM confidence)
- Debezium→NATS JetStream walkthroughs (Notch, dev.to/bobur) — topology, `{prefix}.{schema}.{table}` subject limitation, replication-slot mechanics.
- Debezium WAL/slot field reports (Medium, Streamkap, DBAGlobe) — slot-fills-disk failure mode + heartbeat/`max_slot_wal_keep_size` fixes.
- NATS redelivery / exactly-once-minus-bloat field reports (Synadia, Medium).
- Fleet telematics + AI-dashcam feature surveys (Geotab, Samsara, Motive, Tramigo, AddSecure, Fleetx) — convergent table-stakes + ADAS/DMS feature sets.
- Alert-lifecycle norms (SIGNL4, OpsRamp, AlertOps) — ack/suppress/resolve patterns (adjacent IT-alerting, transfers directly).
- Go logging (slog converged default) and JWT/OIDC library landscape (golang-jwt v5 vs jwx).

### Tertiary (LOW confidence)
- Exact alert thresholds/debounce algorithms — inferred implementation choices; validate against real telemetry during Phase 4.

---
*Research completed: 2026-06-20*
*Ready for roadmap: yes*
