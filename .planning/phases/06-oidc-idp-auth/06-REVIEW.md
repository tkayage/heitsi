---
phase: 06-oidc-idp-auth
reviewed: 2026-06-23T00:00:00Z
depth: standard
files_reviewed: 16
files_reviewed_list:
  - services/device-gateway/api/oidc_authenticator.go
  - services/device-gateway/api/routes.go
  - services/device-gateway/api/oidc_authenticator_test.go
  - services/device-gateway/api/bff_isolation_test.go
  - services/device-gateway/api/middleware_test.go
  - services/device-gateway/cmd/admin-bff/config.go
  - services/device-gateway/cmd/admin-bff/main.go
  - services/device-gateway/cmd/customer-bff/config.go
  - services/device-gateway/cmd/customer-bff/main.go
  - services/device-gateway/cmd/mobile-bff/config.go
  - services/device-gateway/cmd/mobile-bff/main.go
  - services/device-gateway/migrations/00019_idp_org_map_and_roles.sql
  - services/device-gateway/migrations/00020_oidc_auth_grants.sql
  - services/device-gateway/queries/idp.sql
  - infrastructure/docker/docker-compose.yml
  - infrastructure/docker/zitadel/init-steps.yaml
findings:
  critical: 1
  warning: 6
  info: 4
  total: 11
status: issues_found
---

# Phase 6: Code Review Report

**Reviewed:** 2026-06-23
**Depth:** standard
**Files Reviewed:** 16
**Status:** issues_found

## Summary

This is the OIDC/IdP authentication phase. The core security-critical path is
implemented well in several respects: the verify-before-claim ordering in
`OIDCAuthenticator.Authenticate` is correct (signature/iss/aud/exp are verified by
go-oidc before any claim is read), tenant_id derives only from the signed
resource-owner claim via `idp_org_map` with a fail-closed lookup, the bearer token
is never logged, the SQL is parameterized, and `AUTH_MODE=oidc` fails closed on
discovery failure. The token-verification tests genuinely exercise the real
go-oidc verifier against a mock IdP (forged-key, expiry, and rotation).

However, the review found one BLOCKER and several warnings that affect correctness
and operational safety:

- **CR-01** — `AUTH_MODE=oidc` does not validate that `OIDC_AUDIENCE` is non-empty,
  so a misconfigured deploy silently builds a verifier that accepts tokens with NO
  audience check, defeating the `aud`-confusion defense (T-06-08).
- **WR-01** — `mapRole` precedence ranks `operator` above `tenant-admin`, so a user
  holding both roles is downgraded to `operator` and denied admin routes.
- Several warnings around JIT upsert constraint collisions, the migration's
  destructive role rewrite without a transaction guard, and a context lifecycle bug
  in the BFF mains.

The `${ZITADEL_MASTERKEY}` is correctly env-sourced (not a committed literal) and
the image tag is concrete (not `:latest`). No hardcoded secrets in the source.

## Critical Issues

### CR-01: oidc mode accepts any audience when OIDC_AUDIENCE is unset

**File:** `services/device-gateway/cmd/admin-bff/main.go:49` (and identical in
`cmd/customer-bff/main.go:49`, `cmd/mobile-bff/main.go:50`)

**Issue:** `buildAuthenticator` builds the verifier with
`provider.Verifier(&oidc.Config{ClientID: cfg.OIDCAudience})`. `OIDCAudience` is an
optional env var (`OIDC_AUDIENCE` with no `required` tag — see `config.go:26`). If
an operator flips `AUTH_MODE=oidc` but forgets to set `OIDC_AUDIENCE`, `ClientID`
is the empty string. In go-oidc, an empty `ClientID` combined with the default
(`SkipClientIDCheck=false`) means the verifier compares the token's `aud` against
`""`, which **no real token will match — every token is rejected** in the common
case; but more dangerously, the audience-confusion threat the phase explicitly
calls out (T-06-08, asserted by the test at
`oidc_authenticator_test.go:96-102`) is silently un-enforced by configuration: the
binary starts successfully and serves, giving a false sense that `aud` is being
checked. The code comments and tests promise "aud is enforced," but nothing fails
closed when the value that enforces it is missing. A misconfiguration of a
security control must fail loudly at startup, not silently weaken/break the gate.

**Fix:** Require `OIDC_ISSUER` and `OIDC_AUDIENCE` whenever oidc mode is selected.
Validate in `buildAuthenticator` before discovery:

```go
case "oidc":
    if cfg.OIDCIssuer == "" || cfg.OIDCAudience == "" {
        log.Error("AUTH_MODE=oidc requires OIDC_ISSUER and OIDC_AUDIENCE; refusing to start")
        os.Exit(1) // fail closed: never serve oidc mode without an enforced audience
    }
    provider, err := oidc.NewProvider(ctx, cfg.OIDCIssuer)
    ...
```

(A conditional-required validation belongs in code, not the `env` struct tag,
since the fields are only required in oidc mode.)

