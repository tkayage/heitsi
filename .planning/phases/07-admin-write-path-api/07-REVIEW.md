---
phase: 07-admin-write-path-api
reviewed: 2026-06-24T00:00:00Z
depth: standard
files_reviewed: 23
files_reviewed_list:
  - services/device-gateway/api/admin_common.go
  - services/device-gateway/api/admin_common_test.go
  - services/device-gateway/api/admin_customer_handler.go
  - services/device-gateway/api/admin_device_handler.go
  - services/device-gateway/api/admin_fleet_handler.go
  - services/device-gateway/api/admin_handler_test.go
  - services/device-gateway/api/admin_subscription_handler.go
  - services/device-gateway/api/admin_subscription_test.go
  - services/device-gateway/api/admin_user_handler.go
  - services/device-gateway/api/admin_vehicle_handler.go
  - services/device-gateway/api/oidc_authenticator.go
  - services/device-gateway/api/routes.go
  - services/device-gateway/ingest/outbox.go
  - services/device-gateway/ingest/outbox_test.go
  - services/device-gateway/internal/isolation_test/admin_writepath_isolation_test.go
  - services/device-gateway/migrations/00021_admin_writepath_rls.sql
  - services/device-gateway/queries/admin_customer.sql
  - services/device-gateway/queries/admin_device.sql
  - services/device-gateway/queries/admin_fleet.sql
  - services/device-gateway/queries/admin_subscription.sql
  - services/device-gateway/queries/admin_user.sql
  - services/device-gateway/queries/admin_vehicle.sql
  - services/device-gateway/queries/device.sql
findings:
  critical: 1
  warning: 4
  info: 3
  total: 8
status: fixed
fix_report: .planning/phases/07-admin-write-path-api/07-REVIEW-FIX.md
fixed_iteration: 1
---

# Phase 7: Code Review Report

**Reviewed:** 2026-06-24T00:00:00Z
**Depth:** standard
**Files Reviewed:** 23
**Status:** issues_found

## Summary

Phase 7 implements the admin write-path API: role-gated entity CRUD handlers, the
`resolveTargetTenant` operator-override gate, the subscription-assignment source +
outbox tx, and migration 00021 (FORCE RLS WITH CHECK on the gateway management tables).

The core security spine is solid and well-tested. The `resolveTargetTenant` gate
correctly pins tenant-admins to their own tenant; the operator override is unit-tested
both ways; the RLS WITH CHECK is exercised against a real non-owner role in
`TestAdminWritePathIsolation`; outbox subjects are server-side consts (no request-derived
NATS subject injection); the subscription path writes only the gateway source + outbox,
never `read_model.tenant_subscription` directly; and `jitProvision` is correctly wrapped
in `WithTenant` so the new `gateway.users` FORCE RLS does not break OIDC login.

However, there is one genuine **BLOCKER**: the new `gateway.tenant_subscription` table
has **no foreign key to `gateway.tenants`**, which breaks the documented and test-assumed
"unknown target tenant → 400" guarantee and allows an operator to silently persist (and
CDC-emit) orphan subscription rows for tenants that do not exist. Several warnings cover a
real operator-cannot-manage-foreign-tenant functional gap on the update/deactivate paths,
a migration-Down irreversibility on the soft-delete columns, and inaccurate doc comments.

## Critical Issues

### CR-01: `gateway.tenant_subscription` has no FK to `gateway.tenants` — orphan subscriptions silently succeed

**Status:** FIXED (commit 69fece3) — FK added, regression test asserts unknown-tenant → 400.


**File:** `services/device-gateway/migrations/00021_admin_writepath_rls.sql:51-60`
**Issue:**
The new source table is created with **no foreign key on `tenant_id`**:

```sql
CREATE TABLE gateway.tenant_subscription (
    tenant_id   uuid        NOT NULL,   -- NO "REFERENCES gateway.tenants(id)"
    id          uuid        NOT NULL,
    plan_code   text        NOT NULL,
    ...
);
```

Every other tenant-scoped management table (`fleets`, `vehicles`, `devices`, `users`)
declares `tenant_id uuid NOT NULL REFERENCES gateway.tenants(id)` (00002/00005). This
table omits it.

The `AssignSubscription` handler doc (admin_subscription_handler.go:55-56) explicitly
claims: *"An unknown target tenant surfaces as an FK violation → 400 via mapWriteError."*
That FK does not exist, so the claim is false. Concretely, an **operator** can POST
`/admin/subscriptions` with `target_tenant_id` set to a random/non-existent UUID:

1. `resolveTargetTenant` returns that UUID (operator override).
2. `WithTenant(tenantID)` sets `app.tenant_id` to it; the RLS WITH CHECK passes because
   the inserted row's `tenant_id` equals the GUC — RLS validates equality, not existence.
3. `UpsertGatewayTenantSubscription` inserts with no FK to reject it → **201/200 success**.
4. A `telemetry.subscription.assigned` outbox row is emitted and CDC projects an
   entitlement for a tenant that does not exist (data-integrity corruption / phantom
   tenant entitlement).

This is a real data-integrity defect and a divergence between the as-built schema and the
asserted security contract. The existing test (`admin_subscription_test.go`) only seeds a
valid tenant, so it never exercises the unknown-tenant path and does not catch this.

**Fix:** Add the FK so an unknown tenant is rejected (23503 → 400 via the existing
`mapWriteError`), matching the sibling tables and the handler's own documentation:

```sql
CREATE TABLE gateway.tenant_subscription (
    tenant_id   uuid        NOT NULL REFERENCES gateway.tenants(id),
    id          uuid        NOT NULL,
    plan_code   text        NOT NULL,
    status      text        NOT NULL DEFAULT 'active',
    started_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, id),
    UNIQUE (tenant_id, plan_code)
);
```

Add a test case asserting an operator assignment to an unseeded tenant returns 400 and
writes no outbox row.

## Warnings

### WR-01: Operators cannot update/deactivate/bind in a foreign tenant — silent no-op (404)

**Status:** FIXED (commit 683f2fe) — operator override now symmetric via ?target_tenant_id=; tenant-admin still pinned.


**File:** `services/device-gateway/api/admin_customer_handler.go:78` (and the same pattern
at admin_customer_handler.go:111, admin_fleet_handler.go:84, admin_fleet_handler.go:118,
admin_vehicle_handler.go:82, admin_vehicle_handler.go:116, admin_device_handler.go:88,
admin_device_handler.go:120, admin_device_handler.go:151, admin_user_handler.go:87)
**Issue:**
Every non-create handler calls `resolveTargetTenant(r, uuid.Nil)`, hardcoding the override
to "none". For an **operator**, this means the write always runs under the operator's *own*
tenant context, even though create handlers accept `target_tenant_id`. Consequences:

- An operator who creates a customer/fleet/user for tenant B (allowed) can never
  rename, deactivate, bind, or change the role of those rows — the WHERE/RLS scopes to the
  operator's own tenant, the row is invisible, and the handler returns **404** for a row
  that demonstrably exists. The cross-tenant admin surface is create-only.
- This is an inconsistent and surprising authorization model: `customers` is an
  operator-only resource (tenancy root) yet operators cannot administer foreign-tenant
  customers post-creation.

This is not a tenant-*leak* (it fails closed), but it is a functional/authorization defect
that makes the operator role unable to perform its stated job across tenants, and it
contradicts the create-path capability.

**Fix:** Parse and honor `target_tenant_id` on the update/deactivate/bind paths for the
operator (e.g. accept it from the body or a query param and pass it through
`resolveTargetTenant`), so operator override is symmetric with create. If create-only
cross-tenant is *intended*, document it explicitly and reclassify the 404 messaging — but
the current asymmetry appears accidental.

### WR-02: Migration 00021 Down is not faithfully reversible — soft-delete state is destroyed and `status` values lost

**Status:** FIXED (commit ea00edc) — lossy Down + binary version-coupling documented (00019 precedent).


**File:** `services/device-gateway/migrations/00021_admin_writepath_rls.sql:141-144`
**Issue:**
Success criterion #5 requires the Down to be reversible. The Down does
`DROP TABLE gateway.tenant_subscription` (acceptable for a new table) and
`DROP COLUMN status` on `gateway.customers`/`gateway.devices`. Dropping the `status`
columns **destroys all soft-deactivation state**: any customer/device deactivated via the
new soft-delete handlers (`status='inactive'`) is silently resurrected to "active" on a
down-then-up cycle, because the re-added column defaults every row back to `'active'`.
A Down that loses business state on rollback is not a clean reversal and can mask a
deactivation in an emergency rollback (a deactivated/abusive device comes back online).

Additionally, after Down runs, the in-tree queries `queries/device.sql` (`GetDeviceBySerial`,
`GetDeviceByID`, `CreateDevice`) and `queries/admin_device.sql` all `SELECT ... status`,
so the prior binary would fail (`column "status" does not exist`) against a rolled-back
schema. The migration and the code that depends on it are version-coupled in a way the
Down does not acknowledge.

**Fix:** Document the lossy/irreversible nature of the `status` drop in the Down (as was
done for 00019 in commit 2714af7), or make the Down a no-op for the columns / guard the
SELECTs. At minimum, add a comment so an operator running Down understands soft-delete
state is discarded.

