---
phase: 09-react-next-js-customer-portal-live-updates
plan: 03
subsystem: ui
tags: [nextjs, react, next-auth, oidc, zitadel, vitest, pnpm-workspace, customer-portal, heitsi-ui]

# Dependency graph
requires:
  - phase: 08-react-next-js-admin-portal
    provides: "auth.ts/bff.ts/auth-session.ts/actions/_shared.ts security spine, the two-tenant bff.concurrency test, AdminShell + @heitsi/ui kit, the .hs/hifi-styles design system, the hs-theme cookie + ThemeToggle pattern"
provides:
  - "apps/customer-portal — Next.js 15 App Router app under the existing pnpm workspace (go.work untouched)"
  - "The Phase-8 server-side security spine cloned 1:1 with CUSTOMER_BFF_URL (zero-module-state bffFetch, per-request token-forward, no tenant header, cache:no-store)"
  - "bff.test.ts + two-tenant Promise.all bff.concurrency.test.ts (no cross-tenant leak gate) green"
  - "CustomerShell — a prop-driven, route-agnostic .cnav top-nav primitive promoted into @heitsi/ui"
  - "The authenticated (portal) route group: root .hs theme layout + per-request requireSession() gate + CustomerShellClient with the in-scope customer nav"
affects: [09-customer-screens, 09-sse-live-map, 09-trips-alerts-health-plan]

# Tech tracking
tech-stack:
  added: []  # all deps reused at admin-portal's pinned versions (next 15.5.19, react 19.2.7, next-auth 5.0.0-beta.31, @auth/core 0.41.2, vitest 3.2.6, @vitejs/plugin-react 5.2.0, jsdom 29.1.1)
  patterns:
    - "Portal scaffold = clone admin-portal's spine 1:1, rename only ADMIN_BFF_URL→CUSTOMER_BFF_URL + drop operator-only helpers"
    - "Shared @heitsi/ui shell promotion: AdminShell (.hs.app sidebar) and CustomerShell (.cnav top-nav) over ONE prop contract (NavItem[] + brand + renderNavLink), route/role-agnostic"
    - "vitest dual-project config (node spine tests + jsdom Wave-2 component tests)"

key-files:
  created:
    - apps/customer-portal/lib/bff.ts
    - apps/customer-portal/lib/auth.ts
    - apps/customer-portal/lib/auth-session.ts
    - apps/customer-portal/lib/actions/_shared.ts
    - apps/customer-portal/lib/bff.concurrency.test.ts
    - packages/ui/src/CustomerShell.tsx
    - apps/customer-portal/app/(portal)/layout.tsx
    - apps/customer-portal/app/(portal)/customer-shell-client.tsx
  modified:
    - packages/ui/src/index.ts
    - pnpm-lock.yaml

key-decisions:
  - "Dropped withTargetTenant/validateTargetTenant from actions/_shared.ts — operator cross-tenant override is admin-only; the customer portal is single-tenant"
  - "CustomerShell rendered the .cnav brand inline (no .brand sidebar padding) so it fits the 60px top bar; reused the shared NavItem type rather than redefining it"
  - "No (portal)/page.tsx placeholder — pnpm build passes without a route at / (the Wave-2 dashboard owns /)"
  - "Map nav icon uses the existing 'activity' glyph (no map-pin glyph in the Ico registry yet); a dedicated glyph can land with the Wave-2 map screen"

patterns-established:
  - "Pattern 1: CUSTOMER_BFF_URL is the ONLY module-level value in bff.ts — token is always a per-call argument; proven by the two-tenant concurrent no-leak test"
  - "Pattern 2: CustomerShell consumes the same prop contract as AdminShell (reusability acceptance criterion) — both portals share one kit"

requirements-completed: [PORTAL-01]

# Metrics
duration: 14min
completed: 2026-06-24
status: complete
---

# Phase 09 Plan 03: Customer Portal Scaffold + CustomerShell Promotion Summary

**apps/customer-portal scaffolded as a 1:1 clone of the Phase-8 security spine (zero-module-state bffFetch on CUSTOMER_BFF_URL, two-tenant no-leak gate green) with a prop-driven .cnav CustomerShell promoted into @heitsi/ui and the authenticated (portal) route group behind a per-request requireSession() gate.**

## Performance

