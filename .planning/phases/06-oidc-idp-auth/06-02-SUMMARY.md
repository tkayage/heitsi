---
phase: 06-oidc-idp-auth
plan: 02
subsystem: auth
tags: [oidc, jwt, go-oidc, golang-jwt, jwks, zitadel, multi-tenancy, rbac, testcontainers]

# Dependency graph
requires:
  - phase: 06-01
    provides: "gateway.idp_org_map table + GetTenantByIdpOrg/UpsertUserBySub sqlc queries + operator|tenant-admin|viewer role CHECK + idp_sub JIT key"
  - phase: 00-foundation
    provides: "Authenticator interface seam (api/auth.go) + TenantContext/RequireRole middleware + HandlerConfig wiring"
provides:
  - "OIDCAuthenticator: verifies Bearer token (sig via JWKS + iss + aud + exp) BEFORE reading any claim, derives tenant SOLELY from the signed resource-owner org claim via idp_org_map (fail closed on miss), flattens project-roles to one canonical role, JIT-provisions a gateway.users row on sub"
  - "NewOIDCAuthenticator(verifier, pool, log) constructor — the drop-in Plan 03's buildAuthenticator calls"
  - "HandlerConfig.Authenticator additive field (nil → HeaderAuthenticator{}) — the seam that swaps the dev header auth for OIDC with no other chain change"
  - "operator|tenant-admin|viewer role vocabulary now consistent across all 7 RequireRole call sites AND the entire api test suite (AUTH-05 reconciliation)"
  - "mock-JWKS RS256 test harness (newMockIDP/mintToken) + two-tenant real-token isolation proof (TestBFFTenantIsolation_OIDC)"
  - "migration 00020: heitsi_app grants on gateway.idp_org_map (SELECT) + gateway.users (SELECT/INSERT/UPDATE) so the BFF pool can actually run the authenticator"
affects: [06-03-PLAN (BFF wiring — buildAuthenticator + AUTH_MODE/OIDC_ISSUER/OIDC_AUDIENCE + Zitadel bootstrap), 07-admin-write-path]

# Tech tracking
tech-stack:
  added:
    - "github.com/coreos/go-oidc/v3 v3.19.0 (OIDC discovery + JWKS-backed ID-token verification)"
    - "github.com/golang-jwt/jwt/v5 v5.3.1 (promoted indirect → direct; RS256 token minting in the mock-JWKS test harness)"
  patterns:
    - "Verify-then-map: go-oidc verifier.Verify (sig/iss/aud/exp) runs BEFORE any claim is read — no jwt.ParseUnverified on the request path"
    - "Fail-closed tenant resolution: a validly-signed token whose org has no idp_org_map row yields ok=false (tenant-less → downstream 403); a nil/misconfigured pool also fails closed, never panics"
    - "Authenticator drop-in via additive HandlerConfig field (nil-default to HeaderAuthenticator{}) — zero change to the frozen interface or TenantContext/RequireRole"
    - "Self-contained mock IdP for OIDC tests: httptest discovery + JWKS endpoints + RS256 mint, driving the REAL go-oidc provider/verifier (no live IdP, no hand-rolled crypto)"

key-files:
  created:
    - services/device-gateway/api/oidc_authenticator.go
    - services/device-gateway/api/oidc_authenticator_test.go
    - services/device-gateway/migrations/00020_oidc_auth_grants.sql
  modified:
    - services/device-gateway/api/routes.go
    - services/device-gateway/api/bff_isolation_test.go
    - services/device-gateway/api/middleware_test.go
    - services/device-gateway/api/alert_handler_test.go
    - services/device-gateway/api/health_read_handler_test.go
    - services/device-gateway/api/subscription_handler_test.go
    - services/device-gateway/api/tracking_handler_test.go
    - services/device-gateway/api/command_handler_test.go
    - services/device-gateway/go.mod
    - services/device-gateway/go.sum

