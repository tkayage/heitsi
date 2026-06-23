---
phase: 06-oidc-idp-auth
verified: 2026-06-23T22:05:00Z
status: human_needed
score: 5/5 must-haves verified
behavior_unverified: 0
overrides_applied: 0
human_verification:
  - test: "Run the one-real-token A1/A2/A3 spike against a live Zitadel (infrastructure/docker/zitadel/bootstrap.md step 6): bring up zitadel + zitadel-db with a 32-char ZITADEL_MASTERKEY, complete the bootstrap, issue ONE real access token for a test user, decode it."
    expected: "(A1) the access token is a JWT (three dot-separated decodable segments), not opaque — confirms Auth Token Type = JWT took effect; (A2) claim urn:zitadel:iam:user:resourceowner:id is present and equals the owning org id; (A3) claim urn:zitadel:iam:org:project:roles is a nested object keyed by role name (map[string]map[string]string). If any diverge, adjust the Plan-02 claim struct / mapRole before flipping AUTH_MODE=oidc."
    why_human: "Requires a running live Zitadel IdP + a real human-issued token. The Go verify path is proven against a mock JWKS IdP (TestOIDCAuthenticator_*, TestBFFTenantIsolation_OIDC) but cannot prove Zitadel's actual emitted claim shape without a live instance. Explicitly deferred at the T-06-SC blocking-human checkpoint."
  - test: "Phase 6 SC1 (portal SSR HttpOnly-cookie session) and SC4 (browser logout + refresh-token rotation) — the BROWSER halves only. Verified when the React admin/customer portals land."
    expected: "A portal user logs in, receives a server-side SSR session backed by an HttpOnly cookie, can log out, and refresh-token rotation occurs silently. The portal forwards a Bearer token to the Go BFF (the BFF half is already proven)."
    why_human: "Intentionally OUT OF SCOPE for Phase 6 ('before any portal exists') and deferred to Phases 8/9 per 06-CONTEXT.md and 06-VALIDATION.md. Phase 6 proves the Go-side verification path only. Listed here for traceability; the actionable closure is in Phases 8/9, not a Phase 6 gap."
deferred:
  - truth: "SC1 portal SSR HttpOnly-cookie session (browser login UI + server-side session)"
    addressed_in: "Phase 8 / Phase 9"
    evidence: "Phase 8 goal: 'a React (Next.js) admin portal that forwards the logged-in user's token'; Depends on 'Phase 6 (login)'. Phase 9 goal depends on 'Phase 6 (login)'. 06-CONTEXT.md <deferred>: 'Portal-side login UI is Phases 8/9; this phase delivers the IdP + backend verification.'"
  - truth: "SC4 browser logout + refresh-token rotation (portal-driven)"
    addressed_in: "Phase 8 / Phase 9"
    evidence: "06-CONTEXT.md: 'Logout/refresh: standard OIDC logout + refresh-token rotation, handled silently by the portal.' 06-VALIDATION.md: 'The deployed-portal end-to-end login (browser → session cookie) is OUT OF SCOPE for Phase 6 (Phases 8/9).' The JWKS-rotation half of SC4 IS in scope and is verified (TestOIDCAuthenticator_Rotation)."
---

# Phase 6: OIDC / IdP Auth Verification Report

**Phase Goal:** A portal user can log in through a real self-hosted OIDC IdP and the BFF derives tenant + role from signed claims only — closing the highest-severity forgeable-tenant pitfall before any portal exists.
**Verified:** 2026-06-23T22:05:00Z
**Status:** human_needed
**Re-verification:** No — initial verification

## Goal Achievement

The phase goal — closing the forgeable-tenant pitfall (T-00-09) by deriving tenant + role **from JWKS-verified signed claims only** — is achieved and behaviorally proven. The `OIDCAuthenticator` verifies signature/iss/aud/exp BEFORE reading any claim, derives `tenant_id` solely from the signed resource-owner org claim via the authoritative `idp_org_map` (fail-closed on miss), enforces the `operator|tenant-admin|viewer` role vocabulary, and drops in behind the frozen `Authenticator` interface (api/auth.go + api/middleware.go unchanged). A real-token two-tenant container test proves no cross-tenant access. The IdP itself is stood up in docker-compose (concrete-tag Zitadel v4.15.3) with a reproducible bootstrap.

