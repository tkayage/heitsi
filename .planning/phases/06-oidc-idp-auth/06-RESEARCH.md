# Phase 6: OIDC / IdP Auth - Research

**Researched:** 2026-06-23
**Domain:** Self-hosted OIDC IdP (Zitadel) + Go-side JWT/JWKS verification, authoritative tenant/role claim mapping, and a drop-in `OIDCAuthenticator` behind the existing `Authenticator` seam
**Confidence:** HIGH for the Go verification stack, the drop-in seam, and the test strategy; MEDIUM for the exact Zitadel claim-mapper wiring (the known MEDIUM-confidence area — pinned below to concrete claim names + the JWT-vs-opaque-token gotcha).

## Summary

This phase wires a real self-hosted **Zitadel** OIDC IdP and replaces the unauthenticated `HeaderAuthenticator` (threat T-00-09, accepted since Phase 0) with an `OIDCAuthenticator` that verifies a Bearer access token against the IdP JWKS and derives `tenant_id` + `role` from **signed claims only**. The existing seam was deliberately designed for exactly this: `TenantContext`, `RequireRole`, and `WithTenant` are untouched — the only new code is one `Authenticator` implementation, an `AUTH_MODE` config knob, an org-id→tenant_id lookup, and a JIT user-provisioning insert. Everything downstream (FORCE-RLS read models, `WithTenant` per-tx binding) already exists and is proven by `TestBFFTenantIsolation`.

The single highest-risk decision is **which claim is authoritative for `tenant_id`**. Zitadel models one Organization per heitsi tenant (locked in CONTEXT). The authoritative, IdP-controlled, non-forgeable org identifier is the token's **resource-owner claim** `urn:zitadel:iam:user:resourceowner:id` (the org that owns the user). The BFF maps that org id → internal `gateway.tenants.id` via a lookup table and **fails closed** on any unmapped value. Roles arrive in the Zitadel project-roles claim (`urn:zitadel:iam:org:project:roles`, a nested map) which the BFF flattens to one of `operator | tenant-admin | viewer`.

**Two gotchas dominate the implementation:** (1) Zitadel access tokens are **opaque by default** — they are only JWTs (locally JWKS-verifiable) when the application's *Auth Token Type* is set to **JWT**; otherwise you must use OAuth2 token introspection. Pick JWT-token-type so the BFF can verify offline against cached JWKS (matches CONTEXT's "go-oidc discovery + cached JWKS"). (2) The existing role vocabulary in code is `owner|admin|operator|viewer` (migration `00005`, routes gate on `admin`/`operator`) but this phase's required vocabulary is `operator|tenant-admin|viewer` (AUTH-05) — these **do not match** and must be reconciled (see Open Questions / Pitfall 5).

**Primary recommendation:** Set the Zitadel app *Auth Token Type = JWT*; verify with `coreos/go-oidc/v3` (discovery + auto-rotating remote JWKS via `oidc.NewRemoteKeySet`) using its `IDTokenVerifier` configured for the access token's `aud`/`iss`; derive `tenant_id` from `urn:zitadel:iam:user:resourceowner:id` → lookup in a new `gateway.idp_org_map` table (fail closed); JIT-provision `gateway.users` keyed on `sub`; keep `HeaderAuthenticator` for tests behind `AUTH_MODE=header`. Test with **locally minted RS256 tokens served from an in-process mock JWKS** (no live IdP in CI) plus the existing two-tenant testcontainers pattern.

## Architectural Responsibility Map

| Capability | Primary Tier | Secondary Tier | Rationale |
|------------|-------------|----------------|-----------|
| User login / session / cookie | IdP + Portal (Next.js, Phase 8/9) | — | OUT OF SCOPE for Phase 6 — backend only. Portal holds the server-side session + HttpOnly cookie and forwards a Bearer token. |
| Issue tokens, mint org/role claims | IdP (Zitadel) | — | Zitadel owns claim minting via app config + Actions v2; heitsi configures, does not build. |
| Verify JWT (sig/iss/aud/exp) against JWKS | API / BFF (Go) | — | The BFF is the authoritative trust boundary; verification must happen server-side before any claim is read. |
| Derive `tenant_id` from signed claim | API / BFF (Go) | Database (lookup) | Org-id claim → internal tenant_id via `gateway.idp_org_map` lookup; fail closed. |
| Role gating | API / BFF (Go) | — | Existing `RequireRole` middleware — unchanged. |
| Tenant-scoped data access | Database (RLS) | API (`WithTenant`) | Existing FORCE-RLS + `SET LOCAL app.tenant_id` chain — unchanged. |
| JIT user provisioning | API / BFF (Go) | Database (`gateway.users`) | First-login insert keyed on IdP `sub`. |

## User Constraints (from CONTEXT.md)

### Locked Decisions
- **IdP product:** Zitadel (Go binary, low-RAM, native multi-tenancy). Keycloak is an accepted equal-footing fallback; the backend seam is unchanged either way.
- **Hosting:** self-hosted via docker compose, added as a new service under `infrastructure/`.
- **Tenant modeling:** one Zitadel instance, one Organization per heitsi tenant; the **org id is the authoritative source for `tenant_id`**.
- **Dev/test auth:** keep the existing `HeaderAuthenticator` for tests/dev; OIDC is used only in deployed BFFs.
- **Session model:** server-side session + HttpOnly secure cookie at the **portal edge** (Phase 8/9); the portal forwards a Bearer access token to the Go BFF (never tokens in browser storage). Phase 6 delivers the Go-side verification only.
- **`tenant_id` source:** derive from the IdP org claim, **validate/lookup against `gateway.tenants`, reject unmapped or forged claims (fail closed)**. The Go BFF is the authoritative tenant boundary — never a portal-set header in prod.
- **Role claim:** map the `roles` claim to **operator / tenant-admin / viewer**; enforce with the existing `RequireRole` at the BFF.
- **JWKS:** go-oidc discovery + cached JWKS with rotation; verify signature + `iss`/`aud`/`exp`.
- **Wiring:** new `OIDCAuthenticator` implements the existing `Authenticator` interface; selected via `AUTH_MODE=oidc|header` (zero changes to `TenantContext`/`RequireRole`/`WithTenant`/handlers).
- **User provisioning:** map IdP `sub` → a `gateway.users` row, JIT-create on first login.
- **Logout/refresh:** standard OIDC logout + refresh-token rotation, handled silently by the portal (portal-side; Phase 6 must not reject a rotated/refreshed valid token, and must survive JWKS key rotation).
- **Failure mode:** fail closed — invalid/expired token → 401; valid token with no mapped tenant → 403.

