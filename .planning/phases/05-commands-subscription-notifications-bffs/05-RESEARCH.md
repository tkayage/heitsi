# Phase 5: Commands + Subscription + Notifications + BFFs - Research

**Researched:** 2026-06-21
**Domain:** Outbound command dispatch over CDC/NATS, subscription entitlements, pluggable notification delivery (email/SMS), tenant-aware read-model BFFs with pluggable auth
**Confidence:** HIGH (the spine — consumer, outbox, RLS read-model, BFF, auth seam — is all proven and in-repo; only the new notification provider libs are MEDIUM)

<user_constraints>
## User Constraints (from CONTEXT.md)

### Locked Decisions

**Command Dispatch & Video Skeleton (CMD-01..04)**
- Outbound command persisted to `device_command` BEFORE dispatch; delivered CDC-driven (reuse the Phase-3 outbox→NATS spine). A dispatcher claims rows with `FOR UPDATE SKIP LOCKED` + `expires_at` so there is no double-dispatch.
- Response stored and correlated to the originating command via `correlation_id`.
- Video commands (start/stop/playback/download) are written as SKELETON rows only — no media/streaming path (defer video to a later milestone).
- Dispatcher lives in a new `cmd/command-dispatcher` consumer on the same backbone (same durable-pull + WithTenant pattern as Phase-4 consumers).

**Subscription Entitlements (SUB-01..04)**
- Plans carry feature entitlements (`gps_tracking`, `ai_alerts`, `notifications`, `video`, `api_access`) and limits (`max_vehicles`, `max_devices`, `retention_days`, notification volume).
- An entitlement-check API (served from read models) is consumed by other services and the BFFs at request time to gate features/limits.
- Subscription state lives in `read_model` tables under ENABLE+FORCE RLS (00006 pattern).
- Seed a default plan set (Basic/Pro/Enterprise) via a migration for dev.

**Notification Delivery (NTF-01..04)**
- Pluggable `Sender` interface. The DEFAULT provider is a dev `log` sender so the pipeline works end-to-end with NO external accounts. Real providers are config-driven.
- Email: SMTP-based sender (works against Mailpit/MailHog in dev); real SMTP/SendGrid/SES selected by config. SMS: pluggable with a dev stub/log default; Twilio is the documented real option.
- Notification service consumes `alert.created` / `notification.requested`, delivers per channel, tracks per-message delivery status, DEDUPS on `(alert_id, channel)`, and applies the subscription's notification volume limit.

**BFF Auth (OIDC) & RBAC (BFF-01, BFF-02)**
- Keep the Phase-0 header seam (`X-Tenant-ID` / `X-Role`) but place it BEHIND a pluggable `Authenticator` (OIDC-verifier) interface, so a real IdP (Keycloak/Zitadel) drops in later WITHOUT touching the BFF/RBAC code. **Wiring a specific IdP is DEFERRED** — must be settled before v1 is declared production-auth-ready.
- Three BFFs as separate `cmd/{admin,customer,mobile}-bff` entrypoints sharing a read-model API package.
- `RequireRole` enforced on every route; BFFs read from READ MODELS ONLY (never raw gateway tables). `WithTenant` + RLS on every request.

### Claude's Discretion
- Concrete column/index layout for command/subscription/notification read-model tables (tenant_id-leading per TEN-02), migration numbering (continues after 00015).
- Whether the entitlement-check is a Go library shared via go.work + a thin HTTP endpoint, or HTTP-only — pick the lower-friction option consistent with the service template.
- Exact default plan tiers/limits and the dev SMTP/log sender details.
- Whether command dispatch reuses the existing outbox table or a dedicated command outbox.

### Deferred Ideas (OUT OF SCOPE)
- Real video/media streaming (deferred milestone) — only `device_command` skeleton rows.
- Wiring a specific OIDC IdP (pluggable seam built; concrete IdP deferred).
- AI alarm ingestion (ALR-06, still deferred from Phase 4).
- WhatsApp/voice/Telegram notifications (email/SMS only).
- Per-tenant notification-rule DSL (fixed severity→channel map only).
</user_constraints>

<phase_requirements>
## Phase Requirements

| ID | Description | Research Support |
|----|-------------|------------------|
| CMD-01 | Outbound commands persisted to `device_command` before dispatch | `gateway.device_command` table exists (00004) with status/expires_at/correlation_id; write API + outbox row in one tx (Pattern: Command Write→Outbox) |
| CMD-02 | Gateway dispatches persisted commands to the target device | command-dispatcher consumer in the GATEWAY process claims `device.command.created` rows with `FOR UPDATE SKIP LOCKED`, writes the encoded JT808 frame to the `session.Registry` net.Conn (Pattern: Dispatch Claim) |
| CMD-03 | Responses stored and correlated to originating command | device response frame → `device_command_response` row with `command_id` (== `correlation_id`); gateway ingest path normalizes the response (Pattern: Response Correlation) |
| CMD-04 | Video commands written to `device_command` as a skeleton, no media path | video command_type values written as `device_command` rows; dispatcher recognizes them but the media/stream path is a no-op stub (skeleton) |
| SUB-01 | Plans with per-plan feature entitlements + limits | `read_model.subscription_plan` + `read_model.tenant_subscription` tables; entitlements/limits as columns or jsonb (Pattern: Entitlement Read Model) |
| SUB-02 | Enforce feature access | entitlement-check returns allowed features; BFFs/services gate on it |
| SUB-03 | Enforce limits (max_vehicles/devices, retention_days, notification volume) | limit columns on plan; volume limit consumed by Notification consumer |
| SUB-04 | Entitlement-check API consumed by other services and BFFs | shared Go lib (`subscription` pkg) + thin HTTP endpoint on a BFF/subscription binary (Pattern: Entitlement Check) |
| NTF-01 | Consume `alert.created` / `notification.requested` | 5th clone of consumer spine bound to `telemetry.alarm.created`/a notification subject; drains `read_model.notification_request` |
| NTF-02 | Deliver email and SMS | pluggable `Sender` interface; log default, SMTP (go-mail) + Twilio real providers |
| NTF-03 | Track per-message delivery status | `read_model.notification_delivery` table (pending→sent→failed) |
| NTF-04 | Apply subscription notification volume limits | per-tenant per-window counter checked against plan limit before send |
| BFF-01 | Admin/Customer/Mobile BFFs read from read models only | clone `cmd/bff`; 3 entrypoints sharing the `api` read-model package; never touch `gateway.*` |
| BFF-02 | BFFs enforce tenant context + RBAC every request | `TenantContext` + `RequireRole` middleware (exists) wrapped behind `Authenticator` interface; `WithTenant` + RLS on every read |
</phase_requirements>