One legitimate human-verification item remains: the A1/A2/A3 one-real-token spike against a live Zitadel was deferred at the T-06-SC checkpoint (the Go verify path is proven against a mock JWKS IdP, not yet against a live-issued token). The portal browser-session halves of SC1/SC4 are intentionally out of scope (Phases 8/9).

### Observable Truths

| #   | Truth   | Status     | Evidence       |
| --- | ------- | ---------- | -------------- |
| 1   | A valid JWT whose resource-owner org maps via idp_org_map yields (tenant_id, role, ok=true) | ✓ VERIFIED | `TestBFFTenantIsolation_OIDC` PASS (18.9s) — tenant A's minted token reads A's row (200) |
| 2   | A token signed by a key NOT in the JWKS is rejected; verify precedes any claim read | ✓ VERIFIED | `TestOIDCAuthenticator_ForgedSig` PASS; oidc_authenticator.go L61 `verifier.Verify` precedes L76 `idToken.Claims`; grep ParseUnverified=0 |
| 3   | A validly-signed token whose org has no idp_org_map row fails closed (ok=false) | ✓ VERIFIED | `TestBFFTenantIsolation_OIDC` unmapped-org case PASS (403/404); lookupTenant returns (Nil,false) on pgx.ErrNoRows |
| 4   | An expired token is rejected | ✓ VERIFIED | `TestOIDCAuthenticator_Expiry` PASS |
| 5   | A token under a rotated kid still verifies (remote key set refetches JWKS) — AUTH-04 JWKS-rotation half | ✓ VERIFIED | `TestOIDCAuthenticator_Rotation` PASS |
| 6   | Authenticator interface unchanged; HandlerConfig gains additive Authenticator field (nil→HeaderAuthenticator{}) | ✓ VERIFIED | api/auth.go + api/middleware.go untouched across all 8 phase commits; routes.go L165-167 nil-default |
| 7   | Every RequireRole call site + test role string uses operator\|tenant-admin\|viewer | ✓ VERIFIED | 7 RequireRole sites all tenant-admin\|operator; grep for admin/owner role strings = 0 (routes + tests); `TestRequireRole` viewer/retired-admin denial PASS |
| 8   | Two-tenant real-token test proves A's token cannot read B's row (RLS) | ✓ VERIFIED | `TestBFFTenantIsolation_OIDC` PASS — B's token on A's vehicle → 404 |
| 9   | Each BFF reads AUTH_MODE/OIDC_ISSUER/OIDC_AUDIENCE; oidc fails closed on discovery error; default header preserved | ✓ VERIFIED | 3× buildAuthenticator + Authenticator:auth + envDefault:"header"; admin main.go L44-47 os.Exit(1) on NewProvider error |
| 10  | docker compose brings up concrete-tag Zitadel (never :latest) + Postgres backend; reproducible two-org+roles+JWT-app bootstrap | ✓ VERIFIED | image ghcr.io/zitadel/zitadel:v4.15.3; zitadel-db postgres; init-steps.yaml roles operator/tenant-admin/viewer + JWT app; ${ZITADEL_MASTERKEY} (no literal) |
| 11  | Migration 00019 applies + reverses cleanly; role CHECK = operator\|tenant-admin\|viewer; idp_sub UNIQUE; no gateway RLS | ✓ VERIFIED | `TestMigrationsReversible` PASS (18s); `TestReadModelRLS` PASS (D-09); migration content confirmed |
| 12  | README documents AUTH_MODE/OIDC vars, vocabulary, fail-closed, masterkey, bootstrap pointer | ✓ VERIFIED | grep: AUTH_MODE=7, OIDC vars=5, bootstrap.md ref=1, MASTERKEY=3, headers-ignored statement present |

**Score:** 5/5 must-haves verified (0 present, behavior-unverified). All five ROADMAP Success Criteria are satisfied for their in-scope (Go-side / IdP-side) portions; the browser-session halves of SC1/SC4 are deferred to Phases 8/9 (see Deferred Items).

### Deferred Items

