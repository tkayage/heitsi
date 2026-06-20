---
phase: 0
slug: foundations-tenant-partitioned-schema
status: draft
nyquist_compliant: false
wave_0_complete: false
created: 2026-06-20
---

# Phase 0 — Validation Strategy

> Per-phase validation contract for feedback sampling during execution.

---

## Test Infrastructure

| Property | Value |
|----------|-------|
| **Framework** | `go test` + testify + testcontainers-go (Postgres 16 + pg_partman, `wal_level=logical`) |
| **Config file** | none — Wave 0 scaffolds the service template + test harness |
| **Quick run command** | `go test ./... -short` |
| **Full suite command** | `go test ./...` (includes testcontainers integration tests) |
| **Estimated runtime** | ~5s quick / ~60–120s full (container spin-up) |

---

## Sampling Rate

- **After every task commit:** Run `go test ./... -short`
- **After every plan wave:** Run `go test ./...`
- **Before `/gsd-verify-work`:** Full suite must be green
- **Max feedback latency:** ~120 seconds (container-backed integration tests)

---

## Per-Task Verification Map

> Populated by the planner from PLAN.md tasks. Anchor points derived from the 5 success criteria:

| Task ID | Plan | Wave | Requirement | Threat Ref | Secure Behavior | Test Type | Automated Command | File Exists | Status |
|---------|------|------|-------------|------------|-----------------|-----------|-------------------|-------------|--------|
| TBD | TBD | 0 | — | — | testcontainers Postgres 16 + pg_partman image boots with `wal_level=logical` | infra | `go test ./internal/testsupport/... -run TestContainerBoots` | ❌ W0 | ⬜ pending |
| TBD | TBD | 1 | TEN-05 | T-0-01 | Two tenants sharing the same device_id cannot read each other's rows (RLS + non-owner role + FORCE ROW LEVEL SECURITY) | integration | `go test ./... -run TestTenantIsolation` | ❌ W0 | ⬜ pending |
| TBD | TBD | 1 | TEN-02 | — | Every telemetry/event/command table PK leads with tenant_id; partitioned tables use composite `(tenant_id, <partition_key>, id)` | integration | `go test ./... -run TestSchemaInvariants` | ❌ W0 | ⬜ pending |
| TBD | TBD | 1 | REF-01, REF-02 | — | device→vehicle→fleet assignment within a tenant; every row carries resolved tenant_id | integration | `go test ./... -run TestReferenceModel` | ❌ W0 | ⬜ pending |
| TBD | TBD | 1 | OBS-01, OBS-02 | — | Template service exposes GET /health + GET /ready; logs carry correlation_id | unit | `go test ./... -run TestHealthAndLogging` | ❌ W0 | ⬜ pending |

*Status: ⬜ pending · ✅ green · ❌ red · ⚠️ flaky*

---

## Wave 0 Requirements

- [ ] testcontainers-go harness with a Postgres 16 + pg_partman image (`wal_level=logical`) — shared test fixture
- [ ] Non-owner DB role fixture for RLS tests (owner bypasses RLS unless FORCE ROW LEVEL SECURITY + non-owner connection)
- [ ] `go test` wiring per the service template + `go.work` workspace

---

## Manual-Only Verifications

| Behavior | Requirement | Why Manual | Test Instructions |
|----------|-------------|------------|-------------------|
| None expected | — | All Phase 0 behaviors (schema invariants, RLS isolation, health/ready, logging) are container-testable | — |

---

## Validation Sign-Off

- [ ] All tasks have `<automated>` verify or Wave 0 dependencies
- [ ] Sampling continuity: no 3 consecutive tasks without automated verify
- [ ] Wave 0 covers all MISSING references
- [ ] No watch-mode flags
- [ ] Feedback latency < 120s
- [ ] `nyquist_compliant: true` set in frontmatter

**Approval:** pending
