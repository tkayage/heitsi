# Phase 7: Admin Write-Path API - Research

**Researched:** 2026-06-24
**Domain:** Go (Chi v5 + pgx/sqlc + goose) tenant-isolated command-write REST API over `gateway.*` source tables with Postgres RLS `WITH CHECK`
**Confidence:** HIGH (grounded in the actual codebase — every recommendation cites a real file)

## Summary

Phase 7 adds a command-write API to the existing `device-gateway` HTTP service so an operator (and a scoped tenant-admin) can CRUD the customer/fleet/vehicle/device/user/subscription estate. The codebase already contains every building block: the `HandlerConfig` + Chi mount pattern (`api/routes.go`), the `sharedconfig.WithTenant` tenant-scoped tx helper, the `RequireRole`/`TenantContext`/`writeJSON`/`forbidden` middleware seam, the transactional-outbox envelope builder (`ingest/outbox.go` + `queries/outbox.sql`), and a fully-worked write-handler precedent in `api/command_handler.go` (CreateCommand: validate → mint UUIDv7 → `WithTenant` tx → insert row + outbox row → 201). The single genuinely new mechanism this phase introduces is **RLS `WITH CHECK` on `gateway.*` write tables** — to date RLS lives ONLY on `read_model.*` (migrations 00006/00011/00013/00015/00016/00017); gateway tables were deliberately RLS-free under decision D-09 ("gateway is the single trusted writer"). That premise no longer holds: the admin BFF connects as the **non-owner `heitsi_app` role** (`cmd/admin-bff/main.go`), so writes through it must be policed by the DB, not just the app.

The critical structural fact: because the write path runs as `heitsi_app`, each writable gateway table needs BOTH (1) explicit DML `GRANT`s to `heitsi_app` (today most gateway tables are owner-only — see 00018/00020 for the scoped-grant precedent) AND (2) `ENABLE` + `FORCE` + `USING`/`WITH CHECK` RLS policies cloned from the read-model pattern (migration 00006). `gateway.tenants` and `gateway.customers` are tenancy roots created by an operator who is *establishing* tenancy, so they are gated at the app layer + `operator` role rather than by a self-referential `WITH CHECK` (CONTEXT decision).

**Primary recommendation:** One new goose migration (00021) adds: RLS `WITH CHECK` + `heitsi_app` DML grants on `gateway.fleets/vehicles/devices/users`, the new `gateway.tenant_subscription` SOURCE table (also FORCE-RLS), and `heitsi_app` DML grants on `gateway.tenants/customers` (operator-app-gated, no RLS). Then add `queries/admin_*.sql` (sqlc-generated, tenant-leading params), an `ingest.BuildSubscriptionOutboxParams` (or generalized builder) for the subscription outbox subject, and a set of handler methods on `*HandlerConfig` mounted on a new role-gated `/admin/<resource>` sub-router — each following the exact `CreateCommand` shape. Prove success criterion #5 with an isolation test cloned from `internal/isolation_test/isolation_test.go` that attempts a cross-tenant INSERT/UPDATE as `heitsi_app` and asserts DB rejection (0 rows / RLS error).

## Architectural Responsibility Map

| Capability | Primary Tier | Secondary Tier | Rationale |
|------------|-------------|----------------|-----------|
| CRUD customer/tenant (MGMT-01) | API / Backend (gateway service, admin BFF) | Database (gateway.tenants/customers) | Operator-only tenancy-root writes; app-layer + operator-role gated |
| CRUD fleets (MGMT-02) | API / Backend | Database (RLS WITH CHECK on gateway.fleets) | Tenant-scoped write; DB enforces tenant on every row |
| CRUD vehicles (MGMT-03) | API / Backend | Database (RLS WITH CHECK on gateway.vehicles) | Same; composite FK keeps vehicle→fleet in-tenant |
| Register/bind/unbind device by serial (MGMT-04) | API / Backend | Database (RLS WITH CHECK on gateway.devices, global UNIQUE serial) | Bind sets vehicle_id+tenant; serial resolvable for ingest tenant-resolution |
| Assign/change subscription plan (MGMT-05) | API / Backend (outbox emit) | Database (gateway.tenant_subscription source) + CDC | Source-table write + outbox_event; CDC propagates to read_model |
| Manage users + roles (MGMT-06) | API / Backend | Database (RLS WITH CHECK on gateway.users) | Tenant-scoped; role vocabulary operator/tenant-admin/viewer (00019) |
| All writes in one WithTenant tx, tenant_id explicit, RLS WITH CHECK (MGMT-07) | API / Backend + Database | — | The security spine; success criterion #5 |

## User Constraints (from CONTEXT.md)

