---
phase: 08-react-next-js-admin-portal
plan: 03
subsystem: admin-portal/web + shared-ui-kit
tags: [next-js, react-19, shared-ui-kit, pnpm-workspace, design-system, hifi-styles, admin-01, theme-toggle]
requires:
  - "08-02: apps/admin-portal scaffold (Next 15 App Router, lib/auth.ts auth(), root .hs/data-theme layout, hifi-styles.css adopted)"
  - "design/heitsi-hifi/hifi-styles.css (locked visual contract — the only local design asset)"
provides:
  - "packages/ui (@heitsi/ui): first shared JS/TS workspace package — prop-driven Hi-Fi kit consumable by admin + future Phase-9 customer portal"
  - "Kit primitives rendering canonical .hs classes: Btn, Ico, Badge/Dot, Table, Stat, Drawer/InfoGrid, Modal, Toast(Provider/Viewport/useToast), AdminShell, HeitsiMark, ThemeToggle"
  - "Authenticated app/(admin)/ route group: per-request auth() guard + AdminShell with the eight Phase-8 nav routes + working cookie-persisted [data-theme] toggle"
  - "Dashboard screen (ADMIN-01): KPI .stat row + recent-activity .card+.table composing the kit"
  - "(admin)/loading.tsx skeleton + (admin)/error.tsx page-level error boundary (UI-SPEC copy)"
  - "kit render test (vitest + @testing-library/react) proving primitives are prop-driven + emit canonical classes"
affects:
  - "All Wave-3 Phase-8 list/detail screens (ADMIN-02..05) compose @heitsi/ui + the (admin) shell"
  - "Phase-9 customer portal reuses the same @heitsi/ui kit (AdminShell is prop-driven, no admin-only assumptions)"
tech-stack:
  added:
    - "@heitsi/ui workspace package (private, type:module, exports ./src/index.ts as TS source)"
    - "@testing-library/react 16.3.0 + @testing-library/jest-dom 6.9.1 (kit render tests, packages/ui)"
    - "next transpilePackages: ['@heitsi/ui'] (compile the TS kit through the app)"
  patterns:
    - "Shared kit lives in a JS/TS pnpm workspace package (packages/ui), kept SEPARATE from the Go packages/* modules in go.work (Pitfall 7) — go.work untouched"
    - "Prop-driven primitives: every component takes data/nav/children as props and emits ONLY the canonical .hs class names; the HOST app owns hifi-styles.css. No router/route/role coupling in the kit (AdminShell.renderNavLink injects the host's <Link>)"
    - "Theme: root layout .hs[data-theme] from the hs-theme cookie (SSR, no flash); ThemeToggle flips data-theme on the .hs root + rewrites the cookie (Q4 resolution)"
    - "Per-request auth() in the (admin) server layout guards the segment (never module-scoped); admin-bff RequireRole stays the authoritative role gate"
key-files:
  created:
    - packages/ui/package.json
    - packages/ui/tsconfig.json
    - packages/ui/vitest.config.ts
    - packages/ui/vitest.setup.ts
    - packages/ui/src/index.ts
    - packages/ui/src/Btn.tsx
    - packages/ui/src/Ico.tsx
    - packages/ui/src/Badge.tsx
    - packages/ui/src/Table.tsx
    - packages/ui/src/Stat.tsx
    - packages/ui/src/Drawer.tsx
    - packages/ui/src/Modal.tsx
    - packages/ui/src/Toast.tsx
    - packages/ui/src/AdminShell.tsx
    - packages/ui/src/HeitsiMark.tsx
    - packages/ui/src/ThemeToggle.tsx
    - packages/ui/src/kit.test.tsx
    - apps/admin-portal/styles/globals.css
    - apps/admin-portal/app/(admin)/layout.tsx
    - apps/admin-portal/app/(admin)/admin-shell-client.tsx
    - apps/admin-portal/app/(admin)/page.tsx
    - apps/admin-portal/app/(admin)/loading.tsx
    - apps/admin-portal/app/(admin)/error.tsx
  modified:
    - pnpm-workspace.yaml
    - pnpm-lock.yaml
    - apps/admin-portal/package.json
    - apps/admin-portal/next.config.js
    - apps/admin-portal/app/layout.tsx
  removed:
    - apps/admin-portal/app/page.tsx
decisions:
  - "Rebuilt the kit 1:1 against design/heitsi-hifi/hifi-styles.css — the prototype hifi-kit.jsx is NOT local (only in the Claude Design project) and the design link was not reachable from the executor. Every primitive renders the canonical .hs class from the UI-SPEC inventory; no tokens introduced outside the locked set."
  - "Kept @heitsi/ui as TS source (exports ./src/index.ts) consumed via Next transpilePackages — no separate build step for a solo dev; the app compiler handles it. packages/ui type-checks standalone (strict)."
  - "AdminShell stays router-agnostic: it accepts a renderNavLink prop so the host injects Next.js <Link>; active-item detection (usePathname → .navitem.on) lives in the app's client wrapper, not the shared kit — keeps the shell portable to the customer portal."
  - "Removed the placeholder app/page.tsx; the (admin) route group's page.tsx now owns / (route groups don't add a path segment), so the Dashboard renders inside the authenticated shell."
  - "Root layout wraps in .hs (theme provider) only; AdminShell adds .app. Added apps/admin-portal/styles/globals.css for html/body height (so .hs.app fills the viewport, matching the prototype index.html) + skeleton/spin helpers with prefers-reduced-motion respected — keeps hifi-styles.css verbatim."
