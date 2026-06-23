---
phase: 06-oidc-idp-auth
plan: 03
subsystem: auth
tags: [oidc, jwt, auth-mode, zitadel, bff, docker-compose, supply-chain, multi-tenancy, rbac]

# Dependency graph
requires:
  - phase: 06-02
    provides: "OIDCAuthenticator + NewOIDCAuthenticator(verifier, pool, log) + additive HandlerConfig.Authenticator field + operator|tenant-admin|viewer vocabulary"
  - phase: 06-01
    provides: "gateway.idp_org_map table (org id -> tenant_id) + GetTenantByIdpOrg/UpsertUserBySub queries"
  - phase: 00-foundation
    provides: "cmd/*-bff composition roots (config -> logger -> pool -> HandlerConfig) + Authenticator/HeaderAuthenticator seam"
provides:
  - "AUTH_MODE/OIDC_ISSUER/OIDC_AUDIENCE config on all three BFFs (default AUTH_MODE=header so dev/tests are unaffected)"
  - "buildAuthenticator per BFF: AUTH_MODE=oidc -> oidc.NewProvider + Verifier{ClientID:OIDC_AUDIENCE} -> NewOIDCAuthenticator (os.Exit(1) on discovery failure, fail closed); default -> HeaderAuthenticator{}"
  - "Zitadel v4 IdP (ghcr.io/zitadel/zitadel:v4.15.3, concrete tag — never :latest) + dedicated zitadel-db Postgres in docker-compose, ZITADEL_MASTERKEY sourced from env"
  - "Reproducible bootstrap: infrastructure/docker/zitadel/init-steps.yaml (instance + first org + heitsi-platform project + operator|tenant-admin|viewer roles + heitsi-bff JWT-token app) + bootstrap.md (second org, idp_org_map seeding, issuer/audience, A1/A2/A3 spike)"
  - "Gateway README Authentication (OIDC) section documenting the deploy flip + fail-closed semantics + masterkey handling"
affects: [07-admin-write-path, 08-admin-portal, 09-customer-portal]

# Tech tracking
tech-stack:
  added:
    - "ghcr.io/zitadel/zitadel:v4.15.3 (self-hosted OIDC IdP, confirmed-legitimate concrete tag via T-06-SC checkpoint)"
    - "postgres:17 (dedicated zitadel-db backend — kept off the heitsi gateway DB)"
  patterns:
    - "AUTH_MODE knob: per-BFF buildAuthenticator switch selecting OIDCAuthenticator (oidc) vs HeaderAuthenticator{} (default header) — the deploy flip is env-only, not a code change"
    - "Fail-closed boot: AUTH_MODE=oidc with a failed oidc.NewProvider -> log.Error + os.Exit(1); a BFF never serves header-trusting requests in oidc mode"
    - "Concrete-tag external image + blocking-human supply-chain gate (T-06-SC) before the IdP image runs — never :latest, masterkey never committed (${ZITADEL_MASTERKEY})"

key-files:
  created:
    - infrastructure/docker/zitadel/init-steps.yaml
    - infrastructure/docker/zitadel/bootstrap.md
  modified:
    - services/device-gateway/cmd/admin-bff/config.go
    - services/device-gateway/cmd/admin-bff/main.go
    - services/device-gateway/cmd/customer-bff/config.go
    - services/device-gateway/cmd/customer-bff/main.go
    - services/device-gateway/cmd/mobile-bff/config.go
    - services/device-gateway/cmd/mobile-bff/main.go
    - infrastructure/docker/docker-compose.yml
    - services/device-gateway/README.md

key-decisions:
  - "Pinned Zitadel image = ghcr.io/zitadel/zitadel:v4.15.3 (latest stable v4, released 2026-06-22). Research suggested v4.12.3 but that tag was not on the recent releases page; v4.15.3 is the confirmed-current v4 stable. Approved at the T-06-SC blocking-human checkpoint."
  - "OIDC_AUDIENCE = the heitsi-bff Zitadel application client id; the Plan-02 verifier enforces aud (SkipClientIDCheck never set). OIDC_ISSUER = the Zitadel discovery base URL (http://localhost:8080 in dev)."
  - "Dedicated zitadel-db (postgres:17) rather than reusing the heitsi gateway DB — keeps Zitadel's schema off the gateway's CDC/RLS surface."
  - "The one-real-token spike (A1/A2/A3 claim-shape confirmation against a live Zitadel token) is DEFERRED — recorded as a pre-deploy human-verification item, not performed. The OIDC verify path is proven only against the Plan-02 mock IdP."

