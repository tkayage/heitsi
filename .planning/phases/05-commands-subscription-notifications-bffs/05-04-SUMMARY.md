---
phase: 05-commands-subscription-notifications-bffs
plan: 04
subsystem: api
tags: [bff, rbac, rls, oidc-seam, authenticator, chi, multi-tenancy, go]

# Dependency graph
requires:
  - phase: 05-commands-subscription-notifications-bffs (05-01)
    provides: command-write route POST /devices/{id}/commands (admin-only) + in-gateway dispatcher
  - phase: 05-commands-subscription-notifications-bffs (05-02)
    provides: GET /entitlements (subscription read-model + shared lib)
  - phase: 05-commands-subscription-notifications-bffs (05-03)
    provides: notification consumer + read_model.notification_request/_delivery
  - phase: 00-foundation
    provides: X-Tenant-ID/X-Role auth seam, RequireRole, WithTenant + FORCE RLS, two-tenant isolation harness
  - phase: 04
    provides: cmd/bff read-API template + read-model handlers (tracking/alert/device-health)
provides:
  - "Pluggable Authenticator interface (HeaderAuthenticator today; OIDC drop-in seam) — api/auth.go"
  - "RouteSet selector on HandlerConfig → per-BFF route subsets sharing the api read-model package"
  - "Three binaries: cmd/admin-bff (manage + command-write + entitlements + fleet reads), cmd/customer-bff (fleet reads, read-only), cmd/mobile-bff (live location + alert feed)"
  - "TestRouteSetMounts (route-presence proof), TestBFFTenantIsolation (two-tenant RLS), TestReadModelOnly (gateway.* read guard)"
affects: [oidc-idp-wiring, admin-portal, customer-portal, mobile-app, future-bff-routes]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "Authenticator interface as the OIDC drop-in seam: TenantContext(auth) delegates identity resolution; RequireRole/TenantFromContext/RoleFromContext unchanged"
    - "RouteSet selector on HandlerConfig: one api package, N binaries, each mounting only its subset; gateway keeps the full set via the zero-value default"
    - "BFF route-presence proof via 403-vs-404 probe (mounted+role-gated → 403; unmounted → 404) — no DB needed"
    - "BFF read-model-only static guard (source grep for gateway.* in read handlers, comment-filtered)"

key-files:
  created:
    - services/device-gateway/api/auth.go
    - services/device-gateway/api/routes_test.go
    - services/device-gateway/api/bff_isolation_test.go
    - services/device-gateway/cmd/admin-bff/main.go
    - services/device-gateway/cmd/admin-bff/config.go
    - services/device-gateway/cmd/customer-bff/main.go
    - services/device-gateway/cmd/customer-bff/config.go
    - services/device-gateway/cmd/mobile-bff/main.go
    - services/device-gateway/cmd/mobile-bff/config.go
  modified:
    - services/device-gateway/api/middleware.go
    - services/device-gateway/api/routes.go
    - services/device-gateway/api/middleware_test.go

key-decisions:
  - "TenantContext signature changed to TenantContext(auth Authenticator) func(http.Handler) http.Handler — a Chi middleware closing over the chosen Authenticator (the only call-site change is routes.go)"
  - "Role is now resolved only alongside a valid tenant (HeaderAuthenticator returns ok=false without a tenant header); a role without a tenant is meaningless per RequireRole's own contract — this tightened one pre-existing test to carry both X-* headers"
  - "RouteSetGateway is the empty string (zero value) so the existing gateway HTTP server is byte-for-byte unchanged when RouteSet is unset"
  - "Customer BFF surface = tracking/alerts/device-health/entitlements (no notification READ endpoint exists yet — 05-03 delivered a consumer, not a read API; deferred to a future BFF route)"
  - "command_handler.go excluded from the read-model-only guard: the admin command WRITE legitimately targets gateway.device_command (D-09, tenant-scoped, not a read)"

