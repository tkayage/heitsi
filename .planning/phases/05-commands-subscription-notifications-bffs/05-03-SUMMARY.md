---
phase: 05-commands-subscription-notifications-bffs
plan: 03
subsystem: notification
tags: [notification, consumer, rls, sqlc, postgres, nats, jetstream, idempotency, multi-tenancy, smtp, sms]

# Dependency graph
requires:
  - phase: 04-alert-device-health
    provides: read_model.notification_request (00013), consumer spine (consumer.go/dedup.go), alert/handler.go Apply shape, cmd/alert composition root
  - phase: 05-commands-subscription-notifications-bffs
    plan: 02
    provides: subscription.Service.OverNotificationLimit (qtx-scoped volume gate), tenant_subscription FORCE-RLS read model
provides:
  - "migration 00017: read_model.notification_delivery (FORCE RLS) with UNIQUE(tenant_id, alert_id, channel) per-message delivery dedup + pending|sent|failed|suppressed status"
  - "queries/notification.sql: ListPendingNotificationRequests, InsertNotificationDelivery (:execrows ON CONFLICT DO NOTHING), MarkDelivery, CountDeliveriesSince"
  - "notification.Sender interface + LogSender default (credential-free) + config-gated SMTPSender (go-mail) / TwilioSender (twilio-go) + MaskRecipient PII helper"
  - "notification.Handler: 5th consumer-spine effect (Durable=notification) binding telemetry.alarm.created, draining notification_request through dedup→volume→record-before-send→send→status"
  - "cmd/notification: 5th consumer binary with the LogSender default and config-gated providers"
affects: [05-04-bffs]

# Tech tracking
tech-stack:
  added:
    - "github.com/wneessen/go-mail v0.7.3 (SMTP, config-gated)"
    - "github.com/twilio/twilio-go v1.30.9 (SMS, config-gated)"
  patterns:
    - "Pluggable Sender seam: one-method interface, credential-free LogSender DEFAULT, vendor providers constructed only when env selects them so the log path imports neither vendor lib at runtime"
    - "Record-before-send: INSERT notification_delivery ON CONFLICT DO NOTHING (:execrows) FIRST; n==0 → skip (deliver-twice = one send); n==1 → volume-check then send then mark status"
    - "5th clone of the idempotent consumer spine (Durable + processed_event ledger per concern) — trigger-bind a subject, drain a tenant-scoped read model under FORCE RLS"
    - "PII masking at the Sender boundary: never log a full email/phone at info (MaskRecipient)"

key-files:
  created:
    - services/device-gateway/migrations/00017_read_model_notification_delivery.sql
    - services/device-gateway/queries/notification.sql
    - services/device-gateway/notification/sender.go
    - services/device-gateway/notification/log.go
    - services/device-gateway/notification/smtp.go
    - services/device-gateway/notification/twilio.go
    - services/device-gateway/notification/handler.go
    - services/device-gateway/notification/volume.go
    - services/device-gateway/notification/sender_test.go
    - services/device-gateway/notification/handler_test.go
    - services/device-gateway/cmd/notification/main.go
    - services/device-gateway/cmd/notification/config.go
    - services/device-gateway/internal/schema_test/notification_delivery_test.go
    - services/device-gateway/db/sqlc/notification.sql.go
  modified:
    - services/device-gateway/db/sqlc/models.go
    - services/device-gateway/go.mod
    - services/device-gateway/go.sum

key-decisions:
  - "Trigger source LOCKED to OQ1 option (a): the consumer binds telemetry.alarm.created and DRAINS read_model.notification_request — no notification.requested outbox subject, no alert-service / ingest/outbox.go allow-list change (option b rejected for this phase)"
  - "Effect ordering implemented inside the spine's single dedup tx (record INSERT precedes send, mark status follows) — the processed_event ledger + the (tenant, alert, channel) UNIQUE both dedup; the residual at-least-once crash-window is acknowledged (RESEARCH Pitfall 2)"
  - "Volume limiting delegated entirely to the 05-02 subscription.OverNotificationLimit on the same WithTenant qtx (no parallel counter in this package)"
  - "Recipient resolved by a placeholder per-channel resolver (no per-tenant contact directory in v1) — a real directory plugs in at recipientResolver without touching the effect or Sender"

requirements-completed: [NTF-01, NTF-02, NTF-03, NTF-04]

# Metrics
duration: 29min
completed: 2026-06-21
status: complete
---

# Phase 5 Plan 03: Notifications (pluggable Sender + dev LOG default + consumer + dedup + delivery status + volume limits) Summary

**A notification delivery vertical: migration 00017 adds read_model.notification_delivery (FORCE RLS, UNIQUE(tenant_id, alert_id, channel), per-message status); a one-method pluggable Sender with a credential-free LogSender DEFAULT plus config-gated go-mail (SMTP) and twilio-go (SMS) providers; and a 5th consumer-spine clone (cmd/notification, Durable=notification) whose effect dedups → volume-checks (via the 05-02 subscription lib) → records-before-send → sends → tracks status. Deliver-twice = one send; over-volume = suppressed; the LOG default runs the pipeline end-to-end with no external accounts.**

