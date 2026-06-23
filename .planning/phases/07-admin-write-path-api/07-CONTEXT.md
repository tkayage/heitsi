# Phase 7: Admin Write-Path API - Context

**Gathered:** 2026-06-23
**Status:** Ready for planning

<domain>
## Phase Boundary

A new command-write API lets an operator (and, scoped, a tenant-admin) create and manage the
customer/fleet/vehicle/device/user/subscription estate. Every write targets `gateway.*` SOURCE
tables inside a single `WithTenant` transaction with `tenant_id` as an explicit parameter, and
writable tenant-scoped tables enforce Postgres RLS `WITH CHECK` so a cross-tenant write is
rejected by the database — not just the app. This is the link that makes a real MC105 device,
once registered + bound, surface in tracking. Read-model writes are never made directly:
subscription assignment flows through `outbox_event` → CDC → `read_model.tenant_subscription`.

Portal UI for these operations is OUT OF SCOPE (Phases 8/9). This phase delivers the
role-gated, JWKS-verified (Phase 6) backend write API only.

</domain>

<decisions>
## Implementation Decisions

### API Surface & Routing
- REST resource routes (`POST/GET/PATCH /admin/<resource>`) mounted on a new role-gated `/admin` Chi sub-router, consistent with the existing `HandlerConfig` method + `routes.go` mounting pattern.
- All 7 entity areas exposed per MGMT-01..07: customers (tenants), fleets, vehicles, devices, users, and subscription-assignment.
- Role gating: **operator** → full access including tenant/customer create + cross-tenant operations; **tenant-admin** → CRUD fleets/vehicles/users within own tenant; **viewer** → no write access (reads live on the existing read-path).
- New-row primary keys are server-generated **UUIDv7** (matches CLAUDE.md PK guidance — time-ordered, B-tree-friendly). Never client-supplied.

### Validation, Errors & Idempotency
- Explicit hand-validation in each handler (Chi + stdlib, NO binding/validation framework per CLAUDE.md) returning HTTP 400 with structured field errors on invalid input.
- Error responses reuse the existing `writeJSON` convention: `{error, code, fields?}`.
- Idempotency: device **bind-by-serial** is idempotent (`ON CONFLICT` on the globally-unique serial); create endpoints return **409** on duplicate. No global Idempotency-Key header in v1.
- Update endpoints use **PATCH-style partial update** (only provided fields are changed), not PUT full-replace.

### Tenant Isolation & RLS WITH CHECK
- Add `ENABLE` + `FORCE` ROW LEVEL SECURITY with both `USING` and `WITH CHECK` policies on the writable tenant-scoped gateway tables: **`gateway.fleets`, `gateway.vehicles`, `gateway.devices`, `gateway.users`** (new migration; gateway source tables currently have NO RLS — only read-models do).
- `gateway.tenants` and `gateway.customers` are operator-managed tenancy roots — gated at the app layer + `operator` role (an operator creating a tenant is establishing tenancy, so `WITH CHECK` keyed on the caller's own tenant does not apply the same way).
- Operator cross-tenant writes: the operator supplies the target `tenant_id` (path/body); it is set as `app.tenant_id` for the `WithTenant` tx, and `WITH CHECK` still enforces every written row matches that `tenant_id`. No superuser/RLS-bypass role.
- Every management write executes in one `sharedconfig.WithTenant(ctx, pool, tenantID, fn)` transaction with `tenant_id` as an explicit sqlc parameter (success criterion #5).

### Subscription Assignment, Outbox & Lifecycle
- Subscription assignment writes a **net-new `gateway.tenant_subscription` source table** AND emits an `outbox_event`; CDC propagates to `read_model.tenant_subscription`. No direct read-model write (success criterion #3). (Today `tenant_subscription` exists only as a read-model — the gateway source table is the source-of-truth this phase introduces.)
- Device binding is by **globally-unique serial** (register device → bind to vehicle/tenant); telemetry then resolves tenant via serial, consistent with the established tenant-resolution / one-device-one-tenant model.
- Outbox events reuse the existing `gateway.outbox_event(aggregate, event_type, subject, payload)` envelope from migration 00009 / `queries/outbox.sql`.
- Lifecycle deletes are **soft-deactivate** (status flag) for customers/devices (criterion #1 says "deactivate a customer"), not hard row deletes.

### Claude's Discretion
- Exact route paths, request/response DTO field names, sqlc query organization, and per-resource validation rules.
- Precise RLS policy SQL wording and the outbox `event_type`/`subject` naming scheme (follow existing 00009 + Phase 6 conventions).

</decisions>

<code_context>
## Existing Code Insights

### Reusable Assets
- `sharedconfig.WithTenant(ctx, pool, tenantID, func(tx pgx.Tx) error)` — canonical tenant-scoped tx (sets `app.tenant_id` via `SET LOCAL`); used by every read handler (e.g. `api/subscription_handler.go`, `tracking_handler.go`).
- `HandlerConfig` methods + `writeJSON` / `forbidden` helpers + `TenantFromContext` / `RequireRole` middleware (`api/middleware.go`, `api/auth.go` — FROZEN, do not modify the seam) provide the handler + auth pattern.
- Phase 6 `OIDCAuthenticator` supplies JWKS-verified `tenant_id` + role context for every `/admin` write.
- `gateway.outbox_event` table (migration 00009) + `queries/outbox.sql` for CDC propagation.
- Existing schema already defines `gateway.tenants/customers/fleets/vehicles/devices/users` (migrations 00002, 00005) and globally-unique device serial (00007).
- `goose` migrations (`migrations/`, sequential `000NN_*.sql` up/down) + `sqlc` (`queries/*.sql` → `db/sqlc/*.go`, no `emit_interface`).

### Established Patterns
- Read-path handlers run under `WithTenant` with FORCE RLS as the sole gate (no explicit tenant filter in the read query). Write-path must mirror this with `WITH CHECK`.
- RLS today is applied ONLY to `read_model.*` tables (migrations 00006/00011/00013/00015/00016/00017) — gateway write tables get RLS for the first time in this phase.
- UUIDv7 PKs, structured `slog` with correlation IDs, env config via `caarlos0/env`, `pgx`/`pgxpool`.

### Integration Points
- New `/admin` Chi sub-router mounted in `api/routes.go` alongside existing route sets, gated by `RequireRole` for operator/tenant-admin.
- New migration(s) for RLS `WITH CHECK` on `fleets/vehicles/devices/users` + the new `gateway.tenant_subscription` source table.
- New `queries/*.sql` (management writes) → `sqlc generate`.
- CDC/Debezium + outbox subject routing already established; new subscription `outbox_event` rows ride that existing pipeline.

</code_context>

<specifics>
## Specific Ideas

- Success criterion #5 is the security spine: a cross-tenant write MUST be rejected by the database (RLS `WITH CHECK`), demonstrated by an integration test that attempts a cross-tenant write and asserts DB rejection.
- Subscription assignment MUST NOT write `read_model.tenant_subscription` directly — it must round-trip through `outbox_event` → CDC, asserted by a test that checks the outbox row is emitted.
- A registered + bound device's telemetry must surface in tracking (the end-to-end "real MC105 appears" link) — at minimum prove the bind makes the serial resolvable to the tenant.

</specifics>

<deferred>
## Deferred Ideas

- Portal UI for all management operations → Phases 8 (admin portal) and 9 (customer portal).
- Global Idempotency-Key header support → future hardening if needed.
- Bulk import / CSV onboarding of fleets/vehicles/devices → not in v1 scope.

</deferred>