patterns-established:
  - "Authenticator seam: a future OIDCAuthenticator implements Authenticate(r) (uuid.UUID, string, bool) and drops into mountGlobalMiddleware with zero downstream change"
  - "RouteSet-per-binary: clone cmd/bff, set RouteSet, mount<Set>Routes in the api package switch"

requirements-completed: [BFF-01, BFF-02]

# Metrics
duration: 11min
completed: 2026-06-21
status: complete
---

# Phase 5 Plan 04: BFFs — pluggable Authenticator + 3 cmd/{admin,customer,mobile}-bff (read-models only) Summary

**Refactored the X-Tenant-ID/X-Role header seam behind a pluggable Authenticator (OIDC drop-in, IdP deferred) and split cmd/bff into three RouteSet-scoped BFF binaries sharing the api read-model package — admin alone exposes the command-write route; a two-tenant test proves FORCE-RLS isolation through the full BFF stack.**

## Performance

- **Duration:** 11 min
- **Started:** 2026-06-21T15:34:35Z
- **Completed:** 2026-06-21T15:45:56Z
- **Tasks:** 3
- **Files modified:** 12 (9 created, 3 modified)

## Accomplishments
- `Authenticator` interface + `HeaderAuthenticator` in `api/auth.go` — the conscious resolution of the standing Phase-5 OIDC concern as a pluggable seam (IdP wiring DEFERRED, threat T-00-09 stays accepted). `RequireRole`/`TenantFromContext`/`RoleFromContext` and the context-key types are unchanged.
- `RouteSet` selector on `HandlerConfig`; `Handler` switches per set. Gateway keeps today's full set (zero-value default).
- Three binaries — `cmd/admin-bff` (8082), `cmd/customer-bff` (8083), `cmd/mobile-bff` (8084) — clone `cmd/bff`, no NATS, connect as the non-owner `heitsi_app` role.
- `TestRouteSetMounts` proves admin exposes `POST /devices/{id}/commands` (403, mounted+role-gated) while customer/mobile 404 it; mobile mounts live location + alert feed.
- `TestBFFTenantIsolation` (container-backed, real Postgres + FORCE RLS via `heitsi_app`): tenant A reads its own location through the mobile BFF stack; tenant B 404s A's row.
- `TestReadModelOnly` + `TestReadModelOnlyGrep`: BFF read handlers reference no `gateway.*` reads (BFF-01).

## Task Commits

Each task was committed atomically:

1. **Task 1: Authenticator interface — refactor the header seam (TDD)** - `5a47cd9` (feat)
2. **Task 2: three cmd/{admin,customer,mobile}-bff binaries — RouteSet subsets** - `ab9a113` (feat)
3. **Task 3: BFF tenant-isolation + read-model-only proof (TDD)** - `118a430` (test)

**Plan metadata:** see final docs commit below.

## Files Created/Modified
- `api/auth.go` (created) - Authenticator interface + HeaderAuthenticator (OIDC drop-in seam)
- `api/middleware.go` (modified) - TenantContext now delegates to an Authenticator; RequireRole et al unchanged
- `api/routes.go` (modified) - RouteSet type + HandlerConfig.RouteSet; Handler switch; mountAdmin/Customer/MobileRoutes
- `api/middleware_test.go` (modified) - TestHeaderAuthenticator, TestTenantContextViaAuthenticator (stub), updated TenantContext call sites
- `api/routes_test.go` (created) - TestRouteSetMounts (per-BFF route-presence proof)
- `api/bff_isolation_test.go` (created) - TestBFFTenantIsolation + TestReadModelOnly(+Grep)
- `cmd/admin-bff/{main,config}.go` (created) - admin BFF binary, RouteSetAdmin, port 8082
- `cmd/customer-bff/{main,config}.go` (created) - customer BFF binary, RouteSetCustomer, port 8083
- `cmd/mobile-bff/{main,config}.go` (created) - mobile BFF binary, RouteSetMobile, port 8084