key-decisions:
  - "OIDC_AUDIENCE contract = the Zitadel app/project client id; the test harness pins it to the literal \"heitsi-bff\" (testAudience). Plan 03 MUST set OIDC_AUDIENCE to the real Zitadel client id and provider.Verifier is built with ClientID set (SkipClientIDCheck never set → aud enforced)."
  - "mapRole precedence is operator > tenant-admin > viewer; Zitadel role names admin/owner fold to tenant-admin (Open Q1); no match returns \"\" so RequireRole denies (empty role is never stashed in context)."
  - "JIT email fallback = the IdP sub (gateway.users.email is NOT NULL, Plan 01 note); a claim-derived email is a later refinement. JIT errors are logged + swallowed so provisioning never 500s a read."
  - "HandlerConfig.Authenticator field was added in the Task 2 commit (not Task 3) because TestBFFTenantIsolation_OIDC needs it to compile; the role-vocab reconciliation stayed in Task 3. Functionally identical to the plan's Task-3 edit-1; only the commit boundary moved."

patterns-established:
  - "Verify-before-claim ordering is the security invariant for any token-backed Authenticator (grep-guarded: Verify line precedes Claims line, zero ParseUnverified)."
  - "OIDC path never reads X-Tenant-ID/X-Role — tenant comes only from the signed resource-owner org claim (grep-guarded: zero header reads in oidc_authenticator.go)."
  - "Least-privilege gateway grants per feature: a new authenticator that reads/writes gateway tables ships its own scoped heitsi_app grant migration (mirrors 00009/00014/00018)."

requirements-completed: [AUTH-02, AUTH-03, AUTH-04, AUTH-05]

# Metrics
duration: 38min
completed: 2026-06-23
status: complete
---

# Phase 06 Plan 02: OIDCAuthenticator + Role Reconciliation Summary

**A JWKS-verifying OIDCAuthenticator (coreos/go-oidc) that verifies sig/iss/aud/exp before reading any claim, derives tenant solely from the signed resource-owner org via idp_org_map (fail closed), flattens roles, and JIT-provisions on sub — dropped in behind the frozen Authenticator interface and proven by a mock-JWKS harness plus a two-tenant real-token isolation test.**

## Performance

- **Duration:** 38 min
- **Started:** 2026-06-23T18:25:18Z
- **Completed:** 2026-06-23T19:03:16Z
- **Tasks:** 3
- **Files modified:** 13 (3 created, 10 modified)

## Accomplishments
- `OIDCAuthenticator` (api/oidc_authenticator.go) implements the FROZEN `Authenticator` interface with zero signature change: `verifier.Verify` (RS256 sig via JWKS + iss + aud + exp) runs BEFORE any claim is read; tenant is derived ONLY from the signed `urn:zitadel:iam:user:resourceowner:id` claim via `GetTenantByIdpOrg` (a miss fails closed); `mapRole` flattens `urn:zitadel:iam:org:project:roles` to one canonical `operator|tenant-admin|viewer`; `jitProvision` upserts `gateway.users` keyed on `sub`; the bearer token is never logged.
- A self-contained mock IdP (httptest discovery + JWKS + RS256 `mintToken`) drives the REAL `oidc.NewProvider`/`Verifier`. Crypto cases prove forged-key → reject, expired → reject, and JWKS key rotation (new kid) survives on the same verifier (AUTH-04). A testcontainers two-tenant test (`TestBFFTenantIsolation_OIDC`) proves with minted Bearer tokens that tenant A reads A (200), tenant B's token on A's vehicle 404s (FORCE RLS), and an unmapped org fails closed (403/404).
- The `operator|tenant-admin|viewer` vocabulary is now consistent across all 7 `RequireRole` call sites in routes.go AND the entire api test suite (AUTH-05); `api/middleware.go` and `api/auth.go` are unchanged. The full api package test suite is green (short + testcontainers, 237s).

## Task Commits

Each task was committed atomically:

1. **Task 1: Add deps + OIDCAuthenticator (verify-then-map, fail closed)** - `afe78a3` (feat)
2. **Task 2: mock-JWKS harness + valid/forged/unmapped/expired/rotation + two-tenant isolation** - `d6c5139` (test)
3. **Task 3: HandlerConfig seam + role-vocab reconciliation (routes.go + test suite)** - `6388a1b` (feat)

## Files Created/Modified
- `services/device-gateway/api/oidc_authenticator.go` - OIDCAuthenticator + NewOIDCAuthenticator + Authenticate/lookupTenant/jitProvision methods + mapRole/bearerToken funcs.
- `services/device-gateway/api/oidc_authenticator_test.go` - mock IdP harness (newMockIDP/mintToken/rotate/verifier) + ForgedSig/Expiry/Rotation crypto cases.
- `services/device-gateway/migrations/00020_oidc_auth_grants.sql` - heitsi_app grants on gateway.idp_org_map (SELECT) + gateway.users (SELECT/INSERT/UPDATE).
- `services/device-gateway/api/routes.go` - additive HandlerConfig.Authenticator field + nil-default in mountGlobalMiddleware + 7 RequireRole call sites reconciled to the new vocabulary.
- `services/device-gateway/api/bff_isolation_test.go` - TestBFFTenantIsolation_OIDC (real-token two-tenant proof) + legacy header path role string updated.
- `services/device-gateway/api/middleware_test.go` - TestRequireRole gates on tenant-admin with operator/viewer/retired-admin denial cases; other role strings reconciled.
- `services/device-gateway/api/{alert,health_read,subscription,tracking,command}_handler_test.go` - X-Role/role args swept to the new vocabulary.
- `services/device-gateway/go.mod`, `go.sum` - go-oidc v3.19.0 + golang-jwt/jwt v5.3.1 promoted to direct, transitive go-jose/oauth2 recorded.