- **Duration:** ~14 min
- **Started:** 2026-06-24T17:22:00Z
- **Completed:** 2026-06-24T17:27:00Z
- **Tasks:** 3
- **Files modified:** 22 (20 created in apps/customer-portal + packages/ui, plus packages/ui/src/index.ts and pnpm-lock.yaml)

## Accomplishments
- New Next.js 15 App Router app under the existing pnpm `apps/*` workspace glob with `go.work` untouched, pinned to admin-portal's exact versions.
- Four security-spine lib files cloned verbatim: `auth.ts` (lazy `requireIssuer()`, access-token jwt callback + refresh path), `bff.ts` (renamed `CUSTOMER_BFF_URL`, zero module request state, per-request `Bearer` forward, `cache:"no-store"`, no tenant header), `auth-session.ts`, `actions/_shared.ts` (operator-only helpers dropped).
- The two-tenant `Promise.all` concurrency no-leak proof + the token-forward unit spec copied and green (8 tests).
- `CustomerShell` promoted into `@heitsi/ui` as a prop-driven, route-agnostic `.cnav` top-nav primitive sharing AdminShell's contract, exported from the kit, consumed (not re-implemented) by the `(portal)` shell.
- The authenticated `(portal)` route group: root `.hs` theme layout (no-flash cookie), per-request `requireSession()` gate, and `CustomerShellClient` rendering the in-scope customer nav.

## Task Commits

Each task was committed atomically:

1. **Task 1: Scaffold customer-portal + clone the security spine** - `bef6f8a` (feat)
2. **Task 2: Promote CustomerShell into @heitsi/ui** - `30dd068` (feat)
3. **Task 3: Authenticated (portal) route group — root + shell layout** - `98eacd6` (feat)

**Plan metadata:** _(this commit)_ (docs: complete plan)

## Files Created/Modified
- `apps/customer-portal/package.json` - App manifest; admin-portal's pinned deps + `@heitsi/ui` workspace dep
- `apps/customer-portal/next.config.js` - `transpilePackages: ['@heitsi/ui']`; no NEXT_PUBLIC_ secrets
- `apps/customer-portal/tsconfig.json` - TS strict, `@/*` alias, Next plugin
- `apps/customer-portal/vitest.config.ts` - dual node + jsdom projects (jsdom is the Phase-9 addition)
- `apps/customer-portal/lib/auth.ts` - Auth.js v5 OIDC against Zitadel; access-token jwt callback + refresh; own confidential client
- `apps/customer-portal/lib/bff.ts` - request-scoped chokepoint; `CUSTOMER_BFF_URL` the only module value
- `apps/customer-portal/lib/auth-session.ts` - `requireSessionToken`/`requireSession` error-aware gates
- `apps/customer-portal/lib/actions/_shared.ts` - `requireToken`/`toActionError`/`ActionResult` (no operator override)
- `apps/customer-portal/lib/bff.test.ts` - token-forward spec (CUSTOMER_BFF_URL, /vehicles/locations)
- `apps/customer-portal/lib/bff.concurrency.test.ts` - two-tenant Promise.all no-leak gate
- `apps/customer-portal/app/api/auth/[...nextauth]/route.ts` - Auth.js catch-all handler
- `apps/customer-portal/middleware.ts` - redirect unauthenticated requests to sign-in
- `apps/customer-portal/.env.example` - server-only OIDC/AUTH/CUSTOMER_BFF_URL; only NEXT_PUBLIC_MAP_STYLE_URL client-safe
- `apps/customer-portal/app/layout.tsx` - root `.hs` theme frame from the hs-theme cookie
- `apps/customer-portal/styles/globals.css` + `styles/hifi-styles.css` - copied verbatim (the `.hs`/`.cnav` design system)
- `apps/customer-portal/app/(portal)/layout.tsx` - per-request `requireSession()` gate → CustomerShellClient
- `apps/customer-portal/app/(portal)/customer-shell-client.tsx` - in-scope customer nav, usePathname active-route, Next `<Link>` injection
- `apps/customer-portal/next-env.d.ts` - Next-generated ambient types (tracked, matching admin convention)
- `packages/ui/src/CustomerShell.tsx` - new prop-driven `.cnav` top-nav shell
- `packages/ui/src/index.ts` - export `CustomerShell` + `CustomerShellProps`
- `pnpm-lock.yaml` - regenerated to include customer-portal; `--frozen-lockfile` verifies clean

