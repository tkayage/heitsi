---
phase: 06-oidc-idp-auth
fixed_at: 2026-06-23T00:00:00Z
review_path: .planning/phases/06-oidc-idp-auth/06-REVIEW.md
iteration: 1
findings_in_scope: 7
fixed: 7
skipped: 0
status: all_fixed
---

# Phase 6: Code Review Fix Report

**Fixed at:** 2026-06-23
**Source review:** .planning/phases/06-oidc-idp-auth/06-REVIEW.md
**Iteration:** 1

**Summary:**
- Findings in scope (Critical + Warning): 7
- Fixed: 7
- Skipped: 0
- Info findings (IN-01..IN-04): out of scope, not fixed (IN-02's correlation-hint
  recommendation was incidentally satisfied by the WR-02 fix; IN-03's `subCopy`
  allocation was incidentally removed by the WR-02 fix).

**Verification (run in the isolated worktree, all green):**
- `go build ./...` — pass
- `go vet ./api/... ./cmd/...` — pass
- `go test ./api/... -short -count=1` — pass

**Constraints honored:** `api/auth.go` and `api/middleware.go` (frozen Authenticator
seam) were NOT touched. Generated `db/sqlc/*.go` was NOT hand-edited; `sqlc generate`
was re-run after touching the migration schema and produced no drift. AUTH-02/03/04/05
test coverage is intact (no test files were modified; the short suite still passes).

## Fixed Issues

### CR-01: oidc mode accepts any audience when OIDC_AUDIENCE is unset

**Files modified:** `services/device-gateway/cmd/admin-bff/main.go`,
`services/device-gateway/cmd/customer-bff/main.go`,
`services/device-gateway/cmd/mobile-bff/main.go`
**Commit:** 5e91b5b
**Applied fix:** Added a conditional-required guard at the top of the `oidc` branch
in `buildAuthenticator` in all three BFF mains: if `cfg.OIDCIssuer == "" ||
cfg.OIDCAudience == ""`, log an error and `os.Exit(1)` before constructing the
verifier — consistent with the existing discovery-failure fail-closed branch. This
prevents a misconfigured deploy from silently building a verifier with an empty
`ClientID` that does not enforce the `aud`-confusion defense (T-06-08). Validation
lives in code (not an env struct tag) because the fields are only required in oidc
mode.

### WR-01: mapRole downgrades tenant-admin to operator when both roles are present

**Files modified:** `services/device-gateway/api/oidc_authenticator.go`
**Commit:** dbf85b6
**Applied fix:** Rewrote `mapRole` to rank by MOST-privileged-wins precedence
(`tenant-admin > operator > viewer`), matching the routes.go privilege hierarchy
where `tenant-admin` is the only role admitted to the admin-only gates. Removed the
`operator` early short-circuit. A user holding both `operator` and `tenant-admin`
now resolves to `tenant-admin` instead of being downgraded and denied admin routes.
Still fail-closed: no matching role returns `""` → `RequireRole` denies.

**NOTE — requires human verification:** This is a behavior/logic change to an
authorization mapping. Tier 1/2 verification (re-read + build + vet + short tests)
passed, but no existing test asserts the operator-vs-tenant-admin precedence (the
suite only exercises single-role tokens), so the corrected precedence is not yet
covered by a regression test. Recommend a developer confirm the intended privilege
order and add a `mapRole` table test covering the both-roles case.

### WR-02: JIT upsert can fail on the UNIQUE (tenant_id, email) constraint

**Files modified:** `services/device-gateway/api/oidc_authenticator.go`
**Commit:** 0e8ae01
**Applied fix:** Changed the JIT email fallback from the raw `sub` to a synthetic,
sub-unique, namespaced address `sub + "@idp.local"`. This keeps the value distinct
from any real/claim-sourced email and unique per sub, so the only conflict that can
fire is the intended `ON CONFLICT (idp_sub)` one — eliminating the realistic
`(tenant_id, email)` collision (a dev row or real email equal to the incoming sub)
that previously made the upsert error and provisioning silently never succeed. Also
escalated the previously-swallowed `Error` to a `Warn` with a non-secret correlation
hint: `sub_hash` (truncated SHA-256 of the sub via a new `subHash` helper — never
the sub or token, per V8) plus `tenant_id`, so a persistently-failing JIT path is
diagnosable in production. The SQL query was NOT changed (only the Go-side email
value), so no sqlc regeneration was needed for this finding. (This incidentally
satisfies IN-02's correlation-hint recommendation and removes the `subCopy`
allocation flagged in IN-03, since the fix passes `&sub` directly.)

