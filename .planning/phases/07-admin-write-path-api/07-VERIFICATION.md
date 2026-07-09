---
phase: 07-admin-write-path-api
verified: 2026-06-24T00:00:00Z
status: human_needed
score: 7/8 must-haves verified
behavior_unverified: 0
overrides_applied: 0
human_verification:
  - test: "Bind a device serial via the admin API, then drive a real/simulated MC105 frame through the gateway and assert the vehicle surfaces in the tracking read model."
    expected: "After register+bind, telemetry from that serial resolves to the bound vehicle/tenant and appears as live location in tracking (the end-to-end MC105 link, success criterion #2)."
    why_human: "Requires a real or simulated MC105 JT808 frame through the full ingest→CDC→read-model pipeline; the code provides register/bind (verified) but the runtime 'surfaces in tracking' behavior cannot be proven by grep/unit test. Declared manual-only in 07-VALIDATION.md."
---

# Phase 7: Admin Write-Path API Verification Report

**Phase Goal:** An operator can create and manage customers, fleets, vehicles, devices, users, and subscription assignments through a new command-write API that writes only `gateway.*` source tables under tenant isolation — the link that makes a real MC105 appear in tracking.
**Verified:** 2026-06-24T00:00:00Z
**Status:** human_needed
**Re-verification:** No — initial verification

## Goal Achievement

### Observable Truths

| #   | Truth | Status | Evidence |
| --- | ----- | ------ | -------- |
| 1 | Operator can create/update/deactivate a customer; operator or tenant-admin can CRUD fleets and vehicles | ✓ VERIFIED | `admin_customer_handler.go`, `admin_fleet_handler.go`, `admin_vehicle_handler.go` each run one `WithTenant` tx; routes operator-only for customers, operator+tenant-admin for fleets/vehicles (`routes.go:133-155`); `TestAdmin*` green (43s). |
| 2 | Operator can register/bind/unbind a device by globally-unique serial, after which telemetry surfaces in tracking | ⚠️ PRESENT_BEHAVIOR_UNVERIFIED | Register-by-serial is idempotent `ON CONFLICT (serial)` (`queries/admin_device.sql:25`); bind sets `vehicle_id` under `WithTenant` making the serial resolvable to the tenant. The handler/query half is verified and tested, but the runtime "telemetry surfaces in tracking" link needs a real/simulated MC105 frame — see Human Verification. |
| 3 | Subscription assignment writes `gateway.tenant_subscription` (source) + outbox_event in same tx; no direct read_model write | ✓ VERIFIED | `admin_subscription_handler.go:91-106` one `WithTenant` tx: `UpsertGatewayTenantSubscription` then `InsertOutboxEvent(BuildSubscriptionOutboxParams(...))`; no read_model query. `TestAdminSubscriptionOutbox` asserts source row + outbox subject `telemetry.subscription.assigned` + `read_model.tenant_subscription` count == 0 (green, 32s). |
| 4 | Operator or tenant-admin can manage users and their roles | ✓ VERIFIED | `admin_user_handler.go` CreateUser/UpdateUserRole under `WithTenant`; role allow-list `operator/tenant-admin/viewer` (`admin_common.go:97`); routes gated `RequireRole("operator","tenant-admin")`. |
| 5 | Every management write runs in one `WithTenant` tx with `tenant_id` as an explicit sqlc param | ✓ VERIFIED | All 9 admin handlers use `sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, ...)` with `tenant_id` as explicit sqlc param (grep across `admin_*_handler.go`). |
| 6 | Writable tenant tables enforce RLS WITH CHECK so a cross-tenant write is rejected by the database | ✓ VERIFIED | `00021` FORCE RLS WITH CHECK on fleets/vehicles/devices/users/tenant_subscription, fail-closed two-arg `current_setting` + `NULLIF`. `TestAdminWritePathIsolation` (non-owner heitsi_app) proves cross-tenant INSERT rejected, cross-tenant UPDATE 0 rows, context-less write rejected (green, 22s). |
| 7 | Phase 6 OIDC login + JIT provisioning still passes under gateway.users FORCE RLS | ✓ VERIFIED | `jitProvision` wraps `UpsertUserBySub` in `WithTenant(tenantID)` (`oidc_authenticator.go:168`); `TestOIDC*` green (32s). |
| 8 | No write touches read_model tables; subject is server-side allow-listed (never request-derived) | ✓ VERIFIED | `subjectSubscriptionAssigned` const (`outbox.go:43`); `BuildSubscriptionOutboxParams` takes no subject arg; outbox unit test green; subscription test asserts read_model untouched. |