### Claude's Discretion
- Exact Zitadel claim-mapper configuration (action / custom-claim mechanism) and the go-oidc/golang-jwt wiring details — settle against the chosen IdP version during planning/research. Acceptance test must reject a forged/unmapped tenant claim.

### Deferred Ideas (OUT OF SCOPE)
- None deferred in discussion. Explicitly out of scope for Phase 6: **portal-side login UI / session cookie wiring** (Next.js — Phases 8/9). Phase 6 = IdP service + Go-side verification/mapping/middleware + decommissioning header auth in deployed BFFs.

## Phase Requirements

| ID | Description | Research Support |
|----|-------------|------------------|
| AUTH-01 | Portal user logs in via self-hosted Zitadel; server-side session (HttpOnly cookie) | Phase 6 delivers the **IdP service** (docker compose) + a registered OIDC application configured *Auth Token Type = JWT*. Session/cookie is portal-side (Phase 8/9). Covered here: bootstrapping Zitadel + an app + ≥2 Organizations reproducibly. |
| AUTH-02 | BFF verifies JWT against JWKS; derives `tenant_id`+`role` from signed claims only | `OIDCAuthenticator` using `coreos/go-oidc/v3` discovery + `oidc.NewRemoteKeySet` (auto-rotating JWKS) + `IDTokenVerifier` (verifies sig/iss/aud/exp). tenant_id from `urn:zitadel:iam:user:resourceowner:id` → lookup; role from project-roles claim. Never reads `X-Tenant-ID` in oidc mode. |
| AUTH-03 | Forged/unmapped tenant claim rejected (fail closed); two-tenant test | Verify-before-read ordering; unmapped org id → 403. Test: mint a token with a forged/altered org claim against a key NOT in the JWKS → 401; valid sig but unmapped org → 403. Reuse `TestBFFTenantIsolation` two-tenant testcontainers pattern with real tokens. |
| AUTH-04 | Logout + expired/rotated token handling (refresh + JWKS rotation) | `oidc.NewRemoteKeySet` auto-refetches JWKS on an unknown `kid` (handles key rotation without restart). Expired token → verifier returns error → 401. Logout/refresh are portal-side; Phase 6 proves rotation-survival + expiry-rejection in tests. |
| AUTH-05 | Role-gated access (operator/tenant-admin/viewer) via `RequireRole` | Map Zitadel project-roles claim → one canonical role string; pass to existing `RequireRole`. **Requires reconciling the existing `admin|operator` route gates + `owner\|admin\|operator\|viewer` DB CHECK with the new vocabulary** (Pitfall 5 / Open Question 1). |

## Standard Stack

### Core
| Library | Version | Purpose | Why Standard |
|---------|---------|---------|--------------|
| `github.com/coreos/go-oidc/v3` | v3.19.0 | OIDC provider discovery, remote (auto-rotating) JWKS key set, ID/access-token verification | `[VERIFIED: go list -m -versions, module proxy]` + `[CITED: CLAUDE.md locked stack]`. The standard Go OIDC discovery/verify library; `oidc.NewRemoteKeySet` handles JWKS caching + rotation; `oidc.NewVerifier`/`provider.Verifier` checks sig/iss/aud/exp. |
| `github.com/golang-jwt/jwt/v5` | v5.3.1 (currently v5.2.2 indirect in go.mod) | Parse/inspect custom claims; **mint test tokens** in unit tests | `[VERIFIED: go list -m -versions]` + `[CITED: CLAUDE.md]`. Used for claim-struct decoding helpers and, crucially, for **minting RS256 test tokens** in the mock-JWKS test strategy. Already present as indirect dep. |
| Zitadel (server) | v4.12.3 (PostgreSQL 17 backend; supports PG 14–18) | Self-hosted OIDC IdP | `[CITED: zitadel.com/docs/self-hosting/deploy/compose]`. Go binary, low RAM, native Organizations (one per tenant). v4 dropped CockroachDB — Postgres only. |

### Supporting
| Library | Version | Purpose | When to Use |
|---------|---------|---------|-------------|
| `github.com/caarlos0/env/v11` | v11 (already used) | Parse `AUTH_MODE`, `OIDC_ISSUER`, `OIDC_AUDIENCE` env into BFF Config | Extend each `cmd/*-bff/config.go`. |
| `github.com/jackc/pgx/v5` + sqlc | v5 (already used) | `idp_org_map` lookup + `gateway.users` JIT upsert queries | New sqlc queries; org-map lookup runs on the gateway schema (no RLS — system-internal, D-09). |
| `github.com/google/uuid` | already used | UUIDv7 for new `gateway.users` rows on JIT create | Matches D-06 (Go-minted UUIDv7 PKs). |
| `github.com/stretchr/testify` + `testcontainers-go` | already used | Two-tenant isolation test with real tokens + mock JWKS | Reuse `internal/testsupport.StartPostgres`/`Migrate` (already wired in `bff_isolation_test.go`). |

### Alternatives Considered
| Instead of | Could Use | Tradeoff |
|------------|-----------|----------|
| Zitadel | Keycloak 25+ (Organizations feature) | Accepted equal-footing fallback (CONTEXT). Backend seam identical; org-id→tenant_id mapping uses a different claim name (Keycloak `organization`/org mapper). Heavier (JVM) for a solo operator — Zitadel preferred. |
| `coreos/go-oidc` `IDTokenVerifier` on a JWT access token | `github.com/zitadel/zitadel-go/v3` SDK | The Zitadel SDK couples the BFF to one IdP and pulls a large dependency. go-oidc keeps the seam IdP-agnostic (Keycloak fallback works unchanged). Use go-oidc. |
| JWT access tokens (local JWKS verify) | OAuth2 token introspection (RFC 7662) | Introspection is a network round-trip per request to the IdP — a latency + availability coupling on the hot path. JWT-token-type + cached JWKS verifies offline. **Set Zitadel app Auth Token Type = JWT.** |
| Custom claim via Zitadel Action | Use built-in `urn:zitadel:iam:user:resourceowner:id` directly | The resource-owner (owning org) claim is built in and authoritative — no Action needed for tenant_id. Reserve Actions v2 only if you want a *flattened* single-string role claim. |

