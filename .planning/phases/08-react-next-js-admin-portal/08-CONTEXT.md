# Phase 8: React (Next.js) Admin Portal - Context

**Gathered:** 2026-06-24
**Status:** Ready for planning

<domain>
## Phase Boundary

A new `apps/admin-portal` React (Next.js App Router) application gives an operator (and scoped
tenant-admin) a UI to manage the entire customer/fleet/vehicle/device/subscription/user estate by
calling the Phase-7 admin write API through the Phase-6-authenticated `admin-bff`. The portal
implements the "Heitsi — Hi-Fi Prototype" visual contract (adopting `design/heitsi-hifi/hifi-styles.css`).
Every server component / server action / route handler forwards the logged-in user's session token to
the BFF (never a god-mode service token), uses per-request context only (no module/global request
state), and issues no direct read-model writes.

OUT OF SCOPE: the customer portal (Phase 9), live SSE updates (Phase 9), notification provider UI
(Phase 11), geofence map overlay (Phase 12), operator cross-tenant dashboard (Phase 13), Firmware
and Audit Logs screens (future, not in v1.1 requirements), Flutter mobile (v2.0).
</domain>

<decisions>
## Implementation Decisions

### App Scaffolding & Tooling
- Introduce a JS **pnpm workspace** at the repo root; the new app lives at `apps/admin-portal`. Go services stay under `go.work` untouched.
- **Next.js 15 App Router** with **TypeScript strict** mode (per CLAUDE.md React/Next.js App Router mandate).
- Adopt `design/heitsi-hifi/hifi-styles.css` **directly** as the design system — wrap the app in the `.hs` root with `[data-theme]`; the prototype's React components port 1:1 (no Tailwind rewrite).
- Build a shared UI kit (`AdminShell`, `Btn`, `Ico`, badges, `HeitsiMark`) ported from the prototype's `hifi-kit.jsx` against the design tokens.

### Auth & Session (tenant-safety spine)
- **Auth.js (NextAuth v5)** with the Phase-6 Zitadel OIDC provider; server-side session.
- Server components / server actions / route handlers forward the **user's** session access token as a Bearer credential to `admin-bff` — never a service/god-mode token (success criterion #4).
- **Per-request context only** — NO module-scoped or global request state in server components or route handlers. A two-tenant concurrent-request integration test must prove no cross-tenant leak (success criterion #3).
- Session stored in an encrypted httpOnly cookie (Auth.js default).

### Data Fetching & API Integration
- Reads: **React Server Components** fetch `admin-bff` server-side with the forwarded token.
- Writes: **Next.js Server Actions** call the Phase-7 admin POST/PATCH endpoints; the UI issues no direct read-model writes (success criterion #4).
- BFF base URL from a **server-only env var** `ADMIN_BFF_URL`.
- Errors/loading via native Next.js `error.tsx` / `loading.tsx`; surface the BFF's `{error, code, fields}` structured errors in forms.

### Screen Scope & Navigation
- Screens: Dashboard, Customers, Fleets, Vehicles, Devices, Device Onboarding, Subscriptions, Users & Roles, Settings — mapping ADMIN-01..06 / MGMT-01..07.
- Ship the `[data-theme]` light/dark toggle (the design system includes it).
- List views use the design-system **table component**, server-fed rows with client-side filter/pagination.
- Firmware and Audit Logs screens are deferred (not in v1.1 requirements).

### Claude's Discretion
- Exact route/folder layout under `apps/admin-portal/app`, component file names, server-action signatures, pnpm/Next version pinning specifics, test runner choice (Vitest/Playwright) for the concurrent-leak test, and how the prototype screen JSX is pulled/rebuilt (the per-screen `hifi-admin*.jsx` sources live in the design project; rebuild the screens against the shared kit + tokens if not pulled).
</decisions>

<code_context>
## Existing Code Insights

### Reusable Assets
- `design/heitsi-hifi/hifi-styles.css` — the complete design system (tokens, light+dark themes, all component CSS: buttons, inputs, cards, KPI, table, shells, drawer, toast, modal), scoped under `.hs`, themed via `[data-theme]`.
- `design/heitsi-hifi/README.md` — screen inventory → roadmap mapping; confirms the prototype is React and ports directly to Next.js.
- Phase 6 `admin-bff` (`services/device-gateway/cmd/admin-bff/`) — the authenticated BFF the portal calls; OIDC/JWKS verified tenant + role context.
- Phase 7 admin write API (`/admin/*` routes: customers, fleets, vehicles, devices register/bind, users, subscriptions) — the endpoints the Server Actions call.

### Established Patterns
- Repo is a Go workspace (`go.work`) with shared Go packages under `packages/` (shared-config, shared-events, shared-logger). `apps/` exists but is currently empty — this phase introduces the first JS app.
- Backend tenant isolation is RLS + token-derived tenant context; the portal mirrors this by forwarding the user token (no service token).

### Integration Points
- New `apps/admin-portal` Next.js app + root pnpm workspace config.
- OIDC login flow against the same Zitadel IdP Phase 6 uses; session token forwarded to `admin-bff` (env `ADMIN_BFF_URL`).
- Server Actions → Phase-7 `/admin/*` write endpoints.

</code_context>

<specifics>
## Specific Ideas

- The "Heitsi — Hi-Fi Prototype" is the binding visual/UX contract (live ref + `design/heitsi-hifi/`). Adopt `hifi-styles.css` tokens directly; do not invent a new visual language.
- Success criterion #3 (no cross-tenant leak under concurrent SSR) is the security spine — it MUST be proven by a two-tenant concurrent-request test, not just asserted.
- The per-screen prototype JSX (`hifi-admin*.jsx`, `hifi-onboard.jsx`, `hifi-kit.jsx`) currently lives in the design project, not locally — pull on demand or rebuild against the shared kit + tokens.

</specifics>

<deferred>
## Deferred Ideas

- Customer portal + live SSE updates → Phase 9.
- Firmware management and Audit Logs screens → future (not in v1.1 requirements).
- Notification-provider settings UI / push-token registration → Phase 11.
- Operator cross-tenant dashboard → Phase 13.

</deferred>