## Decisions Made
- Dropped `withTargetTenant`/`validateTargetTenant` from `actions/_shared.ts` — the operator cross-tenant override is admin-only; the customer portal is single-tenant (caller acts only within its claim-derived tenant).
- `CustomerShell` renders the brand inline in the 60px `.cnav` (the shared `.brand` class carries sidebar padding that would over-size the top bar) and reuses the shared `NavItem` type.
- No `(portal)/page.tsx` placeholder — `pnpm build` passes without a route at `/`; the Wave-2 dashboard will own `/`.

## Deviations from Plan

### Deviation 1 — CustomerShell ported from canonical .cnav CSS (DesignSync MCP unavailable)

- **Found during:** Task 2 (Promote CustomerShell)
- **Issue:** The plan instructs pulling the exact `CustomerShell` JSX from the MCP design project `82c7646b-...` (`hifi-kit.jsx`) via DesignSync `get_file`. `hifi-kit.jsx` is not in the repo (only `hifi-styles.css`, `index.html`, `tweaks-panel.jsx` are present), and the DesignSync MCP `get_file` tool was not available in this execution environment.
- **Fix:** Ported `CustomerShell` 1:1 against the canonical `.cnav` classes in `design/heitsi-hifi/hifi-styles.css` (read in full: `.cnav` 60px top bar, `.cnav .links a` / `a.on` active accent, `.cmain` content region) mirroring AdminShell's prop contract exactly. The CSS fully defines the top-nav markup contract, so the port is faithful; it emits only canonical `.hs`/`.cnav` class names and introduces no new tokens.
- **Files modified:** `packages/ui/src/CustomerShell.tsx`
- **Verification:** `pnpm --filter @heitsi/ui exec tsc --noEmit` clean; `CustomerShell` exported; renders the `.cnav` frame through the prop contract with no route/role coupling. The pixel-level look against the prototype's `CustMap`/`CustDashboard` chrome should be visually confirmed when the Wave-2 screens (which DO pull the MCP screen JSX) land — flagged below for the visual VALIDATION gate.

---

**Total deviations:** 1 (environment constraint, not a Rule 1-4 auto-fix)
**Impact on plan:** None on functionality or the security spine. The shell is correct against the canonical design-system CSS; only the source of the JSX differed. No scope creep.

## Issues Encountered
- `next build` emits a benign `jose` edge-runtime deflate advisory via `next-auth` — identical to admin-portal, not an error; build succeeds.

## User Setup Required

The customer portal needs its OWN Zitadel confidential OIDC client (distinct from the admin client). Configure before running against a live IdP:

- **Zitadel admin console:** Register a confidential web app for `apps/customer-portal` with redirect URI `<AUTH_URL>/api/auth/callback/zitadel`, granted the BFF project audience so the access-token `aud` matches the customer-bff `OIDC_AUDIENCE`.
- **Env vars** (see `apps/customer-portal/.env.example`): `OIDC_ISSUER`, `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET`, `AUTH_SECRET` (`npx auth secret`), `AUTH_URL`, `CUSTOMER_BFF_URL`, and the one client-safe `NEXT_PUBLIC_MAP_STYLE_URL`.

## Deferred VALIDATION items (manual)
- **Live token-audience check** (T-09-13, mirrors Phase 8): confirm the customer-portal client's access-token `aud` is accepted by the customer-bff verifier against a running Zitadel. Deferred to the manual VALIDATION gate.
- **CustomerShell visual parity:** confirm the ported `.cnav` shell matches the prototype's `CustomerShell` chrome once the Wave-2 customer screens (which pull MCP screen JSX) are in place.

## Next Phase Readiness
- Wave 2 can compose the security spine + shared CustomerShell without re-deriving auth or chrome.
- Screens land at `(portal)/page.tsx` (Dashboard, owns `/`) + `/map`, `/vehicles`, `/trips`, `/alerts`, `/health`, `/plan`; the jsdom vitest project is ready for the new hook/component tests.
- No blockers. The Zitadel customer client + live audience check are the only outstanding manual items.

## Self-Check: PASSED

---
*Phase: 09-react-next-js-customer-portal-live-updates*
*Completed: 2026-06-24*