**Installation:**
```bash
# In services/device-gateway
go get github.com/coreos/go-oidc/v3@v3.19.0
go get github.com/golang-jwt/jwt/v5@v5.3.1   # promote from indirect; used in tests + claim structs
go mod tidy
```

**Version verification (run before locking the plan):**
```bash
go list -m -versions github.com/coreos/go-oidc/v3      # confirm v3.19.0 is newest
go list -m -versions github.com/golang-jwt/jwt/v5      # confirm v5.3.1 is newest
# Zitadel image tag — pin a concrete version, do NOT use :latest
docker pull ghcr.io/zitadel/zitadel:v4.12.3
```

## Package Legitimacy Audit

> The legitimacy seam supports only npm/pypi/crates. These are Go modules, verified via `go list -m -versions` against the Go module proxy and cross-checked against the locked CLAUDE.md stack (authoritative project source). No new packages are introduced beyond the two already named in CLAUDE.md.

| Package | Registry | Age | Source Repo | Verdict | Disposition |
|---------|----------|-----|-------------|---------|-------------|
| `github.com/coreos/go-oidc/v3` | Go proxy | mature (v3 line, 5+ yrs) | github.com/coreos/go-oidc | OK | Approved — in CLAUDE.md locked stack |
| `github.com/golang-jwt/jwt/v5` | Go proxy | mature (community fork of dgrijalva, widely used) | github.com/golang-jwt/jwt | OK | Approved — already indirect dep; in CLAUDE.md |
| Zitadel image | ghcr.io/zitadel/zitadel | active (v4.x) | github.com/zitadel/zitadel | OK | Approved — pin `:v4.12.3`, not `:latest` |

**Packages removed due to [SLOP] verdict:** none
**Packages flagged as suspicious [SUS]:** none

## Architecture Patterns

### System Architecture Diagram

```
                         (Phase 8/9 — OUT OF SCOPE here)
   Browser ──login──▶ Next.js Portal ──server-side session (HttpOnly cookie)
                            │
                            │  forwards Bearer <access_token>  (Authorization: Bearer …)
                            ▼
   ┌─────────────────────────────────────────────────────────────────────┐
   │  Go BFF (admin / customer / mobile)  — Phase 6 scope                  │
   │                                                                       │
   │  correlationMiddleware                                                │
   │        │                                                              │
   │  TenantContext(auth)   ── auth = OIDCAuthenticator (AUTH_MODE=oidc)   │
   │        │                          │                                   │
   │        │                          ▼                                   │
   │        │        ┌── 1. extract Bearer token (NOT X-Tenant-ID) ──┐     │
   │        │        │  2. verifier.Verify(ctx, raw)  ───────────────┼──▶ JWKS (cached,
   │        │        │     (sig via JWKS, iss, aud, exp)              │     auto-rotate)
   │        │        │  3. read urn:zitadel:…:resourceowner:id (org) │  ◀── Zitadel
   │        │        │  4. lookup org → gateway.idp_org_map ──────────┼──▶ Postgres (gateway,
   │        │        │     (no row → ok=false → 403 fail-closed)      │     no RLS)
   │        │        │  5. read project-roles claim → canonical role │     │
   │        │        │  6. JIT upsert gateway.users (sub → row) ──────┼──▶ │
   │        │        └── return (tenant_id, role, ok) ────────────────┘     │
   │        ▼                                                              │
   │  RequireRole(operator|tenant-admin|viewer)   (UNCHANGED)              │
   │        ▼                                                              │
   │  read-model handler ──▶ WithTenant(SET LOCAL app.tenant_id) ──▶ FORCE-RLS read
   └─────────────────────────────────────────────────────────────────────┘

   AUTH_MODE=header (tests/dev): auth = HeaderAuthenticator (X-Tenant-ID/X-Role) — UNCHANGED
```

### Recommended Project Structure
```
services/device-gateway/
├── api/
│   ├── auth.go              # EXISTING: Authenticator interface + HeaderAuthenticator (keep)
│   ├── oidc_authenticator.go # NEW: OIDCAuthenticator implements Authenticator
│   └── oidc_authenticator_test.go # NEW: mock-JWKS minted-token tests
├── cmd/
│   ├── admin-bff/config.go   # EDIT: add AUTH_MODE, OIDC_ISSUER, OIDC_AUDIENCE
│   ├── admin-bff/main.go     # EDIT: build Authenticator from cfg, pass into Handler
│   ├── customer-bff/…        # same edits
│   └── mobile-bff/…          # same edits
├── db/
│   ├── queries/idp.sql       # NEW: org-map lookup + users JIT upsert (sqlc)
│   └── sqlc/…                # regenerated
├── migrations/
│   └── 00019_idp_org_map_and_roles.sql # NEW: idp_org_map table + role-vocab reconciliation
infrastructure/docker/
├── docker-compose.yml        # EDIT: add zitadel + its postgres (or reuse) service
└── zitadel/                  # NEW: zitadel config + a bootstrap (init steps / setup) artifact
```

**Key seam change is tiny:** `Handler(*HandlerConfig)` / `mountGlobalMiddleware` currently hard-codes `TenantContext(HeaderAuthenticator{})` (routes.go:159). Add an `Authenticator` field to `HandlerConfig` (defaulting to `HeaderAuthenticator{}` when nil so existing tests are unaffected) and have `mountGlobalMiddleware` use `config.Authenticator`. Each `cmd/*-bff/main.go` builds the authenticator from `AUTH_MODE` and sets it on `HandlerConfig`. **No change to `TenantContext`, `RequireRole`, `WithTenant`, or any handler.**

