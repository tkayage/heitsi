# Phase 5: Commands + Subscription + Notifications + BFFs - Context

**Gathered:** 2026-06-21
**Status:** Ready for planning

<domain>
## Phase Boundary

Close the commercial loop on the proven CDC→NATS backbone: persisted-then-dispatched
outbound commands (with response correlation; video as a skeleton only — no media path),
a Subscription service with feature entitlements + limits exposed via an entitlement-check
API, a Notification service that delivers email/SMS for alerts, and tenant-aware Admin/
Customer/Mobile BFFs that read from read models only with RBAC on every request.
OUT of scope: real video/media streaming (deferred milestone), wiring a specific OIDC IdP
(deferred — pluggable seam built), AI alarm ingestion (ALR-06, still deferred from Phase 4).
</domain>

<decisions>
## Implementation Decisions

### Command Dispatch & Video Skeleton (CMD-01..04)
- Outbound command persisted to `device_command` BEFORE dispatch; delivered CDC-driven
  (reuse the Phase-3 outbox→NATS spine). A dispatcher claims rows with
  `FOR UPDATE SKIP LOCKED` + `expires_at` so there is no double-dispatch.
- Response stored and correlated to the originating command via `correlation_id`.
- Video commands (start/stop/playback/download) are written as SKELETON rows only — no
  media/streaming path (PROJECT decision: defer video to a later milestone).
- Dispatcher LOCALITY (refined by Phase-5 research — supersedes the original "separate
  cmd/command-dispatcher" answer): only the gateway process holds the live device
  `net.Conn` (Phase-2 `session.Registry` is process-local), so a detached dispatcher
  cannot reach the device. For v1 (single-replica dev) the dispatcher runs as an
  IN-GATEWAY goroutine that claims `device_command` rows (`FOR UPDATE SKIP LOCKED` +
  `expires_at`, no double-dispatch) and writes to the device's live conn via the registry.
  Multi-replica routing via the durable `gateway_instance_id` is the documented future path,
  not built now. The persist→claim→dispatch semantics the user accepted are unchanged.

### Subscription Entitlements (SUB-01..04)
- Plans carry feature entitlements (`gps_tracking`, `ai_alerts`, `notifications`, `video`,
  `api_access`) and limits (`max_vehicles`, `max_devices`, `retention_days`,
  notification volume).
- An entitlement-check API (served from read models) is consumed by other services and the
  BFFs at request time to gate features/limits.
- Subscription state lives in `read_model` tables under ENABLE+FORCE RLS (00006 pattern).
- Seed a default plan set (Basic/Pro/Enterprise) via a migration for dev.

### Notification Delivery (NTF-01..04)
- Pluggable `Sender` interface. The DEFAULT provider is a dev `log` sender so the pipeline
  works end-to-end with NO external accounts. Real providers are config-driven.
- Email: an SMTP-based sender (works against Mailpit/MailHog in dev); real SMTP/SendGrid/SES
  selected by config. SMS: pluggable with a dev stub/log default; Twilio is the documented
  real option.
- Notification service consumes `alert.created` / `notification.requested`, delivers per
  channel, tracks per-message delivery status, DEDUPS on `(alert_id, channel)`, and applies
  the subscription's notification volume limit.

### BFF Auth (OIDC) & RBAC (BFF-01, BFF-02) — resolves the standing Phase-5 OIDC concern
- Keep the Phase-0 header seam (`X-Tenant-ID` / `X-Role`) but place it BEHIND a pluggable
  `Authenticator` (OIDC-verifier) interface, so a real IdP (Keycloak/Zitadel per CLAUDE.md)
  drops in later WITHOUT touching the BFF/RBAC code. **Wiring a specific IdP is DEFERRED** —
  this is the conscious resolution of the carried Phase-5 OIDC blocker; it must be settled
  before v1 is declared production-auth-ready.
- Three BFFs as separate `cmd/{admin,customer,mobile}-bff` entrypoints sharing a read-model
  API package.
- `RequireRole` enforced on every route; BFFs read from READ MODELS ONLY (never raw gateway
  tables). `WithTenant` + RLS on every request (Phase-0 pattern).

### Claude's Discretion
- Concrete column/index layout for command/subscription/notification read-model tables
  (tenant_id-leading per TEN-02), migration numbering (continues after 00015).
- Whether the entitlement-check is a Go library shared via go.work + a thin HTTP endpoint,
  or HTTP-only — pick the lower-friction option consistent with the service template.
- Exact default plan tiers/limits and the dev SMTP/log sender details.
- Whether command dispatch reuses the existing outbox table or a dedicated command outbox.

</decisions>

<code_context>
## Existing Code Insights

### Reusable Assets
- The Phase-4 consumer spine (`consumer/` durable pull + `processed_event` dedup + ack-after-commit),
  cloned 3× already (tracking/alert/device-health) — the command-dispatcher and notification
  consumers are the 4th/5th clones.
- `read_model` FORCE-RLS migration pattern (00006); migrations now at 00015.
- The auth seam: `api/middleware.go` (`X-Tenant-ID`/`X-Role`, `TenantFromContext`,
  `RequireRole`) — wrap behind an `Authenticator` interface.
- `cmd/bff` (Phase-4 read-only BFF) — the template for the 3 new BFFs / shared read-model API pkg.
- `device_command` table + `device.command.created` / `device.command.response.created`
  subjects already defined (`ingest/outbox.go`); the Phase-3 outbox→Debezium→NATS spine.
- `WithTenant` tx helper; `packages/shared-events` envelope; `packages/shared-config` env config.
- `alert` + `notification_request` read-models (Phase-4 04-03) — the notification consumer
  reads `notification_request` / `alert.created`.

### Established Patterns
- Idempotent consumers (ON CONFLICT DO NOTHING dedup keyed on event_id + consumer name).
- sqlc (pgx/v5), goose migrations, Chi, nats.go jetstream pull consumers, slog correlation IDs.
- FORCE RLS on read models; tenant_id leads every PK/index.

### Integration Points
- New consumers bind HEITSI_EVENTS subjects (device.command.*, alert.created/notification.requested).
- Entitlement-check API consumed by Notification (volume limits) and BFFs (feature gating).
- BFFs are new cmd/ entrypoints reading read-model tables only.

</code_context>

<specifics>
## Specific Ideas

- The dev `log` notification sender is the DEFAULT so `docker compose up` + an alert produces
  a visible "notification delivered (log)" without any external provider credentials.
- No double-dispatch must be provable (FOR UPDATE SKIP LOCKED + expires_at) — integration test.
- Notification dedup on `(alert_id, channel)` must be provable — deliver-twice = one send.

</specifics>

<canonical_refs>
## Canonical References

- CLAUDE.md — command/subscription/notification stack; OIDC (coreos/go-oidc + golang-jwt) as
  the eventual auth path; Keycloak/Zitadel as IdP options; read-model-only BFFs; RBAC + tenant isolation.
- Phase-0 read_model RLS (00006) + auth seam (api/middleware.go); Phase-3 outbox→NATS spine;
  Phase-4 consumer + alert/notification_request read-models.
- Memory `heitsi-ai-events-deferred` — ALR-06 still deferred (not in this phase).
- STATE.md carried concern (now resolved here): "[Phase 5] OIDC/JWKS + claim-to-tenant mapping
  depends on chosen IdP" → resolved as pluggable Authenticator + deferred IdP wiring.

</canonical_refs>