**Score:** 7/8 truths verified (1 present, behavior-unverified)

### Required Artifacts

| Artifact | Expected | Status | Details |
| -------- | -------- | ------ | ------- |
| `migrations/00021_admin_writepath_rls.sql` | RLS WITH CHECK + grants + status cols + tenant_subscription | ✓ VERIFIED | 5 tables FORCE RLS WITH CHECK; CR-01 FK `REFERENCES gateway.tenants(id)` present (line 52); status cols on customers+devices; lossy Down documented (WR-02). |
| `internal/isolation_test/admin_writepath_isolation_test.go` | cross-tenant rejection proof | ✓ VERIFIED | `TestAdminWritePathIsolation` connects as non-owner appDSN; asserts 4 behaviors; passes (22s). |
| `api/admin_common.go` | DTOs, resolveTargetTenant, mapWriteError, targetTenantFromQuery | ✓ VERIFIED | Operator-override gate pins non-operators; WR-01 `targetTenantFromQuery` for non-create paths. |
| `api/admin_*_handler.go` (5 entity handlers) | one-tx writes, override, soft-deactivate | ✓ VERIFIED | All use single `WithTenant`; WR-03 dead hard-DELETE handlers removed. |
| `api/admin_subscription_handler.go` | source write + outbox emit, one tx | ✓ VERIFIED | `BuildSubscriptionOutboxParams` + `InsertOutboxEvent` + `UpsertGatewayTenantSubscription` in one tx, no read_model write. |
| `ingest/outbox.go` | subject const + builder | ✓ VERIFIED | `subjectSubscriptionAssigned` allow-listed; builder takes no subject arg. |
| `api/oidc_authenticator.go` | WithTenant JIT + exact-match mapRole | ✓ VERIFIED | jitProvision under WithTenant; WR-04 mapRole exact-match (admin/owner no longer elevate). |
| `api/routes.go` | mountAdminWriteRoutes, RouteSetAdmin only, RequireRole | ✓ VERIFIED | Mounted in `mountAdminRoutes` only (line 116); two RequireRole groups. |

### Key Link Verification

| From | To | Via | Status |
| ---- | -- | --- | ------ |
| admin_*_handler.go | db/sqlc | sqlc admin funcs inside `WithTenant(ctx, h.Pool, tenantID, ...)` | WIRED |
| routes.go | middleware (RequireRole) | operator-only + operator/tenant-admin groups | WIRED |
| admin_subscription_handler.go | ingest/outbox.go | `InsertOutboxEvent(BuildSubscriptionOutboxParams(...))` same tx | WIRED |
| oidc_authenticator.go | 00021 | jitProvision upsert under WithTenant so WITH CHECK admits JIT row | WIRED |
| isolation test | 00021 | non-owner appDSN asserts WITH CHECK rejects foreign-tenant row | WIRED |

### Behavioral Spot-Checks