### Pattern 1: OIDC provider discovery + auto-rotating JWKS verifier (build once, at startup)
**What:** Discover the issuer and build a verifier whose key set auto-refetches on unknown `kid` (handles AUTH-04 rotation).
**When to use:** Once per BFF process, in `main.go`, injected into `OIDCAuthenticator`.
```go
// Source: pkg.go.dev/github.com/coreos/go-oidc/v3/oidc  [CITED]
import "github.com/coreos/go-oidc/v3/oidc"

// At startup (main.go). ctx is the process context.
provider, err := oidc.NewProvider(ctx, cfg.OIDCIssuer) // hits {issuer}/.well-known/openid-configuration
if err != nil { /* fail to boot — do not start serving without a verifier */ }

// Access tokens are JWTs (Zitadel app Auth Token Type = JWT). Verify against the
// access token's audience. SkipClientIDCheck=false: aud MUST contain our audience.
verifier := provider.Verifier(&oidc.Config{
    ClientID: cfg.OIDCAudience, // expected `aud`
})
// provider's remote key set auto-rotates: on an unknown kid it refetches JWKS,
// so an IdP signing-key rotation does NOT require a BFF restart (AUTH-04).
```

### Pattern 2: Verify-then-map inside Authenticate (fail closed)
**What:** The full Authenticate body. Order is critical: **verify the signature before reading any claim.**
```go
// Source: heitsi api.Authenticator contract + go-oidc verify  [CITED]
func (a *OIDCAuthenticator) Authenticate(r *http.Request) (uuid.UUID, string, bool) {
    raw := bearerToken(r.Header.Get("Authorization")) // strip "Bearer "
    if raw == "" {
        return uuid.Nil, "", false // 401 path: no usable identity
    }
    // 1. VERIFY FIRST: sig (JWKS), iss, aud, exp — all enforced by Verify.
    idToken, err := a.verifier.Verify(r.Context(), raw)
    if err != nil {
        return uuid.Nil, "", false // invalid/expired/forged → ok=false → 401
    }
    // 2. ONLY NOW extract claims from the verified token.
    var claims struct {
        Sub          string                                `json:"sub"`
        ResourceOwnerID string `json:"urn:zitadel:iam:user:resourceowner:id"`
        ProjectRoles map[string]map[string]string          `json:"urn:zitadel:iam:org:project:roles"`
    }
    if err := idToken.Claims(&claims); err != nil {
        return uuid.Nil, "", false
    }
    // 3. AUTHORITATIVE tenant: org id → internal tenant_id via lookup. No row → fail closed (403).
    tenantID, ok := a.lookupTenant(r.Context(), claims.ResourceOwnerID)
    if !ok {
        return uuid.Nil, "", false // valid token, unmapped org → ok=false; RequireRole/handler → 403
    }
    // 4. role from project-roles claim, flattened to ONE canonical heitsi role.
    role := mapRole(claims.ProjectRoles) // "" if none → RequireRole denies
    // 5. JIT provision: upsert gateway.users (sub → row). Best-effort; failure logs, does not 500 the read.
    a.jitProvision(r.Context(), claims.Sub, tenantID, role)
    return tenantID, role, true
}
```
> **Fail-closed semantics vs the seam:** the existing `Authenticator` contract returns `ok=false` for "no usable identity," and `TenantContext` then leaves the request tenant-less — downstream `RequireRole`/handlers respond 403/404. An invalid token (no identity at all) ideally yields **401**; an unmapped-but-valid token yields **403**. The current single `ok bool` collapses both to "tenant-less → 403." Recommendation: either (a) accept 403 for both (simplest, still fail-closed) or (b) extend `OIDCAuthenticator` to write a 401 directly when a token is present-but-invalid before the chain continues. **(a) is sufficient for AUTH-03/04 (fail-closed is the requirement); (b) is a nicety.** Flag for the planner — do not silently change the `Authenticator` interface signature (that would ripple into `HeaderAuthenticator` and every test).

### Pattern 3: Org-id → tenant_id lookup table (the authoritative mapping)
**What:** A new gateway-schema table mapping the Zitadel org id (the resource-owner claim) to the internal tenant. Lives in `gateway` (no RLS — system-internal, D-09).
```sql
-- Source: heitsi migration pattern (00002/00005)  [CITED]
CREATE TABLE gateway.idp_org_map (
    idp_org_id  text PRIMARY KEY,                       -- Zitadel org id (resource-owner claim)
    tenant_id   uuid NOT NULL REFERENCES gateway.tenants(id),
    created_at  timestamptz NOT NULL DEFAULT now()
);
```
Lookup is a single indexed PK read; a miss returns `ok=false` → fail closed. **This table is the seam that lets ops onboard a tenant: create a Zitadel Organization, then insert one mapping row.** (Phase 7 admin write-path may later manage these rows; Phase 6 seeds them by migration/script for the two-tenant test.)

### Anti-Patterns to Avoid
- **Reading `tenant_id` from a header/claim the user controls** — never read `X-Tenant-ID` in `oidc` mode; never trust a free-text group/username claim. Use the IdP-minted resource-owner org id only.
- **Reading any claim before `Verify` succeeds** — claim extraction must follow signature verification.
- **Using token introspection on the hot path** — couples every request to IdP availability/latency. Use JWT-token-type + cached JWKS.
- **Caching JWKS forever / disabling verification to "fix" rotation** — `oidc.NewRemoteKeySet` already refetches on unknown `kid`; never disable verify.
- **Changing the `Authenticator` interface signature** — it ripples into `HeaderAuthenticator` and every middleware/route test. Add behavior inside the impl, not the contract.
- **Pinning Zitadel `:latest`** — pin a concrete tag (`v4.12.3`) for reproducible dev/CI.

## Don't Hand-Roll

