---
phase: 08-react-next-js-admin-portal
reviewed: 2026-06-24T00:00:00Z
depth: standard
files_reviewed: 26
files_reviewed_list:
  - services/device-gateway/api/admin_read_handler.go
  - services/device-gateway/api/routes.go
  - services/device-gateway/queries/admin_customer.sql
  - services/device-gateway/queries/admin_fleet.sql
  - services/device-gateway/queries/admin_vehicle.sql
  - services/device-gateway/queries/admin_device.sql
  - services/device-gateway/queries/admin_user.sql
  - apps/admin-portal/lib/bff.ts
  - apps/admin-portal/lib/auth.ts
  - apps/admin-portal/middleware.ts
  - apps/admin-portal/app/api/auth/[...nextauth]/route.ts
  - apps/admin-portal/lib/actions/customers.ts
  - apps/admin-portal/lib/actions/users.ts
  - apps/admin-portal/lib/actions/fleets.ts
  - apps/admin-portal/lib/actions/vehicles.ts
  - apps/admin-portal/lib/actions/devices.ts
  - apps/admin-portal/lib/actions/subscriptions.ts
  - apps/admin-portal/app/(admin)/layout.tsx
  - apps/admin-portal/app/(admin)/customers/page.tsx
  - apps/admin-portal/app/(admin)/devices/onboard/page.tsx
  - apps/admin-portal/app/(admin)/subscriptions/page.tsx
  - apps/admin-portal/components/screens/CustomersClient.tsx
  - apps/admin-portal/components/screens/OnboardClient.tsx
  - packages/ui/src/AdminShell.tsx
  - packages/ui/src/Table.tsx
  - packages/ui/src/index.ts
findings:
  critical: 1
  warning: 6
  info: 4
  total: 11
status: issues_found
---

# Phase 8: Code Review Report

**Reviewed:** 2026-06-24
**Depth:** standard
**Files Reviewed:** 26
**Status:** issues_found

## Summary

Reviewed the Phase-8 admin portal: the Go admin READ handlers + hand-written SQL on the
gateway side, and the Next.js admin portal (auth, BFF chokepoint, server actions, RSC pages,
UI kit) on the frontend side.

**Tenant isolation (Go) is solid.** Every list/detail query in `admin_*.sql` leads its WHERE
with `tenant_id = @tenant_id`; the handlers pass that tenant both as the explicit sqlc param
and via `WithTenant`. `resolveTargetTenant` correctly pins any non-operator to its own tenant
and only honors `?target_tenant_id` for an operator role — the cross-tenant override is not
bypassable from the role gate. All SQL is parameterized (no string-built SQL), so no injection
surface. No `dangerouslySetInnerHTML` anywhere in the kit.

**Token forwarding (bff.ts) is correct.** Zero module-scoped mutable request/token/tenant
state; the user's token is a per-call argument; `cache: "no-store"` on every fetch. Server
Actions resolve the token per call via `auth()` and never trust a client-supplied tenant for a
non-operator (the BFF re-gates it).

The one BLOCKER is an auth-correctness bug in the token-refresh path that, on a failed refresh
(e.g. expired/revoked refresh token), can throw a raw runtime error inside the JWT callback
instead of cleanly flagging re-auth — and reads `res.json()` before checking `res.ok`. The
warnings are mostly robustness/consistency issues. None of the warnings are cross-tenant leaks.

## Critical Issues

### CR-01: Refresh path reads `res.json()` before checking `res.ok`, and the error sentinel is lost on a thrown JSON parse

**File:** `apps/admin-portal/lib/auth.ts:66-71`
**Issue:**
In `refreshAccessToken` the response body is parsed *before* the status check:

```ts
const tokens = (await res.json()) as { access_token: string; ... };
if (!res.ok) throw new Error("refresh_token grant failed");
```

When the IdP returns a non-2xx refresh response (expired/revoked/rotated-away refresh token —
the common real-world case), the error body is frequently `{"error":"invalid_grant"}` with no
`access_token`. Two failure modes result:

1. If the error body is valid JSON, `res.json()` succeeds, `tokens.access_token` is `undefined`,
   and only then does `if (!res.ok)` throw — so the intended `"refresh_token grant failed"` path
   *is* reached, but only by luck of ordering. If the IdP returns an empty/non-JSON error body
   (502 from a proxy, HTML error page), `await res.json()` **throws a SyntaxError** that is NOT
   the `Error("refresh_token grant failed")` the caller expects.