### Locked Decisions
- **API surface:** REST resource routes (`POST/GET/PATCH /admin/<resource>`) on a new role-gated `/admin` Chi sub-router, mounted via the existing `routes.go` pattern. All 7 entity areas (customers/tenants, fleets, vehicles, devices, users, subscription-assignment).
- **Role gating:** `operator` → full + cross-tenant + tenant/customer create; `tenant-admin` → CRUD fleets/vehicles/users within own tenant; `viewer` → no write access.
- **PKs:** server-generated **UUIDv7** (`uuid.NewV7()`), never client-supplied.
- **Validation:** explicit hand-validation per handler (Chi + stdlib, NO binding/validation framework), HTTP 400 with structured field errors. Error body reuses `writeJSON` `{error, code, fields?}`.
- **Idempotency:** device bind-by-serial idempotent (`ON CONFLICT` on globally-unique serial); create endpoints return **409** on duplicate. No global Idempotency-Key header in v1.
- **Updates:** PATCH-style partial update (only provided fields), not PUT full-replace.
- **RLS:** `ENABLE` + `FORCE` ROW LEVEL SECURITY with `USING` and `WITH CHECK` on `gateway.fleets`, `gateway.vehicles`, `gateway.devices`, `gateway.users`. `gateway.tenants`/`gateway.customers` are operator-managed roots — app-layer + `operator` role gated (no self-referential WITH CHECK).
- **Operator cross-tenant writes:** operator supplies target `tenant_id` (path/body); it is set as `app.tenant_id` for the `WithTenant` tx and `WITH CHECK` still enforces every written row matches that `tenant_id`. No superuser/RLS-bypass role.
- **Every write** executes in one `sharedconfig.WithTenant(ctx, pool, tenantID, fn)` tx with `tenant_id` as an explicit sqlc param.
- **Subscription assignment:** writes a NET-NEW `gateway.tenant_subscription` SOURCE table AND emits an `outbox_event`; CDC propagates to `read_model.tenant_subscription`. No direct read-model write.
- **Device binding:** by globally-unique serial (register → bind to vehicle/tenant); telemetry resolves tenant via serial.
- **Outbox:** reuse existing `gateway.outbox_event(aggregate, event_type, subject, payload)` envelope (migration 00009 / `queries/outbox.sql`).
- **Lifecycle deletes:** soft-deactivate (status flag) for customers/devices, not hard row deletes.

### Claude's Discretion
- Exact route paths, request/response DTO field names, sqlc query organization, per-resource validation rules.
- Precise RLS policy SQL wording and the outbox `event_type`/`subject` naming scheme (follow 00009 + Phase 6 conventions).

### Deferred Ideas (OUT OF SCOPE)
- Portal UI for all management operations → Phases 8/9.
- Global Idempotency-Key header support → future hardening.
- Bulk import / CSV onboarding of fleets/vehicles/devices → not in v1.

## Phase Requirements

| ID | Description | Research Support |
|----|-------------|------------------|
| MGMT-01 | Operator create/update/deactivate customer (tenant) | `gateway.tenants`/`customers` exist (00002); add status column for soft-deactivate; operator-role gate; `heitsi_app` DML grant |
| MGMT-02 | Operator/tenant-admin CRUD fleets | `gateway.fleets` exists (00002); add RLS WITH CHECK + grant; composite FK (customer_id, tenant_id) already enforces in-tenant parent |
| MGMT-03 | Operator/tenant-admin CRUD vehicles | `gateway.vehicles` exists; RLS WITH CHECK + grant; composite FK (fleet_id, tenant_id) in place |
| MGMT-04 | Operator register/bind/unbind device by serial | `gateway.devices` + global UNIQUE(serial) (00002/00007); bind sets vehicle_id; `ON CONFLICT (serial)` for idempotent register; composite FK (vehicle_id, tenant_id) |
| MGMT-05 | Operator assign/change subscription plan + emit outbox_event | NEW `gateway.tenant_subscription` source table; outbox builder; existing CDC/Debezium routes verbatim subject (no config change if subject is `telemetry.subscription.*` or similar under captured publication — SEE LANDMINE) |
| MGMT-06 | Operator/tenant-admin manage users + roles | `gateway.users` exists (00005/00019); role CHECK = operator/tenant-admin/viewer; UNIQUE(tenant_id,email); RLS WITH CHECK + grant |
| MGMT-07 | All writes to gateway.* in one WithTenant tx, tenant_id explicit, RLS WITH CHECK, no read-model writes | `sharedconfig.WithTenant` + RLS clone from 00006; isolation test from `internal/isolation_test` |

## Standard Stack

All stack is already locked in CLAUDE.md and present in `services/device-gateway/go.mod` and `packages/*`. **This phase installs ZERO new external packages** — it composes existing primitives.

### Core (already in repo)
| Library | Version | Purpose | Why Standard |
|---------|---------|---------|--------------|
| go-chi/chi | v5 | `/admin` sub-router + URL params | Already the router (`api/routes.go`); `chi.URLParam(r,"id")` used in `command_handler.go` [VERIFIED: codebase] |
| jackc/pgx | v5 | tx + pool; `pgtype.UUID`/`pgtype.Timestamptz` | `WithTenant` uses `pgx.Tx`; handlers use `pgxpool.Pool` [VERIFIED: codebase] |
| sqlc | v1.31.x (pgx/v5 mode) | typed queries from `queries/*.sql` → `db/sqlc/*.go` | `sqlc.yaml` configured; no `emit_interface` (methods on concrete `*Queries`) [VERIFIED: codebase + STATE.md decision] |
| pressly/goose | v3 | migration 00021 (sequential `000NN_*.sql` up/down) | `migrations/` dir, embedded via `embed.go` [VERIFIED: codebase] |
| google/uuid | latest | `uuid.NewV7()` server-minted PKs | Used in `command_handler.go`, `ingest/outbox.go` [VERIFIED: codebase] |
| shared-config | local | `WithTenant(ctx, pool, tenantID, fn)` | `packages/shared-config/tenant_tx.go` [VERIFIED: codebase] |
| shared-events | local | `events.Envelope` (11-field) for outbox payload | `packages/shared-events/envelope.go` [VERIFIED: codebase] |