| Behavior | Command | Result | Status |
| -------- | ------- | ------ | ------ |
| go build | `go build ./...` | clean | ✓ PASS |
| Cross-tenant write rejected (criterion #5) | `go test ./internal/isolation_test/ -run TestAdminWritePathIsolation` | ok 22.1s | ✓ PASS |
| Subscription outbox round-trip + no read_model write (criterion #3) | `go test ./api/ -run TestAdminSubscriptionOutbox` | ok | ✓ PASS |
| OIDC/JIT regression under gateway.users RLS | `go test ./api/ -run TestOIDC` | ok | ✓ PASS |
| mapRole exact-match (WR-04) | `go test ./api/ -run TestMapRole_ExactMatchOnly` | ok 0.009s | ✓ PASS |
| Admin handlers: role gating, override, 400/409/403, idempotency | `go test ./api/ -run TestAdmin` | ok 43.4s | ✓ PASS |
| Outbox subject allow-list | `go test ./ingest/ -run Outbox` | ok | ✓ PASS |

### Requirements Coverage

| Requirement | Source Plan | Description | Status | Evidence |
| ----------- | ----------- | ----------- | ------ | -------- |
| MGMT-01 | 07-01/03 | Operator create/update/deactivate customer | ✓ SATISFIED | customer handler + operator-only routes |
| MGMT-02 | 07-03 | Operator/tenant-admin CRUD fleets | ✓ SATISFIED | fleet handler + shared role group |
| MGMT-03 | 07-03 | Operator/tenant-admin CRUD vehicles | ✓ SATISFIED | vehicle handler + shared role group |
| MGMT-04 | 07-01/02/03 | Operator register/bind/unbind device by serial | ✓ SATISFIED (write path); end-to-end tracking link → human | idempotent register, bind/unbind handlers; tracking surfacing manual-only |
| MGMT-05 | 07-02/04 | Subscription assignment emits outbox_event | ✓ SATISFIED | source+outbox one tx, test green |
| MGMT-06 | 07-01/02/03 | Manage users + roles | ✓ SATISFIED | user handler, role allow-list, role gate |
| MGMT-07 | 07-01/03/04 | All writes one WithTenant tx, RLS WITH CHECK, no read-model writes | ✓ SATISFIED | isolation test + all handlers under WithTenant |

All 7 declared requirement IDs (MGMT-01..07) appear in PLAN frontmatter and in REQUIREMENTS.md mapped to Phase 7 (all marked Complete). No orphaned requirements — REQUIREMENTS.md maps no additional IDs to Phase 7.

### Code-Review Fix Confirmation (special attention)

| Fix | Commit | Verified in actual code |
| --- | ------ | ----------------------- |
| CR-01 FK on gateway.tenant_subscription | 69fece3 | `00021:52` `tenant_id uuid NOT NULL REFERENCES gateway.tenants(id)`; subscription test asserts unknown tenant → 400, no orphan source/outbox rows |
| WR-01 operator override on update/deactivate/bind | 683f2fe | `targetTenantFromQuery` wired in update/deactivate/bind/unbind handlers; admin test proves operator rename of foreign-tenant fleet (200) and tenant-admin pinned (404) |
| WR-02 lossy Down documented | ea00edc | `00021:143-155` narrated lossy/version-coupling comment |
| WR-03 dead hard-DELETE handlers removed | dd107c4 | No `DeleteFleet/Vehicle/User` in handlers, routes, queries, or db/sqlc |
| WR-04 mapRole exact-match | 9dca832 | `oidc_authenticator.go:216-238` matches only operator/tenant-admin/viewer; `TestMapRole_ExactMatchOnly` green |

### Anti-Patterns Found

| File | Pattern | Severity | Impact |
| ---- | ------- | -------- | ------ |
| (none) | No TBD/FIXME/XXX/TODO/HACK/PLACEHOLDER in phase files | — | clean |

### Human Verification Required

#### 1. End-to-end MC105 tracking link (success criterion #2)

**Test:** Bind a device serial via the admin API, then drive a real or simulated MC105 JT808 frame through the gateway and observe the tracking read model.
**Expected:** The bound device's telemetry resolves to the vehicle/tenant and the vehicle appears as live location in tracking.
**Why human:** Requires a real/simulated MC105 frame through the full ingest→CDC→read-model pipeline. The register/bind code path is verified and unit-tested (serial becomes resolvable to the tenant via `vehicle_id`), but the runtime "surfaces in tracking" behavior cannot be proven by grep or unit test. Explicitly declared manual-only in `07-VALIDATION.md`.

### Gaps Summary

No blocking gaps. The security spine — single `WithTenant` tx per write with explicit `tenant_id`, FORCE RLS WITH CHECK on the five writable management tables (proven by `TestAdminWritePathIsolation` as the non-owner `heitsi_app` role), subscription writes to `gateway.tenant_subscription` + `outbox_event` only (never `read_model.tenant_subscription`), and JIT provisioning surviving `gateway.users` FORCE RLS (`TestOIDC` green) — is verified in the actual code and proven by passing container-backed tests. All five code-review fixes (CR-01 FK, WR-01 symmetric override, WR-02 documented Down, WR-03 dead-handler removal, WR-04 exact-match mapRole) are present and confirmed against the code, not just the summaries.

The single non-VERIFIED truth (criterion #2 end-to-end tracking surfacing) is a runtime pipeline behavior the planner itself scoped as manual-only; it routes to human verification rather than counting as a gap, since the in-phase write/bind half is fully implemented and tested.

---

_Verified: 2026-06-24T00:00:00Z_
_Verifier: Claude (gsd-verifier)_
