# Phase 5: Commands + Subscription + Notifications + BFFs - Pattern Map

**Mapped:** 2026-06-21
**Files analyzed:** 24 new/modified
**Analogs found:** 23 / 24 (1 net-new external-provider seam has no in-repo analog)

All paths are relative to `services/device-gateway/` unless prefixed with `packages/`.
This phase is **clone-and-extend**: every mechanism has a proven in-repo analog. The
only genuinely new code is the two notification provider impls (go-mail/twilio) behind
a one-method `Sender` interface with a credential-free `LogSender` default.

## File Classification

| New/Modified File | Role | Data Flow | Closest Analog | Match Quality |
|-------------------|------|-----------|----------------|---------------|
| `migrations/00016_read_model_subscription.sql` | migration | CRUD | `migrations/00013_read_model_alert.sql` | exact |
| `migrations/00017_read_model_notification_delivery.sql` | migration | CRUD | `migrations/00013_read_model_alert.sql` | exact |
| `migrations/00018_command_dispatch_indexes.sql` (opt) | migration | CRUD | `migrations/00004_event_command_session_tables.sql` (device_command DDL) | role-match |
| `queries/command.sql` | query | CRUD / claim | `queries/alert.sql` (`AcknowledgeAlert :execrows`) | exact |
| `queries/subscription.sql` | query | CRUD | `queries/alert.sql` (`GetAlertByID`, `ListAlerts`) | exact |
| `queries/notification.sql` | query | CRUD | `queries/alert.sql` (`InsertNotificationRequest :execrows`) | exact |
| `command/dispatcher.go` | service | event-driven | `alert/handler.go` (consumer.ApplyFunc effect) | role-match |
| `command/claim.go` | service | CRUD / claim | `queries/alert.sql` `AcknowledgeAlert` guarded-UPDATE + `ingest/repository.go` WithTenant tx | role-match |
| `command/response.go` | service | transform | `alert/lifecycle.go` (status transition on qtx) | partial |
| `subscription/service.go` | service | CRUD | `alert/notification.go` (qtx-scoped lib method) | role-match |
| `notification/sender.go` | service | request-response | *(none — new external seam)* | none |
| `notification/log.go` (LogSender) | service | request-response | `alert/notification.go` (interface-seam convention) | partial |
| `notification/smtp.go` (go-mail) | service | request-response | *(none — new external seam)* | none |
| `notification/twilio.go` (twilio-go) | service | request-response | *(none — new external seam)* | none |
| `notification/handler.go` | service | event-driven | `alert/handler.go` (consumer.ApplyFunc) | exact |
| `notification/volume.go` | service | CRUD | `subscription/service.go` (count vs limit) | role-match |
| `api/auth.go` (Authenticator) | middleware | request-response | `api/middleware.go` (`TenantContext`/`RequireRole`) | exact |
| `api/command_handler.go` | controller | request-response (write) | `api/alert_handler.go` (`AcknowledgeAlert` write) | exact |
| `api/subscription_handler.go` | controller | request-response (read) | `api/alert_handler.go` (`ListAlerts` read) | exact |
| `cmd/notification/main.go` | config/entrypoint | event-driven | `cmd/alert/main.go` | exact |
| `cmd/notification/config.go` | config | — | `cmd/alert/config.go` | exact |
| `cmd/{admin,customer,mobile}-bff/main.go` | config/entrypoint | request-response | `cmd/bff/main.go` | exact |
| `cmd/{admin,customer,mobile}-bff/config.go` | config | — | `cmd/bff/config.go` | exact |
| command-dispatcher wiring (in `main.go` goroutine) | service | event-driven | `cmd/alert/main.go` (consumer + sweeper concurrent run) + `tcp/server.go` (owns net.Conn) | role-match |

## Pattern Assignments

### `migrations/00016_read_model_subscription.sql` + `00017_read_model_notification_delivery.sql` (migration, CRUD)

**Analog:** `migrations/00013_read_model_alert.sql` (clone the FORCE-RLS block verbatim)