The thrown SyntaxError still propagates up to the `try/catch` in the `jwt` callback
(`auth.ts:121-129`), which catches *any* error and sets `token.error = "RefreshAccessTokenError"`,
so the session does surface re-auth. **However**, `discoveryRes` (auth.ts:47-52) is fetched on
*every* refresh with `cache: "no-store"`, and if `${ISSUER}` is undefined (env unset) the fetch
URL becomes `undefined/.well-known/...` and throws a TypeError — again swallowed as a generic
refresh error, masking a misconfiguration as a routine re-auth. The net effect is a correctness
/ observability defect: genuine config failures and genuine token-revocation are indistinguishable,
and the order-of-operations bug means the explicit guard is effectively dead on the JSON-error path.

**Fix:** Check `res.ok` before parsing, and parse defensively:
```ts
const res = await fetch(discovery.token_endpoint, { /* ... */ });
if (!res.ok) {
  throw new Error(`refresh_token grant failed: ${res.status}`);
}
const tokens = (await res.json()) as {
  access_token: string;
  refresh_token?: string;
  expires_in: number;
};
if (!tokens.access_token || typeof tokens.expires_in !== "number") {
  throw new Error("refresh_token grant returned no access_token");
}
```
Also fail fast at module load if `OIDC_ISSUER` is unset rather than letting `undefined/...`
fetch URLs masquerade as refresh failures.

## Warnings

### WR-01: First sign-in with no `expires_at` makes the token immediately "expired" and forces a refresh on the very next request

**File:** `apps/admin-portal/lib/auth.ts:99-117`
**Issue:** In the `jwt` callback, on first sign-in `token.expiresAt` is set to
`account.expires_at` only when it is a number, else `undefined`. On the next call the validity
check is `if (token.expiresAt && Date.now()/1000 < token.expiresAt)` — when `expiresAt` is
`undefined` this is falsy, so the code falls through and attempts a refresh on a token that may
still be perfectly valid. If the IdP did not return `expires_at` but the access token is live,
this burns a refresh round-trip on every request (and if `refreshToken` is also absent, it just
returns the token, so no crash — but the refresh churn for IdPs that omit `expires_at` is real).
**Fix:** When `account.expires_at` is absent, derive an expiry from `account.expires_in`
(`Math.floor(Date.now()/1000) + account.expires_in`) on first sign-in, or treat a missing
expiry as "valid for a short default window" rather than "expired now."

### WR-02: `parseLimit` integer accumulation can overflow on a very long digit string before the clamp catches it

**File:** `services/device-gateway/api/tracking_handler.go:158-177`
**Issue:** The loop accumulates `n = n*10 + int(c-'0')` and only checks `if n > int(max)` *after*
each addition. `n` is a plain `int` (64-bit on the target platform), so for any realistic input
it clamps to `max` long before overflow — but a pathological `?limit=` with ~19+ digits will keep
multiplying and can wrap negative before the `> max` check fires on a 32-bit build, returning a
negative/garbage limit that then becomes `int32(n)`. On 64-bit this is effectively unreachable
because the `> max` check trips at the 4th digit (max=1000), so it is a latent rather than live
bug. **Fix:** Move the clamp to trigger as soon as `n > int(max)` *inside* the loop (it already
does — verify the early `return max` at line 169-171 is hit before any multiply that could
overflow; it is, since max is small). Lower severity because the small `max` makes it
unreachable in practice, but add an explicit length guard or `strconv.Atoi` + clamp to remove
the latent path entirely.

### WR-03: RSC pages and the route-group layout duplicate the auth redirect, but the page-level check can diverge from the layout's

**File:** `apps/admin-portal/app/(admin)/customers/page.tsx:17-19`, `app/(admin)/layout.tsx:26-29`, `app/(admin)/devices/onboard/page.tsx:21-23`, `app/(admin)/subscriptions/page.tsx:23-25`
**Issue:** Each RSC page independently re-runs `auth()` and redirects when `accessToken` is
missing, while the layout also runs `auth()` and redirects when `session` is missing. The layout
checks `!session` (any session present passes) but the pages check `!session?.accessToken`
(stricter). A session that exists but has `error: "RefreshAccessTokenError"` and a stale/absent
`accessToken` will pass the layout, then each page re-fetches `auth()` and redirects — extra work
and a subtle inconsistency. More importantly, none of the pages check `session.error` — a user
whose refresh failed gets a redirect only because `accessToken` happens to be absent; if a stale
`accessToken` is still present alongside `error`, the page forwards a known-bad token to the BFF
(which then 401s, surfaced as a generic "internal error" rather than a clean re-auth).
**Fix:** Centralize the auth gate (check both `accessToken` AND `error`) in one helper used by
the layout and every RSC read, e.g. `const token = await requireSessionToken()` that redirects on
missing token *or* `session.error`.

### WR-04: `Date` parsing of `created_at` in the client table assumes a parseable string and silently renders "Invalid Date"