## Decisions Made
- **OIDC_AUDIENCE contract.** The verifier is built with `ClientID` set (so `aud` is enforced; `SkipClientIDCheck` is never set — T-06-08). The test harness pins the audience to the literal `heitsi-bff`. **Plan 03 must set `OIDC_AUDIENCE` to the real Zitadel app/project client id** and pass it into `provider.Verifier(&oidc.Config{ClientID: cfg.OIDCAudience})`.
- **mapRole precedence** = `operator > tenant-admin > viewer`; Zitadel `admin`/`owner` role names fold to `tenant-admin` (Open Q1). No match → `""` → RequireRole denies.
- **JIT email fallback** = the IdP `sub` (gateway.users.email is NOT NULL, Plan 01); a claim-derived email is a later refinement. JIT errors are logged and swallowed.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 3 - Blocking] Added migration 00020 granting heitsi_app access to idp_org_map + users**
- **Found during:** Task 2 (TestBFFTenantIsolation_OIDC first run)
- **Issue:** Migration 00019 (Plan 01) created `gateway.idp_org_map` and `gateway.users.idp_sub` but never granted the non-owner `heitsi_app` role any access to them. The OIDCAuthenticator runs `lookupTenant`/`jitProvision` on the BFF's pool, which connects as `heitsi_app`; without the grants the lookup errored and the authenticator failed closed (403) for EVERY valid token — the feature could not work in production either. The container test surfaced it as `expected 200, actual 403`.
- **Fix:** Created `migrations/00020_oidc_auth_grants.sql` granting `SELECT` on `gateway.idp_org_map` and `SELECT, INSERT, UPDATE` on `gateway.users` to `heitsi_app` (least-privilege, table-scoped, reversible Down — mirrors the 00009/00014/00018 scoped-grant pattern). gateway schema, no RLS (D-09).
- **Files modified:** services/device-gateway/migrations/00020_oidc_auth_grants.sql
- **Verification:** TestBFFTenantIsolation_OIDC PASS (A reads A 200, B→A's row 404, unmapped org fail-closed); migration applies cleanly to version 20.
- **Committed in:** `d6c5139` (Task 2 commit)

**2. [Rule 1 - Bug] nil-pool guard in lookupTenant/jitProvision**
- **Found during:** Task 2 (TestOIDCAuthenticator_Rotation)
- **Issue:** A token that successfully verifies but reaches `lookupTenant` with a nil pool panicked (`pgxpool.(*Pool).Acquire` on a nil receiver). A misconfigured/absent pool should fail closed, not crash — and the crypto-only unit tests need a nil pool to keep them DB-free.
- **Fix:** Guard `a.pool == nil` in both `lookupTenant` (return ok=false) and `jitProvision` (return without upserting). A verified token without a usable pool is now tenant-less (403), never a panic.
- **Files modified:** services/device-gateway/api/oidc_authenticator.go
- **Verification:** TestOIDCAuthenticator_Rotation PASS in -short (sub-second, DB-free); forged/expired likewise.
- **Committed in:** `d6c5139` (Task 2 commit)

**3. [Rule 3 - Plan ordering] HandlerConfig.Authenticator field landed in the Task 2 commit**
- **Found during:** Task 2 (vet of the new container test)
- **Issue:** The plan placed `TestBFFTenantIsolation_OIDC` in Task 2 but the `HandlerConfig.Authenticator` field in Task 3 (edit 1); the test cannot compile without the field.
- **Fix:** Added the additive `Authenticator` field + the `mountGlobalMiddleware` nil-default (functionally identical to the plan's Task-3 edit 1) as part of the Task 2 commit; the role-vocabulary reconciliation stayed in Task 3 as planned. Only the commit boundary of one additive edit moved.
- **Files modified:** services/device-gateway/api/routes.go
- **Verification:** `go vet ./api/` exit 0; full suite green.
- **Committed in:** `d6c5139` (Task 2 commit)

---

**Total deviations:** 3 (1 blocking grant migration, 1 nil-pool bug fix, 1 commit-boundary reordering)
**Impact on plan:** Deviations 1 and 2 were essential for correctness — the feature 403'd every token and panicked on a nil pool without them. Deviation 3 is a pure commit-boundary move dictated by the test's compile dependency. No scope creep; the plan's intent (verify-then-map authenticator + mock-JWKS proof + role reconciliation) is fully delivered.

## Issues Encountered
- `go mod tidy` repeatedly timed out reaching the module proxy/sumdb in this environment. Resolved by `go get`-ing go-oidc + golang-jwt (and the transitive go-jose/oauth2) from the warm module cache and hand-promoting go-oidc/jwt to the direct require block; `go build ./api/...` and `go vet ./api/` both pass under workspace mode, and go.sum carries the needed checksums. Standalone (GOWORK=off) build is not applicable — the shared-* packages are workspace-local.

## User Setup Required
None for this plan. (Zitadel deployment + `AUTH_MODE`/`OIDC_ISSUER`/`OIDC_AUDIENCE` env wiring and the org→tenant seed land in Plan 03.)

## Next Phase Readiness
- The OIDCAuthenticator + its constructor are ready for Plan 03's `buildAuthenticator` to wire into each `cmd/*-bff/main.go` via the now-present `HandlerConfig.Authenticator` field.
- **Plan 03 must:** set `OIDC_AUDIENCE` to the real Zitadel client id (the verifier enforces `aud`); seed real Zitadel-org → tenant rows into `gateway.idp_org_map` (still empty); and run the one-real-token spike to confirm assumptions A1/A2/A3 hold against a live Zitadel — that the Zitadel JWT access token is verifiable by go-oidc (A1), the `urn:zitadel:iam:user:resourceowner:id` claim is present (A2), and the `urn:zitadel:iam:org:project:roles` map shape matches `map[string]map[string]string` (A3). These claim shapes are currently proven only against the mock IdP.

## Self-Check: PASSED

All created files exist on disk (oidc_authenticator.go, oidc_authenticator_test.go, 00020_oidc_auth_grants.sql, this SUMMARY) and all three task commits are present in git history (afe78a3, d6c5139, 6388a1b).

---
*Phase: 06-oidc-idp-auth*
*Completed: 2026-06-23*