metrics:
  duration: ~12min
  completed: 2026-06-24
status: complete
---

# Phase 8 Plan 03: Shared @heitsi/ui Kit + Authenticated Admin Shell + Dashboard Summary

Built the **reusable, prop-driven shared UI kit** (`packages/ui`, `@heitsi/ui`) — the first JS/TS workspace package in this Go monorepo — porting the Hi-Fi prototype primitives 1:1 against `hifi-styles.css`, then wired the authenticated `app/(admin)/` shell (per-request `auth()` guard + the eight Phase-8 nav routes + a cookie-persisted `[data-theme]` toggle), the Dashboard screen (ADMIN-01), and per-segment loading/error states — all composing the kit. The kit carries **no admin-only assumptions** (user directive #2): `AdminShell` takes nav items, brand, topbar actions, and children as props and injects the host's router link via `renderNavLink`, so the Phase-9 customer portal consumes the same primitives.

## What Was Built

- **Task 1 — shared `packages/ui` kit (commit f77bf9a):** Added `packages/ui` to the EXISTING `pnpm-workspace.yaml` alongside `apps/*` (the only pnpm-managed dir under `packages/`; the Go modules there have no `package.json`, so pnpm ignores them — `go.work` untouched, Pitfall 7). `@heitsi/ui` is private, `type:module`, exports `./src/index.ts` as TS source with strict `tsconfig`. Ported every primitive as a prop-driven component rendering its canonical `.hs` class: **Btn** (`.btn` + `pri/ghost/soft/danger/sm/lg/block`), **Ico** (lucide-style stroked SVG registry, stroke-width 2), **Badge/Dot** (`.badge .accent/.ok/.warn/.crit/.teal/.outline`, `.dot` + `.pulse`), **Table** (`.table` — columns+rows props, `tr.sel` selection, row-click for the drawer pattern, `.strong/.mono` cells), **Stat** (`.stat .lab/.si/.val/.foot/.delta`), **Drawer/InfoGrid** (`.scrim`+`.drawer` `.dhead/.dbody/.dfoot`, Esc/scrim close), **Modal** (`.hs-scrim2`+`.hs-modal` head/ic/body/foot, focus-trap, destructive variant), **Toast** (`#hs-toasts .hs-toast` + ToastProvider/useToast), **AdminShell** (`.hs.app` → `.sidebar` brand/nav/navfoot + `.main` topbar/content, all props), **HeitsiMark** (gradient `.logo`), **ThemeToggle** (flips `[data-theme]` + persists `hs-theme` cookie). `apps/admin-portal` depends on `@heitsi/ui` (`workspace:*`); `next.config.js` `transpilePackages` it.
- **Task 2 — authenticated (admin) shell (commit 29280fc):** `app/(admin)/layout.tsx` (server) calls `await auth()` per request → redirects unauthenticated to `/api/auth/signin`, reads the `hs-theme` cookie, and renders the shell via `admin-shell-client.tsx` (client) — which composes the shared `AdminShell` with the eight Phase-8 routes (Dashboard, Customers, Fleets, Vehicles, Devices, Device Onboarding, Subscriptions, Users & Roles, Settings), active-item accent via `usePathname()` (`.navitem.on` — the reserved accent), Next `<Link>` injected as the nav-link renderer, and a working `ThemeToggle` in the topbar. `loading.tsx` (spinner + `.table` skeleton rows) and `error.tsx` (page-level "Something went wrong" + "Try again" `reset()`, verbatim UI-SPEC copy). Root `app/layout.tsx` now wraps in `.hs` (theme) only; `styles/globals.css` gives `html/body` full height (so `.hs.app` fills the viewport) + skeleton/spin helpers honoring `prefers-reduced-motion`. Placeholder `app/page.tsx` removed (the `(admin)` group owns `/`).
- **Task 3 — Dashboard + kit render test (commit 1aac667):** `app/(admin)/page.tsx` (ADMIN-01) composes `Stat` (a four-KPI row), a recent-activity `.card` + `Table`, and status `Badge`/`Dot` — real layout/components with placeholder KPI values (no backend dashboard aggregate until Phase 13 DASH). `packages/ui/src/kit.test.tsx` (vitest + `@testing-library/react` under jsdom) asserts Btn renders `.btn`+variant, Badge renders the status variant, Table renders `.table` with the passed rows + `tr.sel` selection, and AdminShell renders `.hs.app` with the passed nav items + `.navitem.on` active + topbar title + `.content` children — proving the primitives are prop-driven.

## Verification Results

- `pnpm --filter @heitsi/ui exec tsc --noEmit` ✓ clean (strict).
- `pnpm --filter @heitsi/ui exec vitest run src/kit.test.tsx` ✓ — **6/6 passed** (~0.1s tests).
- `apps/admin-portal` `pnpm exec tsc --noEmit` ✓ + `pnpm build` ✓ — `/` (Dashboard), `/_not-found`, `/api/auth/[...nextauth]` all server-rendered (`ƒ`); Middleware emitted.
- `packages/ui` present in `pnpm-workspace.yaml`; `@heitsi/ui` imported by `apps/admin-portal`; **`go.work` git diff = 0 lines** (untouched).
- grep gates: `AdminShell` → `hs app` ✓; Btn → `.btn` ✓; Table → `className="table"` ✓; Stat → `.stat` ✓; Badge → `.badge` ✓; `index.ts` barrel-exports all primitives ✓; `(admin)/layout.tsx` → `AdminShell` + `@heitsi/ui` ✓.

## Threat Mitigations Applied (from plan threat_model)

- **T-08-12 (per-request state in kit/shell — Information Disclosure):** every kit primitive is a pure prop-driven render component holding NO request state; the only `auth()` call is per-request inside the `(admin)` server layout, never hoisted to module scope.
- **T-08-13 (unauthenticated shell access — Spoofing):** `(admin)/layout.tsx` calls `auth()` per request and redirects unauthenticated users to sign-in before rendering the shell.
- **T-08-14 (UI showing role-forbidden controls — EoP, disposition: accept):** the portal renders chrome only; the admin-bff `RequireRole` remains the authoritative gate. No self-authorization in the portal.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 3 - Blocking] Root `app/page.tsx` ↔ `(admin)/page.tsx` route collision**
- **Found during:** Task 2.
- **Issue:** Next.js route groups don't add a path segment, so `(admin)/page.tsx` maps to `/` — colliding with the existing placeholder `app/page.tsx` (a build error / ambiguous route).
- **Fix:** Removed the placeholder `app/page.tsx`; the authenticated `(admin)` group now owns `/`, so the Dashboard renders inside the shell. Documented in the Task 2 commit.
- **Files:** removed `apps/admin-portal/app/page.tsx`. **Commit:** 29280fc.

