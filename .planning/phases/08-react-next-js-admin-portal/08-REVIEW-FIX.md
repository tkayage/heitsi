---
phase: 08-react-next-js-admin-portal
fixed_at: 2026-06-24T14:05:00Z
review_path: .planning/phases/08-react-next-js-admin-portal/08-REVIEW.md
iteration: 1
findings_in_scope: 7
fixed: 6
deferred: 1
status: partial
---

# Phase 8: Code Review Fix Report

**Fixed at:** 2026-06-24
**Source review:** 08-REVIEW.md
**Iteration:** 1

**Summary:**
- Findings in scope (BLOCKER + Critical + Warning): 7 (CR-01, WR-01..06)
- Fixed: 6 (CR-01, WR-01, WR-03, WR-04, WR-05, WR-06)
- Deferred: 1 (WR-02 — latent/unreachable Go bug, see below)
- Info findings (IN-01..04): IN-01 folded into the WR-06 fix; IN-02/03/04 not in scope (left as-is)

**Verification (post-fix, full):**
- `apps/admin-portal`: `pnpm exec tsc --noEmit` → clean (exit 0)
- `apps/admin-portal`: `pnpm exec vitest run` → **33/33 passing** (was 32; +1 new WR-05 rejection spec)
- `services/device-gateway`: `go build ./...` → clean (exit 0)
- `services/device-gateway`: `go vet ./api/` → clean (exit 0)
- Node 24.14.1 / pnpm 10.33.0 / go 1.26.4

Security spine preserved: bff.ts still holds zero module request state, the user's
token remains a per-call argument, `cache:"no-store"` is untouched, and the
operator override is still gated by the BFF's `resolveTargetTenant` (the new
client-side UUID check is an early-reject convenience, NOT a relaxation — a
non-operator is still pinned server-side).

## Fixed Issues

### CR-01: Refresh path reads `res.json()` before checking `res.ok` (BLOCKER)

**Files modified:** `apps/admin-portal/lib/auth.ts`
**Commit:** 0104539
**Applied fix:**
- `res.ok` is now checked BEFORE the body is parsed; the body is validated
  (`access_token` present, `expires_in` is a number) so a non-2xx grant or a
  non-JSON proxy error page yields a deterministic error, never a stray
  `SyntaxError`.
- OIDC discovery is wrapped so a discovery/transport failure throws a dedicated
  `RefreshConfigError`, which the `jwt` callback logs via `console.error` —
  distinguishing a genuine config/transport failure from routine refresh-token
  revocation while still setting the `RefreshAccessTokenError` re-auth sentinel.
- Module-load fail-fast: throws if `OIDC_ISSUER` is unset, so an
  `undefined/.well-known/...` fetch URL can no longer masquerade as a refresh
  failure.
- Sentinel/return shape unchanged (`token.error = "RefreshAccessTokenError"`).

### WR-01: First sign-in with no `expires_at` forces a refresh every request

**Files modified:** `apps/admin-portal/lib/auth.ts`
**Commit:** 0104539 (same auth.ts commit as CR-01)
**Applied fix:** On first sign-in, when `account.expires_at` is absent but
`account.expires_in` is present, derive `token.expiresAt =
floor(now/1000) + expires_in`. Only when both are absent is `expiresAt` left
undefined. A still-valid access token is no longer treated as expired on the
next request.

### WR-03: RSC pages duplicate the auth redirect and never check `session.error`

**Files modified:** `apps/admin-portal/lib/auth-session.ts` (new),
`app/(admin)/layout.tsx`, and all eight RSC pages
(`customers`, `devices`, `devices/onboard`, `users`, `fleets`, `vehicles`,
`subscriptions`, `settings`)
**Commit:** 83a8814
**Applied fix:** Added `lib/auth-session.ts` exporting `requireSessionToken()`
(RSC reads) and `requireSession()` (layout). Both redirect to sign-in on a
missing session OR a `RefreshAccessTokenError` sentinel, so a stale `accessToken`
sitting alongside a failed-refresh error is never forwarded to the BFF. Every
RSC page and the route-group layout now use the single gate, removing the
divergent per-page `session?.accessToken` check.

