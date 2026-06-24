---
phase: 08-react-next-js-admin-portal
plan: 02
subsystem: admin-portal/web
tags: [next-js, auth-js-oidc, tenant-isolation, bff-chokepoint, pnpm-workspace, admin-06]
requires:
  - "Phase 6 Zitadel OIDC issuer (admin-bff verifies access tokens against it)"
  - "Phase 7/8-01 admin-bff /admin/* read+write endpoints (ADMIN_BFF_URL target)"
  - "design/heitsi-hifi/hifi-styles.css (locked visual contract)"
provides:
  - "First JS app in the Go monorepo: apps/admin-portal (Next.js 15 App Router, TS strict)"
  - "Root pnpm workspace (package.json + pnpm-workspace.yaml) scoped to apps/* — go.work untouched"
  - "lib/bff.ts — request-scoped bffFetch chokepoint (zero module request state) + {error,code,fields} reader"
  - "lib/auth.ts — Auth.js v5 Zitadel OIDC session forwarding the user access_token (+ refresh path)"
  - "ADMIN-06 security spine tests: token-forwarding unit + two-tenant concurrent no-leak gate"
  - "Adopted hifi-styles.css; layout wraps app in .hs app + cookie-driven data-theme"
affects:
  - "All later Phase 8 screens (ADMIN-01..05) — every RSC read + Server Action write goes through bffFetch"
tech-stack:
  added:
    - "next 15.5.19"
    - "react / react-dom 19.2.7"
    - "next-auth 5.0.0-beta.31 (+ @auth/core 0.41.2 for type augmentation)"
    - "typescript 5.9.3 (strict)"
    - "vitest 3.2.6 + @vitejs/plugin-react 5.2.0 + jsdom 29.1.1"
    - "@playwright/test 1.61.1 (optional E2E)"
    - "eslint 9.39.4 + eslint-config-next 15.5.19 + @eslint/eslintrc 3.3.5"
    - "pnpm workspace (pnpm 10.33.0)"
  patterns:
    - "Per-request token isolation: token resolved per-request via auth(), passed as an explicit argument to a stateless bffFetch; the ONLY module-level value is the static ADMIN_BFF_URL string — no module-scoped token/tenant/authed-client state"
    - "Every BFF fetch sets cache:no-store and forwards the USER's Bearer access token (never a service/god-mode token); the portal sets no tenant header (tenant derived only from the signed claim by admin-bff)"
    - "Server-only env (no NEXT_PUBLIC_ prefix) for ADMIN_BFF_URL + all OIDC/auth secrets"
    - "Library-level Promise.all two-tenant concurrent test over the real bffFetch path is the accepted automated ADMIN-06 gating proof; true HTTP/Playwright SSR variant deferred to manual VALIDATION"
key-files:
  created:
    - package.json
    - pnpm-workspace.yaml
    - apps/admin-portal/package.json
    - apps/admin-portal/next.config.js
    - apps/admin-portal/tsconfig.json
    - apps/admin-portal/next-env.d.ts
    - apps/admin-portal/eslint.config.mjs
    - apps/admin-portal/styles/hifi-styles.css
    - apps/admin-portal/app/layout.tsx
    - apps/admin-portal/app/page.tsx
    - apps/admin-portal/lib/auth.ts
    - apps/admin-portal/lib/bff.ts
    - apps/admin-portal/app/api/auth/[...nextauth]/route.ts
    - apps/admin-portal/middleware.ts
    - apps/admin-portal/.env.example
    - apps/admin-portal/vitest.config.ts
    - apps/admin-portal/playwright.config.ts
    - apps/admin-portal/lib/bff.test.ts
    - apps/admin-portal/lib/bff.concurrency.test.ts
    - apps/admin-portal/tests/e2e/auth.spec.ts
  modified:
    - .gitignore
decisions:
  - "Pinned Next 15.5.19 (latest 15.x, honoring the CONTEXT lock — NOT 16.x), React 19.2.7, TS 5.9.3, next-auth 5.0.0-beta.31; pnpm-lock.yaml committed"
  - "@vitejs/plugin-react pinned to 5.2.0 (not 6.0.3): 6.x requires vite@^8 but vitest 3.2.6 brings vite 7 — 5.2.0 supports vite 7, eliminating the unmet-peer warning"
  - "Added @auth/core@0.41.2 as an explicit devDependency so the @auth/core/jwt module resolves under pnpm strict isolation for the JWT type augmentation (next-auth/jwt only re-exports via `export *`, which TS cannot augment)"
  - "Theme persistence via a server-readable cookie (hs-theme) read in the root layout — renders the correct data-theme on first paint, no light-flash (Q4 resolution)"
  - "lib/bff.ts module-level value is exactly one static string (ADMIN_BFF_URL); the token is always a per-call argument — the structural guarantee behind the no-leak property"
metrics:
  duration: ~10min
  completed: 2026-06-24
status: complete
---

# Phase 8 Plan 02: Admin Portal Scaffold + Auth.js OIDC + bffFetch Security Spine Summary