**FORCE-RLS table pattern** (00013 lines 36-69 / 71-94) — clone EXACTLY per new read_model table:
```sql
CREATE TABLE read_model.<name> (
    tenant_id   uuid NOT NULL,
    id          uuid NOT NULL,                 -- UUIDv7 minted in Go
    ...,
    PRIMARY KEY (tenant_id, id)                -- tenant-leading (TEN-02)
);
CREATE INDEX <name>_tenant_<x>_idx ON read_model.<name> (tenant_id, <x>);

GRANT SELECT, INSERT, UPDATE, DELETE ON read_model.<name> TO heitsi_app;

ALTER TABLE read_model.<name> ENABLE ROW LEVEL SECURITY;
ALTER TABLE read_model.<name> FORCE  ROW LEVEL SECURITY;   -- FORCE polices the owner too (Pitfall 4)

CREATE POLICY tenant_isolation ON read_model.<name>
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);
```
Critical invariants from 00006/00013: **both ENABLE and FORCE**; the fail-closed two-arg
`current_setting('app.tenant_id', true)` + `NULLIF(...,'')` form (context-less query → 0 rows,
never a raising 500); grant the FULL DML set to `heitsi_app`; no cross-schema FK to `gateway.*`.

**Dedup constraint for `notification_delivery`** — clone `notification_request`'s unique key (00013 lines 79-83):
```sql
PRIMARY KEY (tenant_id, id),
UNIQUE (tenant_id, alert_id, channel)   -- deliver-twice = one send (Pitfall 2)
```
Note (RESEARCH Pattern 5): `notification_request` already has `UNIQUE(tenant_id, alert_id, channel)` —
that is the *request* dedup. `notification_delivery` is a SEPARATE table tracking per-message send
status (`pending|sent|failed|suppressed`) so a retried send does not double-send.

