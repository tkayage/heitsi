---
phase: 07-admin-write-path-api
fixed_at: 2026-06-24T00:00:00Z
review_path: .planning/phases/07-admin-write-path-api/07-REVIEW.md
iteration: 1
findings_in_scope: 5
fixed: 5
deferred: 0
rejected: 0
status: all_fixed
build: pass
vet: pass
tests: pass
---

# Phase 7: Code Review Fix Report

**Fixed at:** 2026-06-24
**Source review:** .planning/phases/07-admin-write-path-api/07-REVIEW.md
**Iteration:** 1

**Summary:**
- Findings in scope: 5 (1 BLOCKER + 4 WARNING; the 3 INFO findings were out of scope)
- Fixed: 5
- Deferred: 0
- Rejected: 0

**Final validation:**
- `go build ./...` — PASS
- `go vet ./api/...` — PASS
- `go test ./api/... ./internal/isolation_test/... -count=1` — PASS
  (api 224s, isolation_test 21s). TestOIDC* Phase-6 regression and
  TestAdminWritePathIsolation both GREEN; new CR-01/WR-01/WR-04 assertions GREEN.

## Fixed Issues

### CR-01 (BLOCKER): `gateway.tenant_subscription` had no FK to `gateway.tenants`

**Files modified:** `migrations/00021_admin_writepath_rls.sql`, `api/admin_subscription_test.go`
**Commit:** 69fece3
**Applied fix:** Added `REFERENCES gateway.tenants(id)` to the `tenant_id` column of the
new source table, matching every sibling tenant-scoped table. RLS WITH CHECK validates
`tenant_id` equality with the GUC, not existence, so without the FK an operator could
persist an orphan subscription (and CDC-emit a phantom-tenant entitlement) for a
non-existent tenant. The FK makes an unknown tenant fail with SQLSTATE 23503, which the
existing `mapWriteError` maps to 400 — exactly the contract the handler doc already
claimed. Added a regression test asserting an operator assignment to an unseeded tenant
returns 400 and writes neither a `gateway.tenant_subscription` source row nor a
`telemetry.subscription.assigned` outbox row (atomic rollback). No `sqlc generate` needed:
the FK is a schema constraint, not referenced by any query, so generated Go is unchanged.
This is a schema/data-integrity fix verified by an integration test, not a latent logic
change.

### WR-01: Operator cross-tenant override was create-only (update/deactivate/bind 404'd)

**Files modified:** `api/admin_common.go`, `api/admin_customer_handler.go`,
`api/admin_fleet_handler.go`, `api/admin_vehicle_handler.go`, `api/admin_device_handler.go`,
`api/admin_user_handler.go`, `api/admin_handler_test.go`
**Commit:** 683f2fe
**Applied fix:** The non-create handlers hardcoded `resolveTargetTenant(r, uuid.Nil)`, so
an operator who created a resource for tenant B could never modify it — RLS hid the row and
the handler returned a spurious 404, making the cross-tenant admin surface create-only.
Added a `targetTenantFromQuery(r)` helper that reads `?target_tenant_id=` (the
path-addressed update/deactivate/bind routes have no body or a field-only body, so the
override rides the query string rather than the body DTO used by create). It is passed
through the *same* `resolveTargetTenant` gate, which still IGNORES the requested target for
any non-operator — a tenant-admin remains pinned to its own tenant. All RLS behavior is
unchanged. Wired into UpdateCustomer, DeactivateCustomer, UpdateFleet, UpdateVehicle,
BindDevice, UnbindDevice, DeactivateDevice, and UpdateUserRole (the subscription path
already takes the override from its body). Added tests proving an operator can rename a
foreign-tenant fleet via the override and a tenant-admin cannot (404).

### WR-02: Migration 00021 Down destroys soft-deactivation state

**Files modified:** `migrations/00021_admin_writepath_rls.sql`
**Commit:** ea00edc
**Applied fix:** Documented the intentional, lossy nature of the Down. The Down drops the
`status` columns this migration added, discarding all soft-deactivation state; a
down-then-up cycle re-adds the column with `DEFAULT 'active'`, silently resurrecting every
deactivated customer/device. Since the column is owned by this migration there is nowhere
to preserve the value once the feature is reverted, so the data loss is inherent (a
non-destructive approach is not reasonable here). Following the 00019 lossy-Down precedent
(commit 2714af7), added a comment in the Down acknowledging the data loss AND the
version-coupling caveat (the current binary SELECTs `status`, so the Down must run in
lockstep with deploying a pre-00021 binary). Documentation-only change.

### WR-03: Unmounted hard-DELETE handlers (DeleteFleet/DeleteVehicle/DeleteUser)

**Files modified:** `api/admin_fleet_handler.go`, `api/admin_vehicle_handler.go`,
`api/admin_user_handler.go`, `queries/admin_fleet.sql`, `queries/admin_vehicle.sql`,
`queries/admin_user.sql`, `db/sqlc/admin_fleet.sql.go`, `db/sqlc/admin_vehicle.sql.go`,
`db/sqlc/admin_user.sql.go`
**Commit:** dd107c4
**Applied fix:** Removed the three dead handlers (preferred per the review). They were never
mounted in any route set, existed only to give the sqlc DELETE funcs a caller, and
implemented hard-DELETE semantics that contradict the soft-deactivate lifecycle rule — a
future route wiring could have exposed an unreviewed hard-delete with cascade-FK risk. Also
removed the three unreferenced `DeleteFleet`/`DeleteVehicle`/`DeleteUser` queries and
re-ran `sqlc generate` (v1.31.1) to drop the generated funcs/params. Build, vet, and the
container-backed write/isolation tests stay green.

### WR-04: `mapRole` silently elevated IdP `admin`/`owner` to tenant-admin

**Files modified:** `api/oidc_authenticator.go`, `api/maprole_test.go` (new)
**Commit:** 9dca832
**Applied fix:** Removed the synonym elevation. `mapRole` folded the non-heitsi IdP role
names `"admin"`/`"owner"` into the highest-privilege heitsi role (the only one admitted to
the command-write gate), making privilege a function of IdP-side naming — a mis-provisioned
or unrelated `admin`/`owner` project role would silently promote its holder. Tightened to
exact-match the canonical `operator|tenant-admin|viewer` vocabulary only (fail-closed: any
other name is ignored, and a synonym-only claim resolves to `""` → denied). Added a
`mapRole` unit test asserting `admin`/`owner` do NOT resolve to tenant-admin (and that
most-privileged-wins still holds for canonical roles). The Phase-6 OIDC tests
(TestOIDCAuthenticator_*) exercise only the `operator` role, so this tightening does not
change their behavior — confirmed GREEN.

## Out-of-Scope (not addressed)

The three INFO findings were outside the requested BLOCKER+WARNING scope and were left
as-is for a future hardening pass:

- **IN-01:** No DB CHECK on `tenant_subscription.status` (only `'active'` is ever written
  today; latent).
- **IN-02:** `allowedSubscriptionPlanCodes` can drift from `subscription_plan.code` (no
  cross-schema FK; acceptable per the documented no-FK constraint).
- **IN-03:** `GET /vehicles/{id}/location` registered in both mobile and tracking route
  sets (duplication, not a bug).

---

_Fixed: 2026-06-24_
_Fixer: Claude (gsd-code-fixer)_
_Iteration: 1_