**Installation:** none. `go generate ./...` (sqlc) + `goose up` after writing the new migration + queries.

## Package Legitimacy Audit

> No external packages are added in this phase. All dependencies are already vendored/in `go.mod` and locked by CLAUDE.md.

| Package | Registry | Verdict | Disposition |
|---------|----------|---------|-------------|
| (none — phase composes existing stack) | — | — | — |

**Packages removed due to [SLOP] verdict:** none
**Packages flagged as suspicious [SUS]:** none

## Architecture Patterns

### System Architecture Diagram

```
  Operator / tenant-admin (JWT bearer)
            │
            ▼
  [admin-bff binary]  RouteSet=RouteSetAdmin, pool = heitsi_app (NON-owner)
            │  cmd/admin-bff/main.go
            ▼
  correlationMiddleware → TenantContext(OIDCAuthenticator)   ← Phase 6 (FROZEN)
            │  resolves tenant_id + role from signed claims
            ▼
  /admin/<resource> Chi group  ─ RequireRole("operator")            (tenant/customer create, cross-tenant)
                               ─ RequireRole("operator","tenant-admin")  (fleets/vehicles/users)
            │
            ▼
  HandlerConfig.<Verb><Resource>(w, r)
     1. tenantID := TenantFromContext  (operator may override via path/body target tenant_id)
     2. parse + hand-validate body (stdlib json.Decoder, MaxBytesReader)  → 400 on bad input
     3. uuid.NewV7() for new-row PK
     4. WithTenant(ctx, h.Pool, tenantID, func(tx) {
            q := sqlc.New(tx)
            q.<Insert|Update|Soft-Deactivate><Resource>(...)   ← RLS WITH CHECK enforces tenant on write
            // subscription path ONLY:
            q.InsertOutboxEvent(BuildSubscriptionOutboxParams(...))
        })                                                      ← single tx, atomic
     5. writeJSON(201 created | 200 patched | 409 conflict | 403 forbidden)
            │
            ▼ (subscription path)
  gateway.tenant_subscription (source)  +  gateway.outbox_event (INSERT)
            │
            ▼  Debezium Server (pgoutput) tails outbox_event WAL, Outbox SMT routes by `subject`
            ▼  NATS JetStream  →  read-model projector  →  read_model.tenant_subscription
```

### Recommended Project Structure (additive, no new dirs required)
```
services/device-gateway/
├── api/
│   ├── admin_customer_handler.go      # MGMT-01 (operator-only)
│   ├── admin_fleet_handler.go         # MGMT-02
│   ├── admin_vehicle_handler.go       # MGMT-03
│   ├── admin_device_handler.go        # MGMT-04 (register/bind/unbind)
│   ├── admin_user_handler.go          # MGMT-06
│   ├── admin_subscription_handler.go  # MGMT-05 (writes source + outbox)
│   └── routes.go                      # EDIT: add mountAdminWriteRoutes()
├── queries/
│   ├── admin_customer.sql  admin_fleet.sql  admin_vehicle.sql
│   ├── admin_device.sql    admin_user.sql   admin_subscription.sql
│   └── (→ sqlc generate → db/sqlc/*.sql.go)
├── ingest/outbox.go                   # EDIT: add BuildSubscriptionOutboxParams + subject const
├── migrations/00021_admin_writepath_rls.sql   # RLS WITH CHECK + grants + tenant_subscription source
└── internal/isolation_test/admin_writepath_isolation_test.go  # success criterion #5 proof
```

### Pattern 1: Tenant-scoped write handler (THE template — clone CreateCommand)
**What:** Every write handler follows `api/command_handler.go::CreateCommand` exactly.
**When to use:** all MGMT write endpoints.
```go
// Source: services/device-gateway/api/command_handler.go (verbatim shape)
func (h *HandlerConfig) CreateFleet(w http.ResponseWriter, r *http.Request) {
    tenantID, ok := TenantFromContext(r.Context())
    if !ok { forbidden(w); return }
    // operator may target another tenant via body/path; tenant-admin is pinned to own tenant.
    r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
    var req createFleetRequest
    if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
        writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"}); return
    }
    // ... hand-validate fields → 400 with {error, code, fields} ...
    id, err := uuid.NewV7()
    if err != nil { writeJSON(w, 500, ...); return }
    werr := sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
        return sqlc.New(tx).InsertFleet(r.Context(), sqlc.InsertFleetParams{
            ID: pgUUID(id), TenantID: pgUUID(tenantID), /* ... */ })
    })
    // map pgx unique-violation → 409; RLS rejection → 403/500; else 201
    writeJSON(w, http.StatusCreated, map[string]string{"id": id.String()})
}
```
Note `pgUUID(uuid.UUID) pgtype.UUID` is a small per-package helper (defined in `command_handler.go` / isolation_test etc.) — define one local to `api` if not already exported there.

