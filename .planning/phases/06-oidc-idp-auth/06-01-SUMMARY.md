---
phase: 06-oidc-idp-auth
plan: 01
subsystem: database
tags: [oidc, auth, zitadel, sqlc, goose, pgx, multi-tenancy, jit-provisioning]

# Dependency graph
requires:
  - phase: 00-foundation
    provides: gateway.users (00005 RBAC) + gateway.tenants (00002) + goose migration runner + sqlc pipeline
provides:
  - "gateway.idp_org_map table — authoritative Zitadel-org-id -> tenant_id binding (no RLS, D-09)"
  - "gateway.users.role CHECK reconciled to AUTH-05 vocabulary (operator|tenant-admin|viewer)"
  - "gateway.users.idp_sub UNIQUE column for JIT user keying"
  - "GetTenantByIdpOrg sqlc query — non-tenant-scoped org->tenant lookup (fail-closed on miss)"
  - "UpsertUserBySub sqlc query — idempotent sub-keyed JIT user upsert"
  - "Generated typed Go: db/sqlc/idp.sql.go + GatewayIdpOrgMap model"
affects: [06-02-PLAN (OIDCAuthenticator), 06-03-PLAN (BFF wiring + fail-closed test), 07-admin-write-path]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "Authoritative org->tenant binding table keyed solely on the IdP-minted org id (the resolution input, tenant the output)"
    - "Sanctioned non-tenant-scoped read exception (GetTenantByIdpOrg) mirroring GetDeviceBySerialAny — explicitly documented in SQL + generated comments"
    - "Reversible role-vocabulary CHECK swap via goose Down (deterministic fold + inverse un-fold)"

key-files:
  created:
    - services/device-gateway/migrations/00019_idp_org_map_and_roles.sql
    - services/device-gateway/queries/idp.sql
    - services/device-gateway/db/sqlc/idp.sql.go
  modified:
    - services/device-gateway/db/sqlc/models.go

key-decisions:
  - "email value strategy for UpsertUserBySub deferred to Plan 02: the gateway.users.email column is NOT NULL (from 00005), so Plan 02 MUST pass a non-empty value — a claim-derived email if available, otherwise the IdP sub as a fallback. The query/params do not default it."
  - "owner|admin -> tenant-admin fold is deterministic on Up; goose Down un-folds tenant-admin -> admin to keep the migration reversible (owner is not reconstructable and is intentionally collapsed)."
  - "idp_sub is nullable + UNIQUE: Postgres permits multiple NULLs, so pre-IdP/dev users coexist; only IdP-provisioned users occupy the unique keyspace."

patterns-established:
  - "Org->tenant resolution table: org id is the lookup INPUT, tenant_id the OUTPUT; a zero-row result is the fail-closed (ok=false / 403) signal."
  - "Generated sqlc code committed as-is (no hand-edits); querier.go interface is NOT emitted in this project (sqlc.yaml has no emit_interface)."

requirements-completed: [AUTH-03, AUTH-05]

# Metrics
duration: 8min
completed: 2026-06-23
status: complete
---

# Phase 06 Plan 01: OIDC Schema + Query Foundation Summary

**gateway.idp_org_map org->tenant binding table, role-vocab reconciliation to operator|tenant-admin|viewer, idp_sub JIT key, and the GetTenantByIdpOrg / UpsertUserBySub sqlc queries the OIDCAuthenticator will call.**

## Performance

- **Duration:** 8 min
- **Started:** 2026-06-23T18:13:01Z
- **Completed:** 2026-06-23T18:21:54Z
- **Tasks:** 2
- **Files modified:** 4 (3 created, 1 modified)

## Accomplishments
- Migration `00019` creates `gateway.idp_org_map` (the authoritative Zitadel-org -> tenant_id binding), reconciles the `gateway.users.role` CHECK to the AUTH-05 vocabulary, and adds `gateway.users.idp_sub UNIQUE` — all with no gateway-schema RLS (D-09), and reversible via `goose Down`.
- `queries/idp.sql` defines `GetTenantByIdpOrg` (the sanctioned non-tenant-scoped org->tenant lookup, fail-closed on miss) and `UpsertUserBySub` (idempotent `ON CONFLICT (idp_sub)` JIT upsert).
- `sqlc generate` emitted `db/sqlc/idp.sql.go` with both typed methods + `UpsertUserBySubParams`, and added the `GatewayIdpOrgMap` model to `models.go`. `go build ./...` passes.

## Task Commits

Each task was committed atomically:

1. **Task 1: Migration 00019 — idp_org_map + role-vocab reconciliation + idp_sub** - `3cd1ec9` (feat)
2. **Task 2: idp.sql queries + sqlc regeneration** - `285f2c3` (feat)

