---
phase: 5
slug: commands-subscription-notifications-bffs
status: draft
nyquist_compliant: true
wave_0_complete: false
created: 2026-06-21
---

# Phase 5 — Validation Strategy

> Per-phase validation contract for feedback sampling during execution.

---

## Test Infrastructure

| Property | Value |
|----------|-------|
| **Framework** | go test (+ testcontainers-go: Postgres + NATS) |
| **Config file** | none — reuses Phase-4 testsupport (Postgres + NATS helpers) |
| **Quick run command** | `go test -short ./...` (touched module) |
| **Full suite command** | `go build github.com/heitsi/heitsi/... && go test github.com/heitsi/heitsi/...` |
| **Estimated runtime** | ~depends (testcontainers spin-up) |

---

## Sampling Rate

- **After every task commit:** `go test -short ./...` for the touched package
- **After every plan wave:** full suite
- **Before `/gsd-verify-work`:** full suite green
- **Max feedback latency:** integration tests gate on container startup

---

## Per-Task Verification Map

*Planner fills from RESEARCH.md §Validation Architecture (per-requirement test commands + Wave 0).*

| Task ID | Plan | Wave | Requirement | Threat Ref | Secure Behavior | Test Type | Automated Command | File Exists | Status |
|---------|------|------|-------------|------------|-----------------|-----------|-------------------|-------------|--------|
| 05-01-T1 | 05-01 | 1 | CMD-01/02/03/04 | T-05-01/05 | no-double-dispatch, expired-skip, response-correlation, video-skeleton, tenant-scoped claim | integration (PG) | `go test ./command/ -run 'TestNoDoubleDispatch\|TestExpiredCommandSkipped\|TestResponseCorrelation\|TestVideoSkeleton\|TestCommandClaimTenantScoped'` | ❌ Wave 0 | ⬜ pending |
| 05-01-T2 | 05-01 | 1 | CMD-02/03/04 | T-05-01/05 | dispatcher claim+registry conn write; video no-op; response correlate | integration (PG) | `go test ./command/` (same set, GREEN) | ❌ → created T1 | ⬜ pending |
| 05-01-T3 | 05-01 | 1 | CMD-01/02 | T-05-02/03/04 | command+outbox one tx; in-gateway dispatcher goroutine | integration | `go test ./api/ ./command/ ./ingest/ -short` | ✅ extends api | ⬜ pending |
| 05-02-T1 | 05-02 | 2 | SUB-01 | T-05-07 | subscription read-model FORCE-RLS + seed | integration (PG) | `go test ./internal/... -run 'Schema\|Migration\|Isolation' -short` | ✅ schema tests | ⬜ pending |
| 05-02-T2 | 05-02 | 2 | SUB-01/02/03 | T-05-07/08/09 | feature gating, limits, tenant-scoped entitlement read | unit+integration | `go test ./subscription/ -run 'TestFeatureEntitlement\|TestLimits\|TestEntitlementTenantScoped'` | ❌ Wave 0 | ⬜ pending |
| 05-02-T3 | 05-02 | 2 | SUB-04 | T-05-07/09 | GET /entitlements read-model only, tenant+role gated | integration | `go test ./api/ -run 'TestEntitlementCheck' -short` | ❌ Wave 0 | ⬜ pending |
| 05-03-T1 | 05-03 | 3 | NTF-03 | T-05-10/14 | notification_delivery FORCE-RLS + (alert_id,channel) dedup | integration (PG) | `go test ./internal/... -run 'Schema\|Migration' -short` | ✅ schema tests | ⬜ pending |
| 05-03-T2 | 05-03 | 3 | NTF-02 | T-05-12/13/SC | Sender interface + LogSender default; recipient masking | unit | `go test ./notification/ -run 'TestSenderDispatch\|TestRecipientMasking'` | ❌ Wave 0 | ⬜ pending |
| 05-03-T3 | 05-03 | 3 | NTF-01/03/04 | T-05-10/11 | consume; record-before-send; deliver-twice=one send; volume suppress; status | integration (NATS+PG) | `go test ./notification/ -run 'TestConsumeNotification\|TestDeliverTwiceOneSend\|TestDeliveryStatus\|TestVolumeLimit'` | ❌ Wave 0 | ⬜ pending |
| 05-04-T1 | 05-04 | 4 | BFF-02 | T-05-06/16 | Authenticator seam; RequireRole unchanged | unit | `go test ./api/ -run 'TestHeaderAuthenticator\|TestRequireRole\|TestTenantContextViaAuthenticator'` | ✅ partial (middleware_test.go) | ⬜ pending |
| 05-04-T2 | 05-04 | 4 | BFF-01 | T-05-17/18 | 3 BFF binaries, read-model only, heitsi_app role | build+vet | `go build ./cmd/admin-bff/ ./cmd/customer-bff/ ./cmd/mobile-bff/ && go vet ./cmd/admin-bff/ ./cmd/customer-bff/ ./cmd/mobile-bff/` | ❌ Wave 0 | ⬜ pending |
| 05-04-T3 | 05-04 | 4 | BFF-01/02 | T-05-15/17 | two-tenant isolation; read-model-only assertion | integration (PG RLS) | `go test ./api/ -run 'TestBFFTenantIsolation\|TestReadModelOnly'` | ❌ Wave 0 | ⬜ pending |