### WR-03: Destructive role UPDATE in migration 00019 not guarded against data loss on Down

**Files modified:** `services/device-gateway/migrations/00019_idp_org_map_and_roles.sql`
**Commit:** 2714af7
**Applied fix:** Documentation-and-acknowledgment fix (no DDL semantic change, so no
sqlc drift). A faithful inverse is provably impossible: the Up fold
`{owner, admin} -> tenant-admin` is non-injective. Adding a permanent backup column
was rejected because sqlc reflects Up-only DDL, so the column would leak into the
steady-state `GatewayUser` model as if permanent (verified: it appeared in
`models.go` when tried). Instead, the header now prominently documents the
irreversibility (`!!! IRREVERSIBLE ROLE FOLD (WR-03) !!!`), states that the Down is a
deliberately lossy, deterministic best-effort restore (not a faithful inverse),
advises an out-of-band snapshot of `gateway.users.role` before a Down if exact
restore matters, and notes goose runs the Down's DROP CONSTRAINT → UPDATE → ADD
CONSTRAINT sequence atomically in one transaction. The data mutation is now
explicit and acknowledged rather than silent.

### WR-04: BFF mains derive discovery from a non-cancelable context.Background()

**Files modified:** `services/device-gateway/cmd/admin-bff/main.go`,
`services/device-gateway/cmd/customer-bff/main.go`,
`services/device-gateway/cmd/mobile-bff/main.go`
**Commit:** 973c386
**Applied fix:** Wrapped `oidc.NewProvider` in a bounded
`context.WithTimeout(ctx, 15*time.Second)` (with `defer cancel()`) in all three BFF
mains, so a hung/unreachable IdP at boot fails fast and reaches the `os.Exit(1)`
fail-closed branch promptly instead of wedging the process indefinitely. The
verifier's later per-request JWKS refetches use the request context, not the
discovery context, so the timeout does not affect steady-state operation.

### WR-05: jitProvision runs on the request's context

**Files modified:** `services/device-gateway/api/oidc_authenticator.go`
**Commit:** 0e8ae01 (committed together with WR-02; both are in this file)
**Applied fix:** The `jitProvision` call site now derives a detached, time-bounded
context: `context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)`.
A client disconnect between verify and the upsert no longer cancels the best-effort
persistence mid-flight, and a slow gateway DB write is bounded rather than able to
stall the request indefinitely. Kept synchronous (the result still gates `role`
downstream); the bounded detached context is the low-risk part of the reviewer's
recommendation.

### WR-06: HeaderAuthenticator dev seam remains the silent default in deployable BFF binaries

**Files modified:** `services/device-gateway/cmd/admin-bff/main.go`,
`services/device-gateway/cmd/customer-bff/main.go`,
`services/device-gateway/cmd/mobile-bff/main.go`
**Commit:** b7c154e
**Applied fix (low-risk half of the reviewer's recommendation):** Added a loud
startup `WARN` in the `default` (header-mode) branch of `buildAuthenticator` in all
three BFF mains: "AUTH_MODE is not 'oidc' — running with the UNAUTHENTICATED header
seam; DO NOT use in production" (with the `auth_mode` value). This makes a prod
deploy that forgets `AUTH_MODE=oidc` screamingly visible in the logs.

**Deferred-with-reason:** The reviewer's second, optional suggestion — requiring an
explicit `ALLOW_INSECURE_HEADER_AUTH=true` env var before header mode will start —
was NOT applied. It would change the documented Phase 6 dev-default contract
(`AUTH_MODE` defaults to `"header"` so existing tests/dev are unaffected, per
config.go and the BFF doc comments) and would break the default-on dev/test path
unless every test and dev invocation also set the new env var. That is a scope
change to the dev seam's contract, so per the fix-scope guidance it is noted here
rather than forced. The loud WARN delivers the core operational-safety value without
breaking the documented default.

## Skipped Issues

None — all in-scope (Critical + Warning) findings were fixed.

---

_Fixed: 2026-06-23_
_Fixer: Claude (gsd-code-fixer)_
_Iteration: 1_
