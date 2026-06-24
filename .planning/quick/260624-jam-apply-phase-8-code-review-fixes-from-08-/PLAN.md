# Quick Task 260624-jam: Apply Phase-8 code review fixes from 08-REVIEW.md

**Created:** 2026-06-24
**Status:** complete

## Task

Apply fixes for the in-scope findings in
`.planning/phases/08-react-next-js-admin-portal/08-REVIEW.md` (BLOCKER/Critical +
WARNING), commit each atomically as `fix(08): <id> ...`, and write
`08-REVIEW-FIX.md`.

## Scope

- CR-01 (BLOCKER): harden OIDC refresh path in `lib/auth.ts`
- WR-01: derive token expiry on first sign-in
- WR-03: centralize error-aware RSC auth gate
- WR-04: guard `created_at` Date parsing
- WR-05: validate operator `target_tenant_id` (UUID) before forwarding
- WR-06 + IN-01: extract duplicated action helpers/types to `_shared.ts`
- WR-02: deferred (latent/unreachable Go bug, outside Phase-8 change set)

## Constraints

- Preserve the verified security spine (bff.ts zero module state, per-request
  token, BFF-side tenant gating).
- Verify with `tsc --noEmit`, `vitest run`, `go build ./...`, `go vet ./api/`.