---

## Wave 0 Requirements

Each test file below is CREATED by the task that owns it (TDD RED step), then made GREEN in the same plan — no test infra install needed (testcontainers PG+NATS + internal/testsupport already present).

- [ ] `command/dispatcher_test.go` — TestNoDoubleDispatch (two concurrent claimers), TestExpiredCommandSkipped, TestResponseCorrelation, TestCommandClaimTenantScoped (05-01 T1, CMD-02/03)
- [ ] `command/skeleton_test.go` — TestVideoSkeleton (05-01 T1, CMD-04)
- [ ] `subscription/service_test.go` — TestFeatureEntitlement, TestLimits, TestEntitlementTenantScoped (05-02 T2, SUB-01..03)
- [ ] `api/` TestEntitlementCheck (05-02 T3, SUB-04)
- [ ] `notification/sender_test.go` — TestSenderDispatch, TestRecipientMasking (05-03 T2, NTF-02)
- [ ] `notification/handler_test.go` — TestConsumeNotification, TestDeliverTwiceOneSend, TestDeliveryStatus, TestVolumeLimit (05-03 T3, NTF-01/03/04)
- [ ] `api/middleware_test.go` (extend) — TestHeaderAuthenticator, TestTenantContextViaAuthenticator; TestRequireRole stays green (05-04 T1, BFF-02)
- [ ] `api/bff_isolation_test.go` — TestBFFTenantIsolation, TestReadModelOnly (05-04 T3, BFF-01/02)
- [ ] Shared fixtures: reuse internal/testsupport + the Phase-0 two-tenant isolation harness (exist)
- [ ] Framework install: none — go test + testcontainers already wired

---

## Manual-Only Verifications

- Package Legitimacy checkpoint (05-03, blocking-human) — verify go-mail + twilio-go on pkg.go.dev/GitHub before first `go get`.
- Dev end-to-end smoke (optional): `docker compose up` → POST a command via admin BFF → observe device_command pending→dispatching→acknowledged; trigger an alert → observe one "notification delivered (log)" line + notification_delivery status='sent'.

---

## Validation Sign-Off

- [ ] All tasks have `<automated>` verify or Wave 0 dependencies
- [ ] Sampling continuity: no 3 consecutive tasks without automated verify
- [ ] Wave 0 covers all MISSING references
- [ ] No watch-mode flags
- [x] `nyquist_compliant: true` set in frontmatter

**Approval:** approved (planner) 2026-06-21 — every task has an `<automated>` verify; Wave 0 test files are created in-plan (TDD RED) before their GREEN tasks; no 3-consecutive-task gap; no watch-mode flags.
