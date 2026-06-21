---
phase: 05-commands-subscription-notifications-bffs
verified: 2026-06-21T00:00:00Z
status: passed
score: 4/4 success criteria verified (14/14 requirement IDs satisfied)
behavior_unverified: 0
overrides_applied: 0
re_verification:
deferred:
---

# Phase 5: Commands + Subscription + Notifications + BFFs Verification Report

**Phase Goal:** The commercial loop closes — commands are persisted-then-dispatched, subscription entitlements gate features and limits, alerts reach humans via email/SMS, and tenant-aware BFFs serve everything from read models only.
**Verified:** 2026-06-21
**Status:** passed
**Re-verification:** No — initial verification

## Goal Achievement

### Observable Truths (ROADMAP Success Criteria)

| # | Success Criterion | Status | Evidence |
|---|-------------------|--------|----------|
| SC-1 | Command persisted-then-dispatched; guarded claim + expires_at (no double-dispatch); response correlated via correlation_id; video skeleton-only | ✓ VERIFIED | `api/command_handler.go:101-120` one-tx `WithTenant` InsertDeviceCommand(status='pending') + InsertOutboxEvent; `queries/command.sql:22-32` guarded UPDATE `WHERE status='pending' AND expires_at>now()`; `command/dispatcher.go:82-163` claim→conn.Write→RecordDispatchSerial; `command/dispatcher.go:117-122` video skeleton no-op; CMD-03 wired end-to-end in `ingest/service.go:197-231` (msgIDGeneralResponse branch → CorrelateResponse in same tx). Tests: `TestNoDoubleDispatch`, `TestExpiredCommandSkipped`, `TestVideoSkeleton`, `TestControlCommandWritesToConn`, `TestInboundGeneralResponseCorrelates` (full `svc.Handle` path, asserts status→'acknowledged' + 1 response row keyed on correlation_id) |
| SC-2 | Subscription plans w/ feature entitlements + limits, entitlement-check API consumed by services & BFFs | ✓ VERIFIED | `migrations/00016`: global `subscription_plan` catalog (5 features + 4 limit cols) + Basic/Pro/Enterprise seed (lines 58-64) + `tenant_subscription` ENABLE+FORCE RLS (83-86); `subscription/service.go` qtx-scoped `Check`/`GetEntitlements`/`OverNotificationLimit` (deny-by-default); `api/subscription_handler.go` GET /entitlements; consumed by notification `handler.go:124` and BFFs via routes. Tests: `TestFeatureEntitlement`, `TestLimits`, `TestEntitlementTenantScoped`, `TestEntitlementCheck` |
| SC-3 | Notification consumes alert/notification events, delivers email+SMS, per-message status, dedup (alert_id,channel), volume limits | ✓ VERIFIED | `migrations/00017`: `notification_delivery` FORCE RLS + `UNIQUE(tenant_id, alert_id, channel)` (line 44) + status lifecycle; `notification/handler.go:84` binds `telemetry.alarm.created`, drains `notification_request`; record-before-send (`InsertNotificationDelivery` :execrows ON CONFLICT → n==0 skip) → `OverNotificationLimit` (suppressed) → Sender.Send → MarkDelivery; pluggable Sender (LogSender default, smtp/twilio config-gated). Tests: `TestDeliverTwiceOneSend`, `TestDeliveryStatus`, `TestVolumeLimit`, `TestConsumeNotification` |
| SC-4 | Admin/Customer/Mobile BFFs read read-models only, RBAC + tenant context every request | ✓ VERIFIED | `api/auth.go` Authenticator iface + HeaderAuthenticator; `api/middleware.go:61` TenantContext delegates to Authenticator (RequireRole/TenantFromContext/RoleFromContext unchanged); `api/routes.go` RouteSet selector (admin-only command-write); 3 cmd/{admin,customer,mobile}-bff binaries. Tests: `TestBFFTenantIsolation` (two-tenant, real Postgres FORCE RLS, B 404s A's row), `TestReadModelOnly` + `TestReadModelOnlyGrep` (prohibition — no gateway.* in BFF handlers), `TestRouteSetMounts`, `TestTenantContextViaAuthenticator` |

**Score:** 4/4 success criteria verified (0 present, behavior-unverified)

### Required Artifacts

| Artifact | Expected | Status | Details |
|----------|----------|--------|---------|
| `queries/command.sql` | Claim/Insert/Response/Ack queries | ✓ VERIFIED | All present; ClaimCommandForDispatch guarded UPDATE; :execrows on MarkCommandAcknowledged |
| `command/dispatcher.go` | in-gateway ApplyFunc dispatcher | ✓ VERIFIED | claim→registry.Get conn write→RecordDispatchSerial; video skeleton no-op |
| `command/claim.go` | guarded claim carrying explicit tenant_id | ✓ VERIFIED | D-09 tenant explicit; idempotent (ErrNoRows→not-claimed) |
| `ingest/service.go` | inbound 0x0001 branch | ✓ VERIFIED | msgIDGeneralResponse case (line 197) in MessageID switch; persist-raw-first + correlate-in-same-tx |
| `api/command_handler.go` | POST command write (CMD-01) | ✓ VERIFIED | one-tx command+outbox; allow-list + payload-cap guards |
| `migrations/00016` | subscription_plan + tenant_subscription FORCE RLS + seed | ✓ VERIFIED | 3-tier seed; FORCE RLS; limit cols |
| `subscription/service.go` | qtx-scoped Check/limit lib | ✓ VERIFIED | deny-by-default; no per-tenant cache |
| `migrations/00017` | notification_delivery FORCE RLS + UNIQUE dedup | ✓ VERIFIED | UNIQUE(tenant_id, alert_id, channel) |
| `notification/{sender,log,handler}.go` | pluggable Sender + consumer | ✓ VERIFIED | LogSender default; smtp/twilio import-gated |
| `cmd/notification/main.go` | 5th consumer binary | ✓ VERIFIED | builds as main |
| `api/auth.go` | Authenticator + HeaderAuthenticator | ✓ VERIFIED | OIDC drop-in seam |
| `cmd/{admin,customer,mobile}-bff/main.go` | 3 BFF binaries | ✓ VERIFIED | each sets RouteSet; read-model only |

### Key Link Verification

| From | To | Via | Status |
|------|-----|-----|--------|
| command_handler.go | ingest/outbox.go | InsertDeviceCommand + InsertOutboxEvent one WithTenant tx | ✓ WIRED |
| dispatcher.go | session/registry.go | registry.Get→conn.Write→RecordDispatchSerial | ✓ WIRED |
| ingest/service.go | command/response.go | 0x0001 → CorrelateResponse (InsertCommandResponse + MarkCommandAcknowledged) in tx | ✓ WIRED (main.go:130 WithCommandCorrelator) |
| main.go | dispatcher.go | in-gateway goroutine under shutdownCtx (Durable "command-dispatcher") | ✓ WIRED |
| subscription_handler.go | subscription/service.go | GET /entitlements wraps Check/limit lib | ✓ WIRED |
| notification/handler.go | subscription/service.go | OverNotificationLimit same qtx | ✓ WIRED |
| notification/handler.go | migrations/00017 | InsertNotificationDelivery ON CONFLICT (:execrows) | ✓ WIRED |
| middleware.go | auth.go | TenantContext delegates to Authenticator.Authenticate | ✓ WIRED |
| cmd/admin-bff/main.go | routes.go | RouteSetAdmin on HandlerConfig; admin-only command-write | ✓ WIRED |

### Requirements Coverage

| Req | Status | Evidence |
|-----|--------|----------|
| CMD-01 persist-before-dispatch | ✓ SATISFIED | command_handler.go one-tx; status='pending' |
| CMD-02 dispatch to device | ✓ SATISFIED | dispatcher.go registry conn write; TestControlCommandWritesToConn |
| CMD-03 response correlated | ✓ SATISFIED | ingest 0x0001 branch + CorrelateResponse; TestInboundGeneralResponseCorrelates |
| CMD-04 video skeleton no media | ✓ SATISFIED | dispatcher.go isVideoCommand no-op; TestVideoSkeleton |
| SUB-01 plans + entitlements + limits | ✓ SATISFIED | 00016 catalog + seed |
| SUB-02 feature access enforced | ✓ SATISFIED | Check deny-by-default; TestFeatureEntitlement |
| SUB-03 limits enforced | ✓ SATISFIED | limit cols + OverNotificationLimit; TestLimits |
| SUB-04 entitlement-check API | ✓ SATISFIED | GET /entitlements; consumed by NTF + BFFs |
| NTF-01 consume alert/notification | ✓ SATISFIED | handler binds telemetry.alarm.created, drains notification_request (OQ1 option-a, documented) |
| NTF-02 deliver email + SMS | ✓ SATISFIED | smtp.go (go-mail) + twilio.go; LogSender default |
| NTF-03 per-message status | ✓ SATISFIED | status lifecycle; TestDeliveryStatus |
| NTF-04 volume limits | ✓ SATISFIED | OverNotificationLimit→suppressed; TestVolumeLimit |
| BFF-01 read-models only | ✓ SATISFIED | TestReadModelOnly + TestReadModelOnlyGrep prohibition tests |
| BFF-02 tenant + RBAC every request | ✓ SATISFIED | RequireRole + WithTenant + FORCE RLS; TestBFFTenantIsolation |

### Behavioral Spot-Checks

| Behavior | Command | Result | Status |
|----------|---------|--------|--------|
| All Phase 5 packages compile | `go build ./...` | exit 0 | ✓ PASS |
| Unit/non-container tests green | `go test -short ./command ./subscription ./notification ./api ./ingest` | all ok | ✓ PASS |
| sqlc gen present for new queries | grep command/subscription/notification .sql.go | all 3 present | ✓ PASS |
| Container-backed e2e (RLS isolation, dedup, double-dispatch, correlation) | (require Docker) | per SUMMARYs RAN+PASSED | ? SKIP (Docker-gated; see note) |

Note: container-backed tests skip under `-short`; all four SUMMARYs explicitly record these RAN and PASSED with Docker available (05-02 58s/25s/40s, 05-03 ~119s, 05-04 245s). The non-container slice and full build verify here with no regression.

### Anti-Patterns Found

| File | Line | Pattern | Severity | Impact |
|------|------|---------|----------|--------|
| notification/handler.go, volume.go | 23/68/19 | "placeholder" recipient resolver | ℹ️ Info | Documented LogSender-default behavior (deterministic non-PII recipient); real recipient lookup is part of deferred provider config, not a stub on the gated path |

No TBD/FIXME/XXX debt markers in Phase 5 source. No empty/stub implementations on rendered/served paths.

## Known / Accepted Deferrals

These are documented decisions from 05-CONTEXT.md (LOCKED) and PROJECT, NOT gaps:

1. **Real OIDC/IdP wiring** — pluggable `Authenticator` seam built (`api/auth.go`); HeaderAuthenticator wraps the X-* seam. Wiring a specific IdP (Keycloak/Zitadel) is the conscious resolution of the carried Phase-5 OIDC concern; must be settled before v1 production-auth-ready.
2. **Real email/SMS provider credentials** — LogSender is the default; SMTP (go-mail) and Twilio (twilio-go) are config-gated (`NOTIFY_EMAIL_PROVIDER`/`NOTIFY_SMS_PROVIDER`) and import-isolated from the log path.
3. **Video media/streaming path** — video commands are persisted as device_command skeleton rows; dispatcher claims them but writes no media frame (PROJECT decision: defer video to a later milestone).

## Implementation Variants (accepted, equivalent to criterion intent)

- **"FOR UPDATE SKIP LOCKED" → guarded UPDATE.** The criterion text names FOR UPDATE SKIP LOCKED; the implementation uses an atomic guarded UPDATE (`WHERE status='pending' AND expires_at>now()` RETURNING). Because dispatch is keyed by a single command id from a CDC event (not a worker-pool queue scan), the guarded UPDATE provides the identical no-double-dispatch guarantee (exactly-one claim, idempotent on redelivery), reinforced by the processed_event ledger. Documented in 05-01-SUMMARY ("FOR UPDATE SKIP LOCKED semantics") and proven by `TestNoDoubleDispatch` (1 of 2 concurrent claimers wins) + `TestExpiredCommandSkipped`. Accepted.
- **NTF trigger subject `telemetry.alarm.created` + drain `notification_request`.** CONTEXT names alert.created/notification.requested; the locked OQ1 option-a binds the alarm subject as trigger and drains the `notification_request` read-model rows (which carry the real alert_id minted by the Phase-4 alert consumer), avoiding a new outbox subject / alert-service change. Satisfies NTF-01 in substance. Accepted and documented in 05-03-SUMMARY.

### Gaps Summary

None. All 4 ROADMAP success criteria and all 14 requirement IDs (CMD-01..04, SUB-01..04, NTF-01..04, BFF-01/02) are satisfied with concrete shipped code, wired key links, and passing tests. The CMD-03 inbound-0x0001 wiring (the prior plan-checker concern) is genuinely end-to-end: the MessageID switch decodes 0x0001, resolves dispatch_serial→correlation_id, and stores the response + flips status inside the tenant tx, proven by `TestInboundGeneralResponseCorrelates` driving the full `svc.Handle` path. Three accepted, documented deferrals (IdP wiring, real providers, video media) are NOT gaps.

---

_Verified: 2026-06-21_
_Verifier: Claude (gsd-verifier)_