| # | Item | Addressed In | Evidence |
|---|------|-------------|----------|
| 1 | SC1 portal SSR HttpOnly-cookie session (browser login UI) | Phase 8 / Phase 9 | Phase 8 goal forwards "the logged-in user's token", Depends on "Phase 6 (login)"; 06-CONTEXT.md defers portal login UI to 8/9 |
| 2 | SC4 browser logout + refresh-token rotation (portal-driven) | Phase 8 / Phase 9 | 06-CONTEXT.md: logout/refresh "handled silently by the portal"; 06-VALIDATION.md marks browser session OUT OF SCOPE for Phase 6. (JWKS-rotation half of SC4 is in scope and VERIFIED.) |

### Required Artifacts

| Artifact | Expected    | Status | Details |
| -------- | ----------- | ------ | ------- |
| `migrations/00019_idp_org_map_and_roles.sql` | idp_org_map + role-vocab + idp_sub | ✓ VERIFIED | 67 lines; CREATE TABLE gateway.idp_org_map; CHECK operator/tenant-admin/viewer; UNIQUE idp_sub; reversible Down; 0 RLS |
| `migrations/00020_oidc_auth_grants.sql` | heitsi_app grants (deviation, essential) | ✓ VERIFIED | 27 lines; SELECT on idp_org_map + SELECT/INSERT/UPDATE on users — without it every valid token 403'd |
| `queries/idp.sql` | GetTenantByIdpOrg + UpsertUserBySub | ✓ VERIFIED | non-tenant-scoped org→tenant lookup (no tenant predicate); ON CONFLICT (idp_sub) upsert |
| `db/sqlc/idp.sql.go` | generated typed methods | ✓ VERIFIED | GetTenantByIdpOrg + UpsertUserBySub present; compiles |
| `api/oidc_authenticator.go` | OIDCAuthenticator verify-then-map | ✓ VERIFIED | 203 lines; Authenticate/lookupTenant/jitProvision/mapRole/bearerToken; verify-before-claim; no token logging |
| `api/oidc_authenticator_test.go` | mock-JWKS harness + crypto cases | ✓ VERIFIED | 256 lines; ForgedSig/Expiry/Rotation; real go-oidc provider against httptest JWKS |
| `api/routes.go` | HandlerConfig.Authenticator + role reconciliation | ✓ VERIFIED | additive field + nil-default; 7 RequireRole sites reconciled |
| `cmd/{admin,customer,mobile}-bff/*` | AUTH_MODE config + buildAuthenticator | ✓ VERIFIED | all 3 wired; os.Exit(1) on discovery error |
| `infrastructure/docker/docker-compose.yml` | zitadel + zitadel-db | ✓ VERIFIED | v4.15.3 concrete tag; env-sourced masterkey |
| `infrastructure/docker/zitadel/{bootstrap.md,init-steps.yaml}` | reproducible bootstrap | ✓ VERIFIED | 124 + 73 lines; roles + JWT app + idp_org_map seeding + A1/A2/A3 spike |

### Key Link Verification

