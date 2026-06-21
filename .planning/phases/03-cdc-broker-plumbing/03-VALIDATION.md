---
phase: 3
slug: cdc-broker-plumbing
status: draft
nyquist_compliant: false
wave_0_complete: false
created: 2026-06-21
---

# Phase 3 — Validation Strategy

> Per-phase validation contract for feedback sampling during execution.

---

## Test Infrastructure

| Property | Value |
|----------|-------|
| **Framework** | go test + testcontainers-go (Postgres+NATS); docker-compose for the full Debezium loop |
| **Config file** | docker-compose.yml (Postgres logical WAL, NATS-JS, Debezium Server); none for go test |
| **Quick run command** | `go test ./...` |
| **Full suite command** | `go test ./... && docker compose up -d && ./scripts/e2e-cdc-check.sh` |
| **Estimated runtime** | ~30s unit; ~2–3 min full CDC e2e |
| **Max feedback latency** | 30 seconds (unit) |

---

## Sampling Rate

- **After every task commit:** Run `go test ./...`
- **After every plan wave:** Run the full suite (unit + CDC e2e where infra is up)
- **Before `/gsd-verify-work`:** Full suite green; the three acceptance e2e checks pass
- **Max feedback latency:** 30 seconds

---

## Per-Task Verification Map

| Task ID | Wave | Requirement | Test Type | Automated Command | File Exists | Status |
|---------|------|-------------|-----------|-------------------|-------------|--------|
| 3-xx | 0 | CDC-01..03 | manual/e2e | `nats sub 'telemetry.>'` then insert → assert subject + envelope shape | ❌ W0 | ⬜ pending |
| 3-xx | 1 | CDC-03 | unit | `go test ./internal/.../outbox/...` (envelope build) | ❌ W0 | ⬜ pending |
| 3-xx | 1 | CDC-03 | unit/integration | `go test` transactional outbox insert in ingest tx (testcontainers Postgres) | ❌ W0 | ⬜ pending |
| 3-xx | 2 | CDC-04 | manual/e2e | stop connector → assert `pg_replication_slots` lag bounded + slot drops at cap | ❌ W0 | ⬜ pending |
| 3-xx | 2 | CDC-01..03 | manual/e2e | downed durable consumer → restart → assert zero event loss | ❌ W0 | ⬜ pending |

*Status: ⬜ pending · ✅ green · ❌ red · ⚠️ flaky*

---

## Wave 0 Requirements

- [ ] `nats sub 'telemetry.>' 'device.>'` spike harness — confirm exact message body shape (bare envelope vs Debezium-wrapped) under `table.expand.json.payload=true` (Open Q#2 — resolves acceptance criterion #1 before write-path is finalized)
- [ ] `scripts/e2e-cdc-check.sh` — insert → assert-on-subject helper
- [ ] testcontainers-go fixtures for Postgres (logical WAL) + NATS-JS, for the transactional-outbox integration test

*Debezium Server itself is exercised via docker-compose, not testcontainers, in v1.*

---

## Manual-Only Verifications

| Behavior | Requirement | Why Manual | Test Instructions |
|----------|-------------|------------|-------------------|
| Insert lands on correct per-type subject w/ full envelope | CDC-01/02/03 | Spans Postgres→Debezium→NATS; Debezium runs as a container | Bring up compose, `nats sub 'telemetry.>'`, insert an event row, assert subject + 11-field envelope |
| WAL bounded when connector stopped; slot drops at cap | CDC-04 | Requires stopping a container and watching `pg_replication_slots` over time | Stop Debezium, generate inserts, observe slot lag rise then slot drop at `max_slot_wal_keep_size`; disk stays bounded |
| Zero-loss for downed durable consumer | (success #3) | Requires a deploy-window outage simulation | Stop a durable pull consumer, publish events, restart, assert all events delivered (Limits retention) |

---

## Validation Sign-Off

- [ ] All tasks have `<automated>` verify or Wave 0 dependencies
- [ ] Sampling continuity: no 3 consecutive tasks without automated verify
- [ ] Wave 0 covers all MISSING references (subject-shape spike first)
- [ ] No watch-mode flags
- [ ] Feedback latency < 30s
- [ ] `nyquist_compliant: true` set in frontmatter

**Approval:** pending