### WR-04: `Date` parsing of `created_at` can render "Invalid Date"

**Files modified:** `apps/admin-portal/components/screens/CustomersClient.tsx`
**Commit:** f57d5f7
**Applied fix:** Added `formatCreatedAt(value, mode)` which returns an em-dash
when `isNaN(date.getTime())`, used at both the table cell and the detail-drawer
InfoGrid (date-only vs date+time). No more literal "Invalid Date" on a
non-ISO / null / epoch value.

### WR-05: Operator `target_tenant_id` override is client-supplied and unvalidated

**Files modified:** `apps/admin-portal/lib/actions/_shared.ts` (new) + all six
action modules + four action test files
**Commit:** 1a6e3b6
**Applied fix:** Added `validateTargetTenant()` to the shared module: when a
`target_tenant_id` is present it must match an RFC-4122 UUID, else the action
returns a field-level error (`code: "invalid_target_tenant_id"`) and skips the
BFF round-trip. Wired into every action that forwards the override
(create/update/deactivate customer; invite/role user; create/update fleet;
create/update vehicle; register/bind/unbind/deactivate device; assign
subscription). **Not** a tenant-isolation change — the BFF still pins
non-operators regardless. The "gate its presence on the operator role in the UI"
half of the review's fix is a UI-surface change (no operator-only
`target_tenant_id` input exists in the reviewed screens today); the dead-but-live
POST surface is now hardened at the action boundary via the UUID reject, which
closes the wasted-round-trip / generic-error concern. A future operator UI
control can build on the validated action.

### WR-06: `withTargetTenant` / `requireToken` / `toActionError` duplicated across six files

**Files modified:** `apps/admin-portal/lib/actions/_shared.ts` (new) + all six
action modules
**Commit:** 1a6e3b6 (same commit as WR-05 — the shared module introduces both)
**Applied fix:** Extracted `requireToken`, `toActionError`, `withTargetTenant`,
and the `ActionResult` / `ActionError` types into `lib/actions/_shared.ts`;
all six action files import them (each re-exports `ActionResult` to preserve its
public type surface for the client screens). `devices.ts` `RegisterResult` now
reuses the shared `ActionError` for its failure half. Behavior identical; a
future auth-helper change is now a one-file edit. (This also resolves **IN-01**:
the redeclared `ActionResult` / near-duplicate `RegisterResult` are consolidated.)

## Deferred Issues

### WR-02: `parseLimit` integer accumulation overflow (Go)

**File:** `services/device-gateway/api/tracking_handler.go:158-177`
**Reason for deferral:** The review itself classifies this as **latent, not
live** — `max` is small (1000), so the `if n > int(max)` clamp trips at the
4th digit, long before any multiply could overflow a 64-bit `int` on the target
platform. It is unreachable in practice on the deployed 64-bit build. It is also
**outside the Phase-8 change set** (`tracking_handler.go` is a Phase-1/tracking
file, not in this review's `files_reviewed_list`), so touching it here would
widen the blast radius beyond the admin-portal phase under review. The Go build
+ vet are clean. Recommended follow-up (low priority): replace the hand-rolled
digit loop with `strconv.Atoi` + clamp, or add an explicit length guard, to
remove the latent path. Tracked for a future gateway-hardening task.

## Info findings (not in scope; noted)

- **IN-01** — resolved as part of WR-06 (shared `ActionResult` / `ActionError`).
- **IN-02** (`writeJSON` swallows the encode error, Go) — not fixed; Info-only,
  Go file outside the admin-portal change set.
- **IN-03** (`OnboardClient` reads `vehicle_id` twice) — not fixed; Info-only,
  cosmetic/display-only.
- **IN-04** (RLS comment nuance in `admin_read_handler.go`) — not fixed;
  Info-only, comment clarification, no code impact.

---

_Fixed: 2026-06-24_
_Fixer: Claude (gsd-code-fixer, via /gsd-quick)_
_Iteration: 1_
