# Heitsi — Hi-Fi Prototype (design reference)

Imported from the Claude Design project **Heitsi** (`claude.ai/design`) via the design connector.

- **Live canonical reference:** https://claude.ai/design/p/82c7646b-3922-4683-9819-f9913a8f1596?file=Heitsi+-+Hi-Fi+Prototype.html
- **Project id:** `82c7646b-3922-4683-9819-f9913a8f1596`
- **Imported:** 2026-06-23

This is the **visual/UX contract** for the v1.1 web portals (ROADMAP Phases 8 & 9). It is a
reference, not the production app — the portals are built in **React / Next.js App Router**
(stack chosen 2026-06-23; the design's `plan.txt` originally said SvelteKit, but we standardized
on React to match this prototype directly), adopting the token system in `hifi-styles.css`.

> Because the prototype is already React, the `hifi-*.jsx` screens port **directly** into the
> Next.js portals — no Svelte rewrite. Reuse the components; swap the prototype's browser-Babel
> setup for a real Next.js build, move OIDC to a server-side session, and replace mock data with
> BFF calls.

## What's in this folder (imported)

| File | What it is | Status |
|------|-----------|--------|
| `index.html` | Prototype entry (React 18 + Babel-standalone, loads the JSX screens) | ✅ imported |
| `hifi-styles.css` | **The design system** — tokens (color/space/radius/shadow), light+dark themes, all component CSS (buttons, inputs, cards, KPI, table, shells, map, drawer, toast, modal). Scoped under `.hs`, themed via `[data-theme]`. | ✅ imported |
| `tweaks-panel.jsx` | Prototype-only theming panel (accent/dark/radius/density). Not product code. | ✅ imported |
| `plan.txt` | The platform implementation plan that drove the design (services, gateway tables, CDC subjects, portal/mobile screen scope). | see `../plan.txt`* |

\* `plan.txt` content is captured in the import notes / can be re-pulled from the design project.

## Not yet copied locally (live in the design project)

The per-screen React sources are the reference for the Phase 8/9 Next.js port. They remain in
the design project and can be pulled on demand when each phase is executed:

- **Shared kit:** `hifi-kit.jsx` (icons `Ico`, `Btn`, badges, `AdminShell`, `CustomerShell`, `HeitsiMark`), `hifi-actions.jsx`
- **Admin screens:** `hifi-admin.jsx`, `hifi-admin2.jsx`, `hifi-admin3.jsx`, `hifi-admin4.jsx`, `hifi-onboard.jsx`
- **Customer screens:** `hifi-customer.jsx`, `hifi-customer2.jsx`, `hifi-customer3.jsx`
- **Mobile screens:** `hifi-mobile.jsx`, `hifi-mobile2.jsx`
- **Wireframes (superseded):** `wf-*.jsx`, `design-canvas.jsx`
- **Brand:** `uploads/Heitsi Branding Guidelines.docx`, `uploads/Implementation Plan- Vehicle Telemetry SaaS Platform.docx`

> To make `index.html` render fully offline, all `hifi-*.jsx` files it `<script src=...>`s must sit
> alongside it. Until then, use the live link above for the full clickable prototype.

## Screen inventory → v1.1 roadmap mapping

**Admin Portal (→ Phase 8 — React/Next.js `apps/admin-portal`):**
Dashboard · Customers · Fleets · Vehicles · Devices · Device Onboarding · Subscriptions ·
Alerts · Users & Roles · Settings → **MGMT-01..07 / ADMIN-01..06**
Firmware · Audit Logs → *future (not in v1.1 requirements)*

**Customer Portal (→ Phase 9 — React/Next.js `apps/customer-portal`):**
Dashboard · Map · Vehicles · Alerts → **PORTAL-01..07 / SSE-01**
Drivers · Reports → *future*; **Live Video · Playback → v2.0 (JT1078, out of v1.1 scope)**

**Mobile (Flutter):** deferred to **v2.0** (not built in v1.1).

## Using this during Phase 8 / 9

1. Adopt `hifi-styles.css` tokens as the portals' design tokens (use it directly, or port `.hs` variables into the Next.js theme / CSS layer).
2. Reuse `hifi-kit.jsx` primitives as React components (Button, Badge, Icon, Shell, Table, Stat, Drawer, Toast) — they're already React; just productionize.
3. Build each route against its screen in the live prototype; pull the matching `hifi-*.jsx` for exact markup/spacing when implementing.
4. Honor the Phase 8/9 success criteria (server-side OIDC session, no module-scoped/global server state, token forwarding) — the design is the *visual* contract; the security contract comes from the roadmap.