## Files Created/Modified
- `services/device-gateway/migrations/00019_idp_org_map_and_roles.sql` - idp_org_map table, role CHECK swap (operator|tenant-admin|viewer), idp_sub UNIQUE column; reversible up/down.
- `services/device-gateway/queries/idp.sql` - `GetTenantByIdpOrg :one` (org->tenant, no tenant predicate) + `UpsertUserBySub :exec` (sub-keyed JIT upsert).
- `services/device-gateway/db/sqlc/idp.sql.go` - sqlc-generated typed methods `GetTenantByIdpOrg(ctx, idpOrgID string) (pgtype.UUID, error)` and `UpsertUserBySub(ctx, UpsertUserBySubParams) error`.
- `services/device-gateway/db/sqlc/models.go` - added `GatewayIdpOrgMap` struct.

## Decisions Made
- **`email` strategy deferred to Plan 02 (NOT NULL constraint).** `gateway.users.email` is `NOT NULL` (from 00005). `UpsertUserBySub` therefore requires the caller to pass a non-empty email. Plan 02 must supply a claim-derived email where the IdP provides one, falling back to the `sub` value otherwise. The query intentionally does not default or relax this.
- **Reversible role fold.** Up folds `owner`/`admin` -> `tenant-admin`; Down folds `tenant-admin` -> `admin` before restoring the legacy `('owner','admin','operator','viewer')` CHECK, so the round-trip is clean (proven by `TestMigrationsReversible`).
- **`querier.go` is not generated in this project.** The plan frontmatter listed `db/sqlc/querier.go` as an expected output, but `sqlc.yaml` does not configure `emit_interface`, so no `Querier` interface file exists. The new methods are added directly to the concrete `*Queries` type in `idp.sql.go`. See Deviations.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 3 - Blocking] Corrected verification test target path**
- **Found during:** Task 1 (migration verification)
- **Issue:** The plan's automated verify command was `go test ./db/... -run Migrat`, but `./db/` contains no test files. The migration reversibility test (`TestMigrationsReversible`, which matches `-run Migrat`) and the RLS/D-09 invariants live in `./internal/schema_test/`.
- **Fix:** Ran the equivalent verification against the actual location: `go test ./internal/schema_test/ -run Migrat -count=1` (reversibility) plus `TestReadModelRLS` (D-09 no-gateway-RLS invariant). Both pass with migration 00019 applied.
- **Files modified:** None (test-target correction only).
- **Verification:** `TestMigrationsReversible` PASS (66s), `TestReadModelRLS` PASS (111s), confirming 00019 round-trips and adds no gateway RLS.
- **Committed in:** N/A (no file change; documented here).

**2. [Rule 3 - Plan/reality mismatch] querier.go not emitted**
- **Found during:** Task 2 (sqlc regeneration)
- **Issue:** Plan frontmatter and `<artifacts_this_phase_produces>` expected `db/sqlc/querier.go` to gain the two methods, but this project's `sqlc.yaml` has no `emit_interface: true`, so no `querier.go` exists or is generated.
- **Fix:** None needed — the methods are correctly emitted on the concrete `*Queries` type in `idp.sql.go`, which is how every other query in this codebase is generated. Did not introduce a `querier.go` (would diverge from the established project convention).
- **Files modified:** None.
- **Verification:** `go build ./...` exit 0; `grep` confirms both methods present in `idp.sql.go`.
- **Committed in:** `285f2c3` (Task 2 commit, generated code).

---

**Total deviations:** 2 (both Rule 3 - blocking/plan-reality mismatch; neither required a code change beyond following the project's actual conventions).
**Impact on plan:** No scope creep. The plan's intent (reversible migration + two compiling typed queries) is fully satisfied; only the verify-command path and the querier.go expectation were reconciled against this repo's real structure.

## Issues Encountered
- testcontainers-backed schema tests are slow to start (Postgres container pull/boot); an initial 2-minute timeout terminated a run mid-flight. Re-ran with a longer timeout and all targeted tests passed cleanly.

## User Setup Required
None - no external service configuration required. (IdP/Zitadel wiring and env config arrive in Plan 02/03.)

## Next Phase Readiness
- The org->tenant binding table and both typed queries exist and compile — Plan 02's `OIDCAuthenticator` can now resolve `tenant_id` from a verified org claim and JIT-provision users.
- **Plan 02 dependency to honor:** pass a non-empty `email` to `UpsertUserBySub` (column is `NOT NULL`); convert `pgx.ErrNoRows` from `GetTenantByIdpOrg` into `ok=false` / 403 (fail closed, threat T-06-01).
- `gateway.idp_org_map` is empty — Plan 02/03 (or operator seed) must insert the real Zitadel-org -> tenant rows before any login can succeed.

## Self-Check: PASSED

---
*Phase: 06-oidc-idp-auth*
*Completed: 2026-06-23*