### WR-03: `DeleteFleet`/`DeleteVehicle`/`DeleteUser` are unmounted dead handlers (hard-DELETE) contradicting the soft-delete lifecycle rule

**Status:** FIXED (commit dd107c4) — dead handlers + queries removed, sqlc regenerated.


**File:** `services/device-gateway/api/admin_fleet_handler.go:112` (also
admin_vehicle_handler.go:110, admin_user_handler.go:114)
**Issue:**
These three handlers perform a **hard `DELETE`** and their own comments admit they are
*"not mounted in Plan 03's route set"* — they exist only to give the `DeleteFleet`/
`DeleteVehicle`/`DeleteUser` sqlc funcs a caller. This is dead, unreachable handler code
that:
1. Cannot be exercised by any route (untested behavior shipped into the binary).
2. Implements hard-DELETE semantics that directly conflict with the phase's stated
   soft-deactivate lifecycle rule (customers/devices soft-deactivate; here fleets/
   vehicles/users hard-delete with cascade-FK risk to children).

Shipping unreachable write handlers that violate the lifecycle convention is a
maintainability and future-footgun defect: a later route wiring could expose a
hard-delete that was never reviewed against cascade behavior or tenant isolation under
load.

**Fix:** Either delete these handlers and their queries until the admin portal genuinely
needs them, or mount them behind the operator gate with explicit tests and a documented
cascade/soft-delete decision. Do not keep unreachable write code "for completeness."

### WR-04: `mapRole` silently elevates unknown elevated-sounding roles to tenant-admin

**Status:** FIXED (commit 9dca832) — exact-match canonical roles only; admin/owner no longer elevate; unit test added.


**File:** `services/device-gateway/api/oidc_authenticator.go:209-231`
**Issue:**
`mapRole` folds the literal IdP role names `"admin"` and `"owner"` (not part of the heitsi
vocabulary) into the highest-privilege heitsi role `tenant-admin`:

```go
case "tenant-admin", "admin", "owner":
    sawAdmin = true
```

This is a privilege-elevation surface driven entirely by IdP-side role naming. If the
Zitadel project ever defines an `"admin"` or `"owner"` role for an unrelated purpose (or a
mis-provisioned org grants one), every such user is silently promoted to the most
privileged heitsi role, which is the only role admitted to the admin-only command-write
gate. The mapping is privilege-granting, undocumented in the role contract, and based on
guessed synonyms rather than an explicit IdP→heitsi allow-list.

**Fix:** Map only the exact, agreed heitsi role names and treat anything else as no-match
("" → denied). If `admin`/`owner` synonyms are genuinely required, pin them to an explicit,
reviewed allow-list constant and add a test asserting that an unexpected elevated role name
does NOT resolve to `tenant-admin`.

## Info

### IN-01: `defaultSubscriptionStatus` mismatch with allowed statuses is unvalidated

**File:** `services/device-gateway/api/admin_subscription_handler.go:20`,
`services/device-gateway/migrations/00021_admin_writepath_rls.sql:55`
**Issue:** The handler always writes `status='active'`; the table comment documents
`active|suspended|cancelled` but there is no CHECK constraint and no allow-list for the
status column. Today only `'active'` is ever written, so this is latent, but a future
status-change path could persist an arbitrary string. Consider a DB CHECK mirroring the
`plan_code` discipline.

### IN-02: `plan_code` allow-list and `subscription_plan.code` can silently drift

**File:** `services/device-gateway/api/admin_subscription_handler.go:27-31`
**Issue:** `allowedSubscriptionPlanCodes` ("basic"/"pro"/"enterprise") is a hand-maintained
mirror of `subscription_plan.code` (00016) with *no cross-schema FK*. If the plan catalog
changes, an assignment for a real new plan is rejected (or a removed plan still accepted)
until this map is hand-edited. Acceptable for now given the documented no-FK constraint,
but worth a test that pins the two lists together or a startup check.

### IN-03: Duplicate location-route registration across BFF sets is easy to desync

**File:** `services/device-gateway/api/routes.go:181`, `routes.go:235`
**Issue:** `GET /vehicles/{id}/location` is wired in both `mountMobileRoutes` and
`mountTrackingRoutes` with the same handler and role gate. Not a bug, but the duplication
means a future change to the tracking gate (e.g. tightening roles) can silently leave the
mobile copy behind. Consider sharing one helper for the shared endpoint.

---

_Reviewed: 2026-06-24T00:00:00Z_
_Reviewer: Claude (gsd-code-reviewer)_
_Depth: standard_
