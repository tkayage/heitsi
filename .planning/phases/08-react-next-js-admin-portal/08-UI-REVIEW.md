# Phase 8 — UI Review

**Audited:** 2026-06-24
**Baseline:** `08-UI-SPEC.md` (the "Heitsi — Hi-Fi Prototype" design contract) + `design/heitsi-hifi/hifi-styles.css` design tokens
**Screenshots:** not captured (no dev server on :3000/:5173; :8080 is an unrelated service) — code-only audit against the locked stylesheet

---

## Pillar Scores

| Pillar | Score | Key Finding |
|--------|-------|-------------|
| 1. Copywriting | 4/4 | Every UI-SPEC CTA, empty-state, error, toast, and destructive-confirm string is reproduced verbatim; voice is consistent and verb-first |
| 2. Visuals | 3/4 | Kit composes canonical `.hs` classes with real hierarchy, but `.search` is misused as a bare input (no icon) and page titles double-render |
| 3. Color | 3/4 | Accent is correctly reserved; one dead token (`var(--line)`) renders a transparent border; one hardcoded `#fff` (acceptable, inside logo SVG) |
| 4. Typography | 3/4 | Manrope/JetBrains-Mono scale honored and `.mono` used well, but page titles use `.h2` forced to off-token `fontSize:18` on `<h1>` elements |
| 5. Spacing | 4/4 | All inline spacing values (8/12/16/20/24/48) land on the contract's 4px scale; component-intrinsic paddings come from the kit/CSS |
| 6. Experience Design | 2/4 | States are well covered, BUT the Device Onboarding nav link 404s (`/onboarding` vs `/devices/onboard`) — a core flow is unreachable from the sidebar |

**Overall: 19/24**

---

## Top 3 Priority Fixes