## Summary

Phase 5 is overwhelmingly a **clone-and-extend** phase, not a greenfield one. Every hard mechanism this phase needs is already proven and merged in the `device-gateway` module: the durable-pull idempotent consumer spine (`consumer/consumer.go` + `consumer/dedup.go`), the transactional outbox→Debezium→NATS path (`ingest/outbox.go`, migration 00009), the FORCE-RLS read-model migration pattern (00006/00010/00013), the read-only BFF binary (`cmd/bff/main.go`), the `TenantContext`/`RequireRole`/`TenantFromContext` auth seam (`api/middleware.go`), and the per-pod device socket `session.Registry` + durable `gateway_instance_id`. The `device_command`/`device_command_response` tables (00004) and the `device.command.created`/`device.command.response.created` subjects (`ingest/outbox.go`) already exist, as does `read_model.notification_request` with a `UNIQUE(tenant_id, alert_id, channel)` dedup constraint and a fixed severity→channel rule map (`alert/notification.go`).

The single genuinely new architectural fact: **the command-dispatcher must run inside the gateway process** (or as a goroutine in the gateway binary), because only that process holds the live device `net.Conn` in its per-pod `session.Registry`. A standalone `cmd/command-dispatcher` (per CONTEXT) is correct only if it runs co-located with the socket-owning gateway replica and consults `gateway_instance_id` to decide whether it owns the socket. The `FOR UPDATE SKIP LOCKED` claim is a claim against `gateway.device_command` rows (not the outbox) so two gateway replicas never both write the same command to the wire. This is the one design decision the planner must lock with the user (single-replica dev assumption vs. instance-routed dispatch).

**Primary recommendation:** Cut four vertical slices in this order — (1) Commands (write API → outbox → in-gateway dispatcher with SKIP-LOCKED claim → response correlation, video skeleton), (2) Subscription (read-model + entitlement-check shared lib + thin HTTP), (3) Notifications (5th consumer clone + pluggable Sender with log default, SMTP/Twilio config-driven, delivery-status + volume limit), (4) BFFs (3 cmd entrypoints behind a pluggable `Authenticator`). Reuse `go-mail v0.7.3` for SMTP, `twilio-go v1.30.9` for SMS, both behind the `Sender` interface so the log default needs zero credentials.

## Architectural Responsibility Map

| Capability | Primary Tier | Secondary Tier | Rationale |
|------------|-------------|----------------|-----------|
| Persist outbound command | API / Backend (gateway write API) | Database (`gateway.device_command`) | CMD-01: command durably stored before any dispatch; one tx writes command row + outbox row |
| Dispatch command to device | API / Backend (in-gateway dispatcher) | — | Only the gateway process holds the live device socket (`session.Registry`); dispatch cannot live in a detached service |
| Claim command for dispatch | Database (`FOR UPDATE SKIP LOCKED`) | API/Backend | DB row-lock is the only contention-free no-double-dispatch primitive across replicas |
| Command response correlation | API/Backend (gateway ingest) | Database (`device_command_response`) | Response frame arrives on the device socket → normalized like other inbound frames → correlated by `command_id` |
| Subscription entitlement store | Database (`read_model` RLS) | — | Read-model under FORCE RLS; tenant-scoped |
| Entitlement check | API/Backend (shared Go lib + HTTP) | Database | Other services link the lib; external callers (future) use HTTP |
| Notification delivery | API/Backend (consumer + Sender) | External (SMTP/Twilio) | At-least-once consumer + idempotent send-tracking; provider is pluggable |
| Delivery-status tracking | Database (`notification_delivery`) | API/Backend | Per-message status row updated by the consumer |
| BFF read APIs | API/Backend (3 BFF binaries) | Database (read models, RLS) | Read-model-only; tenant + RBAC on every request |
| BFF authentication | API/Backend (`Authenticator` interface) | — | Header seam now; OIDC verifier drops in behind the same interface later |

## Standard Stack

### Core (all already in `go.mod` — verified)
| Library | Version | Purpose | Why Standard |
|---------|---------|---------|--------------|
| Go | 1.26.4 | Language/toolchain | `go.work` workspace; `go version` confirmed `[VERIFIED: go version → go1.26.4]` |
| github.com/go-chi/chi/v5 | v5.3.0 | HTTP routing for BFFs | Existing BFF/gateway router `[VERIFIED: go.mod]` |
| github.com/jackc/pgx/v5 | v5.9.2 | Postgres driver + pool | The driver; `FOR UPDATE SKIP LOCKED` is plain SQL through sqlc `[VERIFIED: go.mod]` |
| sqlc | v1.31.x (gen) / config `sql_package: pgx/v5` | Typed SQL | Existing `sqlc.yaml`; new queries go under `queries/` `[VERIFIED: sqlc.yaml]` |
| github.com/pressly/goose/v3 | v3.27.1 | Migrations | Continue after 00015 `[VERIFIED: go.mod]` |
| github.com/nats-io/nats.go | v1.52.0 (jetstream subpkg) | Durable pull consumers | Consumer spine uses the modern `jetstream` package `[VERIFIED: go.mod + consumer.go]` |
| github.com/caarlos0/env/v11 | v11.4.1 | Env config | Every `cmd/*/config.go` `[VERIFIED: go.mod]` |
| github.com/google/uuid | v1.6.0 | UUIDv7 PKs / correlation_id | `uuid.NewV7()` used throughout `[VERIFIED: go.mod]` |
| log/slog | stdlib | Structured logs + correlation IDs | `packages/shared-logger` `[VERIFIED: codebase]` |

### Supporting (NEW for this phase — Notification delivery only)
| Library | Version | Purpose | When to Use |
|---------|---------|---------|-------------|
| github.com/wneessen/go-mail | v0.7.3 | SMTP email sender | The SMTP real provider behind the `Sender` interface; works against Mailpit in dev. `net/smtp` is frozen (no new features) and lacks MIME/attachment ergonomics `[CITED: pkg.go.dev/net/smtp "frozen"; mailtrap/mailersend 2025 comparisons]` |
| github.com/twilio/twilio-go | v1.30.9 | SMS sender (real) | The documented Twilio SMS provider behind the `Sender` interface; only loaded when SMS provider=twilio `[VERIFIED: go list -m -versions]` |