| Problem | Don't Build | Use Instead | Why |
|---------|-------------|-------------|-----|
| OIDC discovery + JWKS fetch/cache/rotation | A manual `GET /.well-known/jwks.json` + key cache | `oidc.NewProvider` + `provider.Verifier` (remote key set) | go-oidc handles `kid` selection, key rotation refetch, and alg pinning correctly; hand-rolled caches break on rotation (Pitfall 4). |
| JWT signature + iss/aud/exp validation | Manual base64 decode + `crypto/rsa` verify | `verifier.Verify(ctx, raw)` | One call enforces sig, iss, aud, exp, nbf consistently; manual checks routinely miss `aud` or `alg`-confusion. |
| Tenant identity from a token | A bespoke claim parser trusting a group name | resource-owner org-id claim → lookup table | Authoritative, unique, IdP-controlled; group names are non-unique/forgeable-by-config (Pitfall 1). |
| Token minting for tests | Stand up a live Zitadel in CI | golang-jwt RS256 mint + in-process mock JWKS | Live IdP in CI is flaky/slow; a local keypair gives deterministic forged-vs-valid token tests (Test strategy). |

**Key insight:** every part of "verify a token and trust a claim" is a well-trodden footgun. The whole point of the pre-existing `Authenticator` seam is that the only thing you actually author is the **org-id → tenant_id mapping policy** and the **role flattening** — the crypto is the library's job.

## Runtime State Inventory

> This phase is mostly additive (new authenticator + new IdP) but it **decommissions header auth in deployed BFFs** and **changes the role vocabulary**, which touches runtime/config state. Inventory:

| Category | Items Found | Action Required |
|----------|-------------|------------------|
| Stored data | `gateway.users.role` CHECK constraint allows `owner\|admin\|operator\|viewer` (migration 00005); routes gate on `admin`/`operator`. New vocabulary is `operator\|tenant-admin\|viewer`. Any seeded test/dev users carry old role strings. | **Migration** to reconcile the CHECK + a decision on mapping `admin→tenant-admin`, dropping/keeping `owner` (Open Q1). Re-seed any dev users. New `gateway.idp_org_map` table added. |
| Live service config | Zitadel is a **new** service — its Organizations, project, app (client id/secret, Auth Token Type=JWT), and roles live **in Zitadel's own DB/UI, not in git**. The org-id↔tenant_id mapping rows live in Postgres. | Provide a reproducible **bootstrap** (Zitadel `init`/`setup` steps + a config/`ZITADEL_FIRSTINSTANCE` block or an API script) so two Organizations + a project + roles are created the same way in dev/CI. Document client id/audience as env. |
| OS-registered state | None. | None — verified: no scheduler/systemd/pm2 artifacts in repo. |
| Secrets/env vars | NEW env vars per BFF: `AUTH_MODE` (oidc\|header), `OIDC_ISSUER`, `OIDC_AUDIENCE` (+ portal-side client secret, Phase 8/9). NEW Zitadel secret: `ZITADEL_MASTERKEY` (exactly 32 chars — once set it cannot be changed without losing encrypted data). | Add to `cmd/*-bff/config.go`; source `ZITADEL_MASTERKEY` from env/secret store; never commit. Default `AUTH_MODE=header` so existing tests/dev are unchanged unless explicitly switched. |
| Build artifacts | go.mod: `golang-jwt/jwt/v5` is currently **indirect**; `go-oidc/v3` not yet present. | `go get` both; `go mod tidy` promotes jwt to direct. No stale binaries. |

**The canonical question — after every repo file is updated, what runtime state still holds the old assumption?** (1) The Zitadel instance's own configuration (orgs/app/roles) is external to git — covered by the bootstrap artifact. (2) Deployed BFF env must flip `AUTH_MODE=oidc` (a deploy change, not a code change) — document it. (3) Any existing user rows with old role strings.

## Common Pitfalls

### Pitfall 1: Zitadel access token is opaque, not a JWT → local JWKS verify silently impossible
**What goes wrong:** You wire `provider.Verifier(...).Verify(ctx, token)` and every token fails to parse, because Zitadel issues **opaque** access tokens by default; only the ID token is a JWT, and the access token is JWT only when the application's *Auth Token Type* is set to **JWT**.
**Why it happens:** OIDC ID-token verification examples assume a JWT; access tokens follow a different default in Zitadel.
**How to avoid:** In the Zitadel application config, set **Auth Token Type = JWT**. Then the access token the portal forwards is locally verifiable against JWKS (no introspection round-trip). Document this as a required IdP config step in the bootstrap. `[CITED: zitadel.com/docs/apis/openidoauth/claims + token-management blog]`
**Warning signs:** `Verify` returns "oidc: malformed jwt" / "failed to unmarshal" for every real token while minted test tokens pass.

### Pitfall 2: Wrong/non-authoritative claim chosen for tenant_id (collisions or forgeability)
**What goes wrong:** Mapping `preferred_username`, an email domain, or a free-text role/group to tenant_id lets two real customers collide on one tenant, or lets a user influence their tenant.
**Why it happens:** Zitadel emits many claims; the org binding is not obvious and the resource-owner urn looks obscure.
**How to avoid:** Use **`urn:zitadel:iam:user:resourceowner:id`** (the id of the Organization that owns the user) as the sole authoritative org identifier, mapped via `gateway.idp_org_map`. It is IdP-minted, unique, and not user-editable. Reject unmapped values (fail closed). `[CITED: zitadel.com/docs/guides/integrate/retrieve-user-roles]`
**Warning signs:** Two customers share a tenant row; a token edit changes the effective tenant; the mapping reads a `name`/`domain` string.

### Pitfall 3: Reading claims before verifying the signature
**What goes wrong:** Parsing the JWT body to "peek" at tenant/role before `Verify` lets a forged token's claims be trusted (the AUTH-03 failure).
**How to avoid:** `verifier.Verify` first; only call `idToken.Claims(&dst)` on its result. Never `jwt.ParseUnverified` on the request path.
**Warning signs:** A token signed by a key not in the JWKS still resolves a tenant.

### Pitfall 4: JWKS cached forever → rotation outage, or verify disabled to "fix" it
**What goes wrong:** A static JWKS cache rejects valid tokens after the IdP rotates keys; the panic-fix is to disable verification, which accepts forged tokens.
**How to avoid:** Use `oidc.NewProvider`'s remote key set (via `provider.Verifier`) which refetches JWKS on an unknown `kid`. Never disable verification. (AUTH-04 rotation requirement.) `[CITED: pkg.go.dev/github.com/coreos/go-oidc/v3/oidc]`
**Warning signs:** Login outage after an IdP key rotation; or, conversely, expired/forged tokens passing.