## Warnings

### WR-01: mapRole downgrades tenant-admin to operator when both roles are present

**File:** `services/device-gateway/api/oidc_authenticator.go:159-179`

**Issue:** `mapRole` short-circuits and returns `"operator"` the moment it sees the
`operator` project role, with declared precedence `operator > tenant-admin >
viewer`. But the actual privilege hierarchy in `routes.go` is the inverse:
`tenant-admin` is the ONLY role admitted to the admin-only gates (`/admin/ping`
via `mountProtectedRoutes`, and `POST /devices/{id}/commands` via
`mountCommandRoutes:241`), while read routes admit both. A Zitadel user granted
BOTH `operator` and `tenant-admin` therefore collapses to `operator` and is
**denied** the admin command-write route they should be allowed to use. This is a
correctness/access defect: the flattening must pick the MOST privileged role, not
the first-seen one. (It fails closed — denies rather than over-grants — so it is a
WARNING, not a BLOCKER, but it will produce confusing 403s for legitimate admins.)

**Fix:** Rank by privilege, with `tenant-admin` highest:

```go
func mapRole(projectRoles map[string]map[string]string) string {
    var sawAdmin, sawOperator, sawViewer bool
    for name := range projectRoles {
        switch name {
        case "tenant-admin", "admin", "owner":
            sawAdmin = true
        case "operator":
            sawOperator = true
        case "viewer":
            sawViewer = true
        }
    }
    switch {
    case sawAdmin:
        return "tenant-admin"
    case sawOperator:
        return "operator"
    case sawViewer:
        return "viewer"
    }
    return ""
}
```

### WR-02: JIT upsert can fail on the UNIQUE (tenant_id, email) constraint

**File:** `services/device-gateway/api/oidc_authenticator.go:142-150` and
`services/device-gateway/queries/idp.sql:28-30`

**Issue:** `UpsertUserBySub` does `ON CONFLICT (idp_sub) DO UPDATE`, but
`gateway.users` also carries `UNIQUE (tenant_id, email)` (migration 00005). The JIT
path sets `email = sub`. Two scenarios break the upsert:
(1) A pre-existing/dev row with `idp_sub = NULL` whose `email` equals the incoming
`sub` for the same tenant → the INSERT violates `(tenant_id, email)`, which the
`ON CONFLICT (idp_sub)` clause does not cover, so the statement errors.
(2) The same human provisioned under two different orgs/tenants is not the
collision here, but a single physical email reused as both a real email and a
`sub`-as-email fallback can collide.
The error is logged and swallowed (request continues), so it is not a crash — but
JIT provisioning silently never succeeds for affected users, and the `users` row
is never created/refreshed. The "idempotent" guarantee in the query comment holds
only for the `idp_sub` conflict, not the `(tenant_id, email)` one.

**Fix:** Either make `email` genuinely distinct from `sub` (derive from a verified
`email` claim, falling back to e.g. `sub + "@idp.local"`), or broaden the upsert to
handle both unique keys, or drop the `email`-as-`sub` fallback in favor of a
claim-sourced email. At minimum, escalate the swallowed error to a `Warn`/`Error`
with enough non-secret context (sub hash, err_class) to detect the silent failure
in production.

### WR-03: Destructive role UPDATE in migration 00019 is not guarded against data loss on Down

**File:** `services/device-gateway/migrations/00019_idp_org_map_and_roles.sql:43,62`

**Issue:** The Up migration runs `UPDATE gateway.users SET role = 'tenant-admin'
WHERE role IN ('owner','admin')`. The Down migration runs `UPDATE ... SET role =
'admin' WHERE role = 'tenant-admin'`. This is **lossy and non-reversible**: any row
that was legitimately `'admin'` before Up and any row that was legitimately
`'owner'` both fold to `'tenant-admin'` on Up, and Down restores ALL of them to
`'admin'` — `'owner'` is permanently lost, and a row that was natively
`'tenant-admin'` (created after Up) is rewritten to `'admin'` on Down even though
it was never `admin`. The comment acknowledges "owner is not reconstructable," but
silently mutating role data — which is an authorization attribute — on a rollback
is a data-integrity hazard for a security-relevant column. There is also no
explicit transaction wrapping; goose runs each migration in a transaction by
default, but the destructive UPDATE + CHECK swap should be asserted as atomic.

**Fix:** Document the irreversibility prominently and consider preserving the
pre-migration role in a backup column (or audit table) so Down can restore exactly.
At minimum, verify goose's per-statement transaction behavior covers the
DROP CONSTRAINT → UPDATE → ADD CONSTRAINT sequence atomically (use
`-- +goose NO TRANSACTION` only if intentionally opting out, which it should not).

### WR-04: BFF mains derive the pool/discovery from a non-cancelable context.Background()

**File:** `services/device-gateway/cmd/admin-bff/main.go:57,67,73` (identical in
customer-bff and mobile-bff)