### Supporting (test-only)
| Library | Version | Purpose | When to Use |
|---------|---------|---------|-------------|
| github.com/testcontainers/testcontainers-go | v0.43.0 | Postgres + NATS containers | Integration tests for SKIP-LOCKED claim, dedup, RLS `[VERIFIED: go.mod]` |
| .../modules/postgres, .../modules/nats | v0.43.0 | PG/NATS modules | Already used by existing integration tests `[VERIFIED: go.mod]` |
| github.com/stretchr/testify | v1.11.1 | Assertions | Existing test convention `[VERIFIED: go.mod]` |
| axllent/mailpit (Docker image) | latest | Dev SMTP catcher | Optional dev compose service so the SMTP sender has a target; the LOG sender needs nothing. MailHog is unmaintained — Mailpit is its active successor `[ASSUMED]` |

### Alternatives Considered
| Instead of | Could Use | Tradeoff |
|------------|-----------|----------|
| go-mail (SMTP) | stdlib net/smtp | net/smtp is frozen/feature-complete-only; fine for a *minimal* log-equivalent but lacks MIME/timeout ergonomics. go-mail is the maintained 2025 default. For the LOG default sender, no SMTP lib is loaded at all. |
| twilio-go (SMS) | raw HTTP POST to Twilio REST | Hand-rolling the REST call avoids a dep but reimplements retries/error shapes; twilio-go is the vendor SDK. SMS real provider is optional (log/stub default), so the dep is config-gated. |
| Shared Go entitlement lib (go.work) | HTTP-only entitlement check | A shared `subscription` package linked by Notification/BFFs avoids a network hop on the hot path and keeps tenant context compile-checked; a thin HTTP endpoint is added for future external callers (SUB-04 says "consumed by other services AND BFFs"). RECOMMENDED: lib + thin HTTP, since all consumers are in-module today. |
| Dedicated command outbox table | Reuse `gateway.outbox_event` | The shared outbox already carries an arbitrary `subject`; commands use `device.command.created` (already an allow-listed subject). Reuse it — no new Debezium table to add to the publication, no new SMT routing. RECOMMENDED: reuse `outbox_event`. |

**Installation:**
```bash
cd services/device-gateway
go get github.com/wneessen/go-mail@v0.7.3
go get github.com/twilio/twilio-go@v1.30.9
# go-mail and twilio-go are only imported by the notification package; the LOG
# sender (default) imports neither.
```

**Version verification (run during planning to reconfirm — versions drift):**
```bash
go list -m -versions github.com/wneessen/go-mail   # confirm v0.7.3 latest
go list -m -versions github.com/twilio/twilio-go   # confirm v1.30.9 latest
```

## Package Legitimacy Audit

| Package | Registry | Age | Downloads | Source Repo | Verdict | Disposition |
|---------|----------|-----|-----------|-------------|---------|-------------|
| github.com/wneessen/go-mail | Go modules (proxy.golang.org) | ~4 yrs (v0.1.0 → v0.7.3) | widely used, ~3k+ GitHub stars | github.com/wneessen/go-mail | OK | Approved — verify import path during planning |
| github.com/twilio/twilio-go | Go modules | ~5 yrs (v0.0.1 → v1.30.9, v1.0.0 GA) | vendor-official SDK | github.com/twilio/twilio-go | OK | Approved — vendor-published |

**Packages removed due to [SLOP] verdict:** none
**Packages flagged as suspicious [SUS]:** none

*Both packages were discovered via WebSearch / training knowledge; their version lists were confirmed via `go list -m -versions` (registry existence). The exact import paths and that go-mail is the current maintained choice are `[CITED]` from 2025 comparison articles, not from official Go docs — the planner should add a `checkpoint:human-verify` before the first install of each, since registry existence alone does not fully confer VERIFIED status. `go list` proxies through the public Go module proxy (no separate registry-malice signal available for Go modules the way npm audit provides).*

## Architecture Patterns

### System Architecture Diagram

```
COMMANDS slice
  Admin BFF / write API ──(1 tx)──> gateway.device_command (status='pending', expires_at, correlation_id)
                                 └─> gateway.outbox_event (subject='device.command.created')
                                          │ Debezium (WAL)
                                          ▼
                                   NATS HEITSI_EVENTS (device.command.created)
                                          │ durable pull
                                          ▼
                          command-dispatcher (IN the gateway process)
                            │  claim: UPDATE device_command SET status='dispatching'
                            │         WHERE id=$1 AND status='pending' AND expires_at>now()
                            │         ... FOR UPDATE SKIP LOCKED  (no double-dispatch)
                            │  encode JT808 frame
                            ▼
                     session.Registry.Get(device_id) -> net.Conn ──> DEVICE
                                          ▲
                     DEVICE response frame on the same socket
                                          │ gateway ingest normalize
                                          ▼
                       gateway.device_command_response (command_id == correlation_id)
                       UPDATE device_command SET status='acknowledged'

SUBSCRIPTION slice
  migration seed (Basic/Pro/Enterprise) -> read_model.subscription_plan
  tenant assignment                     -> read_model.tenant_subscription
  subscription Go pkg .Check(ctx, tenantID, feature) ── reads (WithTenant+RLS) ──> plan row
       ▲                              ▲
       │ linked by                    │ HTTP GET /entitlements (thin)
  Notification consumer          BFFs (feature gating)

NOTIFICATIONS slice
  NATS (telemetry.alarm.created / notification.requested)
       │ durable pull (5th consumer clone, "notification")
       ▼
  notification consumer (WithTenant + processed_event dedup)
    1. read read_model.notification_request (pending) for the alert
    2. volume check: subscription.Check limit vs notification_delivery count in window
    3. dedup: INSERT notification_delivery (tenant, alert_id, channel) ON CONFLICT DO NOTHING
    4. if newly inserted -> Sender.Send(channel, ...) [log | smtp(go-mail) | twilio]
    5. UPDATE notification_delivery status = sent|failed
       (Sender failure -> status='failed', Nak -> redeliver; dedup keeps send single)

BFF slice
  cmd/{admin,customer,mobile}-bff (separate binaries, shared api pkg)
    Authenticator (interface) -> HeaderAuthenticator (X-Tenant-ID/X-Role)  [OIDC verifier later]
    -> TenantContext -> RequireRole(per route) -> handler -> WithTenant -> read_model.* (FORCE RLS)
```

