# Phase 8: React (Next.js) Admin Portal - Research

**Researched:** 2026-06-24
**Domain:** Next.js App Router (SSR) admin UI · Auth.js v5 OIDC session · per-request token forwarding · multi-tenant SSR isolation
**Confidence:** HIGH (stack/auth/isolation), MEDIUM (one scope gap: read endpoints — see Open Questions)

<user_constraints>
## User Constraints (from CONTEXT.md)

### Locked Decisions
- **pnpm workspace** at the repo root; the new app lives at `apps/admin-portal`. Go services stay under `go.work` untouched.
- **Next.js 15 App Router** with **TypeScript strict** mode.
- Adopt `design/heitsi-hifi/hifi-styles.css` **directly** as the design system — wrap the app in the `.hs` root with `[data-theme]`; the prototype's React components port 1:1 (no Tailwind rewrite).
- Build a shared UI kit (`AdminShell`, `Btn`, `Ico`, badges, `HeitsiMark`) ported from the prototype's `hifi-kit.jsx` against the design tokens.
- **Auth.js (NextAuth v5)** with the Phase-6 Zitadel OIDC provider; server-side session.
- Server components / server actions / route handlers forward the **user's** session access token as a Bearer credential to `admin-bff` — never a service/god-mode token (success criterion #4).
- **Per-request context only** — NO module-scoped or global request state in server components or route handlers. A two-tenant concurrent-request integration test must prove no cross-tenant leak (success criterion #3).
- Session stored in an encrypted httpOnly cookie (Auth.js default).
- Reads: **React Server Components** fetch `admin-bff` server-side with the forwarded token.
- Writes: **Next.js Server Actions** call the Phase-7 admin POST/PATCH endpoints; the UI issues no direct read-model writes (success criterion #4).
- BFF base URL from a **server-only env var** `ADMIN_BFF_URL`.
- Errors/loading via native Next.js `error.tsx` / `loading.tsx`; surface the BFF's `{error, code, fields}` structured errors in forms.
- Screens: Dashboard, Customers, Fleets, Vehicles, Devices, Device Onboarding, Subscriptions, Users & Roles, Settings.
- Ship the `[data-theme]` light/dark toggle.
- List views use the design-system **table component**, server-fed rows with client-side filter/pagination.
- Firmware and Audit Logs screens are **deferred** (not in v1.1 requirements).

### Claude's Discretion
- Exact route/folder layout under `apps/admin-portal/app`, component file names, server-action signatures, pnpm/Next version pinning specifics, test runner choice (Vitest/Playwright) for the concurrent-leak test, and how the prototype screen JSX is pulled/rebuilt.

### Deferred Ideas (OUT OF SCOPE)
- Customer portal + live SSE updates → Phase 9.
- Firmware management and Audit Logs screens → future (not in v1.1 requirements).
- Notification-provider settings UI / push-token registration → Phase 11.
- Operator cross-tenant dashboard → Phase 13.
</user_constraints>

<phase_requirements>
## Phase Requirements

| ID | Description | Research Support |
|----|-------------|------------------|
| ADMIN-01 | React (Next.js App Router) admin portal (`apps/admin-portal`) with server-side OIDC login, talking to admin-bff | Auth.js v5 Zitadel provider + server-side session (Standard Stack, Pattern 1); `ADMIN_BFF_URL` server-only env |
| ADMIN-02 | Manage customers / tenants UI | Server Actions → `POST/PATCH /admin/customers*` (Phase-7 endpoints, see Architecture). **Read/list endpoint MISSING — see Open Q1** |
| ADMIN-03 | Manage fleets / vehicles / devices UI (incl. device serial bind) | Server Actions → `POST/PATCH /admin/{fleets,vehicles,devices}*` + `/admin/devices/{id}/bind`. **Read/list endpoints MISSING — see Open Q1** |
| ADMIN-04 | Manage subscriptions / plan assignment UI | Server Action → `POST /admin/subscriptions` (operator-only); read via existing `GET /entitlements` |
| ADMIN-05 | Manage users / roles UI | Server Actions → `POST /admin/users`, `PATCH /admin/users/{id}`. **Read/list endpoint MISSING — see Open Q1** |
| ADMIN-06 | No module/global request state; user token forwarded (no god-mode); two-tenant concurrent test proves no leak | Pattern 2 (per-request token forwarding) + Pattern 3 (concurrent-leak test) + Don't-Hand-Roll + Pitfalls 1–3 |
</phase_requirements>

## Summary

Phase 8 builds the **first JavaScript app in this Go monorepo** — a Next.js App Router admin portal under `apps/admin-portal`, introduced via a root **pnpm workspace** (Go's `go.work` is untouched). It is a *thin SSR client* over the already-shipped backend: Phase 6 gave the `admin-bff` a JWKS-verifying `OIDCAuthenticator` that derives `tenant_id` + `role` **only from signed Zitadel claims** in the `Authorization: Bearer` access token, and Phase 7 added the `/admin/*` write endpoints (POST/PATCH for customers, fleets, vehicles, devices, users, subscriptions). The portal's job is to (a) run a server-side OIDC login against the **same Zitadel IdP** Phase 6 uses, (b) **forward the logged-in user's Zitadel access token** to `admin-bff` on every server-side call, and (c) render the "Heitsi — Hi-Fi Prototype" design (adopt `hifi-styles.css` verbatim).

The security spine of this phase is **per-request token isolation** (ADMIN-06 / success criteria #3+#4). The dominant failure mode in Next.js SSR is storing request data (a token, a tenant id, a pre-configured fetch/axios client) in a **module-level variable** — in a long-lived Node server that variable is shared across all concurrent requests, so request A's token can serve request B's response, leaking tenant B's data. The correct pattern is: resolve the token **inside each call** via Auth.js's `auth()` (which reads the per-request encrypted cookie), pass it as an explicit argument to a stateless data-access function, and never hoist it to module scope. The two-tenant concurrent-request test fires two SSR renders with two different tenants' sessions **simultaneously** and asserts each response contains only its own tenant's data.

**Primary recommendation:** pnpm workspace + Next.js 15 (App Router, TS strict) + Auth.js v5 (`next-auth@beta`) with a **Zitadel OIDC provider**. Persist the Zitadel `access_token` in the Auth.js `jwt` callback; expose it to the server via `auth()`; build **one request-scoped `bffFetch(path, { token })` helper** that every Server Component read and Server Action write calls with the freshly-resolved token — zero module-level token/tenant/client state. **Critical scope finding: the Phase-7 admin API has only write endpoints; there are NO list/GET endpoints for customers/fleets/vehicles/devices/users.** The planner MUST resolve this (add admin read endpoints to `admin-bff`, or descope list screens) before the portal can render its tables — see Open Q1.

## Architectural Responsibility Map

| Capability | Primary Tier | Secondary Tier | Rationale |
|------------|-------------|----------------|-----------|
| OIDC login / token acquisition | Frontend Server (Next.js route handler `/api/auth/*`) | IdP (Zitadel) | Auth.js runs the authorization-code flow server-side; tokens never touch the browser JS |
| Session storage | Frontend Server (encrypted httpOnly cookie) | — | Auth.js default; cookie is the only client-held artifact, opaque to JS |
| Token verification + tenant/role derivation | API / Backend (`admin-bff` OIDCAuthenticator) | — | Already shipped in Phase 6; portal does NOT re-verify or trust claims itself |
| Entity reads (lists/detail) | API / Backend (`admin-bff` read endpoints) | Frontend Server (RSC fetch) | **Gap: read endpoints not yet built — Open Q1.** RSC fetches; BFF owns data + RLS |
| Entity writes (create/update/bind/assign) | API / Backend (Phase-7 `/admin/*`) | Frontend Server (Server Action) | Server Action forwards token to the authoritative write API; no client-side writes |
| Tenant isolation | API / Backend (FORCE RLS + signed-claim tenant) | Frontend Server (per-request token only) | DB+BFF own the hard boundary; the portal must not *re-introduce* a leak via module state |
| Visual rendering / theme | Browser / Client | Frontend Server (SSR markup) | `hifi-styles.css` + `[data-theme]`; interactive bits (filter, drawer, toggle) are client components |
| Form validation feedback | Browser / Client | API / Backend (authoritative `{error,code,fields}`) | Client renders BFF field errors; the BFF is the validation authority |

## Standard Stack

### Core
| Library | Version | Purpose | Why Standard |
|---------|---------|---------|--------------|
| **Next.js** | `15.x` (latest 15 line) `[CITED: CONTEXT.md locked decision]` | App Router SSR framework | Locked by CONTEXT.md + CLAUDE.md React/Next.js App Router mandate. **NOTE:** npm `latest` is now `16.2.9` `[VERIFIED: npm registry]`; CONTEXT pins **15** — honor the lock, pin the latest 15.x patch |
| **React / React-DOM** | `19.x` (ships with Next 15) `[VERIFIED: npm registry — react 19.2.7 latest]` | UI runtime | Next.js 15 bundles React 19; the prototype is React 18 but its JSX ports forward-compatibly |
| **TypeScript** | `5.x` strict (avoid TS 6 beta) `[VERIFIED: npm — 5.x stable; 6.0.3 is latest but new]` | Type safety | CONTEXT mandates TS strict. Pin a stable 5.x; TS 6 is brand-new (2026-06) |
| **next-auth (Auth.js v5)** | `5.0.0-beta.31` (`next-auth@beta`) `[VERIFIED: npm registry — beta dist-tag]` | Server-side OIDC session | Locked by CONTEXT. v5 is the App-Router-native line; `auth()` replaces `getServerSession`. Still beta-tagged but the de-facto stable v5 `[CITED: authjs.dev/getting-started/migrating-to-v5]` |
| **pnpm** | `10.x`/`11.x` `[VERIFIED: npm registry — 11.9.0 latest]` | Workspace package manager | Locked by CONTEXT (root pnpm workspace). Pin via `packageManager` field + `pnpm-workspace.yaml` |

### Supporting
| Library | Version | Purpose | When to Use |
|---------|---------|---------|-------------|
| **Vitest** | `2.x`/`3.x` `[VERIFIED: npm — 4.1.9 latest; pin a stable 2/3]` | Unit/integration test runner (the two-tenant concurrent test) | Discretion (CONTEXT). Fast, ESM-native; good for testing data-access helpers + Server Actions in isolation |
| **@playwright/test** | `1.61.x` `[VERIFIED: npm registry]` | E2E / true concurrent-SSR browser test | Optional alternative for the concurrent-leak proof if exercised through the real HTTP server rather than unit-level |
| **@auth/core** | (transitive dep of next-auth v5) `[VERIFIED: npm — 0.34.3]` | Auth.js provider primitives | Pulled in by `next-auth@beta`; the Zitadel provider lives here. No separate install needed |

### Alternatives Considered
| Instead of | Could Use | Tradeoff |
|------------|-----------|----------|
| Auth.js v5 | Hand-rolled `openid-client` + custom cookie session | More control, but re-implements PKCE/state/JWKS/refresh — explicitly Don't-Hand-Roll; CONTEXT locked Auth.js |
| Auth.js built-in Zitadel provider | Generic OIDC provider config pointing at `OIDC_ISSUER` | Both work; a generic provider with `issuer`+`clientId`+`clientSecret` is the most robust against provider-package drift. Verify whether a named `Zitadel` provider exists in this beta (Open Q2) |
| pnpm | npm/yarn workspaces | CONTEXT locked pnpm; no reason to deviate |
| Server-fed + client filter | Server-side pagination params | CONTEXT locked "server rows + client filter/pagination"; fine for admin-scale lists |

**Installation:**
```bash
# at repo root — introduce the pnpm workspace (does not touch go.work)
corepack enable
pnpm init                      # root package.json (private, workspaces)
# pnpm-workspace.yaml:  packages:\n  - 'apps/*'

# scaffold the app (run inside apps/admin-portal or via create-next-app)
pnpm create next-app@15 apps/admin-portal --ts --app --eslint --no-tailwind --src-dir
pnpm --filter admin-portal add next-auth@beta
pnpm --filter admin-portal add -D vitest @vitejs/plugin-react
# optional E2E:
pnpm --filter admin-portal add -D @playwright/test
```

**Version verification (run before pinning):**
```bash
npm view next version            # 16.2.9 latest — but pin latest 15.x per CONTEXT lock
npm view next dist-tags          # confirm the newest 15.x patch to pin
npm view next-auth dist-tags.beta # 5.0.0-beta.31
npm view pnpm version            # 11.9.0
```

## Package Legitimacy Audit

> Verified via `gsd-tools query package-legitimacy check --ecosystem npm` + `npm view`.

| Package | Registry | Age | Downloads | Source Repo | Verdict | Disposition |
|---------|----------|-----|-----------|-------------|---------|-------------|
| `next` | npm | published 2026-06-09 (recent patch) | 43.2M/wk | github.com/vercel/next.js | SUS (`too-new`) | **Approved** — "too-new" is a patch-recency artifact; 43M weekly downloads + official Vercel repo. Legit |
| `react` | npm | published 2026-06-01 | 150.3M/wk | github.com/facebook/react | SUS (`too-new`) | **Approved** — patch recency only; 150M weekly downloads + official Facebook repo |
| `react-dom` | npm | published 2026-06-01 | 141M/wk | github.com/facebook/react | SUS (`too-new`) | **Approved** — same as react |
| `next-auth` | npm | published 2026-04-14 | 5.0M/wk | github.com/nextauthjs/next-auth | **OK** | Approved |
| `typescript` | npm | stable 5.x | very high | github.com/microsoft/TypeScript | OK (pin 5.x) | Approved — avoid 6.0 beta |
| `vitest` | npm | stable | high | github.com/vitest-dev/vitest | OK | Approved (pin 2.x/3.x stable) |
| `@playwright/test` | npm | 1.61.x | high | github.com/microsoft/playwright | OK | Approved (optional) |
| `pnpm` | npm | 11.9.0 | high | github.com/pnpm/pnpm | OK | Approved |

**Packages removed due to [SLOP] verdict:** none.
**Packages flagged as suspicious [SUS]:** `next`, `react`, `react-dom` — all flagged **solely** on the `too-new` signal (a recently-published patch of an extremely high-download package from its canonical official repo). These are **not** slopsquat risks. No `checkpoint:human-verify` needed beyond pinning exact versions in `pnpm-lock.yaml`. The planner should pin exact versions and rely on the committed lockfile.

## Architecture Patterns

### System Architecture Diagram

```
                         ┌─────────────────────────────────────────────┐
   Browser (operator)    │  Next.js admin-portal (apps/admin-portal)   │
   ┌──────────────┐      │  ── Frontend Server tier (SSR) ──           │
   │  React UI    │      │                                             │
   │  .hs themed  │◀────▶│  /api/auth/[...nextauth]  (Auth.js handlers)│──┐ authz-code + PKCE
   │  client bits │ HTML │   ├ jwt callback: persist Zitadel           │  │
   │ (filter,     │      │   │   access_token + expiry into JWT cookie │  ▼
   │  drawer,     │      │   └ session/auth(): expose token server-side │ ┌──────────────┐
   │  theme tgl)  │      │                                             │ │  Zitadel IdP │
   └──────────────┘      │  RSC page render ──┐                        │ │ (Phase 6)    │
        ▲   │ Server      │                    │ per request:           │ └──────────────┘
        │   │ Action POST │   Server Action ───┤  token = await auth()  │
        │   └────────────▶│                    │  bffFetch(path,{token})│
        │  encrypted      │                    ▼                        │
        │  httpOnly       │            ┌──────────────────┐             │
        │  cookie         │            │ bffFetch helper  │             │
        └─────────────────┤            │ (request-scoped, │             │
                          │            │  NO module state)│             │
                          └────────────┼──────────────────┼─────────────┘
                                       │ Authorization:   │
                                       │ Bearer <token>   │
                                       ▼                  ▼
                          ┌─────────────────────────────────────────────┐
                          │  admin-bff  (services/device-gateway,       │
                          │  cmd/admin-bff — Phase 6/7, ALREADY SHIPPED)│
                          │   OIDCAuthenticator: verify JWKS sig/iss/   │
                          │   aud/exp → tenant_id from resourceowner    │
                          │   claim → role from project-roles claim     │
                          │   ── reads (RLS) ──   ── /admin/* writes ──  │
                          └───────────────┬─────────────────────────────┘
                                          ▼
                                  PostgreSQL (FORCE RLS, tenant-scoped)
```

The portal owns **no** trust decisions — it forwards the token; `admin-bff` is the authority. The single chokepoint that all reads and writes pass through is the request-scoped `bffFetch` helper.

### Recommended Project Structure
```
apps/admin-portal/
├── app/
│   ├── (auth)/                 # login / unauthenticated routes
│   ├── (admin)/                # authenticated shell group (AdminShell layout)
│   │   ├── layout.tsx          # .hs.app shell, nav, topbar, theme provider
│   │   ├── page.tsx            # Dashboard (ADMIN-01)
│   │   ├── customers/          # list + detail drawer + create (ADMIN-02)
│   │   ├── fleets/  vehicles/  devices/  (ADMIN-03)
│   │   ├── devices/onboard/    # stepper (MGMT-04 bind)
│   │   ├── subscriptions/      # (ADMIN-04)
│   │   ├── users/              # (ADMIN-05)
│   │   ├── settings/
│   │   ├── loading.tsx error.tsx   # per-segment, can be nested per route
│   ├── api/auth/[...nextauth]/route.ts   # Auth.js handlers
│   └── globals.css             # @import the design system OR copy hifi-styles.css
├── lib/
│   ├── auth.ts                 # Auth.js config (Zitadel provider, callbacks)  — exports { auth, handlers, signIn, signOut }
│   ├── bff.ts                  # bffFetch(path, {token, method, body}) — THE request-scoped chokepoint
│   └── actions/                # Server Actions ("use server") per entity
├── components/
│   ├── kit/                    # ported hifi-kit.jsx primitives (Btn, Ico, Badge, Table, Drawer, Stat, Toast, AdminShell, HeitsiMark)
│   └── screens/                # per-screen client/server composition
├── styles/hifi-styles.css      # adopted verbatim from design/heitsi-hifi/
├── middleware.ts               # optional: redirect unauthenticated to login
├── pnpm-lock.yaml  package.json  tsconfig.json (strict)  next.config.js
```

### Pattern 1: Server-side OIDC session with token persistence (Auth.js v5)
**What:** Configure Auth.js with a Zitadel OIDC provider; persist the Zitadel `access_token` (and its expiry) into the JWT so server code can forward it.
**When to use:** ADMIN-01 login; every authenticated render.
**Example:**
```typescript
// lib/auth.ts
// Source: authjs.dev/getting-started/migrating-to-v5 + authjs.dev/guides/integrating-third-party-backends [CITED]
import NextAuth from "next-auth"

export const { auth, handlers, signIn, signOut } = NextAuth({
  providers: [
    {
      id: "zitadel",
      name: "Zitadel",
      type: "oidc",
      issuer: process.env.OIDC_ISSUER,        // SAME issuer Phase 6 admin-bff verifies against
      clientId: process.env.OIDC_CLIENT_ID,   // confidential portal client (NOT the heitsi-bff app)
      clientSecret: process.env.OIDC_CLIENT_SECRET,
      // request the audience the BFF enforces (OIDC_AUDIENCE = heitsi-bff client id) so the
      // access token's `aud` passes the BFF verifier — see Open Q2/Q3.
      authorization: { params: { scope: "openid profile email" } },
    },
  ],
  callbacks: {
    async jwt({ token, account }) {
      // persist the Zitadel access token + expiry on first sign-in
      if (account) {
        token.accessToken = account.access_token
        token.expiresAt = account.expires_at
        // (refresh handling: store account.refresh_token; refresh when expired — see Pitfall 5)
      }
      return token
    },
    async session({ session, token }) {
      // expose to server-side auth(); on the server auth() returns jwt() contents
      ;(session as any).accessToken = token.accessToken
      return session
    },
  },
})
```
```typescript
// app/api/auth/[...nextauth]/route.ts
export { GET, POST } from "@/lib/auth"   // re-export handlers
```

### Pattern 2: Per-request token forwarding — the request-scoped `bffFetch` chokepoint (ADMIN-06 spine)
**What:** Resolve the user's token *inside each request* and pass it explicitly to a stateless fetch helper. **No module-level token, tenant, or pre-authed client.**
**When to use:** EVERY read (RSC) and EVERY write (Server Action). This is success criterion #4 + #3.
**Example:**
```typescript
// lib/bff.ts — request-scoped, stateless. The token is an ARGUMENT, never a module variable.
// Source: authjs.dev/guides/integrating-third-party-backends [CITED]; Next.js per-request guidance [CITED]
const BFF = process.env.ADMIN_BFF_URL!   // server-only env (no NEXT_PUBLIC_ prefix)

export async function bffFetch<T>(
  path: string,
  opts: { token: string; method?: string; body?: unknown } ,
): Promise<T> {
  const res = await fetch(`${BFF}${path}`, {
    method: opts.method ?? "GET",
    headers: {
      Authorization: `Bearer ${opts.token}`,   // the USER's token — never a service token
      "Content-Type": "application/json",
    },
    body: opts.body ? JSON.stringify(opts.body) : undefined,
    cache: "no-store",   // never cache tenant-scoped responses (Pitfall 4)
  })
  if (!res.ok) throw await toBffError(res)     // surface {error,code,fields}
  return res.json() as Promise<T>
}
```
```typescript
// A Server Component read — token resolved per-request via auth(), passed explicitly:
// app/(admin)/customers/page.tsx
import { auth } from "@/lib/auth"
import { bffFetch } from "@/lib/bff"
export default async function CustomersPage() {
  const session = await auth()                       // per-request: reads THIS request's cookie
  if (!session) redirect("/login")
  const token = (session as any).accessToken
  const customers = await bffFetch<Customer[]>("/admin/customers", { token }) // see Open Q1
  return <CustomersTable rows={customers} />
}
```
```typescript
// A Server Action write — same per-request token resolution:
// lib/actions/customers.ts
"use server"
import { auth } from "@/lib/auth"
import { bffFetch } from "@/lib/bff"
export async function createCustomer(form: FormData) {
  const session = await auth()
  if (!session) throw new Error("unauthenticated")
  const token = (session as any).accessToken
  return bffFetch("/admin/customers", { token, method: "POST", body: parse(form) })
}
```

### Pattern 3: Two-tenant concurrent-request no-leak test (success criterion #3 proof)
**What:** Fire two SSR data fetches **concurrently**, each with a different tenant's session token, and assert each result contains only its own tenant's data. The test deliberately overlaps requests to catch any module-level state that the first request could "set" and the second "read."
**When to use:** ADMIN-06 acceptance gate. This MUST exist, not just be asserted.
**Example (Vitest, unit-level against the data-access layer):**
```typescript
// lib/bff.concurrency.test.ts  [ASSUMED shape — adapt to chosen runner]
import { describe, it, expect, vi } from "vitest"
// Mock auth() to return tenant A's token in one async context and tenant B's in another,
// OR drive two real SSR renders against a stub BFF that echoes the Bearer token it received.
it("concurrent renders never cross tokens (no module-state leak)", async () => {
  const seen: Record<string, string> = {}
  const stubBff = (token: string) => { /* record + return tenant-tagged rows for `token` */ }
  // interleave: start A, start B, await both — order is non-deterministic on purpose
  const [a, b] = await Promise.all([
    renderCustomers({ token: "tenant-A-token" }, stubBff),
    renderCustomers({ token: "tenant-B-token" }, stubBff),
  ])
  expect(a.every(r => r.tenant === "A")).toBe(true)   // A saw only A
  expect(b.every(r => r.tenant === "B")).toBe(true)   // B saw only B
  expect(seen["tenant-A-token"]).not.toBe(seen["tenant-B-token"])
})
```
**Stronger variant (Playwright, true HTTP concurrency):** boot the portal against a stub/`admin-bff` configured with two tenants, log in as two users in two browser contexts, hit the same list route at the same time, assert disjoint data. This proves the whole SSR stack, not just the helper. The unit-level test is faster and sufficient for the *module-state* property; the Playwright variant is the belt-and-suspenders proof.

> **The test only proves the property if the production code path is structured so a leak is *possible* to detect** — i.e., the token must flow through the same `auth()`→`bffFetch` path. A test against hand-stubbed-everything proves nothing. Wire the test through the real `bffFetch` and real Server Component/Action functions.

### Anti-Patterns to Avoid
- **Module-scoped authed client:** `const api = axios.create({ headers: { Authorization: ... }})` at file top — the header is fixed at module load and shared across all concurrent requests. Forbidden (Pitfall 1).
- **Caching tenant-scoped fetches:** any `fetch` without `cache: "no-store"` (or a per-tenant cache key) can serve tenant A's response to tenant B (Pitfall 4).
- **Re-deriving tenant/role in the portal:** the portal must NOT decode the JWT to make authz decisions — `admin-bff` is the authority. The portal forwards; the BFF decides (and 403s a viewer, fail-closed).
- **Service/god-mode token to the BFF:** never call `admin-bff` with a machine token; always the logged-in user's access token (success criterion #4).
- **`NEXT_PUBLIC_ADMIN_BFF_URL`:** the BFF URL/token must be server-only — a `NEXT_PUBLIC_` prefix ships it to the browser.

## Don't Hand-Roll

| Problem | Don't Build | Use Instead | Why |
|---------|-------------|-------------|-----|
| OIDC authorization-code flow (PKCE, state, nonce) | Custom redirect + token-exchange code | **Auth.js v5 OIDC provider** | Subtle, security-critical; CONTEXT locked Auth.js |
| Session storage / encryption | Custom cookie crypto | **Auth.js encrypted httpOnly cookie** | JWE/rotation handled; rolling your own leaks or mis-signs |
| JWKS verification / claim parsing | Decoding the JWT in the portal | **`admin-bff` OIDCAuthenticator (Phase 6)** | Already verifies sig/iss/aud/exp + maps tenant fail-closed; the portal must not duplicate or weaken it |
| Token refresh on expiry | Manual timer | **Auth.js refresh-token rotation** in the `jwt` callback | Standard documented pattern; see Pitfall 5 |
| Design system / components | New CSS or Tailwind rewrite | **`design/heitsi-hifi/hifi-styles.css` + ported `hifi-kit.jsx`** | LOCKED visual contract; port 1:1 |
| Per-request state plumbing | A global request registry | **Function arguments + `auth()`/`cookies()`/`headers()`** (request-scoped APIs) | Next.js gives request-scoped primitives; module globals leak |

**Key insight:** in this phase almost everything hard is already solved by either Auth.js (login/session/refresh) or the shipped `admin-bff` (verification/tenant/RLS). The portal's *only* novel responsibility is to **not re-introduce a tenant leak** via SSR state — which is a discipline (per-request, no module state), not a library.

## Runtime State Inventory

> This phase is greenfield (a new app), not a rename/refactor. Inventory is minimal but two cross-cutting runtime facts matter for planning:

| Category | Items Found | Action Required |
|----------|-------------|------------------|
| Stored data | None — the portal persists nothing of its own; all state is in Postgres via the BFF | None |
| Live service config | **Zitadel client for the portal**: the portal is a *confidential web client* and needs its OWN Zitadel app registration (client id + secret + redirect URI `https://<portal>/api/auth/callback/zitadel`), distinct from the Phase-6 `heitsi-bff` JWT app. This lives in Zitadel's DB (runtime state, not git) — see Open Q2/Q3 | New Zitadel app registration + redirect URI; document in bootstrap |
| OS-registered state | None | None |
| Secrets/env vars | New server-only env: `OIDC_ISSUER` (reuse Phase 6 value), `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET`, `ADMIN_BFF_URL`, `AUTH_SECRET` (Auth.js cookie key), `AUTH_URL`. None in git | Provision via secret store; `.env.local` for dev (gitignored) |
| Build artifacts | New `apps/admin-portal/.next/`, `node_modules/`, root `pnpm-lock.yaml`, `node_modules/.pnpm` | Add to `.gitignore`; commit `pnpm-lock.yaml` |

**Nothing found in OS-registered / stored-data categories** — verified by the app being a fresh SSR client with no local persistence.

## Common Pitfalls

### Pitfall 1: Module-scoped request state (THE phase-defining leak)
**What goes wrong:** A token, tenant id, or pre-authed fetch/axios client declared at module top is shared across every concurrent SSR request in the long-lived Node server. Request A sets it; request B reads A's value → cross-tenant data leak.
**Why it happens:** Developers reflexively create a "configured API client" once, as in a browser SPA — but the server is multi-tenant and long-lived.
**How to avoid:** Token is always a **function argument** resolved per-request via `auth()`. The only module-level constant allowed is the *static* `ADMIN_BFF_URL` string (no request data). `bffFetch` holds zero request state.
**Warning signs:** any `let`/mutable module variable assigned inside a handler; an `axios.create(...)`/`fetch` wrapper with a baked-in `Authorization` header at module scope. `[VERIFIED: Next.js community guidance — globalThis/AsyncLocalStorage discussion]` `[CITED: github.com/vercel/next.js/discussions/55263, /43658]`

### Pitfall 2: Trusting client-set tenant/role in the portal
**What goes wrong:** Reading a tenant id from a header/query/cookie the client controls and using it to scope data.
**Why it happens:** Convenience.
**How to avoid:** The portal never derives tenant — it forwards the **signed** access token; `admin-bff` derives tenant from the `urn:zitadel:iam:user:resourceowner:id` claim only (Phase 6, fail-closed). Mirrors the backend rule: tenant from a JWKS-verified claim, never a client-set value.
**Warning signs:** any `X-Tenant-ID` set by the portal; any tenant param in a fetch to the BFF.

### Pitfall 3: Wrong token / wrong audience to the BFF
**What goes wrong:** Forwarding the OIDC *id_token* instead of the *access_token*, or an access token whose `aud` ≠ the BFF's `OIDC_AUDIENCE` (`heitsi-bff` client id) → the Phase-6 verifier rejects it (403 on every call).
**Why it happens:** Auth.js exposes both tokens; the BFF enforces `aud` (SkipClientIDCheck is never set — Phase 6).
**How to avoid:** Persist and forward `account.access_token`. Ensure the Zitadel portal client requests an access token whose audience includes the BFF's expected audience (configure the audience/scope in the Zitadel app, or grant the BFF project to the portal app). Confirm with the deferred Phase-6 A1/A2/A3 one-real-token spike. `[CITED: 06-02-SUMMARY.md, 06-03-SUMMARY.md]`
**Warning signs:** every BFF call returns 403 with a valid login; the token is opaque (not a decodable JWT) → the Zitadel app's Auth Token Type isn't JWT.

### Pitfall 4: Caching tenant-scoped fetches
**What goes wrong:** Next.js may cache `fetch` results; a cached tenant-A response served to tenant B.
**How to avoid:** `cache: "no-store"` on every BFF fetch (or a per-tenant cache tag). For admin data, no-store is correct. `[VERIFIED: Next.js fetch-cache discussion]` `[CITED: github.com/vercel/next.js/discussions/51279]`
**Warning signs:** stale data across users; identical responses for different tenants.

### Pitfall 5: Access-token expiry mid-session
**What goes wrong:** The persisted access token expires; subsequent BFF calls 401/403 even though the Auth.js session cookie is still valid.
**How to avoid:** Store `refresh_token` + `expires_at` in the `jwt` callback; when `Date.now() > expiresAt`, refresh via the Zitadel token endpoint inside `jwt()` (Auth.js "refresh token rotation" pattern). Maps to AUTH-04 (Phase 6 proved JWKS rotation on the verify side; the portal owns the *client-side* refresh). `[CITED: authjs.dev — refresh token rotation guide]`
**Warning signs:** users get 403s after ~1h of activity.

### Pitfall 6: Next.js 15 vs 16 / React 19 churn + beta Auth.js
**What goes wrong:** CONTEXT pins Next 15, but npm `latest` is 16; `next-auth@beta` API can shift between betas.
**How to avoid:** Pin EXACT versions in `package.json` + commit `pnpm-lock.yaml`. Don't float `next-auth@beta` in CI — pin `5.0.0-beta.31` (or the chosen beta). `[VERIFIED: npm registry]`
**Warning signs:** `create-next-app@latest` pulls Next 16; lockfile churn breaks the build.

### Pitfall 7: `pnpm` workspace colliding with `go.work`
**What goes wrong:** Adding JS tooling that scans the whole repo trips over Go dirs, or CI runs `pnpm install` from the wrong root.
**How to avoid:** Scope `pnpm-workspace.yaml` to `apps/*` (and `packages/*` only if a JS shared pkg appears) — do NOT include `services/` or Go `packages/`. Keep `go.work` untouched (CONTEXT locked). `[VERIFIED: codebase — go.work lists Go modules only; apps/ is empty]`

## Code Examples

### Reading the BFF error envelope `{error, code, fields}` for forms
```typescript
// lib/bff.ts — surface structured BFF errors to Server Actions / forms (UI-SPEC error contract)
export type BffError = { error: string; code?: string; fields?: Record<string, string> }
async function toBffError(res: Response): Promise<Error & { bff?: BffError }> {
  let body: BffError | undefined
  try { body = await res.json() } catch { /* non-JSON */ }
  const e = new Error(body?.error ?? `BFF ${res.status}`) as Error & { bff?: BffError }
  e.bff = body
  return e
}
```

### Adopting the design system (no Tailwind)
```typescript
// app/layout.tsx — wrap the app in the .hs root + theme; import the verbatim stylesheet
import "../styles/hifi-styles.css"  // copied from design/heitsi-hifi/hifi-styles.css
export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    <html lang="en">
      <body>
        {/* theme persisted client-side; default light */}
        <div className="hs app" data-theme="light">{children}</div>
      </body>
    </html>
  )
}
```
> Manrope + JetBrains Mono load via the `@import url(...fonts.googleapis...)` already at the top of `hifi-styles.css` (line 5) — verified. For production, prefer `next/font` self-hosting to avoid the runtime Google Fonts request, but the `@import` works as-is. `[VERIFIED: codebase — design/heitsi-hifi/hifi-styles.css line 5]`

## State of the Art

| Old Approach | Current Approach | When Changed | Impact |
|--------------|------------------|--------------|--------|
| `getServerSession()` / `useSession` everywhere | single `auth()` (server) from Auth.js v5 | Auth.js v5 | Cleaner per-request session access on the server `[CITED: authjs.dev]` |
| Pages Router `getServerSideProps` | App Router RSC + Server Actions | Next 13+/15 | SSR reads are RSC; writes are Server Actions (CONTEXT locked) |
| Module-singleton API client (SPA habit) | Per-request token argument | App Router multi-tenant SSR | Singleton clients leak across requests (Pitfall 1) |
| Next 14 / React 18 | Next 15 / React 19 | 2024–2025 | CONTEXT pins 15; prototype's React 18 JSX ports forward |

**Deprecated/outdated:**
- `getServerSession`, `getToken`, `withAuth`, `useSession`-on-server → replaced by `auth()` in v5.
- Trusting `X-Tenant-ID` in `header` AUTH_MODE → that mode is dev-only; production BFFs run `AUTH_MODE=oidc` (Phase 6).

## Assumptions Log

| # | Claim | Section | Risk if Wrong |
|---|-------|---------|---------------|
| A1 | Auth.js v5 has/accepts a Zitadel OIDC provider config via a generic `type:"oidc"` provider pointing at `OIDC_ISSUER` | Pattern 1, Stack | LOW — generic OIDC provider always works even if a named `Zitadel` provider is absent; verify the exact provider import (Open Q2) |
| A2 | The portal needs its OWN confidential Zitadel client (separate from `heitsi-bff` JWT app) with a web redirect URI | Runtime Inventory, Open Q2/Q3 | MEDIUM — wrong client setup blocks login; must be created in Zitadel bootstrap |
| A3 | The Zitadel access token forwarded by the portal will carry an `aud` the BFF's `OIDC_AUDIENCE` accepts | Pitfall 3, Open Q3 | HIGH — if `aud` mismatches, every BFF call 403s; resolve via Zitadel audience/project grant + the deferred A1/A2/A3 spike |
| A4 | The two-tenant concurrent test shape (Vitest `Promise.all` over the real `bffFetch` path) proves the no-leak property | Pattern 3 | MEDIUM — exact runner/harness is Claude's discretion; the *property* (per-request token, no module state) is the firm requirement |
| A5 | `cache: "no-store"` is sufficient to prevent cross-tenant fetch caching in the pinned Next 15.x | Pitfall 4 | LOW — documented behavior; confirm against the exact 15.x patch |

## Open Questions (RESOLVED)

> Resolved during planning (2026-06-24): Q1 → operator approved adding admin read endpoints; planned as Wave-1 plan 08-01 before the UI list screens. Q2 → generic `type:"oidc"` provider against `OIDC_ISSUER` (plan 08-02). Q3 → audience handled via Zitadel portal-client project grant; live one-real-token check deferred to a manual VALIDATION gate (08-VALIDATION.md). Q4 → cookie-based persisted `[data-theme]` (plan 08-03, Claude's discretion).

1. **MISSING admin READ/LIST endpoints (BLOCKING for list screens).** `RESOLVED → plan 08-01 (Wave 1, early).`
   - What we know: Phase 7 shipped only **write** endpoints under `/admin/*` (POST/PATCH for customers, fleets, vehicles, devices, users; POST subscriptions). `admin-bff`'s only reads are `/vehicles/*` tracking, `/alerts`, `/devices/{id}/health`, `/entitlements`, `/admin/ping` — all over `read_model.*` tables. There are **no** `GET /admin/customers`, `/admin/fleets`, `/admin/vehicles`, `/admin/devices`, `/admin/users` list endpoints, and **no `read_model` projections** for these management entities (`read_model.*` covers alert/device_health/location/trip/subscription only). `[VERIFIED: codebase — api/routes.go, migrations grep]`
   - What's unclear: how the portal's list/detail screens (Customers, Fleets, Vehicles, Devices, Users tables in the UI-SPEC) get their rows.
   - Recommendation: **The planner MUST add admin read endpoints to `admin-bff`** (GET list + GET detail for customers/fleets/vehicles/devices/users), reading `gateway.*` source tables under `WithTenant` + the existing role gates — a backend sub-scope of this phase. This is real backend work the CONTEXT did not fully surface. Alternative (worse): descope the list screens to write-only forms. **Flag for discuss-phase / planner: this is the single biggest scope item and likely warrants its own plan/wave.**

2. **Zitadel provider package + portal client registration.**
   - What we know: Phase 6 created a `heitsi-bff` Zitadel app with **Auth Token Type = JWT** for the BFF audience; the portal is a *different* OIDC client.
   - What's unclear: whether `next-auth@beta` ships a named `Zitadel` provider or needs a generic OIDC config; the portal's Zitadel client id/secret/redirect URI don't exist yet.
   - Recommendation: use a generic `type:"oidc"` provider against `OIDC_ISSUER` (robust); add a portal web-app registration to the Zitadel bootstrap (`infrastructure/docker/zitadel/bootstrap.md`). Verify the provider import during planning.

3. **Access-token audience for the BFF.**
   - What we know: the BFF enforces `aud == OIDC_AUDIENCE` (= `heitsi-bff` client id); the deferred Phase-6 A1/A2/A3 one-real-token spike is still outstanding.
   - What's unclear: whether a token the *portal* client obtains will carry an `aud` the BFF accepts (audience projection in Zitadel).
   - Recommendation: configure the Zitadel portal app to request the BFF audience (project grant / `urn:zitadel:iam:org:project:id:<projectid>:aud` scope) and run the deferred one-real-token spike as part of this phase's verification — it directly gates whether the portal can talk to the BFF at all.

4. **Theme persistence mechanism.**
   - What we know: UI-SPEC requires a persisted `[data-theme]` toggle.
   - Recommendation: persist via a cookie (SSR-readable, no flash) or `localStorage` with an inline pre-hydration script. Claude's discretion; cookie avoids the light-flash on first paint.

## Environment Availability

| Dependency | Required By | Available | Version | Fallback |
|------------|------------|-----------|---------|----------|
| Node.js | Next.js build/runtime | ✗ not detected on host | — | Install Node 20+ LTS (Next 15 needs ≥18.18; use 20/22) |
| pnpm | workspace | ✗ (install via corepack) | target 11.x | `corepack enable` ships pnpm |
| npm registry | package install | ✓ | — | — (verified `npm view` works) |
| Zitadel IdP | OIDC login | ✓ (compose, Phase 6) | ghcr.io/zitadel/zitadel:v4.15.3 | dev: run via docker-compose |
| admin-bff | all reads/writes | ✓ (built, Phase 6/7) | — | run `cmd/admin-bff` against the gateway DB |
| Go toolchain | (unaffected — backend only) | ✓ | go1.26.x | — |

**Missing dependencies with no fallback:** none blocking — Node.js + pnpm are standard installs (`corepack enable` handles pnpm).
**Missing dependencies with fallback:** Node.js must be installed on the host/CI runner (verify `node --version` ≥ 20 before scaffolding).

## Validation Architecture

> `nyquist_validation` not found in `.planning/config.json` as `false` → treated as enabled.

### Test Framework
| Property | Value |
|----------|-------|
| Framework | **Vitest** (unit/integration) `[discretion — CONTEXT]`; optional **Playwright** for true HTTP-concurrent E2E |
| Config file | none yet — Wave 0 creates `vitest.config.ts` (+ `@vitejs/plugin-react`) under `apps/admin-portal` |
| Quick run command | `pnpm --filter admin-portal test` (Vitest, watch off: `vitest run`) |
| Full suite command | `pnpm --filter admin-portal test && pnpm --filter admin-portal exec playwright test` (if E2E added) |

### Phase Requirements → Test Map
| Req ID | Behavior | Test Type | Automated Command | File Exists? |
|--------|----------|-----------|-------------------|-------------|
| ADMIN-06 | Two-tenant concurrent render → no cross-tenant leak | integration | `vitest run lib/bff.concurrency.test.ts` | ❌ Wave 0 |
| ADMIN-06 | Server Action/RSC forward user token (Bearer), never service token | unit | `vitest run lib/bff.test.ts` (assert Authorization header == passed token) | ❌ Wave 0 |
| ADMIN-06 | No module-scoped request state | static + unit | lint rule / review + the concurrency test | ❌ Wave 0 |
| ADMIN-02..05 | Server Action posts to correct `/admin/*` path with body | unit | `vitest run lib/actions/*.test.ts` (mock bffFetch, assert path/method/body) | ❌ Wave 0 |
| ADMIN-01 | OIDC login redirects + session establishes | E2E (optional) | `playwright test auth.spec.ts` | ❌ Wave 0 |
| ADMIN-04 | Plan assign calls `POST /admin/subscriptions` | unit | `vitest run lib/actions/subscriptions.test.ts` | ❌ Wave 0 |

### Sampling Rate
- **Per task commit:** `pnpm --filter admin-portal test` (Vitest run).
- **Per wave merge:** full Vitest suite (+ Playwright if present) + `pnpm --filter admin-portal build` (catches Next 15 / beta-Auth.js type breaks).
- **Phase gate:** the **two-tenant concurrent no-leak test must be green** before `/gsd-verify-work` (it is the success-criterion-#3 gate).

### Wave 0 Gaps
- [ ] `apps/admin-portal/vitest.config.ts` — Vitest + React plugin
- [ ] `lib/bff.test.ts` — token-forwarding unit (covers ADMIN-06 token rule)
- [ ] `lib/bff.concurrency.test.ts` — two-tenant concurrent no-leak (covers ADMIN-06)
- [ ] `lib/actions/*.test.ts` — per-entity Server Action path/method/body assertions
- [ ] (optional) `playwright.config.ts` + `tests/e2e/auth.spec.ts` for the true-HTTP concurrent variant
- [ ] Framework install: `pnpm --filter admin-portal add -D vitest @vitejs/plugin-react` (+ `@playwright/test` if E2E)

## Security Domain

> `security_enforcement` not disabled in config → enabled.

### Applicable ASVS Categories

| ASVS Category | Applies | Standard Control |
|---------------|---------|-----------------|
| V2 Authentication | yes | Auth.js v5 OIDC (authz-code + PKCE) against Zitadel; tokens server-side only |
| V3 Session Management | yes | Auth.js encrypted httpOnly cookie; `AUTH_SECRET`; logout + token refresh (Pitfall 5) |
| V4 Access Control | yes | Authoritative at `admin-bff` (`RequireRole` operator/tenant-admin/viewer); portal forwards token, does not self-authorize. UI may hide controls by role but must not be the gate |
| V5 Input Validation | yes | Authoritative at the BFF (`{error,code,fields}`); portal renders field errors; client validation is UX-only |
| V6 Cryptography | yes (delegated) | JWT/JWKS handled by Auth.js (client) + go-oidc (BFF) — never hand-rolled |
| V8 Data Protection | yes | Access token never logged, never sent to the browser, never in a `NEXT_PUBLIC_` var; `cache:"no-store"` on tenant data |

### Known Threat Patterns for Next.js SSR multi-tenant portal

| Pattern | STRIDE | Standard Mitigation |
|---------|--------|---------------------|
| Cross-request tenant leak via module-scoped state | Information Disclosure | Per-request token argument; no module mutable state; two-tenant concurrent test (Pattern 3) |
| Forwarding a god-mode/service token | Elevation of Privilege | Always forward the user's access token; no machine token in the portal |
| Wrong-audience / id-token forwarded | Spoofing | Forward `access_token` with BFF-accepted `aud`; BFF verifies (Pitfall 3) |
| Token exfiltration to client | Information Disclosure | Server-only env + session; never `NEXT_PUBLIC_`; never serialize token into client props |
| Cached tenant data served cross-tenant | Information Disclosure | `cache:"no-store"` / per-tenant cache key (Pitfall 4) |
| CSRF on Server Actions | Tampering | Auth.js + Next.js Server Action same-origin/action protections; keep mutations in Server Actions, not open GET routes |
| Open redirect on login callback | Tampering | Auth.js validates callback URLs; pin `AUTH_URL`/allowed redirect |

## Sources

### Primary (HIGH confidence)
- Codebase: `services/device-gateway/api/routes.go`, `api/oidc_authenticator.go`, `cmd/admin-bff/main.go` — exact BFF route surface, token extraction, claim shape, role gates. (ground truth)
- Codebase: `design/heitsi-hifi/hifi-styles.css`, `README.md` — design tokens, fonts, scoping, prototype port path. (ground truth)
- `.planning/phases/06-*/06-02-SUMMARY.md`, `06-03-SUMMARY.md` — OIDC verify-then-map, `aud` enforcement, Zitadel app/claims, deferred A1/A2/A3 spike. (ground truth)
- `.planning/phases/07-*/07-04-SUMMARY.md` — admin write surface, subscription/outbox, no-read-model-write discipline. (ground truth)
- npm registry via `npm view` — `next 16.2.9`, `next-auth@beta 5.0.0-beta.31`, `react 19.2.7`, `pnpm 11.9.0`, `@auth/core 0.34.3`. (verified this session)
- gsd `package-legitimacy check` — verdicts + download/repo signals for next/react/next-auth/etc. (verified this session)

### Secondary (MEDIUM confidence)
- [authjs.dev — Migrating to v5 / Integrating Third Party Backends](https://authjs.dev/getting-started/migrating-to-v5) — `auth()`, jwt/session callbacks, Bearer forwarding pattern.
- [Next.js fetch-cache + Authorization discussion](https://github.com/vercel/next.js/discussions/51279) — caching/no-store for auth'd fetches.
- [Next.js request-scoped / singleton discussions](https://github.com/vercel/next.js/discussions/55263) — module-state-across-requests danger.

### Tertiary (LOW confidence)
- [next-auth releases / version notes](https://github.com/nextauthjs/next-auth/releases) — beta cadence (pin exact).
- General community guidance on Next.js multi-tenant cache keys (cross-checked against the no-store recommendation).

## Metadata

**Confidence breakdown:**
- Standard stack: HIGH — versions verified against npm this session; Auth.js/Next/pnpm all locked by CONTEXT.
- Auth / token forwarding: HIGH — BFF contract read directly from code; Auth.js pattern is the documented standard.
- Per-request isolation pattern + test: HIGH on the *principle* (verified from code + community guidance), MEDIUM on the exact test harness (Claude's discretion).
- Scope completeness: MEDIUM — **the missing admin read endpoints (Open Q1) is a real gap** the CONTEXT under-specified; flagged prominently.
- Zitadel audience/client setup: MEDIUM — depends on the still-deferred A1/A2/A3 spike (Open Q3).

**Research date:** 2026-06-24
**Valid until:** 2026-07-08 (Auth.js beta + Next 15→16 churn make the JS stack fast-moving — re-verify versions if planning slips past ~2 weeks)