| From | To  | Via | Status | Details |
| ---- | --- | --- | ------ | ------- |
| oidc_authenticator.go | db/sqlc/idp.sql.go | lookupTenant→GetTenantByIdpOrg; jitProvision→UpsertUserBySub | ✓ WIRED | sqlc.New(a.pool).GetTenantByIdpOrg at L111; UpsertUserBySub at L142 |
| routes.go | oidc_authenticator.go | mountGlobalMiddleware uses config.Authenticator | ✓ WIRED | config.Authenticator resolved at L165, passed to TenantContext |
| cmd/*-bff/main.go | api/oidc_authenticator.go | buildAuthenticator returns NewOIDCAuthenticator | ✓ WIRED | admin main.go L50 returns api.NewOIDCAuthenticator(verifier, pool, log) |

### Data-Flow Trace (Level 4)

| Artifact | Data Variable | Source | Produces Real Data | Status |
| -------- | ------------- | ------ | ------------------ | ------ |
| OIDCAuthenticator | tenantID | GetTenantByIdpOrg(idp_org_map) seeded by container test | ✓ — real DB row resolves to tenant_id; miss → fail closed | ✓ FLOWING |

### Behavioral Spot-Checks

| Behavior | Command | Result | Status |
| -------- | ------- | ------ | ------ |
| Module builds | `go build ./...` | BUILD_OK | ✓ PASS |
| Vet clean | `go vet ./api/... ./cmd/... ./db/...` | VET_OK | ✓ PASS |
| Crypto-failure cases (short) | `go test ./api/... -run OIDCAuthenticator -short` | ok 0.42s | ✓ PASS |
| Two-tenant real-token isolation | `go test ./api/... -run TestBFFTenantIsolation_OIDC` | PASS 18.9s | ✓ PASS |
| Role vocabulary enforcement | `go test ./api/... -run TestRequireRole` | PASS (5 subtests) | ✓ PASS |
| Migration round-trip + RLS | `go test ./internal/schema_test/ -run 'Migrat|RLS'` | both PASS | ✓ PASS |

### Requirements Coverage

| Requirement | Source Plan | Description | Status | Evidence |
| ----------- | ---------- | ----------- | ------ | -------- |
| AUTH-01 | 06-03 | Self-hosted OIDC IdP exists + issues verifiable tokens (portal SSR session deferred) | ✓ SATISFIED (IdP half) | Zitadel v4.15.3 compose + bootstrap; SSR cookie session → Phases 8/9 |
| AUTH-02 | 06-02, 06-03 | BFF verifies JWT vs JWKS; tenant+role from signed claims only | ✓ SATISFIED | verify-before-claim; no X-Tenant/X-Role reads in OIDC path; TestBFFTenantIsolation_OIDC |
| AUTH-03 | 06-01, 06-02 | Forged/unmapped tenant claim rejected; two-tenant test proves no cross-tenant access | ✓ SATISFIED | TestBFFTenantIsolation_OIDC (cross-tenant 404 + unmapped fail-closed) |
| AUTH-04 | 06-02, 06-03 | Expired/rotated tokens handled (JWKS rotation in scope; browser logout/refresh deferred) | ✓ SATISFIED (token half) | TestOIDCAuthenticator_Expiry + _Rotation; portal logout/refresh → Phases 8/9 |
| AUTH-05 | 06-01, 06-02 | Role-gated access operator/tenant-admin/viewer via RequireRole | ✓ SATISFIED | migration CHECK + 7 RequireRole sites + TestRequireRole denial cases |

All 5 declared requirement IDs (AUTH-01..05) are accounted for across the three plans; no orphaned requirements (REQUIREMENTS.md maps exactly AUTH-01..05 to Phase 6, all claimed by plans).

### Anti-Patterns Found

| File | Line | Pattern | Severity | Impact |
| ---- | ---- | ------- | -------- | ------ |
| (none) | — | No TBD/FIXME/XXX/TODO/HACK/PLACEHOLDER in any phase-modified source | ℹ️ Info | Clean |

### Human Verification Required

1. **A1/A2/A3 one-real-token spike against live Zitadel** — bring up Zitadel + zitadel-db, complete the bootstrap, issue and decode one real access token. Confirm (A1) it is a JWT not opaque, (A2) `urn:zitadel:iam:user:resourceowner:id` is present = owning org id, (A3) `urn:zitadel:iam:org:project:roles` is a nested object keyed by role name. If any diverge, adjust the Plan-02 claim struct / mapRole before flipping `AUTH_MODE=oidc`. *(Deferred at the T-06-SC blocking-human checkpoint; the Go verify path is proven only against the mock JWKS IdP.)*

2. **SC1/SC4 browser-session halves** — portal SSR HttpOnly-cookie login + logout + refresh-token rotation. Verified when the React portals land (Phases 8/9). Listed for traceability; actionable closure is in Phases 8/9, not a Phase 6 gap.

### Gaps Summary

No gaps. Every in-scope must-have is VERIFIED with passing behavioral tests against the actual codebase: the verify-before-claim ordering, forged/expired/unmapped/rotation handling, two-tenant real-token isolation, role-vocabulary enforcement, migration reversibility + D-09 no-RLS, the frozen-interface drop-in, the AUTH_MODE fail-closed BFF wiring, the concrete-tag IdP + reproducible bootstrap, and the documented operational surface. The forgeable-tenant pitfall (T-00-09) is closed: tenant is derived solely from a JWKS-verified signed claim, and a forged/unmapped/expired token fails closed.

Status is `human_needed` (not `passed`) solely because two human-verification items exist: the deliberately-deferred live-Zitadel A1/A2/A3 spike (a legitimate human-only check requiring a live IdP + real token), and the Phase-8/9 portal-session halves of SC1/SC4 (out of scope here). Neither is a gap.

---

_Verified: 2026-06-23T22:05:00Z_
_Verifier: Claude (gsd-verifier)_