### Pitfall 5: Role-vocabulary mismatch between code and the requirement
**What goes wrong:** Existing routes gate on `RequireRole("admin","operator")` and the DB CHECK allows `owner|admin|operator|viewer`, but AUTH-05 mandates `operator|tenant-admin|viewer`. If the OIDCAuthenticator emits `tenant-admin` while routes still gate on `admin`, every tenant-admin is 403'd.
**How to avoid:** Reconcile in this phase: decide the canonical set (`operator|tenant-admin|viewer`), update the `RequireRole(...)` call sites in `routes.go`, migrate the `gateway.users.role` CHECK, and map Zitadel roles → the canonical set in one place (`mapRole`). Keep `HeaderAuthenticator` tests emitting the new vocabulary too. **This is a cross-cutting edit — surface it as an explicit task.** `[VERIFIED: grep routes.go + migration 00005]`
**Warning signs:** tenant-admins denied; tests still passing `X-Role: admin`; CHECK constraint violation on JIT insert of role `tenant-admin`.

### Pitfall 6: Zitadel project-roles claim is a nested map, not a string
**What goes wrong:** Decoding `urn:zitadel:iam:org:project:roles` as `string` or `[]string` fails; the claim shape is `{"roleName": {"orgId": "orgDomain"}}`.
**How to avoid:** Decode as `map[string]map[string]string`; the **keys** are the role names. Flatten to one canonical heitsi role (define precedence, e.g. operator > tenant-admin > viewer). Optionally use a Zitadel Action v2 (`pre access token` trigger, `setClaim`) to emit a flattened scalar role claim if the nested map is awkward — but the built-in nested map is sufficient. `[CITED: zitadel.com/blog/custom-claims + retrieve-user-roles]`
**Warning signs:** role always `""`; JSON unmarshal type error on the roles claim.

## Code Examples

### Build the Authenticator from AUTH_MODE (in each cmd/*-bff/main.go)
```go
// Source: heitsi seam + go-oidc  [CITED]
func buildAuthenticator(ctx context.Context, cfg Config, pool *pgxpool.Pool, log *slog.Logger) api.Authenticator {
    switch cfg.AuthMode {
    case "oidc":
        provider, err := oidc.NewProvider(ctx, cfg.OIDCIssuer)
        if err != nil {
            log.Error("oidc discovery failed; refusing to start", "issuer", cfg.OIDCIssuer, "error", err)
            os.Exit(1) // fail closed: never serve without a verifier
        }
        verifier := provider.Verifier(&oidc.Config{ClientID: cfg.OIDCAudience})
        return api.NewOIDCAuthenticator(verifier, pool, log)
    default: // "header" — tests/dev only (T-00-09 dev seam)
        return api.HeaderAuthenticator{}
    }
}
// ...then: router := api.Handler(&api.HandlerConfig{ Logger: log, Pool: pool,
//                  RouteSet: api.RouteSetAdmin, Authenticator: auth })
```

### HandlerConfig wiring change (api/routes.go) — the only seam edit
```go
// Source: heitsi api/routes.go  [CITED]
type HandlerConfig struct {
    // …existing fields…
    Authenticator Authenticator // NEW; nil → HeaderAuthenticator{} (existing tests unaffected)
}

func mountGlobalMiddleware(r chi.Router, config *HandlerConfig) {
    r.Use(correlationMiddleware(config.Logger))
    auth := config.Authenticator
    if auth == nil {
        auth = HeaderAuthenticator{} // preserve exact pre-phase behavior
    }
    r.Use(TenantContext(auth)) // TenantContext itself UNCHANGED
}
```

### Mock-JWKS test harness (mint RS256 tokens; no live IdP)
```go
// Source: golang-jwt v5 + httptest + go-oidc remote keyset  [CITED]
// Generate an RSA keypair; serve its public key as a JWKS from an httptest.Server
// and serve a matching /.well-known/openid-configuration pointing at it. Build the
// real go-oidc verifier against that issuer. Mint tokens with golang-jwt:
//   - valid token (correct kid, iss, aud, exp, resourceowner claim that maps)   → 200
//   - token signed by a DIFFERENT key (forged)                                  → 401 (sig fail)
//   - valid sig but resourceowner claim that has NO idp_org_map row             → 403 (fail closed)
//   - expired token                                                             → 401
// Combine with the existing two-tenant testcontainers seed (bff_isolation_test.go):
// tenant A's real token reads only A's row; A's token cannot read B's vehicle (RLS).
```

## State of the Art

| Old Approach | Current Approach | When Changed | Impact |
|--------------|------------------|--------------|--------|
| `X-Tenant-ID`/`X-Role` header (T-00-09 dev seam) | OIDC JWT + JWKS verify, tenant from signed org claim | This phase | Closes the forgeable-tenant pitfall before any portal exists. |
| Zitadel on CockroachDB | Zitadel v4 on **PostgreSQL only** (14–18; 17 default) | Zitadel v3→v4 | Self-host with Postgres; can reuse the existing PG flavor or a dedicated DB. |
| Per-request token introspection | JWT-token-type + cached/rotating JWKS local verify | n/a (config choice) | No IdP round-trip on the read hot path. |
| Legacy `nc.JetStream()` etc. (unrelated) | — | — | — |

**Deprecated/outdated:** CockroachDB backend for Zitadel (dropped in v4). Do not follow older Zitadel compose guides that use CockroachDB.

## Assumptions Log