## Decisions Made
- **TenantContext signature change.** `TenantContext(next http.Handler)` → `TenantContext(auth Authenticator) func(http.Handler) http.Handler`. This is the seam: the only production call site changed is `routes.go` (`r.Use(TenantContext(HeaderAuthenticator{}))`). A future `OIDCAuthenticator` slots in with no other change.
- **Role resolution is now tenant-scoped.** `HeaderAuthenticator.Authenticate` returns `ok=false` without a valid `X-Tenant-ID`, so a role is never set without a tenant. This matches `RequireRole`'s documented invariant ("role is only meaningful alongside a tenant context") and is more correct than the prior independent role read. See deviation below.
- **Customer BFF notification surface deferred.** 05-03 delivered a notification *consumer* + delivery read-model, but no notification *read API*. The customer BFF mounts the existing read handlers (tracking/alerts/device-health/entitlements); a notification read endpoint is a future BFF route, not in this plan's scope.
- **command_handler.go excluded from the read-model-only guard.** The admin command WRITE targets `gateway.device_command` by design (D-09 — the one tenant-scoped gateway write, not a read). The guard covers the read handlers the BFF subsets reuse.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 1 - Bug] Tightened TestRequireRoleThroughRouter to carry a tenant header**
- **Found during:** Task 1 (Authenticator refactor)
- **Issue:** The existing `TestRequireRoleThroughRouter/admin_role_passes` set only `X-Role: admin` (no `X-Tenant-ID`). Pre-refactor, `TenantContext` set the role context independently of the tenant; post-refactor `HeaderAuthenticator.Authenticate` correctly returns `ok=false` without a tenant, so no role was resolved → 403 instead of the expected 200.
- **Fix:** The plan's own behavior spec requires `HeaderAuthenticator` to return `ok=false` for absent/malformed credentials, and `RequireRole`'s contract states role is tenant-scoped. The test now sets both `X-Tenant-ID` and `X-Role` (a well-formed admin identity), matching real callers. No production code weakened.
- **Files modified:** services/device-gateway/api/middleware_test.go
- **Verification:** `go test ./api/ -run TestRequireRole` green.
- **Committed in:** `5a47cd9` (Task 1 commit)

---

**Total deviations:** 1 auto-fixed (1 bug — a stale test assumption exposed by the intended, more-correct seam behavior)
**Impact on plan:** No scope creep; the fix aligns a pre-existing test with the plan's own behavior contract. No production behavior was loosened — the seam is strictly tighter (role requires a tenant).

## Issues Encountered
None — all three `<verify>` blocks plus the full phase `<verification>` ran green, including the container-backed two-tenant isolation test against real Postgres with FORCE RLS via the non-owner `heitsi_app` role.

## Container Tests
All container-backed tests RAN (Docker available): `TestBFFTenantIsolation` passed against a real Postgres 16 + pg_partman container (heitsi_app non-owner role). The full `go test ./api/` suite passed (245s) with no regressions across all phases' tests.

## User Setup Required
None - no external service configuration required. (OIDC IdP wiring is DEFERRED by design — the Authenticator seam is the resolution; a concrete IdP must be wired before v1 is declared production-auth-ready, per CONTEXT.md.)

## Next Phase Readiness
- BFF read surface complete: three tenant-aware, RBAC-gated, read-model-only binaries.
- **Carried v1-blocker (unchanged):** wiring a concrete OIDC IdP (Keycloak/Zitadel) behind the `Authenticator` interface — the header seam stays unauthenticated (T-00-09) until then.
- Customer-facing notification READ endpoint is a candidate future BFF route (consumer + delivery read-model already exist from 05-03).

## Self-Check: PASSED

All created files present on disk; all three task commits (`5a47cd9`, `ab9a113`, `118a430`) found in git history.

---
*Phase: 05-commands-subscription-notifications-bffs*
*Completed: 2026-06-21*