### Recommended Project Structure (extends existing single `device-gateway` module)
```
services/device-gateway/
├── migrations/
│   ├── 00016_read_model_subscription.sql   # subscription_plan + tenant_subscription (RLS) + seed
│   ├── 00017_read_model_notification_delivery.sql  # delivery-status + (alert_id,channel) dedup
│   └── 00018_command_dispatch_indexes.sql  # (optional) claim index on device_command(status, expires_at)
├── command/            # NEW: dispatcher effect — claim (SKIP LOCKED), encode, write to Registry conn, video skeleton
│   ├── dispatcher.go
│   ├── claim.go        # FOR UPDATE SKIP LOCKED claim query wrapper
│   └── response.go     # correlate device_command_response -> device_command
├── subscription/       # NEW: entitlement read + Check(ctx, tenantID, feature/limit) shared lib
│   └── service.go
├── notification/       # NEW: Sender interface + log/smtp/twilio impls + consumer effect + volume limit
│   ├── sender.go       # Sender interface + LogSender (default)
│   ├── smtp.go         # go-mail SMTP sender (build-time/config-gated)
│   ├── twilio.go       # twilio-go SMS sender (config-gated)
│   ├── handler.go      # consumer.ApplyFunc: dedup + volume + deliver + status
│   └── volume.go
├── api/                # EXTEND: Authenticator interface; subscription + notification + command write handlers
│   ├── auth.go         # NEW: Authenticator interface + HeaderAuthenticator wrapping the X-* seam
│   ├── command_handler.go  # NEW: POST /devices/{id}/commands (CMD-01 write)
│   └── subscription_handler.go # NEW: GET /entitlements
├── cmd/
│   ├── command-dispatcher/ # per CONTEXT — but see "Command Dispatch Locality" pitfall
│   ├── notification/   # NEW: 5th consumer clone (cmd/alert is the template)
│   ├── admin-bff/      # NEW: clone cmd/bff
│   ├── customer-bff/   # NEW: clone cmd/bff
│   └── mobile-bff/     # NEW: clone cmd/bff
└── queries/
    ├── command.sql     # claim/dispatch/response-correlate queries
    ├── subscription.sql
    └── notification.sql
```

### Pattern 1: Command Write → Outbox (CMD-01)
**What:** A write API (admin role) inserts the `device_command` row AND an `outbox_event` row in ONE `WithTenant` tx, exactly mirroring `ingest/repository.go`'s event+outbox pattern. The outbox subject is the already-reserved `device.command.created`.
**When to use:** Every outbound command, including video skeleton commands.
**Example:**
```go
// Source: in-repo pattern — ingest/outbox.go buildOutboxParams + repository.go (one WithTenant tx)
// Reuse the existing subjectCommand = "device.command.created" allow-list entry.
err := sharedconfig.WithTenant(ctx, pool, tenantID, func(tx pgx.Tx) error {
    q := sqlc.New(tx)
    cmdID, _ := uuid.NewV7()              // == correlation_id
    if err := q.InsertDeviceCommand(ctx, sqlc.InsertDeviceCommandParams{
        ID: pgUUID(cmdID), TenantID: pgUUID(tenantID), DeviceID: pgUUID(deviceID),
        CommandType: cmdType, CommandPayload: payload,
        Status: "pending", ExpiresAt: pgTs(now.Add(cmdTTL)), CorrelationID: pgUUID(cmdID),
    }); err != nil { return err }
    // outbox row carrying the device.command.created envelope (subject in allow-list)
    return q.InsertOutboxEvent(ctx, buildCommandOutboxParams(tenantID, deviceID, cmdID))
})
```

### Pattern 2: Dispatch Claim with FOR UPDATE SKIP LOCKED (CMD-02 — no double-dispatch)
**What:** The dispatcher, on receiving `device.command.created`, claims the row with a transactional `SELECT ... FOR UPDATE SKIP LOCKED` (or the equivalent guarded `UPDATE ... WHERE status='pending' AND expires_at > now()` with `:execrows`). Only one replica wins; an expired command is never dispatched.
**When to use:** Every command dispatch; the claim is the proof of "no double-dispatch."
**Example:**
```sql
-- Source: standard Postgres queue pattern; the claim runs inside WithTenant.
-- Option A (explicit lock + update):
SELECT id, device_id, command_type, command_payload
FROM gateway.device_command
WHERE tenant_id = $1 AND id = $2 AND status = 'pending' AND expires_at > now()
FOR UPDATE SKIP LOCKED;
-- if a row is returned: encode + write to socket, then
UPDATE gateway.device_command
SET status = 'dispatching', sent_at = now(), updated_at = now()
WHERE tenant_id = $1 AND id = $2;
-- Option B (single guarded UPDATE, :execrows == 1 means this replica claimed it):
UPDATE gateway.device_command
SET status = 'dispatching', sent_at = now(), updated_at = now()
WHERE tenant_id = $1 AND id = $2 AND status = 'pending' AND expires_at > now();
```
Either is idempotent across redelivery: a duplicate `device.command.created` delivery finds the row already `dispatching`/`acknowledged` (0 rows updated → no second wire write). Pair with the `processed_event` ledger (`consumer="command-dispatcher"`) like every other consumer.

### Pattern 3: Response Correlation (CMD-03)
**What:** The device's response arrives as an inbound frame on the SAME socket. The gateway's existing ingest/normalize path writes a `gateway.device_command_response` row whose `command_id` equals the original command's `correlation_id`, then updates `device_command.status`.
**When to use:** When a device acks/responds to a dispatched command.
**Note:** The JT808 general-response (0x0001) carries the serial of the platform message it answers; the dispatcher must record the device-message serial it used so the inbound response can be matched back to `correlation_id`. Verify exact 0x0001/0x8XYZ mapping against the captured MC105 frames (memory: `mc105-captured-frames`).

### Pattern 4: Pluggable Sender (NTF-02)
**What:** A `Sender` interface with a `LogSender` default (zero deps/creds), plus config-selected `SMTPSender` (go-mail) and `TwilioSender` (twilio-go). Selection is by env (`NOTIFY_EMAIL_PROVIDER=log|smtp`, `NOTIFY_SMS_PROVIDER=log|twilio`).
**Example:**
```go
// Source: in-repo interface-seam convention (cf. consumer.ApplyFunc, session optional setters)
type Sender interface {
    Send(ctx context.Context, n Notification) error // Notification carries channel, to, subject, body
}
type LogSender struct{ log *slog.Logger }            // DEFAULT — logs "notification delivered (log)"
func (s LogSender) Send(ctx context.Context, n Notification) error {
    s.log.Info("notification delivered (log)", "channel", n.Channel, "to", n.To); return nil
}
// SMTPSender (go-mail) and TwilioSender (twilio-go) implement the same interface,
// constructed only when config selects them so the LOG path needs no external creds.
```

### Pattern 5: Notification dedup + volume limit (NTF-03/NTF-04)
**What:** A `read_model.notification_delivery` row keyed `UNIQUE(tenant_id, alert_id, channel)` is INSERTed `ON CONFLICT DO NOTHING` (`:execrows`). Send happens ONLY on `n==1` (first), mirroring the `applyOnFirstDelivery` dedup seam. Status updates to `sent`/`failed` after the Sender returns. Volume limit: count `notification_delivery` rows in the window for the tenant, compare to `subscription.Check` limit; over-limit → skip send and mark `suppressed`.
**Note:** `read_model.notification_request` already has `UNIQUE(tenant_id, alert_id, channel)` (00013) — but that is the *request* dedup, not the *delivery* dedup. The new `notification_delivery` table tracks per-message send status separately so a retried send doesn't double-send (Pitfall 2).