| # | Claim | Section | Risk if Wrong |
|---|-------|---------|---------------|
| A1 | Zitadel access token, with app *Auth Token Type = JWT*, is locally JWKS-verifiable by `coreos/go-oidc` `provider.Verifier` using the access token's `aud`. | Patterns 1–2, Pitfall 1 | If Zitadel's JWT access token isn't accepted by go-oidc's ID-token verifier (e.g. `aud`/`typ` differences), may need `oidc.NewVerifier` with a custom config or introspection fallback. **Validate with one real token during planning spike.** |
| A2 | `urn:zitadel:iam:user:resourceowner:id` is present in the access token and equals the user's owning Organization id (one org per tenant). | Pattern 3, Pitfall 2 | If absent from the access token (vs introspection only), an Action v2 `setClaim` is needed to mint it. Confirm against a real token. |
| A3 | Project-roles claim shape is `map[string]map[string]string` keyed by role name. | Pitfall 6 | If shape differs by Zitadel version/flat-claims setting, adjust the decode struct. |
| A4 | The canonical role set should become `operator\|tenant-admin\|viewer`, replacing `admin`/`operator` route gates and the `owner\|admin\|operator\|viewer` CHECK. | Pitfall 5, Open Q1 | If `owner` must be retained or `admin` kept as an alias, the migration + `RequireRole` edits differ. **Needs a decision (Open Q1).** |
| A5 | Zitadel v4.12.3 image tag is appropriate to pin for dev/CI. | Standard Stack | If a newer/older LTS is preferred, re-pin; verify `docker pull` before locking. |

## Open Questions

1. **Role vocabulary reconciliation (must resolve before planning the migration).**
   - What we know: code today uses `admin`/`operator` route gates + a `owner|admin|operator|viewer` DB CHECK; AUTH-05 mandates `operator|tenant-admin|viewer`.
   - What's unclear: does `admin` map to `tenant-admin`? Is `owner` dropped or folded into `tenant-admin`? Is there an `operator` (cross-tenant/staff) vs `tenant-admin` (within-tenant) distinction that affects route gates?
   - Recommendation: adopt `operator|tenant-admin|viewer`; map `admin→tenant-admin`, retire `owner`; update every `RequireRole(...)` call site + the CHECK in one migration; centralize Zitadel-role→canonical mapping in `mapRole`. Confirm with the user during discuss/plan.

2. **401 vs 403 granularity through the single-`ok` seam.**
   - What we know: the `Authenticator` returns one `ok bool`; tenant-less → 403/404 downstream.
   - What's unclear: whether AUTH-04 "expired token handling" requires a distinct **401** (vs the seam's 403).
   - Recommendation: fail-closed is the hard requirement and 403-for-both satisfies AUTH-03/04. If 401 is desired for invalid tokens, have `OIDCAuthenticator` short-circuit a 401 itself rather than changing the interface. Decide in planning.

3. **Two-Organization bootstrap reproducibility.**
   - What we know: need ≥2 Zitadel Organizations + a project + roles for the two-tenant fail-closed test, created identically in dev/CI.
   - What's unclear: bootstrap mechanism — Zitadel `ZITADEL_FIRSTINSTANCE` config block vs a post-start Management-API script vs `zitadel setup` steps file.
   - Recommendation: a committed, idempotent bootstrap (config block for the first instance/admin + a small API script for the second org + project/roles + the two `idp_org_map` rows). Settle the exact mechanism in the planning spike.

## Environment Availability

| Dependency | Required By | Available | Version | Fallback |
|------------|------------|-----------|---------|----------|
| Docker / docker compose | Zitadel service + testcontainers tests | ✓ (compose stack already used) | existing | — |
| Go toolchain | Build BFFs + tests | ✓ | go 1.26.0 (go.mod) | — |
| `coreos/go-oidc/v3` | OIDCAuthenticator | ✗ (not yet in go.mod) | add v3.19.0 | none — required |
| `golang-jwt/jwt/v5` | claim decode + test minting | ✓ (indirect v5.2.2) | promote to v5.3.1 | none — required |
| PostgreSQL 16 (heitsi image) | gateway DB + idp_org_map; Zitadel needs PG 14–18 | ✓ | pg16 (compose) | Zitadel can share or use a dedicated PG service — decide in planning |
| Zitadel image | IdP service | ✗ (new) | pull `ghcr.io/zitadel/zitadel:v4.12.3` | Keycloak 25+ (accepted fallback) |

**Missing dependencies with no fallback:** `coreos/go-oidc/v3` (must `go get`).
**Missing dependencies with fallback:** Zitadel image — Keycloak 25+ is the accepted equal-footing fallback (seam unchanged).

## Validation Architecture

> `.planning/config.json` not inspected for an explicit `nyquist_validation:false`; treating validation as enabled. The repo already has a strong Go test culture (`*_test.go` throughout `api/`, testcontainers in `internal/testsupport`).

### Test Framework
| Property | Value |
|----------|-------|
| Framework | Go `testing` + `stretchr/testify` + `testcontainers-go` (Postgres) |
| Config file | none (standard `go test`); testcontainers via `internal/testsupport` |
| Quick run command | `go test ./api/... -run OIDC -short` |
| Full suite command | `go test ./...` (container-backed tests run when not `-short`) |

### Phase Requirements → Test Map
| Req ID | Behavior | Test Type | Automated Command | File Exists? |
|--------|----------|-----------|-------------------|-------------|
| AUTH-02 | Valid JWT → tenant_id+role from claims; verify sig/iss/aud/exp | unit (mock JWKS) | `go test ./api/ -run TestOIDCAuthenticator_Valid` | ❌ Wave 0 |
| AUTH-03 | Forged token (wrong signing key) rejected | unit (mock JWKS) | `go test ./api/ -run TestOIDCAuthenticator_ForgedSig` | ❌ Wave 0 |
| AUTH-03 | Valid sig, unmapped org claim → fail closed | unit + integration | `go test ./api/ -run TestOIDCAuthenticator_UnmappedTenant` | ❌ Wave 0 |
| AUTH-03 | Two-tenant: A's real token cannot read B's row (RLS) | integration (testcontainers) | `go test ./api/ -run TestBFFTenantIsolation_OIDC` | ❌ Wave 0 (extend existing pattern) |
| AUTH-04 | Expired token → rejected; JWKS rotation (new kid) → still verifies | unit (mock JWKS) | `go test ./api/ -run TestOIDCAuthenticator_Expiry,Rotation` | ❌ Wave 0 |
| AUTH-05 | tenant-admin role admitted; viewer denied on gated route | unit (route stack) | `go test ./api/ -run TestRequireRole_OIDCVocab` | ❌ Wave 0 (extend middleware_test.go) |

