# Phase 6: OIDC / IdP Auth - Context

**Gathered:** 2026-06-23
**Status:** Ready for planning
**Mode:** Smart discuss (autonomous)

<domain>
## Phase Boundary

A portal user logs in through a real self-hosted OIDC IdP and the BFF derives `tenant_id` + `role`
from JWKS-verified signed claims only — closing the highest-severity forgeable-tenant pitfall
before any portal exists. Delivers: self-hosted IdP, claim mappers, `sub`→`gateway.users` mapping,
a new `OIDCAuthenticator` dropped into the existing pluggable `Authenticator` interface, and
decommissioning the header auth in deployed BFFs. Requirements: AUTH-01..05.
</domain>

<decisions>
## Implementation Decisions

### Identity Provider & deployment
- IdP product: **Zitadel** (Go binary, low-RAM, native multi-tenancy) — Keycloak is an accepted equal-footing fallback, backend seam unchanged either way.
- Hosting: **self-hosted** via docker compose, added as a new service under `infrastructure/`.
- Tenant modeling: **one Zitadel instance, one Organization per heitsi tenant**; the org id is the authoritative source for `tenant_id`.
- Dev/test auth: **keep the existing `HeaderAuthenticator` for tests/dev**; OIDC is used only in deployed BFFs.

### Token, session & claim mapping
- Session model: **server-side session + HttpOnly secure cookie** at the portal edge; the portal forwards a Bearer access token to the Go BFF (never tokens in browser storage).
- `tenant_id` source: derive from the IdP org claim, **validate/lookup against `gateway.tenants`, and reject unmapped or forged claims (fail closed)**. The Go BFF is the authoritative tenant boundary — never a portal-set header in prod.
- Role claim: map the `roles` claim to **operator / tenant-admin / viewer**; enforce with the existing `RequireRole` at the BFF.
- JWKS: **go-oidc discovery + cached JWKS with rotation**; verify signature + `iss`/`aud`/`exp`.

### Rollout & migration
- Authenticator wiring: new **`OIDCAuthenticator` implements the existing `Authenticator` interface**; selected via an `AUTH_MODE=oidc|header` config knob (zero changes to `TenantContext`/`RequireRole`/`WithTenant`/handlers).
- User provisioning: map IdP `sub` → a `gateway.users` row, **JIT-create on first login**.
- Logout/refresh: standard OIDC logout + **refresh-token rotation**, handled silently by the portal.
- Failure mode: **fail closed** — invalid/expired token → 401; valid token with no mapped tenant → 403.

### Claude's Discretion
- Exact Zitadel claim-mapper configuration (action/custom-claim mechanism) and the go-oidc/golang-jwt wiring details — settle against the chosen IdP version during planning/research. Acceptance test must reject a forged/unmapped tenant claim.
</decisions>

<code_context>
## Existing Code Insights

### Reusable Assets
- Pluggable `Authenticator` interface (v1.0, `services/device-gateway/api/auth.go`) — header-based today, designed as an OIDC drop-in.
- `TenantContext`, `RequireRole` middleware, and `WithTenant` (SET LOCAL app.tenant_id) — unchanged by this phase.
- Already-chosen deps `coreos/go-oidc/v3` + `golang-jwt/jwt/v5` (in CLAUDE.md stack) — activate here.
- Three RouteSet-scoped BFF binaries under `cmd/*-bff` sharing the `api` package.

### Established Patterns
- Tenant isolation via tenant_id-leading keys + FORCE RLS; tenant context set per-tx from a validated claim.
- Config via env vars (caarlos0/env); structured slog logging with correlation IDs.

### Integration Points
- `cmd/admin-bff`, `cmd/customer-bff`, `cmd/mobile-bff` auth middleware; a `gateway.users` (+ role) table; new IdP service in docker compose.
</code_context>

<specifics>
## Specific Ideas

OIDC is a true drop-in behind the v1.0 `Authenticator` seam (per ARCHITECTURE research) — zero changes to the tenant/RLS chain. Keep the header authenticator path alive for tests so integration tests don't require a live IdP.
</specifics>

<deferred>
## Deferred Ideas

None — discussion stayed within phase scope. (Portal-side login UI is Phases 8/9; this phase delivers the IdP + backend verification.)
</deferred>