### Pattern 6: Pluggable Authenticator (BFF-02)
**What:** An `Authenticator` interface resolves `(tenantID, role)` from a request. `HeaderAuthenticator` wraps the existing `X-Tenant-ID`/`X-Role` seam; a future `OIDCAuthenticator` (coreos/go-oidc + golang-jwt) drops in with no change to `RequireRole`/handlers. `TenantContext` middleware calls the configured `Authenticator` instead of reading headers directly.
**Example:**
```go
// Source: refactor of existing api/middleware.go TenantContext
type Authenticator interface {
    Authenticate(r *http.Request) (tenantID uuid.UUID, role string, ok bool)
}
type HeaderAuthenticator struct{} // reads X-Tenant-ID / X-Role (today's seam)
// TenantContext(auth Authenticator) returns the middleware; RequireRole unchanged.
```

### Anti-Patterns to Avoid
- **Dispatching commands from a process that doesn't own the socket.** Only the gateway replica holding the device `net.Conn` in its `session.Registry` can write to the device. A detached dispatcher must route via `gateway_instance_id` or be co-located. (See Pitfall: Command Dispatch Locality.)
- **Sending notifications before recording the delivery row.** Send-then-record loses idempotency on crash → double-send. Record (ON CONFLICT) first; send only on first-insert.
- **Reading gateway raw tables from a BFF.** BFFs are read-model-only (BFF-01). Subscription/notification/command reads for the customer/admin views must come from `read_model.*`, not `gateway.*`.
- **Session-level `SET app.tenant_id` on a pooled connection.** Always `WithTenant` (SET LOCAL inside a tx) — the existing helper. A session-scoped GUC leaks across pooled requests (threat T-00-06).
- **Per-event subject minted from device/command data.** Subjects come from the server-side allow-list in `outbox.go` only.

## Don't Hand-Roll

| Problem | Don't Build | Use Instead | Why |
|---------|-------------|-------------|-----|
| No-double-dispatch across replicas | A Go mutex / in-memory "claimed" set | `FOR UPDATE SKIP LOCKED` on `device_command` | Survives restart, works across replicas, contention-free |
| Idempotent consumer | A custom seen-set | existing `consumer.Dedup` + `read_model.processed_event` (consumer="notification"/"command-dispatcher") | Proven; one tx with the effect |
| Tenant isolation on reads | Manual `WHERE tenant_id=` in every BFF query | `WithTenant` + FORCE RLS (00006 pattern) | RLS is the backstop; existing migrations clone trivially |
| SMTP MIME/encoding | Hand-built net/smtp message | go-mail | net/smtp is frozen; MIME/timeout handled |
| SMS REST plumbing | Hand-built Twilio HTTP calls | twilio-go (config-gated) | Vendor SDK; only loaded when SMS=twilio |
| Outbox→NATS bridge | A new relay service for commands | reuse `gateway.outbox_event` + existing Debezium `device.command.created` route | Subject already allow-listed; no new Debezium table |
| Notification dedup | Custom dedup | `UNIQUE(tenant_id, alert_id, channel)` + ON CONFLICT DO NOTHING | Mirrors the proven `notification_request` constraint |
| BFF auth verification | Bespoke token parsing now | `Authenticator` interface (header seam now, OIDC later) | Defers IdP without blocking; coreos/go-oidc + golang-jwt are the documented future path |

**Key insight:** This phase's "don't hand-roll" list is dominated by *don't re-invent what Phases 0–4 already proved*. The only net-new external code is the two notification provider libs, both behind a one-method interface with a credential-free default.

## Runtime State Inventory

Phase 5 is additive feature work (new tables, new consumers, new BFF binaries), not a rename/refactor/migration. No existing stored data, live service config, OS-registered state, secrets, or build artifacts are renamed or migrated.

| Category | Items Found | Action Required |
|----------|-------------|------------------|
| Stored data | None — new `read_model` tables only; no existing rows mutated | none |
| Live service config | NATS stream `HEITSI_EVENTS` already binds `device.>` and `telemetry.>` (compose + `broker.EnsureStream`) — the new `device.command.created`/`notification.requested` subjects are ALREADY captured by the existing `device.>`/`telemetry.>` wildcards; no stream change | verify wildcard coverage; likely no change |
| OS-registered state | None | none |
| Secrets/env vars | NEW env vars only (`NOTIFY_*_PROVIDER`, SMTP host/creds, `TWILIO_*`); no existing var renamed. Real SMTP/Twilio creds must be secret-managed before non-dev (mirrors the Debezium-role IN-04 note) | add new env keys; LOG default needs none |
| Build artifacts | New `cmd/*` binaries; existing binaries unaffected | new Docker build targets |

**Nothing found in category:** Confirmed — no rename/migration surface. The one thing to verify (not migrate): that the existing `HEITSI_EVENTS` stream's `device.>`/`telemetry.>` subject filters already cover the new command/notification subjects (they do, per `provision-stream` in compose).

## Common Pitfalls