**Issue:** `ctx := context.Background()` is used for both `db.MustPool(ctx, ...)`
and `buildAuthenticator(ctx, ...)` → `oidc.NewProvider(ctx, ...)`. The OIDC
discovery HTTP call therefore has **no timeout and no cancellation** — if the IdP
discovery endpoint hangs (slow/unreachable Zitadel at boot), the BFF blocks
indefinitely in `oidc.NewProvider` with no deadline, never reaching the
`os.Exit(1)` fail-closed branch in a bounded time. For a startup-critical security
dependency this should have a deadline so a wedged IdP produces a fast, observable
failure rather than a hung process.

**Fix:** Use a bounded context for discovery:

```go
discCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
defer cancel()
provider, err := oidc.NewProvider(discCtx, cfg.OIDCIssuer)
```

### WR-05: jitProvision runs on the request's context, tying a write to the client connection

**File:** `services/device-gateway/api/oidc_authenticator.go:94,130`

**Issue:** `jitProvision` is called with `r.Context()`. JIT provisioning is a
best-effort side effect that "must never fail the request," yet it shares the
request context: if the client disconnects (context canceled) between verify and
the upsert, the upsert is canceled mid-flight, which is exactly the
non-determinism the "best-effort" intent tries to avoid. Worse, it runs
synchronously inside `Authenticate`, on the hot auth path, so a slow gateway DB
write adds latency to every authenticated request even though its result is
discarded.

**Fix:** Run provisioning with a detached, time-bounded context derived from the
base (e.g. `context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)`)
so a client disconnect does not cancel the persistence, and consider whether it
needs to block the request at all.

### WR-06: HeaderAuthenticator dev seam remains the silent default in deployable BFF binaries

**File:** `services/device-gateway/cmd/*/config.go:24` (`AuthMode envDefault:"header"`)
and `main.go:51-53`

**Issue:** All three BFF binaries default `AUTH_MODE` to `"header"`, which wires the
unauthenticated `HeaderAuthenticator` — a caller can assert ANY `X-Tenant-ID` /
`X-Role` and be trusted. This is intentional for dev, but the same binary is what
ships, and the only thing standing between a production deploy and a fully
unauthenticated, tenant-spoofable API is an env var being set correctly. There is
no startup guard that warns/refuses when header mode is selected outside an
explicitly-flagged dev environment.

**Fix:** Log a loud `WARN` on startup whenever `AUTH_MODE != "oidc"` ("running with
UNAUTHENTICATED header seam — DO NOT use in production"), and consider requiring an
explicit `ALLOW_INSECURE_HEADER_AUTH=true` before header mode will start, so a
prod deploy that forgets `AUTH_MODE=oidc` fails closed rather than serving
spoofable auth.

## Info

### IN-01: buildAuthenticator is duplicated verbatim across three BFF mains

**File:** `services/device-gateway/cmd/{admin,customer,mobile}-bff/main.go:41-54`

**Issue:** The `buildAuthenticator` function (and the entire serve/shutdown block)
is byte-for-byte identical across the three BFF binaries. The fix for CR-01 must be
applied in three places, which is exactly the kind of drift duplication invites.

**Fix:** Hoist `buildAuthenticator` (and ideally the hardened-server/shutdown
boilerplate) into a shared helper in the `api` package or a small internal
`bffmain` package the three mains call.

### IN-02: jitProvision logs use a static err_class but discard the failing sub

**File:** `services/device-gateway/api/oidc_authenticator.go:149`

**Issue:** The swallowed upsert error logs only `"err_class","db"` — correct to
never log the token, but it provides no way to correlate which provisioning failed
(no sub hash, no tenant id). Combined with WR-02, a silently failing JIT path is
effectively invisible in production logs.

**Fix:** Include a non-secret correlation hint (e.g. a hash of `sub`, the
`tenant_id`) so the silent-failure mode is diagnosable without leaking the
identity.

### IN-03: subCopy is an unnecessary allocation

**File:** `services/device-gateway/api/oidc_authenticator.go:141,147`

**Issue:** `subCopy := sub` then `IdpSub: &subCopy` copies a string to take its
address. `sub` is a function parameter (already a local copy); `&sub` would be
equally safe. Minor noise.

**Fix:** Use `IdpSub: &sub` directly, or have the params take a value type.

### IN-04: init-steps.yaml ships a dev password literal

**File:** `infrastructure/docker/zitadel/init-steps.yaml:29`

**Issue:** `Password: 'Heitsi-Admin-1!'` is a committed literal. It is flagged
dev-only with `PasswordChangeRequired: true`, and the masterkey is correctly
externalized, so this is acceptable for the local bootstrap — but a committed
credential literal is worth calling out so it never gets reused in a non-dev
FirstInstance config.

**Fix:** Keep dev-only; if this file is ever templated for a shared/staging
instance, source the bootstrap password from the environment like the masterkey.

---

_Reviewed: 2026-06-23_
_Reviewer: Claude (gsd-code-reviewer)_
_Depth: standard_