### Pattern 2: sqlc tenant-leading queries (tenant_id FIRST param)
**What:** every query takes `tenant_id` as `$1` so the generated Go signature *requires* it.
```sql
-- Source: queries/device.sql + queries/idp.sql conventions
-- name: InsertFleet :one
INSERT INTO gateway.fleets (id, tenant_id, customer_id, name)
VALUES ($1, $2, $3, $4)
RETURNING id, tenant_id, customer_id, name, created_at;

-- name: RegisterDeviceBySerial :one
-- idempotent register: ON CONFLICT on globally-unique serial (00007)
INSERT INTO gateway.devices (id, tenant_id, serial)
VALUES ($1, $2, $3)
ON CONFLICT (serial) DO NOTHING
RETURNING id, tenant_id, vehicle_id, serial, created_at;

-- name: BindDeviceToVehicle :exec
UPDATE gateway.devices SET vehicle_id = $3
WHERE tenant_id = $1 AND id = $2;   -- RLS WITH CHECK also guards the new row image
```
Because writes run under FORCE RLS, the explicit `tenant_id` predicate is belt-and-suspenders with the policy — keep BOTH (matches read-model query convention; the predicate is the app-layer enforcement, RLS is the DB backstop).

### Pattern 3: RLS WITH CHECK on a gateway write table (clone migration 00006/00016)
```sql
-- Source: migrations/00006_read_model_rls.sql + 00016 + 00018 grant pattern
-- +goose Up
GRANT SELECT, INSERT, UPDATE, DELETE ON gateway.fleets TO heitsi_app;
ALTER TABLE gateway.fleets ENABLE ROW LEVEL SECURITY;
ALTER TABLE gateway.fleets FORCE  ROW LEVEL SECURITY;   -- FORCE polices the owner too (Pitfall: bare ENABLE skips owner)
CREATE POLICY tenant_isolation ON gateway.fleets
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);
```
Repeat for `gateway.vehicles`, `gateway.devices`, `gateway.users`. The two-arg `current_setting('app.tenant_id', true)` + `NULLIF(...,'')` is the FAIL-CLOSED form: a context-less write sees the policy as `tenant_id = NULL` → never true → rejected, never a raised "unrecognized parameter" error.

### Pattern 4: Outbox emission for subscription assignment (clone BuildCommandOutboxParams)
```go
// Source: services/device-gateway/ingest/outbox.go::BuildCommandOutboxParams
// Add a server-side allow-list subject constant alongside the existing seven:
const subjectSubscriptionAssigned = "telemetry.subscription.assigned" // or "tenant.subscription.assigned"
// Build the 11-field events.Envelope, marshal to payload, return InsertOutboxEventParams.
// Emit INSIDE the same WithTenant tx as the gateway.tenant_subscription write.
```
The subject is ALWAYS chosen from the server allow-list, NEVER minted from request data (Pitfall 5 / threat T-05-03).

### Anti-Patterns to Avoid
- **Writing `read_model.tenant_subscription` directly** — the read model is CDC-projected only; the source of truth is the new `gateway.tenant_subscription`. Direct write = success criterion #3 violation.
- **`SET` (session-level) app.tenant_id** — must be `set_config(..., true)` (transaction-local). `WithTenant` already does this; never bypass it.
- **Bare `ENABLE ROW LEVEL SECURITY` without `FORCE`** — the table owner (migration role) silently bypasses RLS; the `heitsi_app` non-owner write would still pass but the test seeded as owner would be misleading.
- **Minting an outbox subject from request data** — always allow-list.
- **Client-supplied PKs** — always `uuid.NewV7()` server-side.
- **Adding a `tenant_id` predicate to `GetDeviceBySerialAny`** — that ingest bootstrap lookup is the one sanctioned tenant-unscoped read; binding-by-serial preserves global UNIQUE(serial) so it stays single-match.

## Don't Hand-Roll

| Problem | Don't Build | Use Instead | Why |
|---------|-------------|-------------|-----|
| Tenant-scoped tx + RLS context | a custom `SET app.tenant_id` wrapper | `sharedconfig.WithTenant` | Already correct (tx-local set_config, bound param, auto-reset on pooled conn) |
| Outbox envelope | a new event struct | `events.Envelope` + `ingest` builders | 11-field contract is frozen across all producers/consumers (D-10) |
| Outbox → NATS bridge | any Go publish code | Debezium Server Outbox SMT (already configured) | `application.properties` routes by `subject` column verbatim; Debezium is the ONLY publisher |
| Role gating | per-handler role checks | `RequireRole(...)` middleware on the route group | `api/middleware.go` (FROZEN seam) |
| Auth / tenant resolution | any token parsing | Phase 6 `OIDCAuthenticator` (FROZEN) | tenant_id+role from signed claims only |
| JSON error responses | bespoke writers | `writeJSON` + `forbidden` | established `{error, code, fields?}` convention |
| Cross-tenant write rejection | app-only checks | RLS `WITH CHECK` (DB enforces) | success criterion #5 demands DB-level rejection |

**Key insight:** Phase 7 is almost entirely *composition* of existing, tested primitives. The only net-new mechanism is RLS on gateway tables (a clone of the read-model RLS migration) and the `gateway.tenant_subscription` source table.

## Runtime State Inventory

> Not a rename/refactor phase — but it introduces a new source table and changes the RLS posture of four existing gateway tables. Relevant carry-state:

| Category | Items Found | Action Required |
|----------|-------------|------------------|
| Stored data | Existing rows in `gateway.fleets/vehicles/devices/users` were inserted by the OWNER with no `app.tenant_id`. After FORCE RLS is enabled, owner-path reads still work (migrations run as owner); but any *existing* `heitsi_app` access path must now run under `WithTenant` or it sees zero rows. | Audit: confirm no current `heitsi_app` code reads these four tables outside `WithTenant`. The OIDC authenticator reads `gateway.users` via `UpsertUserBySub` WITHOUT a tenant context (JIT provision) — SEE LANDMINE below; FORCE RLS on `gateway.users` could break Phase 6 JIT provisioning. |
| Live service config | Debezium `application.properties` captures `gateway.outbox_event` only; subscription outbox rows ride the existing pipeline IF the subject is publishable by the existing stream. | Verify the new subscription subject falls under the provisioned NATS stream's subjects (or extend stream subjects). No Debezium table-list change needed (still outbox_event). |
| OS-registered state | None. | None. |
| Secrets/env vars | `heitsi_app` DSN (admin-bff `DATABASE_URL`) unchanged. | None — new grants are DDL, not credentials. |
| Build artifacts | sqlc-generated `db/sqlc/*.sql.go` regenerated after new queries. | `go generate ./...` / `sqlc generate`; commit generated code (house convention). |

## Common Pitfalls

### Pitfall 1: FORCE RLS on `gateway.users` breaks Phase 6 JIT provisioning (HIGHEST RISK)
**What goes wrong:** `OIDCAuthenticator.jitProvision()` calls `UpsertUserBySub` (an `ON CONFLICT (idp_sub)` upsert on `gateway.users`) BEFORE any tenant context is established for some paths, and it runs as `heitsi_app`. If `gateway.users` gets FORCE RLS `WITH CHECK`, that upsert must run with `app.tenant_id` set to the user's tenant or the INSERT's `WITH CHECK` rejects it / the SELECT-on-conflict sees zero rows.
**Why it happens:** today `gateway.users` has NO RLS (D-09); Phase 6 grants (00020) gave `heitsi_app` SELECT/INSERT/UPDATE assuming owner-equivalent visibility.
**How to avoid:** verify `jitProvision` already wraps its write in `WithTenant(tenantID)` (the tenant is resolved from `idp_org_map` first). If it does NOT, either (a) wrap it, or (b) reconsider whether `gateway.users` gets FORCE RLS this phase vs. a USING/WITH CHECK that the JIT path can satisfy. **This must be checked against `api/oidc_authenticator.go` before writing the migration.** Add a Phase-6 regression test to the migration's verification.
**Warning signs:** Phase 6 auth tests (`TestOIDCAuthenticator_*`, `TestBFFTenantIsolation_OIDC`) fail after applying 00021.

### Pitfall 2: Operator cross-tenant create needs the target tenant in `app.tenant_id`
**What goes wrong:** an operator creating a fleet for tenant B authenticates with their OWN tenant claim, but the row must be written under tenant B. If `WithTenant` is called with the operator's own tenant, the `WITH CHECK` rejects the tenant-B row.
**How to avoid:** for operator-role write handlers, resolve the *target* `tenant_id` from the path/body and pass THAT to `WithTenant` (and as the explicit sqlc param). Gate this override behind `RequireRole("operator")` so tenant-admins can never set a foreign tenant. tenant-admin handlers always use `TenantFromContext` (own tenant).
**Warning signs:** operator create returns 403/500 with an RLS violation; cross-tenant create test fails.

### Pitfall 3: Tenancy roots (`gateway.tenants`/`customers`) and the WITH CHECK paradox
**What goes wrong:** an operator creating a brand-new tenant has no pre-existing tenant context that matches the new tenant id; a self-referential `WITH CHECK (id = app.tenant_id)` is awkward and the seed-style INSERT problem (see migration 00016 header) bites.
**How to avoid:** per CONTEXT decision, DO NOT put RLS on `gateway.tenants`/`customers`. Gate them at the app layer with `RequireRole("operator")` only. Grant `heitsi_app` DML on them so the operator path works. Document this as the deliberate exception (mirrors why `read_model.subscription_plan` is RLS-free).

### Pitfall 4: New `gateway.tenant_subscription` source table name collision with the read model
**What goes wrong:** `read_model.tenant_subscription` already exists (00016). The new SOURCE table is `gateway.tenant_subscription` — distinct schema, same base name. sqlc generates a model per table; ensure query files reference the schema-qualified name and the generated Go type names don't clash confusingly.
**How to avoid:** schema-qualify everywhere (`gateway.tenant_subscription`). The source table is the source-of-truth this phase introduces; CDC propagates it to the read model (never write the read model directly).

### Pitfall 5: Soft-deactivate needs a status column that may not exist yet
**What goes wrong:** CONTEXT mandates soft-deactivate (status flag) for customers and devices, but `gateway.customers` (00002) and `gateway.devices` (00002) have NO status/active column today.
**How to avoid:** add `status text NOT NULL DEFAULT 'active' CHECK (...)` (or `deactivated_at timestamptz`) to `gateway.customers` and `gateway.devices` in migration 00021. Deactivate = UPDATE status, not DELETE.

### Pitfall 6: Unique-violation → 409 mapping
**What goes wrong:** a duplicate create (e.g. duplicate `UNIQUE(tenant_id, email)` on users, or `UNIQUE(serial)` on a non-idempotent device register) surfaces as a generic 500.
**How to avoid:** inspect the pgx error for a `*pgconn.PgError` with `Code == "23505"` (unique_violation) and map to 409. For device register-by-serial, prefer `ON CONFLICT (serial) DO NOTHING ... RETURNING` and treat 0 returned rows as the idempotent/conflict case.

## Code Examples