### Pitfall 1: Command Dispatch Locality (the one genuinely new risk)
**What goes wrong:** A `cmd/command-dispatcher` run as a standalone process (as CONTEXT's wording suggests) cannot reach the device — the live `net.Conn` lives in the gateway replica's process-local `session.Registry`, never persisted.
**Why it happens:** The Phase-4 consumers (tracking/alert/device-health) only WRITE to the DB, so they run detached. Command dispatch must WRITE TO THE DEVICE SOCKET, which is process-local.
**How to avoid:** Run the dispatcher as a goroutine inside the gateway binary (alongside the TCP server), OR route by `gateway_instance_id`: the dispatcher looks up the owning replica from `device_connection_session.gateway_instance_id` and only dispatches if it is that replica (others SKIP-LOCK-skip and Nak/redeliver until the owner claims). For dev (single gateway replica) the simplest correct form is in-gateway goroutine.
**Warning signs:** A dispatcher that imports `consumer` but not `session.Registry`/`tcp` — it has no socket to write to. A command stuck `dispatching` with no device write.
**Planner action:** Lock the locality decision with the user — in-gateway goroutine (dev-simple, correct for ≤1 gateway replica) vs. instance-routed standalone (multi-replica-correct, more code). This is the single highest-leverage design choice in the phase.

### Pitfall 2: Notification double-send under at-least-once
**What goes wrong:** JetStream redelivers; if `Sender.Send` ran before the delivery row was committed, a crash between send and commit double-sends on redelivery.
**Why it happens:** At-least-once delivery + an external side effect (email/SMS) that is not transactional with the DB.
**How to avoid:** INSERT `notification_delivery` (ON CONFLICT DO NOTHING) FIRST, in the WithTenant tx; commit; THEN send; THEN UPDATE status. On redelivery the INSERT returns 0 rows → skip send. Accept that a crash *after* commit but *before* send leaves a `pending` row a sweep/retry re-sends once (at-least-once on the wire is unavoidable for email/SMS; dedup makes it at-most-once-per-(alert,channel) in steady state).
**Warning signs:** Two emails for one alert; `notification_delivery` rows with status still `pending` long after the alert.

### Pitfall 3: Acking before the effect commits
**What goes wrong:** Lost effect on crash.
**How to avoid:** Reuse `consumer.Consumer.handle` exactly — it acks ONLY after `Dedup` returns nil. Do NOT bypass the spine.

### Pitfall 4: RLS bypass on BFF reads (owner role)
**What goes wrong:** A BFF connecting as the table-owner role silently bypasses ENABLE RLS.
**How to avoid:** BFFs connect as the non-owner `heitsi_app` role; new read-model tables get ENABLE **and FORCE** RLS (clone 00006/00013 exactly). FORCE polices even the owner.
**Warning signs:** A two-tenant isolation test passing without WithTenant — means RLS isn't policing.

### Pitfall 5: Entitlement-check staleness / caching
**What goes wrong:** Caching entitlements in-process makes a plan downgrade take effect late; not caching adds a read to every gated request.
**How to avoid:** For v1, read the entitlement per request inside the existing WithTenant tx (no cache) — volumes are low and the read is a single tenant-scoped PK lookup. If a cache is later needed, key it by `(tenant_id)` with a short TTL and document the staleness window. Do NOT cache across tenants in one map without tenant-keying (cross-tenant leak risk).
**Warning signs:** Entitlement decisions that don't change after a plan update; a global cache map without tenant in the key.

### Pitfall 6: Expired commands dispatched late
**What goes wrong:** A command whose `expires_at` passed while queued gets dispatched.
**How to avoid:** The claim query's `AND expires_at > now()` predicate (Pattern 2) — an expired row claims 0 rows; mark it `expired` via a sweep or on the failed claim.

## Code Examples

### Notification consumer effect (dedup → volume → send → status)
```go
// Source: clone of alert/handler.go + consumer.applyOnFirstDelivery dedup seam
func (h *Handler) Apply(ctx context.Context, qtx *sqlc.Queries, env events.Envelope) error {
    reqs, err := qtx.ListPendingNotificationRequests(ctx, /* alert_id from env */)
    if err != nil { return err }
    for _, req := range reqs {
        // 1. dedup delivery (ON CONFLICT DO NOTHING, :execrows)
        n, err := qtx.InsertNotificationDelivery(ctx, deliveryParams(env, req))
        if err != nil { return err }
        if n == 0 { continue } // already delivered (or delivering) — skip
        // 2. volume limit (subscription shared lib, same tenant tx)
        if over, _ := h.subs.OverNotificationLimit(ctx, qtx, env.TenantID); over {
            _ = qtx.MarkDelivery(ctx, req.ID, "suppressed"); continue
        }
        // 3. send (effect commits the row first; Sender called after tx in the caller,
        //    OR mark sent inside tx + send after commit — see Pitfall 2)
        // 4. status update happens post-send
    }
    return nil
}
```

### FOR UPDATE SKIP LOCKED claim (sqlc query annotation)
```sql
-- name: ClaimCommandForDispatch :one
-- Source: standard PG queue claim; runs inside WithTenant.
UPDATE gateway.device_command
SET status = 'dispatching', sent_at = now(), updated_at = now()
WHERE tenant_id = $1 AND id = $2 AND status = 'pending' AND expires_at > now()
RETURNING id, device_id, command_type, command_payload;
```
(For multi-row sweeps of pending commands use `SELECT ... FOR UPDATE SKIP LOCKED LIMIT n`; for the CDC-driven single-command path the guarded UPDATE above is sufficient and simplest.)

## State of the Art

| Old Approach | Current Approach | When Changed | Impact |
|--------------|------------------|--------------|--------|
| net/smtp for app email | go-mail (maintained) | net/smtp frozen since long ago | Use go-mail for the SMTP provider; net/smtp only for trivial text if at all |
| MailHog dev SMTP catcher | Mailpit | MailHog unmaintained (~2023) | Use Mailpit image in dev compose if an SMTP target is wanted; LOG sender needs none |
| Legacy `nc.JetStream()` API | `nats.go/jetstream` package | nats.go modern API | Already used by the consumer spine — keep it |

**Deprecated/outdated:**
- net/smtp: frozen (feature-complete only) per pkg.go.dev — not "broken," but not the default for new app email.
- MailHog: superseded by Mailpit `[ASSUMED]`.

## Assumptions Log

| # | Claim | Section | Risk if Wrong |
|---|-------|---------|---------------|
| A1 | Command-dispatcher must be co-located with the socket-owning gateway process (Registry is process-local) | Pitfall 1 / Diagram | HIGH — a standalone dispatcher cannot reach the device; wrong topology means CMD-02 never works. Grounded in `session/registry.go` (in-repo), so confidence is high, but the planner MUST confirm the in-gateway-goroutine vs instance-routed choice with the user. |
| A2 | Reuse `gateway.outbox_event` (not a dedicated command outbox) | Alternatives / Don't Hand-Roll | LOW — both work; reuse avoids new Debezium wiring. User left it to Claude's discretion. |
| A3 | Entitlement-check = shared Go lib + thin HTTP (not HTTP-only) | Stack / Pattern | LOW — discretion item; lib avoids a network hop for in-module consumers. |
| A4 | go-mail v0.7.3 is the maintained SMTP default; Mailpit replaces MailHog | Stack / State of the Art | LOW — confirmed maintained via version list + 2025 articles; LOG default means no hard dependency. |
| A5 | The existing `HEITSI_EVENTS` `device.>`/`telemetry.>` filters already cover the command/notification subjects | Runtime State Inventory | LOW-MEDIUM — verify against `broker.EnsureStream`/compose during planning; if a new subject falls outside the wildcards, the stream config needs a line. |
| A6 | `notification.requested` is an intended subject (CONTEXT names it) but no producer exists yet; today only `telemetry.alarm.created` + the `notification_request` read-model exist | Notifications slice | MEDIUM — the alert service writes `read_model.notification_request` rows (00013) but does NOT publish a `notification.requested` event. The notification consumer likely binds `telemetry.alarm.created` and reads `notification_request`, OR a new outbox subject must be added. Planner must resolve the trigger source. |
| A7 | Default plan tiers Basic/Pro/Enterprise with the listed entitlements/limits | Subscription slice | LOW — discretion item; exact numbers to be set in the seed migration. |
| A8 | JT808 command/response correlation uses the platform-message serial recorded at dispatch time | Pattern 3 | MEDIUM — exact 0x0001 general-response mapping must be verified against captured MC105 frames (memory `mc105-captured-frames`) and the existing jt808 codec. |

## Open Questions (RESOLVED)

1. **Notification trigger: event vs. read-model poll?** → **RESOLVED: option (a).**
   - What we know: `read_model.notification_request` rows are written by the alert consumer (00013); the alert service does NOT currently publish a `notification.requested` event. `telemetry.alarm.created` exists on the bus.
   - Resolution: The notification consumer binds `telemetry.alarm.created` and reads `read_model.notification_request` for the alert (option a). Option (b) — adding a `notification.requested` outbox subject — is rejected for this phase because it would require touching the alert service + `ingest/outbox.go`'s allow-list, which are OUT of 05-03's `files_modified`. Locked in CONTEXT.md (Notification Delivery) and 05-03 Task 3 (handler binds `telemetry.alarm.created`, drains `notification_request`; no alert-service/outbox change).

2. **Command dispatcher locality (single vs multi-replica).** → **RESOLVED: in-gateway goroutine (single-replica v1).**
   - What we know: `session.Registry` is process-local; `gateway_instance_id` is the durable cross-pod indirection.
   - Resolution: v1 assumes one gateway replica → the dispatcher runs as an IN-GATEWAY goroutine wired in `main.go` alongside `tcpSrv` (not a detached `cmd/command-dispatcher` binary). Multi-replica routing via `gateway_instance_id` is the documented future path, not built now. Locked in CONTEXT.md (Command Dispatch & Video Skeleton — Dispatcher LOCALITY) and 05-01 (Task 2 dispatcher.go + Task 3 main.go goroutine wiring).

3. **Customer/Mobile BFF surface scope.** → **RESOLVED: per-BFF route subsets via a RouteSet selector.**
   - What we know: admin = manage (customers/fleets/vehicles/devices/subscriptions), customer = their fleet's tracking/alerts/health/notifications, mobile = a subset (live location + alert feed).
   - Resolution: `api.HandlerConfig` carries a `RouteSet` selector; each BFF mounts only its subset. admin = manage + the command-write POST /devices/{id}/commands (05-01) + GET /entitlements (05-02) + plan/subscription views (admin gets the write endpoints this phase); customer = fleet tracking/alerts/health/notifications read-only (admin+operator); mobile = read-only live location + alert feed. Locked in CONTEXT.md (BFF Auth & RBAC) and 05-04 Task 2 (mountAdminRoutes/mountCustomerRoutes/mountMobileRoutes + TestRouteSetMounts proving admin-only command-write).

## Environment Availability

| Dependency | Required By | Available | Version | Fallback |
|------------|------------|-----------|---------|----------|
| Go toolchain | all | ✓ | go1.26.4 | — |
| Postgres (heitsi image) | all read-model + command tables | ✓ (compose) | 16 + pg_partman | — |
| NATS JetStream | command-dispatcher + notification consumers | ✓ (compose) | nats:2.11 | — |
| Debezium Server | command outbox → NATS | ✓ (compose) | quay.io/debezium/server:3.5 | — |
| SMTP catcher (Mailpit) | SMTP sender dev test ONLY | ✗ (not in compose yet) | — | LOG sender (default) — no SMTP needed for the pipeline |
| Twilio account | SMS real provider ONLY | ✗ | — | LOG/stub SMS sender (default) — no account needed |

**Missing dependencies with no fallback:** none.
**Missing dependencies with fallback:** Mailpit (fallback: LOG email sender, the default), Twilio (fallback: LOG/stub SMS sender, the default). The credential-free LOG default is exactly why the pipeline runs end-to-end with `docker compose up` and no external accounts (CONTEXT "Specific Ideas").

## Validation Architecture

### Test Framework
| Property | Value |
|----------|-------|
| Framework | Go stdlib `testing` + testify v1.11.1; testcontainers-go v0.43.0 (postgres + nats modules) |
| Config file | none (Go convention); `sqlc.yaml` for query gen |
| Quick run command | `go test ./...` (within `services/device-gateway`) |
| Full suite command | `go build github.com/heitsi/heitsi/... && go test github.com/heitsi/heitsi/...` |

### Phase Requirements → Test Map
| Req ID | Behavior | Test Type | Automated Command | File Exists? |
|--------|----------|-----------|-------------------|-------------|
| CMD-01 | command persisted before dispatch (status='pending') | integration (PG) | `go test ./command/ -run TestCommandPersistedBeforeDispatch` | ❌ Wave 0 |
| CMD-02 | no double-dispatch (two claimers, one wins) | integration (PG) | `go test ./command/ -run TestNoDoubleDispatch` | ❌ Wave 0 |
| CMD-02 | expired command not dispatched | integration (PG) | `go test ./command/ -run TestExpiredCommandSkipped` | ❌ Wave 0 |
| CMD-03 | response correlated by command_id | integration | `go test ./command/ -run TestResponseCorrelation` | ❌ Wave 0 |
| CMD-04 | video command stored as skeleton, no media path | unit | `go test ./command/ -run TestVideoSkeleton` | ❌ Wave 0 |
| SUB-01/02 | plan entitlements / feature gating | unit + integration | `go test ./subscription/ -run TestFeatureEntitlement` | ❌ Wave 0 |
| SUB-03 | limit enforcement (vehicles/devices/volume) | unit | `go test ./subscription/ -run TestLimits` | ❌ Wave 0 |
| SUB-04 | entitlement-check API/lib | integration | `go test ./api/ -run TestEntitlementCheck` | ❌ Wave 0 |
| NTF-01 | consume alert/notification event | integration (NATS+PG) | `go test ./notification/ -run TestConsumeNotification` | ❌ Wave 0 |
| NTF-02 | email + SMS delivered (LogSender) | unit | `go test ./notification/ -run TestSenderDispatch` | ❌ Wave 0 |
| NTF-03 | delivery status tracked | integration | `go test ./notification/ -run TestDeliveryStatus` | ❌ Wave 0 |
| NTF-03 | dedup (alert_id,channel) — deliver-twice = one send | integration | `go test ./notification/ -run TestDeliverTwiceOneSend` | ❌ Wave 0 |
| NTF-04 | volume limit suppresses over-limit | integration | `go test ./notification/ -run TestVolumeLimit` | ❌ Wave 0 |
| BFF-01 | BFFs read read-model only (never gateway.*) | integration | `go test ./cmd/admin-bff/ -run TestReadModelOnly` (or api pkg) | ❌ Wave 0 |
| BFF-02 | tenant + RBAC on every request; two-tenant isolation | integration (PG RLS) | `go test ./api/ -run TestBFFTenantIsolation` | ❌ Wave 0 |
| BFF-02 | RequireRole denies wrong role (403) | unit | `go test ./api/ -run TestRequireRole` (extend existing `middleware_test.go`) | ✅ partial (middleware_test.go) |

### Sampling Rate
- **Per task commit:** `go test ./<package>/...` for the touched package (fast, mostly unit + small PG containers).
- **Per wave merge:** `go test github.com/heitsi/heitsi/...` (full suite incl. testcontainers integration).
- **Phase gate:** Full suite green + `go build github.com/heitsi/heitsi/...` before `/gsd-verify-work`.

### Wave 0 Gaps
- [ ] `command/dispatcher_test.go` — TestNoDoubleDispatch (two concurrent claimers), TestExpiredCommandSkipped, TestResponseCorrelation (CMD-02/03)
- [ ] `command/skeleton_test.go` — TestVideoSkeleton (CMD-04)
- [ ] `subscription/service_test.go` — feature + limit checks (SUB-01..03)
- [ ] `notification/handler_test.go` — TestDeliverTwiceOneSend (dedup), TestVolumeLimit (NTF-03/04)
- [ ] `notification/sender_test.go` — LogSender + interface conformance (NTF-02)
- [ ] `api/` BFF tests — TestBFFTenantIsolation (two-tenant, clone the Phase-0 isolation test shape), TestEntitlementCheck
- [ ] Shared fixtures: reuse `internal/testsupport` + `internal/isolation_test` PG container helpers (exist)
- [ ] Framework install: none — testing infra already present

## Security Domain

### Applicable ASVS Categories (L1)

| ASVS Category | Applies | Standard Control |
|---------------|---------|-----------------|
| V2 Authentication | yes (seam) | `Authenticator` interface; header seam now (NOT trusted), coreos/go-oidc + golang-jwt later. Document the seam as un-authenticated until IdP wired (carries threat T-00-09). |
| V3 Session Management | partial | BFFs are stateless request-scoped; no server session. JWT session arrives with OIDC (deferred). |
| V4 Access Control | yes | `RequireRole` per route (TEN-03); `WithTenant` + FORCE RLS tenant isolation on every read; command-write authorization gated to admin role. |
| V5 Input Validation | yes | uuid.Parse path params (existing pattern), bounded list limits (existing `parseLimit`), command_type validated against an allow-list, command_payload size cap. |
| V6 Cryptography | partial | No hand-rolled crypto. TLS for SMTP (go-mail STARTTLS) and Twilio (HTTPS). Secrets (SMTP/Twilio creds) secret-managed, never logged (slog never logs DSN/creds — existing rule). |
| V7 Error Handling/Logging | yes | slog correlation IDs (OBS-02); never log notification PII (email/phone) at info level — log channel + masked recipient. |
| V8 Data Protection | yes (PII) | Notification recipients (email/phone) are PII — store minimally in read models, mask in logs, RLS-scope `notification_delivery`. |

### Known Threat Patterns for Go/Postgres/NATS pipeline

| Pattern | STRIDE | Standard Mitigation |
|---------|--------|---------------------|
| Cross-tenant data read via BFF | Information Disclosure | FORCE RLS + WithTenant; non-owner `heitsi_app` role; two-tenant isolation test (BFF-02) |
| Command injection to wrong tenant's device | Tampering / Elevation | command-write inside WithTenant (RLS WITH CHECK); device_id resolved under tenant scope; claim query carries `tenant_id` |
| Double-dispatch / replayed command | Tampering | `FOR UPDATE SKIP LOCKED` + status guard + `expires_at`; processed_event ledger |
| Notification spam / volume abuse | Denial of Service | subscription notification volume limit (NTF-04); maxAckPending backpressure (consumer) |
| Notification double-send | (reliability/cost) | delivery dedup `UNIQUE(tenant_id, alert_id, channel)` + record-before-send |
| Notification PII leak in logs | Information Disclosure | mask recipient in logs; never log full email/phone |
| Spoofed role/tenant header (today's seam) | Spoofing | ACCEPTED for dev (T-00-09); the `Authenticator` interface is the drop-in point — flagged as a v1-blocker before production-auth-ready (CONTEXT) |
| SMTP/Twilio creds exposure | Information Disclosure | secret-managed env; LOG default needs none; never logged |

## Sources

### Primary (HIGH confidence)
- In-repo ground truth (read this session): `services/device-gateway/consumer/{consumer.go,dedup.go}`, `ingest/outbox.go`, `api/{middleware.go,routes.go,alert_handler.go}`, `cmd/{bff,alert}/main.go`, `alert/notification.go`, `session/registry.go` (via grep), migrations `00004/00006/00008/00009/00010/00013`, `sqlc.yaml`, `infrastructure/docker/docker-compose.yml`, `go.mod`. — the spine, tables, subjects, auth seam, and socket-registry locality are all verified.
- `go list -m -versions github.com/wneessen/go-mail` → v0.7.3 latest; `github.com/twilio/twilio-go` → v1.30.9 latest. `go version` → go1.26.4. — [VERIFIED]

### Secondary (MEDIUM confidence)
- pkg.go.dev/net/smtp (package frozen) + 2025 Go email comparisons (mailtrap.io, mailersend.com, sendlayer.com): go-mail is the maintained default; net/smtp lacks MIME/attachment ergonomics. — [CITED]

### Tertiary (LOW confidence)
- Mailpit replacing MailHog as the dev SMTP catcher — [ASSUMED] from training knowledge; LOG default means no hard dependency.

## Metadata

**Confidence breakdown:**
- Standard stack: HIGH — every core lib is already in go.mod and exercised; the two new libs are version-verified and behind an optional interface.
- Architecture: HIGH for the reused spine (proven in-repo); MEDIUM for the two net-new decisions (dispatcher locality, notification trigger source) which are flagged as Open Questions for the planner/user.
- Pitfalls: HIGH — derived directly from the in-repo consumer/outbox/RLS patterns and their documented threat notes.

**Research date:** 2026-06-21
**Valid until:** 2026-07-21 (stable; the in-repo facts don't expire — re-verify go-mail/twilio-go versions if planning slips past this)