Scaffolded the first JavaScript app in this Go monorepo — `apps/admin-portal` (Next.js 15.5.19 App Router, TS strict) under a root pnpm workspace scoped to `apps/*` with `go.work` untouched — wired Auth.js v5 server-side OIDC against the Phase-6 Zitadel issuer forwarding the user's access token, built the request-scoped `bffFetch` chokepoint that holds **zero** module request state, adopted `hifi-styles.css` verbatim, and proved the ADMIN-06 per-request isolation spine with a token-forwarding unit test and a two-tenant concurrent no-leak gate (verified to fail against a deliberately leaky implementation).

## What Was Built

- **Task 1 — workspace + scaffold + design system (commit 9420567):** Root `package.json` (private) + `pnpm-workspace.yaml` scoping `packages` to `apps/*` only (Pitfall 7 — Go dirs excluded, `go.work` clean). Scaffolded `apps/admin-portal`: Next 15.5.19, React/react-dom 19.2.7, TS 5.9.3 strict, App Router, no Tailwind, `@/*` path alias. Pinned exact versions; committed `pnpm-lock.yaml`. Copied `hifi-styles.css` verbatim; `app/layout.tsx` imports it and wraps children in `<div className="hs app" data-theme={theme}>` with the theme read from a server cookie. `.gitignore` updated for `node_modules/`, `.next/`, `.env.local`, playwright artifacts, `*.tsbuildinfo`.
- **Task 2 — Auth.js OIDC + bffFetch chokepoint (commit b8bb53a):** `lib/auth.ts` exports `{ auth, handlers, signIn, signOut }` from a generic `type:"oidc"` Zitadel provider against `OIDC_ISSUER`; the jwt callback persists `account.access_token` + `expires_at` + `refresh_token` (with a discovery-driven refresh path, Pitfall 5); the session callback exposes `accessToken` server-only. `lib/bff.ts` is the stateless chokepoint: the only module-level value is the static `ADMIN_BFF_URL` string; `bffFetch(path,{token})` forwards `Authorization: Bearer ${opts.token}` (the user's token argument) with `cache:"no-store"` and no tenant header, and throws a `BffFetchError` carrying the `{error,code,fields}` envelope on `!ok`. The auth route re-exports `handlers` GET/POST; `middleware.ts` redirects unauthenticated requests to the Auth.js sign-in flow. `.env.example` documents the server-only OIDC/BFF/AUTH vars (none `NEXT_PUBLIC_`).
- **Task 3 — ADMIN-06 security tests (commit de5ec87):** `vitest.config.ts` (node env, `@` alias) + `playwright.config.ts`. `lib/bff.test.ts` asserts the forwarded `Authorization` equals the passed token (two distinct tokens forwarded verbatim), `cache:"no-store"` is set, no `X-Tenant-ID`/tenant query is injected, the URL is `ADMIN_BFF_URL+path`, and the `{error,code,fields}` envelope surfaces on 400. `lib/bff.concurrency.test.ts` fires two (and ten) `bffFetch` calls with different tenant tokens interleaved via `Promise.all` against a stub BFF that tags rows by the Bearer it received (with asymmetric async delays to force interleaving) — A sees only A, B only B, distinct tokens. `tests/e2e/auth.spec.ts` is the login-redirect E2E stub, skipped unless `RUN_E2E=1` (live-IdP audience check deferred to the manual VALIDATION gate).

## Verification Results

- `pnpm install --frozen-lockfile` ✓ (lockfile generated by an initial normal install, then committed — see Deviation 1).
- `pnpm exec tsc --noEmit` ✓ (app + test files, strict).
- `pnpm build` ✓ — Compiled successfully; Middleware emitted; `/`, `/_not-found`, `/api/auth/[...nextauth]` all server-rendered (`ƒ`).
- `pnpm exec vitest run lib/bff.test.ts lib/bff.concurrency.test.ts` ✓ — **8/8 passed in ~0.5s** (well under 60s, no watch).
- grep gates: `cache:"no-store"` present; `Bearer ${opts.token}` present; no module-scoped `axios.create`/`Authorization`; no `NEXT_PUBLIC_` on the BFF URL / tokens (only rule-stating comments).
- `pnpm-workspace.yaml` lists `apps/*` and NOT `services/` or Go `packages/`; `go.work` unmodified (git CLEAN).
- **Leak-detection spike:** a deliberately leaky `bffFetch` (token stored in module scope) was run against the concurrency assertion in a throwaway `lib/*.test.ts` — it **failed** as expected (A read B's token under interleaving), confirming the gate has teeth. Throwaway file removed.

## Threat Mitigations Applied (from plan threat_model)

- **T-08-06 (module-scoped request-state leak):** `bffFetch` holds zero request state; the token is only ever a per-call argument; the only module value is the static `ADMIN_BFF_URL`. Proven by the two-tenant concurrent test (and the leaky-impl spike that fails it).
- **T-08-07 (god-mode token EoP):** `bffFetch` forwards only `opts.token` (the user's access token); no machine token anywhere; `bff.test.ts` asserts the forwarded token equals the passed token.
- **T-08-08 (id_token / wrong-aud spoofing):** jwt callback persists `account.access_token` (not id_token); offline_access requested; the Zitadel project-audience grant + live-token check are the manual VALIDATION gate.
- **T-08-09 (token/BFF URL to browser):** server-only env (no `NEXT_PUBLIC_`); the access token is exposed only via server-side `auth()`/`session.accessToken`, never serialized to client props; Auth.js httpOnly encrypted cookie.
- **T-08-10 (cross-tenant fetch caching):** `cache:"no-store"` on every `bffFetch`; asserted in `bff.test.ts`.
- **T-08-11 (open redirect on callback):** Auth.js validates callback URLs; `AUTH_URL` pinned via env.
- **T-08-SC (package legitimacy):** all packages pinned to exact versions per the RESEARCH Package Legitimacy Audit (all OK / SUS-too-new only, no SLOP); `pnpm-lock.yaml` committed.

## Deviations from Plan

### Auto-fixed Issues

**1. [Rule 3 - Blocking] Lockfile bootstrap ordering for `pnpm install --frozen-lockfile`**
- **Found during:** Task 1 verification.
- **Issue:** The plan's verify command runs `pnpm install --frozen-lockfile`, but a fresh scaffold has no `pnpm-lock.yaml`, so frozen-lockfile cannot pass first.
- **Fix:** Ran a normal `pnpm install` to generate the lockfile, committed it, then `--frozen-lockfile` passes (and was re-verified in the final suite). This matches the documented CONTEXT constraint; no command was permanently changed.
- **Files:** pnpm-lock.yaml. **Commit:** 9420567.

**2. [Rule 3 - Blocking] `@vitejs/plugin-react` peer-dependency mismatch**
- **Found during:** Task 1 install.
- **Issue:** `@vitejs/plugin-react@6.0.3` requires `vite@^8`, but vitest 3.2.6 resolves vite 7 → unmet-peer warning (risk of resolution drift / runtime breakage).
- **Fix:** Pinned `@vitejs/plugin-react@5.2.0`, which supports vite 7 (and 8). Warning eliminated; vitest runs clean.
- **Files:** apps/admin-portal/package.json, pnpm-lock.yaml. **Commit:** 9420567 (package), b8bb53a (relock).

**3. [Rule 3 - Blocking] `@auth/core/jwt` not resolvable for JWT type augmentation**
- **Found during:** Task 2 typecheck.
- **Issue:** Augmenting `next-auth/jwt` failed (`module cannot be found`) — its `.d.ts` only does `export * from "@auth/core/jwt"`, which TS cannot augment; `@auth/core` is not hoisted to the app under pnpm strict isolation, so `@auth/core/jwt` also did not resolve.
- **Fix:** Added `@auth/core@0.41.2` (the version next-auth bundles) as an explicit devDependency and augmented `@auth/core/jwt` directly. tsc clean.
- **Files:** apps/admin-portal/package.json, apps/admin-portal/lib/auth.ts, pnpm-lock.yaml. **Commit:** b8bb53a.

**Minor (non-deviation) version pins resolved at execution time** (the plan said "verify before pinning"): Next 15.5.19, React 19.2.7, TS 5.9.3, next-auth 5.0.0-beta.31, vitest 3.2.6, @playwright/test 1.61.1, eslint 9.39.4. `next-env.d.ts` gained an auto-generated `routes.d.ts` reference from the Next build (expected, untouched).

## Known Stubs

- **`app/page.tsx`** is a placeholder dashboard landing (heading + sub) so the app scaffolds and builds. Intentional and scoped: the full AdminShell + screen set (ADMIN-01..05) is built in later Phase 8 plans. Not a tenant-data stub — it renders no BFF data.
- **`tests/e2e/auth.spec.ts`** is skipped unless `RUN_E2E=1` (and the second test is `fixme`) — intentional: the live-Zitadel login + real-token audience check is the manual VALIDATION gate (Open Q3), explicitly NOT the automated ADMIN-06 gating proof (which is `bff.concurrency.test.ts`).

## User Setup Required (from plan user_setup — manual, before login works against a live IdP)

- Register a confidential Zitadel **web app** for `apps/admin-portal` (distinct from the Phase-6 `heitsi-bff` JWT app): redirect URI `<AUTH_URL>/api/auth/callback/zitadel`, granted the BFF project audience so the access token `aud` matches `OIDC_AUDIENCE`.
- Provision server-only env in `.env.local`: `OIDC_ISSUER` (reuse Phase 6), `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET`, `ADMIN_BFF_URL`, `AUTH_SECRET` (`npx auth secret`), `AUTH_URL`.
- Document in `infrastructure/docker/zitadel/bootstrap.md`. Run the deferred one-real-token audience check as the manual VALIDATION gate.

## Self-Check: PASSED

- All 20 created files + the modified `.gitignore` present on disk.
- All three task commits (9420567, b8bb53a, de5ec87) present in git history.
- `go.work` unmodified; `pnpm-workspace.yaml` scoped to `apps/*`.