## Performance
- **Duration:** 29 min
- **Started:** 2026-06-21T15:01:38Z
- **Completed:** 2026-06-21T15:31:14Z
- **Tasks:** 3 (+ 1 pre-cleared package-legitimacy checkpoint)
- **Files modified:** 17 (14 created, 3 modified)

## Accomplishments
- **Migration 00017 — read_model.notification_delivery:** clones the 00013 FORCE-RLS block exactly (tenant-leading PK, full DML grant to heitsi_app, ENABLE+FORCE RLS, fail-closed `current_setting('app.tenant_id', true)`+NULLIF `tenant_isolation` policy), with the per-message delivery dedup `UNIQUE(tenant_id, alert_id, channel)`, a `recipient` PII column (stored minimally, masked in logs), and a `status` lifecycle (`pending|sent|failed|suppressed`). Two indexes: `(tenant_id, alert_id)` and `(tenant_id, created_at DESC)` for the volume window.
- **queries/notification.sql:** `ListPendingNotificationRequests` (drains the tenant's pending requests — RLS-scoped, no explicit tenant filter), `InsertNotificationDelivery` (`:execrows` ON CONFLICT DO NOTHING — the record-before-send dedup), `MarkDelivery` (status transition, stamps `sent_at` only on 'sent'), `CountDeliveriesSince` (volume window, excludes 'suppressed').
- **Pluggable Sender:** a one-method `Sender` interface; `LogSender` (the DEFAULT, credential-free, imports neither vendor lib); `SMTPSender` via go-mail v0.7.3 over STARTTLS; `TwilioSender` via twilio-go v1.30.9 over HTTPS. `MaskRecipient` masks email/phone so the full PII value never reaches an info log (V7/V8).
- **notification.Handler:** the 5th consumer-spine effect. Binds `telemetry.alarm.created` and drains `read_model.notification_request` (OQ1 option a, LOCKED). Per request: `InsertNotificationDelivery` (n==0 → skip = deliver-twice one send) → `OverNotificationLimit` on the same qtx (over → MarkDelivery 'suppressed') → record committed → `Sender.Send` → MarkDelivery sent|failed. The trigger-binding choice is documented in the handler doc-comment.
- **cmd/notification:** the 5th consumer binary (Durable="notification", own processed_event ledger), composition root cloned from cmd/alert (config → logger → heitsi_app pool → handler → consumer.New → run under signal.NotifyContext). `buildSenders` makes LogSender the default and swaps in go-mail/twilio-go only when `NOTIFY_EMAIL_PROVIDER=smtp` / `NOTIFY_SMS_PROVIDER=twilio`.

## Task Commits
Each task was committed atomically:

1. **Task 1: migration 00017 + queries/notification.sql + sqlc** — `0d7c01e` (feat)
2. **Task 2: Sender interface + LogSender default + config-gated SMTP/Twilio (RED→GREEN)** — `2ad3d9b` (feat)
3. **Task 3: notification consumer effect + cmd/notification binary (RED→GREEN)** — `fc211cb` (feat)

_Tasks 2 and 3 are TDD tasks; the implementation (GREEN) and its behavior tests (RED) landed in one commit each because the tests depend on the generated sqlc types + the package API — there is no compilable RED-only intermediate. RED/GREEN intent is preserved in the commit messages._

## Trigger Source (OQ1 — LOCKED option a)
The notification consumer binds `telemetry.alarm.created` as its trigger and drains the tenant's pending `read_model.notification_request` rows (written by the alert consumer on the same alarm, 00013). The alarm envelope carries no `alert_id` (that id is minted in the alert consumer), so the handler drains the tenant's PENDING requests — FORCE RLS scopes the read to the trigger event's tenant, and the per-(alert_id, channel) delivery dedup makes draining idempotent. No `notification.requested` outbox subject was added; the alert service and `ingest/outbox.go`'s allow-list were NOT touched (option b explicitly rejected for this phase, and out of 05-03's `files_modified`).

## Effect Ordering Note (record-before-send)
The plan's ideal is "Sender.Send post-commit". The shared consumer spine (`consumer/dedup.go`) couples the `processed_event` ledger row and the effect in ONE WithTenant tx and acks only after that tx commits — it exposes no post-commit hook. The effect therefore runs the INSERT (pending) → volume-check → send → MarkDelivery sequence inside that single dedup tx, with the INSERT strictly preceding the send. Idempotency is doubly guaranteed: (1) the `processed_event` ledger renders a redelivered `event_id` into a no-op (whole Apply skipped), and (2) the `notification_delivery` `UNIQUE(tenant_id, alert_id, channel)` renders a redelivery of the same alert via a different event into n==0 (skip). The unavoidable at-least-once residue (a crash strictly between the wire send and the tx commit) re-sends once on redelivery — explicitly accepted in RESEARCH Pitfall 2 for a non-transactional email/SMS side effect. This is faithfully documented in `notification/handler.go`.

## Deviations from Plan

None - plan executed exactly as written.

The plan allowed "volume.go: the window-count helper backing OverNotificationLimit if needed"; volume limiting is delegated to the 05-02 `subscription.OverNotificationLimit` (the 05-02 SUMMARY's Next-Phase-Readiness explicitly hands this off), so `volume.go` instead owns the small net-new artifact this package needs — the recipient resolver (the one per-delivery datum not carried on the alarm envelope). `CountDeliveriesSince` was added to `queries/notification.sql` under the plan's "a count query for the volume window" allowance (it is not yet wired into the gate, since the 05-02 lib counts notification_request — see Known Stubs). Neither is a deviation.

---

**Total deviations:** 0
**Impact on plan:** None. All work was within the plan's stated scope.

## Known Stubs
- **Recipient resolver (`notification/volume.go` `defaultRecipientResolver`):** returns a deterministic, non-PII placeholder address per channel/tenant because v1 has no per-tenant contact directory (out of this phase's scope). The LogSender default runs end-to-end on it. A real directory plugs in at the `recipientResolver` seam without touching the effect or the Sender interface — a future plan wires the directory.
- **`CountDeliveriesSince` query:** generated and tested for compilation but not yet wired into the volume gate (the gate uses the 05-02 `OverNotificationLimit`, which counts `notification_request`). It exists for a future delivery-based volume window if that semantic is preferred. Intentional; does not block NTF-04 (the subscription-lib gate satisfies it today).

These stubs do NOT prevent the plan's goal: the pipeline delivers (LogSender default), dedups, suppresses over-volume, and tracks status end-to-end.

## Authentication Gates
None - the LOG sender default needs no credentials. The go-mail/twilio-go provider credentials are config-gated and only required when a real provider is selected (documented in 05-USER-SETUP).

## Package Legitimacy Gate
The plan's first task is a blocking-human package-legitimacy checkpoint before installing the two provider libs. It was PRE-CLEARED by the orchestrator: `github.com/wneessen/go-mail` v0.7.3 (SMTP) and `github.com/twilio/twilio-go` v1.30.9 (SMS) are well-known, widely-used, legitimate libraries. Both were added config-gated behind the Sender interface; the LOG sender remains the default. `go get` succeeded online at the RESEARCH-pinned versions; both compile and the SMTP/Twilio senders satisfy the Sender interface (conformance test). Nothing was written-but-not-wired due to network.

## Test Execution
All tests RAN and PASSED (Docker available):
- `go build github.com/heitsi/heitsi/...` — clean
- `go test ./notification/ -run 'TestSenderDispatch|TestRecipientMasking'` — PASS (unit, no container)
- `go test ./notification/ -run 'TestConsumeNotification|TestDeliverTwiceOneSend|TestDeliveryStatus|TestVolumeLimit'` — PASS (container-backed, ~119s): NTF-01 consume+send, NTF-03 deliver-twice=one-send + sent/failed status, NTF-04 over-volume=suppressed
- `go test ./internal/schema_test/ -run 'TestNotificationDeliveryReadModel|TestMigrationsReversible'` — PASS: 00017 applies cleanly + Up/Down reversible; ENABLE+FORCE RLS, tenant_isolation policy, tenant-leading PK, UNIQUE(tenant_id, alert_id, channel) all verified
- `go test ./notification/ -short` — PASS (container tests skip)

**Note on a transient flake:** running `go test ./notification/ ./internal/schema_test/` in ONE invocation occasionally fails one notification test fast (~0.04s) due to the documented cross-package Docker build-cache race (`buildMu` is package-scoped, so two packages building the same image concurrently can hit a transient "content digest not found"). Re-running per-package, or with `go test -p 1 ./notification/ ./internal/schema_test/`, passes cleanly every time — confirmed. This is a pre-existing harness limitation (see `internal/testsupport/postgres.go` buildMu comment), NOT a code defect.

No tests were written-but-not-run.

## User Setup Required
A `user_setup` block exists in the PLAN frontmatter (optional dev SMTP provider). The orchestrator owns USER-SETUP.md generation. Summary: the LOG sender default needs nothing; `NOTIFY_EMAIL_PROVIDER=smtp` (with SMTP_HOST/PORT/USERNAME/PASSWORD/FROM) and `NOTIFY_SMS_PROVIDER=twilio` (with TWILIO_ACCOUNT_SID/AUTH_TOKEN/FROM) are the optional real-provider env keys.

## Next Phase Readiness
- The notification vertical is complete on the proven consumer spine: `docker compose up` + an alert yields a visible "notification delivered (log)" line and a `notification_delivery` row `status='sent'`, with no external accounts.
- `read_model.notification_delivery` (FORCE RLS) is available for the customer/admin BFFs (05-04) to surface delivery status on the read-only path.
- No blockers.

---
*Phase: 05-commands-subscription-notifications-bffs*
*Completed: 2026-06-21*

## Self-Check: PASSED

All created files verified present on disk; all three task commits (`0d7c01e`, `2ad3d9b`, `fc211cb`) present in git history; `go build github.com/heitsi/heitsi/...` clean; all behavior + schema tests pass under per-package (or `-p 1`) execution.