### Mounting the new role-gated admin write routes
```go
// Source: services/device-gateway/api/routes.go (mountCommandRoutes shape)
func mountAdminWriteRoutes(r chi.Router, config *HandlerConfig) {
    // Operator-only tenancy-root + cross-tenant operations.
    r.Group(func(r chi.Router) {
        r.Use(RequireRole("operator"))
        r.Post("/admin/customers", config.CreateCustomer)
        r.Patch("/admin/customers/{id}", config.UpdateCustomer)
        r.Post("/admin/customers/{id}/deactivate", config.DeactivateCustomer)
        r.Post("/admin/devices", config.RegisterDevice)              // register by serial
        r.Post("/admin/subscriptions", config.AssignSubscription)    // source + outbox
    })
    // Operator OR tenant-admin, scoped to own tenant for tenant-admin.
    r.Group(func(r chi.Router) {
        r.Use(RequireRole("operator", "tenant-admin"))
        r.Post("/admin/fleets", config.CreateFleet)
        r.Patch("/admin/fleets/{id}", config.UpdateFleet)
        r.Post("/admin/vehicles", config.CreateVehicle)
        r.Patch("/admin/vehicles/{id}", config.UpdateVehicle)
        r.Post("/admin/devices/{id}/bind", config.BindDevice)
        r.Post("/admin/devices/{id}/unbind", config.UnbindDevice)
        r.Post("/admin/users", config.CreateUser)
        r.Patch("/admin/users/{id}", config.UpdateUserRole)
    })
}
// then in Handler()'s RouteSetAdmin case (and RouteSetGateway if desired): mountAdminWriteRoutes(r, config)
```
Note: there is already a placeholder `mountProtectedRoutes` with `GET /admin/ping` under `RequireRole("tenant-admin")`. Keep route paths from colliding; the new write routes are distinct verbs/paths.

### Cross-tenant write rejection test (success criterion #5)
```go
// Source: clone internal/isolation_test/isolation_test.go (lines 87-117)
// As heitsi_app under tenant B's WithTenant, attempt to INSERT/UPDATE a gateway.fleets
// row carrying tenant A's id; assert the WITH CHECK rejects it (RLS error) OR a
// no-predicate UPDATE on tenant A's row affects 0 rows. Seed tenant A's row under
// tenant A's WithTenant first. Connect via appDSN (heitsi_app), never adminDSN.
```

## State of the Art

| Old Approach | Current Approach | When Changed | Impact |
|--------------|------------------|--------------|--------|
| Gateway tables RLS-free (D-09: single trusted writer) | Writable tenant gateway tables get FORCE RLS WITH CHECK | This phase (Phase 7) | The admin BFF writes as non-owner `heitsi_app`; DB must enforce tenant, not just app |
| `tenant_subscription` exists only as read model (00016) | `gateway.tenant_subscription` source table introduced; CDC projects to read model | This phase | Source-of-truth lives in gateway; read model becomes derived |
| Writes only on ingest hot path (owner role) | Admin command-write path on `heitsi_app` | This phase | Requires explicit `heitsi_app` DML grants per table (precedent: 00018, 00020) |

**Deprecated/outdated:** D-09 ("NO gateway-schema table gets RLS") is now scoped to the *hot ingest path* tables only; writable tenant-management tables are the documented exception starting this phase. Migration 00021 should state this explicitly (as 00018/00020 narrated their gateway-grant exceptions).

## Assumptions Log

| # | Claim | Section | Risk if Wrong |
|---|-------|---------|---------------|
| A1 | `jitProvision`/`UpsertUserBySub` runs (or can run) under a `WithTenant` context, so FORCE RLS on `gateway.users` won't break Phase 6 | Pitfall 1 | HIGH — could break all OIDC logins; MUST verify against `api/oidc_authenticator.go` before finalizing the migration. If it cannot, defer `gateway.users` RLS or use a policy the JIT path satisfies. |
| A2 | The subscription outbox subject (e.g. `telemetry.subscription.assigned`) is publishable by the existing provisioned NATS JetStream stream without a stream-subjects change | Runtime State Inventory / Pitfall 4 | MEDIUM — if the stream's subject filter doesn't cover it, the message is dropped (no-responders); may need to extend `broker.EnsureStream` subjects. Verify the provisioned stream subject list. |
| A3 | Next migration number is 00021 (highest existing is 00020) | Recommended Structure | LOW — trivially verifiable; just don't collide. |
| A4 | `gateway.customers` and `gateway.devices` lack a status/active column and one must be added for soft-deactivate | Pitfall 5 | LOW — confirmed from 00002 DDL read; additive migration. |
| A5 | A `pgUUID`/`pgtype.UUID` helper is available/definable in package `api` (used in command_handler & isolation_test) | Pattern 1 | LOW — pattern is everywhere in the codebase. |

## Open Questions (RESOLVED)

1. **Does FORCE RLS on `gateway.users` break the Phase 6 JIT-provisioning upsert?** (A1)
   - What we know: `UpsertUserBySub` is `ON CONFLICT (idp_sub)`, runs as `heitsi_app`, granted SELECT/INSERT/UPDATE in 00020. Tenant is resolved from `idp_org_map` before provisioning.
   - What's unclear: whether the upsert is wrapped in `WithTenant(resolvedTenant)` today.
   - **RESOLVED:** Plan 07-01 Task 1 confirmed `jitProvision` calls `UpsertUserBySub` UNwrapped (oidc_authenticator.go:157) with `tenantID` already resolved at line 102; the plan wraps the upsert in `WithTenant(tenantID)` BEFORE Task 2 enables FORCE RLS on `gateway.users`, gated by the Phase-6 OIDC regression run.