**File:** `apps/admin-portal/components/screens/CustomersClient.tsx:101,260`
**Issue:** `new Date(c.created_at).toLocaleDateString()` and `.toLocaleString()` assume
`created_at` is an ISO-8601 string. If the BFF ever serializes it as a non-standard format, an
epoch number, or null, this renders the literal string "Invalid Date" to the operator with no
guard. There is no validation that `created_at` is non-empty. **Fix:** Guard the parse:
```ts
const d = new Date(c.created_at);
render: (c) => isNaN(d.getTime()) ? "—" : d.toLocaleDateString();
```

### WR-05: Operator cross-tenant override is wired through every Server Action but never surfaced or constrained in the UI, and is fully client-supplied

**File:** `apps/admin-portal/lib/actions/customers.ts:68`, `users.ts:65`, `fleets.ts:65`, `vehicles.ts:63`, `devices.ts:71`, `subscriptions.ts:52`
**Issue:** Every action reads `formData.get("target_tenant_id")` and forwards it verbatim. This
is correct by design (the BFF's `resolveTargetTenant` ignores it for non-operators), so it is NOT
a tenant-isolation hole. The warning is twofold: (1) the value is entirely client-controlled and
the portal performs zero validation that it is even a UUID before forwarding — a malformed value
is round-tripped to the BFF which 400s, wasting the round-trip and surfacing a generic error; and
(2) none of the reviewed RSC pages or client screens render an input named `target_tenant_id`, so
the override is dead from the UI but live from any crafted form POST. For a tenant-admin this is
harmless (BFF pins them), but the dead-but-live surface should be either removed or made an
explicit, validated operator-only control. **Fix:** Validate `target_tenant_id` is a UUID in the
action before forwarding (reject early with a field error), and gate its presence on the operator
role in the UI so the contract is explicit rather than implicit.

### WR-06: `withTargetTenant` / `requireToken` / `toActionError` are duplicated verbatim across all six action files

**File:** `apps/admin-portal/lib/actions/customers.ts:38-60`, and the same three helpers copy-pasted in `users.ts`, `fleets.ts`, `vehicles.ts`, `devices.ts`, `subscriptions.ts`
**Issue:** `requireToken`, `toActionError`, and `withTargetTenant` are byte-for-byte identical in
all six action modules. Duplication of the auth-token resolution helper in particular is a
maintenance hazard: a future fix to `requireToken` (e.g. adding the `session.error` check from
WR-03) must be applied in six places, and missing one silently weakens auth in that action group.
**Fix:** Extract the three helpers into a shared `lib/actions/_shared.ts` and import them.

## Info

### IN-01: `BffError` / `ActionResult` types redeclared in each action file

**File:** all six `lib/actions/*.ts`
**Issue:** `ActionResult` is redeclared identically in each action file (and `devices.ts` adds a
near-duplicate `RegisterResult`). Consolidate into the shared module alongside the WR-06 helpers.
**Fix:** Export a single `ActionResult` from `lib/bff.ts` or `lib/actions/_shared.ts`.

### IN-02: `writeJSON` silently discards the JSON-encode error

**File:** `services/device-gateway/api/routes.go:333-337`
**Issue:** `_ = json.NewEncoder(w).Encode(body)` swallows the encode error. After
`w.WriteHeader(status)` the status is already committed so little can be done, but a failed encode
on a 200 path produces a truncated body with a 200 status and no log line. **Fix:** Log the encode
error via `config.Logger` / `slog` with the correlation ID so truncated responses are observable.

### IN-03: `OnboardClient` reads `vehicle_id` from FormData twice (form + manual lookup)

**File:** `apps/admin-portal/components/screens/OnboardClient.tsx:60-65`
**Issue:** `submitBind` constructs `fd` from the form, then separately does
`const vehicleId = String(fd.get("vehicle_id") ?? "")` purely to resolve the display plate after
success. Minor: the success-path lookup uses the raw form value rather than what the action
actually bound. Harmless but slightly fragile if the field name changes. **Fix:** Derive the
display label from the action's success payload (have `bindDevice` return the bound vehicle), or
keep but add a comment that this is display-only.

### IN-04: Comment in `admin_read_handler.go` claims FORCE RLS on read tables, but the reads rely solely on the explicit predicate

**File:** `services/device-gateway/api/admin_read_handler.go:24-31`
**Issue:** The header comment states the gateway tenancy-root tables "have NO RLS on the tenancy
roots and FORCE RLS on the rest." `gateway.customers` (a tenancy root) has no RLS, so for that
table the explicit `tenant_id` predicate is genuinely the sole isolation. This is correctly
implemented, but the comment's nuance ("the rest" have FORCE RLS) could lull a future maintainer
into assuming RLS protects a newly added read when it may not. **Fix:** No code change; consider
tightening the comment to enumerate which read tables have RLS vs. which rely only on the
predicate, so the invariant is unambiguous for the next added query.

---

_Reviewed: 2026-06-24_
_Reviewer: Claude (gsd-code-reviewer)_
_Depth: standard_