**2. [Rule 3 - Blocking] `.hs.app` (`height:100%`) had no full-viewport box**
- **Found during:** Task 2.
- **Issue:** `hifi-styles.css` scopes everything under `.hs` and the shell is `height:100%`; the prototype's `index.html` set `html, body { height:100% }` OUTSIDE `.hs`, which the app scaffold did not carry — the shell would collapse.
- **Fix:** Added `apps/admin-portal/styles/globals.css` (the only non-`.hs` global) replicating the prototype's `html/body` height + skeleton/spin helpers (`prefers-reduced-motion` respected). Keeps `hifi-styles.css` verbatim.
- **Files:** `apps/admin-portal/styles/globals.css`, `apps/admin-portal/app/layout.tsx`. **Commit:** 29280fc.

**3. [Rule 1 - Test bug] `getByText("Dashboard")` matched two nodes**
- **Found during:** Task 3 (RED run of the AdminShell test).
- **Issue:** "Dashboard" appeared both as the nav label and the topbar title, so the unscoped `getByText` threw "multiple elements". A test-assertion bug, not a component bug.
- **Fix:** Scoped the nav assertions to the `.nav` element and gave the topbar a distinct title ("Reports") in that test. 6/6 green.
- **Files:** `packages/ui/src/kit.test.tsx`. **Commit:** 1aac667.

## TDD Gate Compliance

Task 3 was marked `tdd="true"`. The kit primitives it asserts (Btn/Badge/Table/AdminShell) were already built in Task 1 (the design-system foundation), so the Task-3 test is a **render-contract test over pre-existing primitives** rather than a fresh RED→GREEN cycle. Per the fail-fast rule, the test surfaced one real defect during its first run (Deviation 3, a multi-match assertion) which was fixed before the suite went green. The single `feat(08-03)` commit for Task 3 carries both the test and the Dashboard implementation; no separate `test(...)` RED commit precedes it because the implementation under test predates this task.

## Known Stubs

- **Dashboard KPI values (`app/(admin)/page.tsx`)** render `—` placeholders and the recent-activity table uses sample rows. This is **intentional and scoped**: there is no backend dashboard aggregate this phase (Phase 13 DASH owns it), and the Wave-3 list screens swap the sample rows for real `bffFetch` reads. The layout and kit components are real (not stubbed); only the data is placeholder. Documented in the page's header comment and the Task 3 commit.
- **Nav routes Customers..Settings** point at routes whose pages land in Wave 3 (ADMIN-02..05); the shell renders the links now (the active-item accent + theme toggle are fully working), but visiting a not-yet-built route 404s until its plan ships. Expected for a foundation plan.

## Self-Check: PASSED

- All 24 created files present on disk; `apps/admin-portal/app/page.tsx` correctly removed.
- All three task commits (f77bf9a, 29280fc, 1aac667) present in git history.
- `go.work` unmodified (git diff = 0 lines); `pnpm-workspace.yaml` lists `apps/*` + `packages/ui` only.
- `@heitsi/ui` type-checks; admin-portal builds; kit test 6/6 green.