2. **Subscription outbox subject + stream coverage** (A2)
   - **RESOLVED:** Plan 07-02 Task 2 adds an allow-listed `subjectSubscriptionAssigned` const; `broker/provision.go:64` `streamSubjects = ["telemetry.>", "device.>"]` already captures `telemetry.subscription.assigned`, so no `EnsureStream` change is needed. Plan 07-04 Task 2 asserts the outbox round-trip (no direct read-model write).

3. **Does the operator override of target `tenant_id` need a guard that the target tenant exists?**
   - **RESOLVED:** Plan 07-03 maps the FK `23503` foreign_key_violation to HTTP 400 via `mapWriteError`; the DB FK to `gateway.tenants(id)` is the authoritative backstop, so no separate pre-check is required.

## Environment Availability

| Dependency | Required By | Available | Version | Fallback |
|------------|------------|-----------|---------|----------|
| PostgreSQL (logical WAL) | RLS + CDC | ✓ (dev compose) | 16.x | — |
| Debezium Server | subscription outbox → read model | ✓ (compose) | 3.5.x | — |
| NATS JetStream | event transport | ✓ (compose) | 2.11.x | — |
| sqlc CLI | regenerate queries | assume ✓ (used through v1.0) | 1.31.x | — |
| goose CLI | apply 00021 | assume ✓ | v3 | embedded run on boot |
| testcontainers-go | integration/isolation tests | ✓ (used in isolation_test) | — | — |

**Missing dependencies with no fallback:** none identified (all present in the dev compose stack).

## Validation Architecture

> nyquist_validation assumed enabled (no `.planning/config.json` override read in this session; treat as enabled).

### Test Framework
| Property | Value |
|----------|-------|
| Framework | Go `testing` + `stretchr/testify` + `testcontainers-go` |
| Config file | none (Go convention) |
| Quick run command | `go test ./services/device-gateway/api/... -short` |
| Full suite command | `go test ./services/device-gateway/...` (container-backed; drops `-short`) |

### Phase Requirements → Test Map
| Req ID | Behavior | Test Type | Automated Command | File Exists? |
|--------|----------|-----------|-------------------|-------------|
| MGMT-01 | operator create/update/deactivate customer | unit+integration | `go test ./services/device-gateway/api/ -run TestAdminCustomer` | ❌ Wave 0 |
| MGMT-02/03 | CRUD fleets/vehicles under WithTenant | integration | `go test ./services/device-gateway/api/ -run TestAdminFleet -run TestAdminVehicle` | ❌ Wave 0 |
| MGMT-04 | register/bind/unbind device by serial; serial resolvable | integration | `go test ./services/device-gateway/api/ -run TestAdminDevice` | ❌ Wave 0 |
| MGMT-05 | subscription assign emits outbox_event; CDC → read model | integration | `go test ./services/device-gateway/... -run TestAdminSubscriptionOutbox` | ❌ Wave 0 |
| MGMT-06 | manage users + roles | integration | `go test ./services/device-gateway/api/ -run TestAdminUser` | ❌ Wave 0 |
| MGMT-07 | cross-tenant write rejected by DB (RLS WITH CHECK) | integration | `go test ./services/device-gateway/internal/isolation_test/ -run TestAdminWritePathIsolation` | ❌ Wave 0 |
| (regression) | Phase-6 OIDC auth still passes after gateway.users RLS | integration | `go test ./services/device-gateway/api/ -run TestOIDC` | ✅ exists (06) |

### Sampling Rate
- **Per task commit:** `go build ./... && go test ./services/device-gateway/api/... -short`
- **Per wave merge:** `go test ./services/device-gateway/... ` (container-backed isolation + outbox round-trip)
- **Phase gate:** full suite green incl. the cross-tenant-rejection and Phase-6 regression tests.