patterns-established:
  - "Per-binary buildAuthenticator copies in each package-main BFF (no shared helper) — matches the existing config.go/main.go clone style, keeps the api package surface unchanged."
  - "External-image supply-chain dependencies ship pinned to a concrete tag and pass a blocking-human legitimacy gate before first run (never auto-approved)."

requirements-completed: [AUTH-01, AUTH-02, AUTH-04]

# Metrics
duration: 1 session (continuation across a blocking-human checkpoint)
completed: 2026-06-23
status: complete
---

# Phase 06 Plan 03: BFF AUTH_MODE Wiring + Zitadel IdP + Bootstrap + README Summary

**An `AUTH_MODE` knob wired into all three BFFs (oidc builds a fail-closed `OIDCAuthenticator`, default stays `HeaderAuthenticator{}`), a concrete-tag self-hosted Zitadel v4 IdP in docker-compose with a reproducible two-org + JWT-app bootstrap, and a documented operational auth surface — making AUTH-01's real IdP and the deploy-time AUTH-02/AUTH-04 wiring real, with the one-real-token A1/A2/A3 spike deferred to a pre-deploy verification step.**

## Accomplishments

- **Task 1 — BFF wiring (`8e1b21a`).** Each of `cmd/{admin,customer,mobile}-bff/config.go` gained `AuthMode` (`envDefault:"header"`), `OIDCIssuer`, and `OIDCAudience` caarlos0/env fields (none required — header mode needs none). Each `main.go` got a `buildAuthenticator(ctx, cfg, pool, log)` that switches on `AuthMode`: `oidc` -> `oidc.NewProvider` (on error `log.Error` + `os.Exit(1)`, fail closed) -> `provider.Verifier(&oidc.Config{ClientID: cfg.OIDCAudience})` -> `api.NewOIDCAuthenticator(verifier, pool, log)`; `default:` -> `api.HeaderAuthenticator{}`. The call was inserted between pool creation and `api.Handler(&api.HandlerConfig{...})`, with `Authenticator: auth` added to each HandlerConfig (each binary keeps its own `RouteSet`). All three BFFs build and vet clean.
- **Task 2 — Zitadel compose + bootstrap (`15a3330`).** A `zitadel` service pinned to `ghcr.io/zitadel/zitadel:v4.15.3` (never `:latest`) plus a dedicated `zitadel-db` (`postgres:17`) with its own named volume were added to `infrastructure/docker/docker-compose.yml`; `ZITADEL_MASTERKEY` is referenced as `${ZITADEL_MASTERKEY}` (never a literal). `infrastructure/docker/zitadel/init-steps.yaml` declares the first-instance + admin + first org (`heitsi-tenant-a`) + `heitsi-platform` project + the three roles `operator|tenant-admin|viewer` + the `heitsi-bff` OIDC app with **Auth Token Type = JWT**. `bootstrap.md` documents the masterkey, the second org (`heitsi-tenant-b`), the two `gateway.idp_org_map` seed rows, the `OIDC_ISSUER`/`OIDC_AUDIENCE` export, and the A1/A2/A3 spike. `docker compose config` validates.
- **Task 2b — supply-chain gate (checkpoint, resolved).** The blocking-human gate T-06-SC was resolved with **"approved"**: `ghcr.io/zitadel/zitadel:v4.15.3` is confirmed a real, current v4 stable release. Kept as the pinned tag. The one-real-token A1/A2/A3 spike was **deferred** (see below), not performed.
- **Task 3 — README auth surface (`191504d`).** Added an "Authentication (OIDC)" section to `services/device-gateway/README.md`: the `AUTH_MODE=header|oidc` knob (default `header`; deployed BFFs flip to `oidc` — a deploy change, not a code change); the `OIDC_ISSUER`/`OIDC_AUDIENCE` env vars; that in oidc mode `X-Tenant-ID`/`X-Role` are ignored and `tenant_id`/`role` come only from JWKS-verified signed claims; the `operator|tenant-admin|viewer` vocabulary; the fail-closed semantics (invalid token -> 403, unmapped org -> 403); the `ZITADEL_MASTERKEY` handling (32 chars, secret store, immutable, never committed); and a pointer to `infrastructure/docker/zitadel/bootstrap.md`. The Phase 0 security note was updated to clarify the headers are a trust boundary only in `header` mode.

## Task Commits

1. **Task 1: BFF config + buildAuthenticator wiring (admin, customer, mobile)** - `8e1b21a` (feat)
2. **Task 2: Zitadel docker-compose service + reproducible two-org bootstrap** - `15a3330` (feat)
3. **Task 2b: Supply-chain image gate (T-06-SC)** - approved at checkpoint (v4.15.3 confirmed); no commit
4. **Task 3: README auth documentation** - `191504d` (docs)