**Subscription seed** — the default Basic/Pro/Enterprise plan rows go in the SAME migration as
`INSERT INTO read_model.subscription_plan ...` (mirror 00009 line 51's seed-in-migration `INSERT`).
A seed INSERT into a FORCE-RLS table runs as the migration owner; verify it is not blocked by the
policy WITH CHECK (the seed runs without `app.tenant_id` set) — if plan rows are tenant-scoped,
set `app.tenant_id` via `set_config(...,false)` inside a `+goose StatementBegin` block, OR make
`subscription_plan` a global (non-tenant) catalog table and only `tenant_subscription` tenant-scoped.

---

### `queries/command.sql` (query, claim) — CMD-02 no-double-dispatch

**Analog:** `queries/alert.sql` `AcknowledgeAlert :execrows` (lines 55-61) — the guarded-UPDATE claim shape

**Claim query** (clone the guarded `UPDATE ... WHERE status=... :execrows` shape; 1 row = this replica won):
```sql
-- name: ClaimCommandForDispatch :one
-- gateway.device_command has NO RLS (D-09) — the claim MUST carry tenant_id = @tenant_id explicitly;
-- there is no FORCE-RLS backstop on gateway.* tables. Every value is a bound @-param.
UPDATE gateway.device_command
SET status = 'dispatching', sent_at = now(), updated_at = now()
WHERE tenant_id = @tenant_id AND id = @id AND status = 'pending' AND expires_at > now()
RETURNING id, device_id, command_type, command_payload, correlation_id;
```
NOTE: `gateway.device_command` is NOT under RLS (00006 D-09 — gateway tables are tenant_id-scoped
only). So unlike `alert.sql`, the command claim runs under `WithTenant` for the GUC discipline but
MUST also carry `tenant_id = @tenant_id` explicitly (no policy backstop on gateway.*). The
`expires_at > now()` predicate is Pitfall 6 (expired command claims 0 rows → never dispatched).
`:execrows`-style guard (or `:one` with pgx.ErrNoRows on no-claim) is the idempotency proof: a
redelivered `device.command.created` finds status already `dispatching`/`acknowledged` → 0 rows → no second wire write.

**Command write + outbox in one tx** — clone `queries/outbox.sql` `InsertOutboxEvent :exec` (lines 16-19)
and add `InsertDeviceCommand`. Both insert in ONE `WithTenant` tx (see Shared Pattern: Write→Outbox).

**Response correlation** — clone `AcknowledgeAlert`'s guarded transition:
```sql
-- name: InsertCommandResponse :exec   (device_command_response, command_id == correlation_id)
-- name: MarkCommandAcknowledged :execrows
UPDATE gateway.device_command SET status = 'acknowledged', updated_at = now()
WHERE tenant_id = @tenant_id AND correlation_id = @correlation_id AND status = 'dispatching';
```

---

### `command/dispatcher.go` + command-dispatcher goroutine (service, event-driven) — CMD-02

**Analog:** `alert/handler.go` (the `consumer.ApplyFunc` effect shape) + `cmd/alert/main.go`
(concurrent consumer-run pattern) + `tcp/server.go`/`session/registry.go` (socket ownership)

**CRITICAL LOCALITY (RESEARCH Pitfall 1, CONTEXT lines 30-35):** The dispatcher CANNOT be a
detached `cmd/command-dispatcher` like the Phase-4 consumers, because only the gateway process
holds the live `net.Conn`. `session.Registry` is process-local and explicitly states (registry.go
lines 16-28): *"A net.Conn is an unserializable, process-local handle. It MUST NEVER be persisted...
dispatch + its authorization are Phase 5."* For v1 (single replica) run the dispatcher as an
**in-gateway goroutine** wired in `main.go` alongside `tcp.Server`, NOT as a separate `cmd/` binary.

**Effect shape** — clone `alert/handler.go` Apply (lines 58-94): the dispatcher implements
`consumer.ApplyFunc(ctx, qtx, env)`; routes by `env.EventType == "device.command.created"`; runs the
claim on `qtx`; on a won claim, looks up the conn and writes:
```go
// Reach the live socket (registry.go lines 59-64) — only works in-process.
conn, ok := registry.Get(deviceID)
if !ok { return nil /* not owned here → Nak/redeliver via instance routing later */ }
frame, _ := jt808.EncodeXxxFrame(phone, serial, ...)   // internal/jt808/encode.go
_, err := conn.Write(jt808.FrameWire(frame))           // frame.go FrameWire wraps 0x7e + escape
```
After the wire write the dispatcher records the platform-message serial it used on the command row
(`RecordDispatchSerial(tenant_id, id, serial)`, added by migration 00018's `device_command.dispatch_serial`)
so the device's inbound 0x0001 general-response (whose ackSerial equals that serial) can be resolved back
to `correlation_id` (Response Correlation, RESEARCH Pattern 3 / CMD-03 wiring in `ingest/service.go`).
The dispatcher binds `device.command.created` via the SAME `consumer.New` spine and `processed_event`
ledger (`Durable: "command-dispatcher"`). Concurrent-run wiring: clone `cmd/alert/main.go` lines 79-118
(consumer + sweeper run under one shutdown ctx, gate pool.Close on both).

**Video skeleton (CMD-04):** the dispatcher recognizes video `command_type` values but the media path
is a no-op stub — claim + status update only, no `conn.Write` of a media stream. The command row is
the skeleton (00004 `device_command` table already supports arbitrary `command_type` + `command_payload` jsonb).

---

### `subscription/service.go` (service, CRUD) — SUB-01..04

**Analog:** `alert/notification.go` (a domain pkg method taking a tenant-scoped `qtx`, lines 38-60)

**Entitlement check (shared lib + thin HTTP)** — the lib method runs on the caller's `qtx` so the
read commits in the SAME WithTenant tx as the consumer/BFF that calls it (RESEARCH Pitfall 5: no
cross-tenant cache; read per request inside WithTenant):
```go
// Source: alert/notification.go RequestNotifications shape (qtx-scoped, no own tx).
func (s *Service) Check(ctx context.Context, qtx *sqlc.Queries, tenantID uuid.UUID, feature string) (bool, error)
func (s *Service) OverNotificationLimit(ctx context.Context, qtx *sqlc.Queries, tenantID uuid.UUID) (bool, error)
```
Reads are read-model-only (`read_model.tenant_subscription` JOIN `subscription_plan`) under the
caller's tenant tx; FORCE RLS scopes them. The thin HTTP endpoint (`api/subscription_handler.go`)
wraps the same lib for future external callers (SUB-04).

---

### `notification/handler.go` (service, event-driven) — NTF-01..04

**Analog:** `alert/handler.go` Apply (exact `consumer.ApplyFunc` clone) + `consumer/dedup.go`
`applyOnFirstDelivery` seam (dedup-decision, lines 75-80)

**Consumer effect** — clone `alert/handler.go` Apply signature exactly; the dedup→volume→send→status
sequence (RESEARCH Code Example, Pattern 5; Pitfall 2 ordering — record BEFORE send):
```go
func (h *Handler) Apply(ctx context.Context, qtx *sqlc.Queries, env events.Envelope) error {
    reqs, _ := qtx.ListPendingNotificationRequests(ctx, /* alert_id from env */)
    for _, req := range reqs {
        n, _ := qtx.InsertNotificationDelivery(ctx, ...)   // ON CONFLICT DO NOTHING, :execrows
        if n == 0 { continue }                              // already delivered/delivering — skip (dedup)
        if over, _ := h.subs.OverNotificationLimit(ctx, qtx, env.TenantID); over {
            _ = qtx.MarkDelivery(ctx, req.ID, "suppressed"); continue
        }
        // record committed first (Pitfall 2); Sender.Send + status update happen post-commit in caller
    }
    return nil
}
```
The `n == 0 → skip` branch mirrors `consumer/dedup.go applyOnFirstDelivery` (n==0 → no-op return nil).
Bind via `consumer.New(consumer.Config{Durable:"notification", FilterSubjects:[...]})`. Per OQ#1 in
RESEARCH: resolve trigger source — bind `telemetry.alarm.created` + read `notification_request`, OR
add a `notification.requested` outbox subject (allow-list `ingest/outbox.go` line 35 already reserves
`subjectCommand`; add a notification subject the same way). `NoTermOnParseError: true` (an alert-derived
notification may carry critical context — never Term).

---

### `notification/sender.go` + `log.go`/`smtp.go`/`twilio.go` (service, request-response) — NTF-02

**Analog:** *(interface-seam convention only — `consumer.ApplyFunc` typedef, `alert/notification.go`
`severityChannels` fixed-map)*. No external-provider analog exists in-repo — this is the one net-new seam.

**Pluggable Sender** (RESEARCH Pattern 4): one-method interface; `LogSender` is the credential-free
DEFAULT so `docker compose up` + an alert yields a visible delivery with no external accounts
(CONTEXT "Specific Ideas"). `SMTPSender` (go-mail v0.7.3) and `TwilioSender` (twilio-go v1.30.9)
implement the same interface, constructed ONLY when env selects them (`NOTIFY_EMAIL_PROVIDER=log|smtp`,
`NOTIFY_SMS_PROVIDER=log|twilio`) so the log path imports neither. PII rule (Security Domain V7/V8):
never log full email/phone at info — log channel + masked recipient.

**checkpoint:human-verify** before first `go get` of go-mail/twilio-go (RESEARCH Package Legitimacy Audit).

---

### `api/auth.go` (middleware, request-response) — BFF-02

**Analog:** `api/middleware.go` `TenantContext`/`RequireRole`/`TenantFromContext` (lines 35-107) — refactor

**Pluggable Authenticator** (RESEARCH Pattern 6): extract the header-reading body of `TenantContext`
(middleware.go lines 66-81) behind an interface so OIDC drops in later WITHOUT touching `RequireRole`
or handlers:
```go
type Authenticator interface {
    Authenticate(r *http.Request) (tenantID uuid.UUID, role string, ok bool)
}
type HeaderAuthenticator struct{}   // reads X-Tenant-ID / X-Role — today's seam (middleware.go lines 17-23)
// TenantContext(auth Authenticator) http.Handler — calls auth.Authenticate instead of reading headers inline.
```
`RequireRole` (lines 88-107) and `TenantFromContext`/`RoleFromContext` (lines 35-51, unexported
context-key types lines 27-30) are UNCHANGED. Wiring a concrete IdP is DEFERRED (resolves the
standing Phase-5 OIDC blocker as a pluggable seam — threat T-00-09 stays accepted until IdP wired).

---

### `api/command_handler.go` (controller, write) — CMD-01

**Analog:** `api/alert_handler.go` `AcknowledgeAlert` (lines 70-123) — the tenant-scoped WRITE handler shape

Clone the structure exactly: `TenantFromContext` (→ 403 if absent), `uuid.Parse(chi.URLParam(r,"id"))`
(→ 400 on bad uuid, never interpolated), `sharedconfig.WithTenant(ctx, h.Pool, tenantID, func(tx) {...})`
with `sqlc.New(tx)`, `writeJSON` responses. The command write is the Write→Outbox one-tx (Shared Pattern).
Gated to admin role via `RequireRole("admin")` in routes (Security V4). `command_type` validated against
an allow-list; `command_payload` size cap (V5).

### `api/subscription_handler.go` (controller, read) — SUB-04

**Analog:** `api/alert_handler.go` `ListAlerts` (lines 25-58) — the tenant-scoped READ handler shape

Clone: `TenantFromContext` gate, `parseLimit` clamp (bounded read, V5), `WithTenant` read with NO
explicit tenant filter (FORCE RLS is the sole gate on read_model), nil-slice → `[]` normalization,
`writeJSON(w, 200, rows)`.

---

### `cmd/notification/{main,config}.go` (entrypoint) — NTF-01

**Analog:** `cmd/alert/{main,config}.go` (exact consumer-binary clone)

`main.go`: clone `cmd/alert/main.go` composition root (lines 35-119) — config → logger → pool →
handler → `consumer.New` → run under `signal.NotifyContext` shutdown. The effect pool connects as
the non-owner `heitsi_app` role so FORCE RLS is policed. `config.go`: clone `cmd/alert/config.go`
(DatabaseURL+NATSURL required, env-default LogLevel) and add `NOTIFY_*_PROVIDER` + SMTP/Twilio keys.

### `cmd/{admin,customer,mobile}-bff/{main,config}.go` (entrypoint) — BFF-01

**Analog:** `cmd/bff/{main,config}.go` (exact read-API-binary clone, 3×)

`main.go`: clone `cmd/bff/main.go` (lines 29-90) verbatim — config → logger → pool → `api.Handler`
→ hardened `*http.Server` with read/write/idle timeouts → `signal.NotifyContext` + `srv.Shutdown`.
NO NATS (BFFs never consume). `config.go`: clone `cmd/bff/config.go` (DATABASE_URL required, PORT
default, NO NATS_URL). Each BFF mounts a different read-model route subset on the shared `api`
package; routes follow `api/routes.go` `mountAlertRoutes` (lines 104-112) — a `r.Group` with
`RequireRole(...)` + read-model handlers only (never `gateway.*`).

## Shared Patterns

### Idempotent consumer spine (dedup + ack-after-commit)
**Source:** `consumer/consumer.go` (lines 85-190) + `consumer/dedup.go` (lines 48-80)
**Apply to:** `notification/handler.go`, command-dispatcher goroutine
```go
// consumer.New(consumer.Config{Durable, FilterSubject(s), Apply, Logger, NoTermOnParseError}, pool)
// Dedup runs InsertProcessedEvent (ON CONFLICT DO NOTHING, :execrows) + the effect in ONE
// WithTenant(env.TenantID) tx; n==1 → run apply, n==0 → no-op. The caller acks ONLY after Dedup
// returns nil (consumer.go lines 174-189) — ack-before-commit is structurally impossible.
```
Each new consumer is a distinct `Durable` / `consumer=` ledger name ("notification", "command-dispatcher").
The effect pool MUST be the non-owner `heitsi_app` role (dedup.go pkg-doc lines 12-14) so FORCE RLS is policed.

### Write → Outbox in one WithTenant tx (CDC spine)
**Source:** `ingest/repository.go` `PersistMessage` (lines 92-109) + `persistEventsTx` (lines 124-161),
`ingest/outbox.go` `buildOutboxParams` (lines 211-256), `queries/outbox.sql` (lines 16-19)
**Apply to:** `api/command_handler.go` (command write), `notification/handler.go` if it emits events
```go
sharedconfig.WithTenant(ctx, pool, tenantID, func(tx pgx.Tx) error {
    qtx := q.WithTx(tx)
    // 1. insert the domain row (device_command)
    // 2. insert the outbox_event row carrying the device.command.created envelope (SAME tx → atomic)
    return qtx.InsertOutboxEvent(ctx, ob)
})
```
Subject is ALWAYS from the server-side allow-list in `ingest/outbox.go` (lines 29-37 — `subjectCommand =
"device.command.created"` already reserved), NEVER minted from device/command data (Pitfall: per-event
subject injection). The gateway NEVER publishes to NATS — Debezium captures the outbox INSERT (00009).
Reuse the shared `gateway.outbox_event` table (00009) — no new Debezium table/publication needed
(RESEARCH A2; `device.command.created` already covered by the `device.>` stream wildcard).

### Tenant isolation on every read/write
**Source:** `packages/shared-config` `WithTenant` (used in `api/alert_handler.go` lines 39-49, 87-106)
**Apply to:** ALL handlers, consumers, dispatcher, subscription lib
```go
sharedconfig.WithTenant(ctx, pool, tenantID, func(tx pgx.Tx) error { ... })
```
SET LOCAL inside a tx (never session-level GUC on a pooled conn — threat T-00-06). read_model queries
carry NO explicit tenant filter (FORCE RLS is the gate); gateway.* queries DO carry `tenant_id = @tenant_id`
(no RLS on gateway tables, D-09).

### Auth / RBAC seam
**Source:** `api/middleware.go` (lines 35-113) — `TenantContext`, `RequireRole`, `TenantFromContext`
**Apply to:** every BFF route group, command-write handler
```go
r.Group(func(r chi.Router) {
    r.Use(RequireRole("admin"))           // 403 on absent/wrong role (lines 88-107)
    r.Post("/devices/{id}/commands", config.CreateCommand)
})
```
Refactored behind `Authenticator` in `api/auth.go` (this phase) — `TenantContext(auth)` calls the
configured authenticator; everything downstream unchanged.

### Consumer binary composition root
**Source:** `cmd/alert/main.go` (lines 35-119) — config → logger → pool → handler → consumer.Run under shutdown ctx
**Apply to:** `cmd/notification/main.go`, command-dispatcher goroutine in `main.go`

### Read-API binary composition root
**Source:** `cmd/bff/main.go` (lines 29-90) — config → logger → pool → api.Handler → hardened http.Server → graceful shutdown
**Apply to:** `cmd/{admin,customer,mobile}-bff/main.go`

## No Analog Found

| File | Role | Data Flow | Reason |
|------|------|-----------|--------|
| `notification/sender.go` (interface) | service | request-response | Net-new seam; only the interface-typedef convention (`consumer.ApplyFunc`) is analogous, not the contents |
| `notification/smtp.go` (go-mail) | service | request-response | No SMTP/email code exists in-repo; follow RESEARCH Pattern 4 + go-mail docs. checkpoint:human-verify the import path before install |
| `notification/twilio.go` (twilio-go) | service | request-response | No SMS code exists in-repo; config-gated vendor SDK. checkpoint:human-verify before install |

These three implement the same one-method `Sender` interface; the `LogSender` default (with an in-repo
interface-seam convention as its only model) carries the pipeline end-to-end with zero external deps.

## Metadata

**Analog search scope:** `services/device-gateway/{consumer,ingest,api,alert,session,tcp,cmd,queries,migrations,internal/jt808}`, `packages/shared-events`
**Files scanned:** consumer.go, dedup.go, outbox.go, repository.go, middleware.go, routes.go, alert_handler.go, alert/{handler,notification}.go, registry.go, bff+alert main/config, queries/{alert,outbox}.sql, migrations 00004/00006/00009/00013, jt808 encode/frame signatures, envelope.go
**Pattern extraction date:** 2026-06-21