### Wave 0 Gaps
- [ ] `internal/isolation_test/admin_writepath_isolation_test.go` — cross-tenant write rejection (MGMT-07, success #5)
- [ ] `api/admin_*_handler_test.go` per resource — validation 400s, 409 conflict, role gating
- [ ] subscription outbox round-trip test (MGMT-05) — assert `gateway.outbox_event` row emitted in the same tx; optionally CDC end-to-end
- [ ] Phase-6 regression run wired into the migration's verification (Pitfall 1)

## Security Domain

> `security_enforcement` assumed enabled.

### Applicable ASVS Categories
| ASVS Category | Applies | Standard Control |
|---------------|---------|-----------------|
| V2 Authentication | yes (inherited) | Phase 6 `OIDCAuthenticator` (FROZEN) — JWKS-verified claims only |
| V3 Session Management | yes (inherited) | server-side OIDC session (Phase 6/portals) |
| V4 Access Control | **yes (core)** | `RequireRole("operator"/"tenant-admin")` + RLS `WITH CHECK` (DB-enforced tenant isolation) |
| V5 Input Validation | **yes** | hand-validation per handler (stdlib), `http.MaxBytesReader` body cap, `uuid.Parse` on path ids, allow-listed enums (roles, plan codes), server-minted PKs |
| V6 Cryptography | no (none hand-rolled this phase) | — |

### Known Threat Patterns for Go/pgx/RLS write-path
| Pattern | STRIDE | Standard Mitigation |
|---------|--------|---------------------|
| Cross-tenant write (operator/tenant-admin escalation) | Elevation/Tampering | RLS `WITH CHECK` keyed on `app.tenant_id`; operator override gated by `RequireRole("operator")`; tenant-admin pinned to `TenantFromContext` |
| SQL injection via tenant_id/serial | Tampering | sqlc bound params (`$N`), never interpolation |
| Outbox subject injection | Tampering | server-side allow-list subject const, never request-derived |
| Mass assignment / client-supplied PK | Tampering | UUIDv7 server-minted; PATCH applies only allow-listed fields |
| Unbounded body DoS | DoS | `http.MaxBytesReader` (precedent: `command_handler.go`) |
| RLS owner-bypass | Elevation | `FORCE ROW LEVEL SECURITY` + tests connect as non-owner `heitsi_app` |
| Tenancy-root over-permission | Elevation | `gateway.tenants/customers` operator-only at app layer; FK backstop to tenants |

## Sources

### Primary (HIGH confidence — codebase ground truth)
- `services/device-gateway/api/routes.go` — HandlerConfig, RouteSet, mount pattern, writeJSON
- `services/device-gateway/api/middleware.go` + `api/auth.go` — TenantContext, RequireRole, TenantFromContext, forbidden (FROZEN seam)
- `services/device-gateway/api/command_handler.go` — THE write-handler template (validate → WithTenant → row+outbox → 201)
- `services/device-gateway/api/subscription_handler.go` — read-path WithTenant precedent
- `packages/shared-config/tenant_tx.go` — WithTenant (tx-local set_config app.tenant_id)
- `packages/shared-events/envelope.go` + `services/device-gateway/ingest/outbox.go` — 11-field envelope + outbox builders + subject allow-list
- `services/device-gateway/migrations/00002` (entity tables), `00005`/`00019` (users + role vocab), `00007` (global serial UNIQUE), `00006`/`00016` (read-model RLS WITH CHECK template), `00009` (outbox_event + Debezium grants), `00018`/`00020` (heitsi_app gateway-grant precedents)
- `services/device-gateway/queries/device.sql`, `idp.sql`, `outbox.sql`, `subscription.sql` — sqlc tenant-leading conventions, ON CONFLICT idempotency
- `services/device-gateway/internal/isolation_test/isolation_test.go` — cross-tenant rejection test template (non-owner appPool)
- `infrastructure/docker/debezium/application.properties` — Outbox SMT routes by `subject` column verbatim; Debezium is the only publisher
- `services/device-gateway/cmd/admin-bff/main.go` — admin BFF uses RouteSetAdmin + heitsi_app pool
- `services/device-gateway/sqlc.yaml` — pgx/v5 mode, no emit_interface

### Secondary (MEDIUM confidence)
- `.claude/CLAUDE.md` Technology Stack — locked picks (Chi/pgx/sqlc/goose/UUIDv7/RLS-as-backstop)
- `.planning/phases/07-admin-write-path-api/07-CONTEXT.md` — user decisions

## Project Constraints (from CLAUDE.md)
- Backend Go (Chi or Gin → Chi v5 here); PostgreSQL + pgx + sqlc; goose migrations; UUIDv7 PKs (time-ordered); `tenant_id` everywhere + RLS as defense-in-depth; structured `slog` with correlation IDs; env config via `caarlos0/env`.
- NO ORM, NO binding/validation framework (hand-validate). sqlc `sql_package: pgx/v5`.
- Multi-tenancy is a HARD requirement: no query/mutation without tenant context; repository layer takes `tenant_id` as a param so a tenant-less query won't compile.
- Definition of Done: migrations where needed, handlers, tenant isolation enforced, basic validation, structured logs w/ correlation IDs, error handling, unit tests for business logic, integration tests where applicable, documented in service README.
- GSD workflow enforcement: edits go through a GSD command (this is planning research, not edits).

## Metadata

**Confidence breakdown:**
- Standard stack: HIGH — entirely existing, locked, in-repo; zero new packages.
- Architecture / patterns: HIGH — direct clones of CreateCommand, read-model RLS migration, outbox builder, isolation test.
- Pitfalls: HIGH for #2–#6 (read from DDL/handlers); the gateway.users-RLS-vs-JIT interaction (#1) is HIGH-risk but needs one confirmatory read of `api/oidc_authenticator.go` in Wave 0.

**Recommended task breakdown (for the planner):**
1. **Wave 0 / migration 00021:** RLS `WITH CHECK` + FORCE + `heitsi_app` DML grants on `gateway.fleets/vehicles/devices/users`; add status/deactivated columns to `gateway.customers`+`gateway.devices`; `heitsi_app` DML grants on `gateway.tenants/customers` (no RLS); create `gateway.tenant_subscription` source table (FORCE RLS). FIRST resolve Open Q1 (oidc_authenticator JIT under WithTenant) before enabling RLS on `gateway.users`.
2. sqlc queries: `queries/admin_{customer,fleet,vehicle,device,user,subscription}.sql` → `sqlc generate`.
3. Outbox: add subscription subject const + `BuildSubscriptionOutboxParams` in `ingest/outbox.go`.
4. Handlers: `api/admin_*_handler.go` (clone CreateCommand shape); operator-tenant-override logic for cross-tenant create.
5. Routes: `mountAdminWriteRoutes` in `routes.go`, wired into RouteSetAdmin.
6. Tests: cross-tenant rejection isolation test (success #5), per-resource handler tests, subscription outbox round-trip, Phase-6 OIDC regression.

**Research date:** 2026-06-24
**Valid until:** 2026-07-24 (stable internal stack; re-check only if the gateway schema or Debezium config changes)