## Decisions Made

- **Pinned Zitadel tag = `v4.15.3`.** Research suggested `v4.12.3`, but that tag was absent from the recent releases page on 2026-06-23; `v4.15.3` (released 2026-06-22) is the confirmed-current v4 stable and was approved at the T-06-SC checkpoint.
- **`OIDC_AUDIENCE` = the `heitsi-bff` client id**, enforced as `aud` by the Plan-02 verifier (consistent with `06-02-SUMMARY.md`, which pinned `heitsi-bff`). **`OIDC_ISSUER`** = the Zitadel discovery base URL.
- **Dedicated `zitadel-db`** (postgres:17) instead of reusing the heitsi gateway DB — keeps Zitadel's schema off the gateway CDC/RLS surface.
- **`buildAuthenticator` is a per-binary copy** in each `package main`, not a shared helper — matches the existing clone style and avoids widening the `api` package.

## Deviations from Plan

None — the three executable tasks ran as written. The Task 2b checkpoint resolved with the research-suggested tag superseded by the confirmed-current `v4.15.3` (a checkpoint-driven version correction, already anticipated by the plan's own note), and the A1/A2/A3 spike was deferred per the user's checkpoint resolution.

## Deferred — Human Verification Required (one-real-token spike: A1/A2/A3)

**Status: DEFERRED, not performed.** The OIDC verify path is currently proven **only against the Plan-02 mock IdP**. Before enabling `AUTH_MODE=oidc` against a live Zitadel, an operator MUST decode one real access token and confirm:

- **A1** — the access token is a **JWT** (three dot-separated, decodable segments), not an opaque string. This confirms the `heitsi-bff` app's **Auth Token Type = JWT** took effect (Pitfall 1); an opaque token cannot be JWKS-verified locally by go-oidc.
- **A2** — the claim `urn:zitadel:iam:user:resourceowner:id` is present and equals the owning org id (the value `gateway.idp_org_map` maps to a `tenant_id`).
- **A3** — the claim `urn:zitadel:iam:org:project:roles` is a **nested object** keyed by role name (`map[string]map[string]string`), matching what `mapRole` flattens.

If any of A1/A2/A3 diverge, the Plan-02 claim struct / `mapRole` must be adjusted in a follow-up gap-closure edit before flipping to oidc. The procedure is documented in `infrastructure/docker/zitadel/bootstrap.md` (step 6) and noted in the gateway README's "Pre-deploy verification (deferred)" callout.

**Two-org / idp_org_map mapping:** the bootstrap declares org `heitsi-tenant-a` (init-steps.yaml) and a manually-created `heitsi-tenant-b`. The real Zitadel resource org ids are runtime state (live in Zitadel's DB, not git) and are NOT yet known — they are recorded by the operator into the two `gateway.idp_org_map` rows during bootstrap step 3/4. The concrete `org id -> tenant_id` pairs the two-tenant test uses are therefore captured at bootstrap time, not at plan-execution time.

## User Setup Required

- Generate a 32-char `ZITADEL_MASTERKEY` and store it in your secret manager (never commit).
- `docker compose up -d zitadel-db zitadel`, complete the bootstrap (`infrastructure/docker/zitadel/bootstrap.md`): create the second org, record both org ids, seed the two `gateway.idp_org_map` rows, confirm the `heitsi-bff` app is JWT-token-type, and export `OIDC_ISSUER`/`OIDC_AUDIENCE`.
- Run the deferred A1/A2/A3 one-real-token spike before flipping any deployed BFF to `AUTH_MODE=oidc`.

## Self-Check: PASSED

- Created/modified files exist on disk: `infrastructure/docker/zitadel/init-steps.yaml`, `infrastructure/docker/zitadel/bootstrap.md`, the three `cmd/*-bff/config.go` + `main.go`, `infrastructure/docker/docker-compose.yml`, `services/device-gateway/README.md`, and this SUMMARY.
- Task commits present in git history: `8e1b21a`, `15a3330`, `191504d`.
- Image tag `ghcr.io/zitadel/zitadel:v4.15.3` confirmed in docker-compose.yml; README grep shows AUTH_MODE/OIDC_ISSUER/OIDC_AUDIENCE, the operator|tenant-admin|viewer vocabulary, the bootstrap.md pointer, ZITADEL_MASTERKEY handling, and the headers-ignored-in-oidc statement.

---
*Phase: 06-oidc-idp-auth*
*Completed: 2026-06-23*