### Sampling Rate
- **Per task commit:** `go test ./api/... -short` (mock-JWKS unit tests; sub-second, no containers)
- **Per wave merge:** `go test ./...` (includes testcontainers two-tenant proof)
- **Phase gate:** full suite green before `/gsd-verify-work`

### Wave 0 Gaps
- [ ] `api/oidc_authenticator_test.go` — mock-JWKS harness (RSA keypair, httptest issuer+JWKS), valid/forged/expired/unmapped token cases (AUTH-02/03/04)
- [ ] Extend `api/bff_isolation_test.go` — two-tenant proof driven by **real minted tokens** through the OIDC authenticator (AUTH-03)
- [ ] Extend `api/middleware_test.go` — RequireRole with the new `operator|tenant-admin|viewer` vocabulary (AUTH-05)
- [ ] Test helper to mint tokens + serve JWKS (golang-jwt v5) — shared by the above

## Security Domain

> `security_enforcement` not explicitly disabled — included. This phase IS the security phase for tenant isolation at the identity boundary.

### Applicable ASVS Categories
| ASVS Category | Applies | Standard Control |
|---------------|---------|-----------------|
| V2 Authentication | yes | OIDC via Zitadel; no local password handling in the BFF; portal owns session. |
| V3 Session Management | partial (portal-side) | Server-side session + HttpOnly/Secure/SameSite cookie at the portal (Phase 8/9); Phase 6 must not depend on or weaken it. |
| V4 Access Control | yes | `RequireRole` (existing) + authoritative tenant binding from signed claim; fail closed on unmapped tenant. |
| V5 Input Validation | yes | Verify token (sig/iss/aud/exp) before trusting any claim; decode claims into typed structs. |
| V6 Cryptography | yes (use library) | JWKS RS256 verification via `coreos/go-oidc`; never hand-roll signature checks. |
| V8 Data Protection | yes | `ZITADEL_MASTERKEY` (32 chars) from secret store; no tokens in logs (extend the DSN-redaction discipline already in slog setup). |

### Known Threat Patterns
| Pattern | STRIDE | Standard Mitigation |
|---------|--------|---------------------|
| Forged tenant claim (T-00-09 resolution) | Spoofing/Elevation | Verify signature via JWKS before reading claims; tenant from IdP-minted org id only; reject unmapped (fail closed). |
| Token replay / expiry bypass | Spoofing | `exp` enforced by verifier; portal handles refresh; expired → 401/403. |
| JWKS rotation outage → verify disabled | Tampering | Auto-rotating remote key set; never disable verification. |
| `alg`/`aud` confusion | Tampering | go-oidc pins alg from JWKS + checks `aud` via `oidc.Config.ClientID`. |
| Cross-tenant read via mis-mapped role/group | Elevation | Map roles from project-roles claim to a fixed set; tenant is independent of role; RLS backstops every read. |
| Token leakage in logs | Info Disclosure | Never log the raw Authorization header or token; correlation-ID logging only. |

## Sources

### Primary (HIGH confidence)
- `go list -m -versions github.com/coreos/go-oidc/v3` → newest **v3.19.0**; `…/golang-jwt/jwt/v5` → newest **v5.3.1** (verified this session).
- heitsi codebase (ground truth): `api/auth.go`, `api/middleware.go`, `api/routes.go`, `migrations/00002`, `migrations/00005`, `cmd/admin-bff/{main,config}.go`, `api/bff_isolation_test.go`, `infrastructure/docker/docker-compose.yml`, `go.mod`.
- `.planning/research/PITFALLS.md` (Pitfalls 3, 6, 7) and `.planning/phases/06-oidc-idp-auth/06-CONTEXT.md` (locked decisions).

### Secondary (MEDIUM confidence)
- [ZITADEL Docker Compose self-hosting](https://zitadel.com/docs/self-hosting/deploy/compose) — v4.12.3, masterkey (32 chars), PostgreSQL-only (PG 14–18).
- [ZITADEL Claims](https://zitadel.com/docs/apis/openidoauth/claims) + [Retrieve User Roles](https://zitadel.com/docs/guides/integrate/retrieve-user-roles) — `urn:zitadel:iam:user:resourceowner:id` (owning org), `urn:zitadel:iam:org:project:roles` nested-map shape.
- [Configuring Custom Claims in ZITADEL](https://zitadel.com/blog/custom-claims) + [Token Management in Zitadel](https://zitadel.com/blog/token-management-in-zitadel) — Actions v2 `pre access token` `setClaim`; JWT-vs-opaque access-token / Auth Token Type behavior.
- [pkg.go.dev coreos/go-oidc/v3/oidc](https://pkg.go.dev/github.com/coreos/go-oidc/v3/oidc) — `NewProvider`, `Verifier`, remote key set rotation.

### Tertiary (LOW confidence)
- General OIDC/JWT verification patterns (training knowledge) — all load-bearing claims tagged ASSUMED in the Assumptions Log and to be confirmed by a one-token planning spike.

## Metadata

**Confidence breakdown:**
- Standard stack (go-oidc/golang-jwt/Zitadel versions): HIGH — verified via go proxy + Zitadel docs.
- Drop-in seam (OIDCAuthenticator behind Authenticator, AUTH_MODE): HIGH — interface read directly from `api/auth.go`; only additive wiring needed.
- Test strategy (mock-JWKS + existing two-tenant testcontainers): HIGH — existing pattern in `bff_isolation_test.go`.
- Claim mapping (resourceowner org id, project-roles shape, JWT-token-type): MEDIUM — claim names cited from Zitadel docs but exact access-token contents must be confirmed against one real token (A1–A3).
- Role-vocabulary reconciliation: MEDIUM — a real code mismatch (Pitfall 5 / Open Q1) needing a user decision.

**Research date:** 2026-06-23
**Valid until:** 2026-07-23 (stack stable; re-verify Zitadel image tag + go-oidc version if planning slips a month)