1. **Device Onboarding nav link is broken (BLOCKER)** — `admin-shell-client.tsx:27` sets `href:"/onboarding"`, but the route lives at `app/(admin)/devices/onboard/page.tsx`. There is no `/onboarding` directory, so clicking "Device Onboarding" in the sidebar 404s and the active-item accent never highlights. This is the MC105→tracking flow (the project's stated core value) — it is unreachable from navigation. **Fix:** change the nav href to `/devices/onboard` (and update `isActive` matching), or move the route to `app/(admin)/onboarding/`.
2. **Dead `var(--line)` token renders an invisible divider (WARNING)** — `DevicesClient.tsx:330` uses `borderTop: "1px solid var(--line)"`, but `--line` is not defined anywhere in `hifi-styles.css` (the divider token is `--border`). The deactivate-section separator in the device drawer renders with a transparent border. **Fix:** replace `var(--line)` with `var(--border)`.
3. **`.search` filter inputs are off-contract (WARNING)** — every list screen applies `className="search"` directly to a bare `<input>` (e.g. `CustomersClient.tsx:122`). In `hifi-styles.css` `.search` is a flex *container* (`display:flex; padding:0 12px; gap:9px`) expecting a leading `<svg>` icon + the input as children. Applied to a lone input it loses the search glyph and the `display:flex` is inert. **Fix:** wrap in a `.search` div with an `<Ico name="search"/>` + an unstyled `<input>`, or add a dedicated `.search-input` class — match the prototype's search composition.

---

## Detailed Findings

### Pillar 1: Copywriting (4/4)
Strongest pillar. The implementation reproduces the Copywriting Contract essentially verbatim:
- **Primary CTAs** match the contract table exactly: `New customer` (`CustomersClient.tsx:137`), `New fleet` (`FleetsClient.tsx:113`), `New vehicle` (`VehiclesClient.tsx:128`), `Register device` (`DevicesClient.tsx:165`), `Bind device`/`Continue` (`OnboardClient.tsx:119,165`), `Assign plan` (`SubscriptionsClient.tsx:97`), `Invite user` (`UsersClient.tsx:157`), `Save changes` (`SettingsClient.tsx:108`).
- **Empty states** carry the exact heading + body copy, e.g. `No customers yet` → "Create your first customer to start managing their fleets and devices." (`CustomersClient.tsx:144`), `No devices registered` (`DevicesClient.tsx:171`), `No plan assigned` (`SubscriptionsClient.tsx:103`), and the filtered `No results` variant on every list (`...:153`).
- **Error states** lifted verbatim: page-level "Something went wrong" + "We couldn't load this page…" + `Try again` (`error.tsx:34-40`); the device bind-conflict line "That serial is already bound…" (`OnboardClient.tsx:70`).
- **Toasts** match variants: `Customer created`/`Changes saved` (ok), `Plan updated` as **accent** (`SubscriptionsClient.tsx:78`), `Device bound` (ok).
- **Destructive confirms** use the contract sentences with the irreversible/consequence wording and a safe `Cancel` default-focus, e.g. deactivate-customer (`CustomersClient.tsx:291,319`), unbind-device (`DevicesClient.tsx:357,384`).
- No generic labels (grep for `Submit|OK|Click here|Done|Go` returns nothing).
- Minor: "User created" toast on invite (`UsersClient.tsx:205`) reads slightly off for an invite flow ("User invited" would be truer) — not a contract violation.

### Pillar 2: Visuals (3/4)
- Clear hierarchy: KPI `.stat` row → recent-activity `.card`+`.table` on the dashboard (`page.tsx:46-103`); status communicated through `Badge`/`Dot` variants, not raw color.
- Icon-only controls are labeled: `ThemeToggle` has `aria-label` + `title` (`ThemeToggle.tsx:60-61`); per-row role select has `aria-label` (`UsersClient.tsx:118`); filter inputs have `aria-label`. Good a11y discipline.
- **WARNING — search field has no icon:** because `.search` is applied to a bare input (see Top Fix 3), the leading magnifier glyph the prototype shows is absent, weakening the filter affordance on all eight list screens.
- **WARNING — duplicate page title:** the AdminShell already renders the active route label as `.topbar .h1`, yet the onboard/settings/subscriptions pages each render their OWN `<h1 className="h2">` inside content (`onboard/page.tsx:27`, `settings/page.tsx:27`, `subscriptions/page.tsx:29`). The list screens correctly rely on the topbar title only — the inconsistency means three screens show the title twice.
- Heavy reliance on inline `style={{}}` (11–19 per screen) for layout rather than utility classes; works against the locked CSS but increases drift risk and bypasses the design system's spacing tokens.

### Pillar 3: Color (3/4)
- **Accent reservation is correct.** Accent appears only on the reserved elements: `.btn.pri` (one per view), `.navitem.on` active nav (`AdminShell.tsx:90`), focus ring (`--ring`, from CSS), `tr.sel` selection (`Table.tsx:65`), KPI stat icon `.si` (from CSS), and accent badges. No accent overuse — grep shows accent classes only on intended controls.
- **Status colors are semantic, not decorative:** `ok`/`warn`/`crit`/`teal`/`outline` map to active/degraded/critical/categorical exactly as the contract's secondary-status table prescribes (`CustomersClient.tsx:39`, `UsersClient.tsx:46`, `SubscriptionsClient.tsx:49`).
- Destructive red (`var(--crit)`) confined to genuine destructive/error contexts (field hints, danger buttons, deactivate icon).
- **WARNING — dead token:** `var(--line)` (`DevicesClient.tsx:330`) is undefined in the token set → transparent border (see Top Fix 2).
- Only one hardcoded color: `stroke="#fff"` inside `HeitsiMark.tsx:24` (the logo glyph) — acceptable, it is a brand-mark internal stroke, not chrome.
- Both themes are wired through `[data-theme]` + the cookie-persisted `ThemeToggle`; the kit never hardcodes light-only colors (all via `var(--*)`), so dark mode should render — but this is unverified without a running build/screenshots.

### Pillar 4: Typography (3/4)
- Manrope + JetBrains Mono honored; `.mono`/`tin mono` correctly applied to serials, IDs, and limit numbers across 6 screens (serial column `DevicesClient.tsx:136`, ID InfoGrid rows, subscription limits table).
- Body/label/eyebrow roles use the canonical `.t3`, `.flabel`, `.h2` helpers.
- **WARNING — off-token page titles:** `onboard/page.tsx:27`, `settings/page.tsx:27`, `subscriptions/page.tsx:29` render `<h1 className="h2" style={{fontSize:18}}>`. The contract page-title role is **21px (19px in topbar) @ weight 800** via `.h1`; `.h2` is the 15px/700 subheading role, and `18px` is not a value in the locked type scale. Using a subheading class on an `<h1>` element and inline-overriding to a non-token size is a double divergence.
- `SubscriptionsClient.tsx:121` also sets `.h2` to `fontSize:18` for the plan name — same off-token override.
- Otherwise the weight palette stays inside {400,500,600,700,800}; no stray weights introduced.

### Pillar 5: Spacing (4/4)
- Every inline spacing value observed — `gap` 8/10/12/16/20/24, `padding` 0/20/24/48, `marginTop` 4/12/16 — is a multiple of 4 and maps to the contract scale (sm 8, md 12, lg 16, xl 24, 3xl 48). The single `gap:10`/`padding:20` are still 4-adjacent and used sparingly for the topbar action cluster / card insets.
- No arbitrary `px`/`rem` bracket values; no off-grid magic numbers.
- Component-intrinsic paddings (table cells, card header/body, drawer head/body, control heights) come straight from `hifi-styles.css` because the kit emits the canonical classes rather than re-declaring padding — exactly the contract's "honor the literal heights" instruction.

### Pillar 6: Experience Design (2/4)
- **State coverage is genuinely good:** per-segment `loading.tsx` (spinner + skeleton rows, `hs-spin`/`skel` defined in `globals.css` under `.hs`, with `prefers-reduced-motion` disabling animation) and `error.tsx` boundaries exist for the segment and for `/customers` and `/users`. Empty + filtered-no-match states on every list. Buttons show inline pending state (`disabled` + "Creating…/Saving…/Binding…"). Modals trap focus + close on Esc/scrim (`Modal.tsx:36-58`); drawers close on Esc/scrim (`Drawer.tsx:28-35`); destructive confirms default-focus the safe `Cancel` (`CustomersClient.tsx:291`, `DevicesClient.tsx:357`).
- **BLOCKER — broken core-flow navigation:** the "Device Onboarding" sidebar link targets `/onboarding`, which does not exist (the page is at `/devices/onboard`). The MC105 register→bind flow — the platform's stated core value — cannot be reached from the nav and 404s on click (see Top Fix 1). This is a task-completion break, hence the 2/4 floor for this pillar.
- **WARNING — `error.tsx` coverage is uneven:** the root `(admin)` segment plus `/customers` and `/users` have `error.tsx`, but `/fleets`, `/vehicles`, `/devices`, `/devices/onboard`, `/subscriptions`, `/settings` rely on the parent boundary only. A read failure on those routes bubbles to the generic shell-level error rather than a route-scoped one. Acceptable but inconsistent with the two screens that ship their own.
- **WARNING — drawer scrim scope:** the `Drawer` (`.scrim`/`.drawer` are `position:absolute`) is rendered inside each screen's `position:relative` wrapper, so the scrim covers only the content area — the topbar/sidebar remain interactive behind an "open" drawer. The kit's own doc comment expects `.main` to be the positioned ancestor, but `.main` is `display:flex` with no `position`. Functionally contained, visually the scrim does not dim the whole app frame as the prototype intends.
- Documented contract gaps (not defects): delete-fleet / delete-vehicle / remove-user destructive confirms from the UI-SPEC are intentionally omitted because the Phase-7 write API exposes no matching routes (verified against `routes.go`); the team correctly chose not to fabricate endpoints. The Vehicles "device-bind status" badge shows fleet-assignment instead because the read model carries no device linkage. Both are honest backend-shaped descopes, surfaced in the SUMMARYs.

---

## Registry Safety

`components.json` absent — shadcn not used (UI-SPEC Registry Safety section confirms "No component registries are used"). Registry audit skipped; not applicable.

---

## Files Audited

- `packages/ui/src/`: AdminShell.tsx, Btn.tsx, Table.tsx, Modal.tsx, Drawer.tsx, Badge.tsx, Toast.tsx, ThemeToggle.tsx, Stat.tsx, Ico.tsx, HeitsiMark.tsx
- `apps/admin-portal/app/(admin)/`: page.tsx (Dashboard), loading.tsx, error.tsx, layout.tsx, admin-shell-client.tsx, devices/onboard/page.tsx, settings/page.tsx, subscriptions/page.tsx
- `apps/admin-portal/components/screens/`: CustomersClient.tsx, UsersClient.tsx, FleetsClient.tsx, VehiclesClient.tsx, DevicesClient.tsx, OnboardClient.tsx, SubscriptionsClient.tsx, SettingsClient.tsx
- `apps/admin-portal/styles/globals.css`
- `design/heitsi-hifi/hifi-styles.css` (token/contract baseline)
- `.planning/phases/08-react-next-js-admin-portal/`: 08-UI-SPEC.md, 08-CONTEXT.md, 08-03/04/05-SUMMARY.md
