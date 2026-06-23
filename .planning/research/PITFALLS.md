# Pitfalls Research — Milestone v1.1 (Integrations + Web Portals)

**Domain:** Adding SvelteKit admin + customer portals, real OIDC/IdP, real email/SMS, and AI/ADAS alarm ingestion on top of a shipped multi-tenant Go telemetry backend (database-first gateway → Debezium CDC → NATS JetStream → idempotent consumers → FORCE-RLS Postgres read models → RBAC'd BFFs)
**Researched:** 2026-06-23
**Confidence:** HIGH for the two hard invariants (tenant isolation via FORCE-RLS + `WithTenant`/`SET LOCAL`, and database-first/CDC) — these are settled product constraints in CLAUDE.md/PROJECT.md and the failure modes are well-documented. MEDIUM for OIDC/Keycloak claim-mapping and live-map transport specifics (depends on chosen IdP version and frontend map lib, to be pinned during the relevant phase).

> Scope note: this is a **subsequent milestone**. The v1.0 backend is shipped and integration-verified. The danger in v1.1 is **regression of two already-working invariants** by adding a new SSR frontend and a new write path:
> 1. **Tenant isolation** — today enforced by `WithTenant` (`SET LOCAL app.tenant_id`) + FORCE RLS on read models, with `tenant_id` derived from a validated identity. A new SSR layer and a real IdP introduce three fresh ways to leak: SSR shared state, server-side fetch that bypasses the per-request tenant binding, and a forgeable/ mis-mapped `tenant_id` claim.
> 2. **Database-first / CDC** — today nothing reaches the read models except via gateway tables → Debezium → NATS → consumers. The new **admin write path** is the first place a developer can be tempted to `UPDATE` a read model directly and silently break durability + decoupling.
>
> Pitfalls are ordered by blast radius. The Critical ones below are the constraint-breakers — treat them as phase gates, not nice-to-haves.

---

## Critical Pitfalls

### Pitfall 1: SSR shared/module-level state leaks one tenant's data to another

**What goes wrong:**
In SvelteKit, anything you put at **module scope** (a top-level `let`, a writable store imported into a `.server.ts`, a cached client, a "current user/tenant" singleton) is created **once per server process and shared across every concurrent request**. The server is long-lived and stateless-per-request only if you keep it that way. If tenant A's request writes `currentTenant`/auth/data into module scope and tenant B's request reads it, B sees A's fleet, positions, and alerts. With multi-tenant telemetry this is the worst possible failure: cross-customer location data exposure.

**Why it happens:**
Developers coming from client-side Svelte (where each browser tab is isolated) reuse the same store/singleton patterns on the server. It also "works" in single-user dev testing and only manifests under concurrency. A cached DB client or a memoized fetch wrapper that closes over a `tenant_id` is an especially subtle variant.

**How to avoid:**
- Keep **all** request-scoped state in `event.locals` (set in `hooks.server.ts` from the validated session) — never in a module-level variable or store.
- Return data from `load` functions; never `store.set(...)` server-side and never cache per-tenant query results in module scope.
- Derive `tenant_id` once per request in `hooks.server.ts` and thread it through `locals`; pass it explicitly into every BFF call. Forbid a "global current tenant".
- Lint/grep rule for the SSR codebase: no mutable top-level bindings in `*.server.ts` except true constants and stateless clients.

**Warning signs:**
Intermittent "wrong customer's vehicles" reports that can't be reproduced single-user; bugs that only appear under load or when two sessions hit the same pod; any `export let tenant` / `let currentUser` at module top level in a server file.

**Phase to address:** Customer-portal + admin-portal SSR foundation phase (the first SvelteKit phase). Make "no module-scoped request state; tenant only via `locals`" a success criterion with a concurrency test.

---

### Pitfall 2: SSR server-side fetch bypasses the per-request RLS tenant binding

**What goes wrong:**
The backend's tenant isolation depends on **every read happening inside a transaction/connection where `SET LOCAL app.tenant_id` was set to the caller's tenant** (the `WithTenant` seam + FORCE RLS). When the SvelteKit server `load` function calls the BFF (or, worse, talks to Postgres directly for SSR), it's easy to issue the query on a connection that never ran `WithTenant`, or to call the BFF without forwarding the authenticated identity. Result: either the query runs with no `app.tenant_id` (RLS returns zero rows → mysterious empty dashboards, "fixed" by someone disabling RLS) **or** it runs as a privileged/service identity that sees all tenants → cross-tenant leak rendered server-side into HTML.

**Why it happens:**
SSR makes the frontend a *second* backend caller. The original isolation invariant assumed callers are the three BFFs; nobody re-checked it for "BFF called by an SSR server that holds a service credential." Server-to-server calls also tempt developers to use a single shared service token instead of the user's session.

**How to avoid:**
- SSR `load` must call the BFF **as the logged-in user**, forwarding the session/access token — not a god-mode service token. The BFF then runs `WithTenant` from the validated claim exactly as it does for any client.
- Do **not** let the SvelteKit server query Postgres directly for tenant data. Keep the read path = SSR → BFF → `WithTenant` → RLS. (Direct DB from SSR re-creates the tenant-binding problem outside the audited seam.)
- Treat "BFF returns rows without a tenant context having been set" as a hard error (fail closed), never as "return all rows".
- Add an integration test: SSR request for tenant A, assert the rendered payload contains zero tenant-B IDs.

**Warning signs:**
Empty dashboards that get "fixed" by relaxing RLS; a service/admin token stored in SvelteKit env and used for normal customer page loads; BFF endpoints that work when called by the SSR server but were never re-tested for tenant scoping under that caller.

**Phase to address:** SvelteKit portal foundation phase (define the SSR→BFF auth-forwarding contract) — verified again in the OIDC phase once real tokens flow.

---

### Pitfall 3: `tenant_id` taken from a forgeable client value or a mis-mapped IdP claim

**What goes wrong:**
With the header-based `Authenticator` (v1.0 dev seam), `tenant_id` may currently arrive in a header/cookie the client can set. If that pattern survives into production — or if the new OIDC mapping reads `tenant_id` from a place the user controls (a query param, a JWT claim the user can self-assert, an unsigned cookie) — a customer can switch tenants by editing one value and read another fleet's data. A subtler version: the IdP **does** carry the org, but the BFF maps the *wrong* claim (e.g. `preferred_username`, or a group name that isn't unique) to `tenant_id`, so two customers collide onto one tenant.

**Why it happens:**
The dev `Authenticator` deliberately trusted a header to move fast in v1.0. Promoting it to OIDC is a claim-mapping task that's easy to do loosely ("just read `tenant` from the token"). Keycloak/Zitadel emit many claims; picking a non-authoritative or non-unique one is a common mistake.

**How to avoid:**
- `tenant_id` must come **only** from a server-validated, signed token claim that the IdP controls — never from a raw header, query param, or client-writable cookie in production.
- Define one authoritative claim: in Keycloak prefer the **Organizations** feature (Keycloak 25+) so org id is minted into the token via an organization/client-scope mapper; map *that* org id → internal `tenant_id` via a lookup table, not by trusting a free-text group name.
- Validate the token (signature via JWKS, `iss`, `aud`, `exp`) **before** extracting any claim; reject tokens whose org/tenant claim has no mapping (fail closed).
- Keep the `Authenticator` interface, but the production impl ignores any inbound `tenant_id` header entirely.

**Warning signs:**
A request can change `tenant_id` by editing a header/cookie and still succeeds; the BFF reads `tenant_id` before signature verification; two real customers share a tenant row; tests pass a `tenant_id` header directly instead of a real token.

**Phase to address:** OIDC/IdP wiring phase (claim-mapping is the core of it). Acceptance test: forging/altering the tenant claim is rejected; a tenant claim with no internal mapping is rejected.

---

### Pitfall 4: Admin write path bypasses the database-first/CDC invariant

**What goes wrong:**
The admin portal needs to *create/edit* customers, fleets, vehicles, devices, subscriptions — the platform's first real write surface. The tempting shortcut is to have the admin BFF `INSERT/UPDATE` the **read-model** tables directly (they're right there and already shaped for display). That silently breaks the core invariant: read models are supposed to be **derived state**, fed only by gateway tables → Debezium → NATS → idempotent consumers. A direct write to a read model is not captured by CDC, isn't replayable, isn't idempotent, and will be **overwritten or duplicated** the next time a consumer projects the authoritative source — producing data that flickers, diverges between services, or vanishes on replay.

**Why it happens:**
v1.0 was read-only on the customer side (one command route aside), so the write path was never designed. The CDC indirection feels like ceremony when "it's just an admin form." The read model is the most convenient table to write because it already matches the UI.

**How to avoid:**
- Decide the authoritative write target **before** building admin forms: writes go to a **source-of-truth/aggregate table** (or an `outbox_event` per the chosen CDC subject-mapping option), and the read models are projected from CDC exactly like telemetry. Admin BFF never writes a read-model table directly.
- If a write genuinely must be synchronous for UX (e.g. "device created" must show immediately), still write the authoritative row + outbox event in one tx and let the projector update the read model; optionally read-your-write from the authoritative table, not by hand-patching the projection.
- Make the rule explicit and greppable: read-model schemas are owned by consumers; the only writers are the projection consumers. Admin BFF has no write grants on read-model tables.

**Warning signs:**
Admin BFF holds `INSERT/UPDATE` grants on read-model tables; an admin edit appears instantly then reverts after a consumer runs; the same entity differs between two services; a CDC replay erases admin changes; new admin tables with no corresponding Debezium capture.

**Phase to address:** Admin-portal write-path phase. Gate: prove an admin create flows source-table → CDC → NATS → consumer → read model (same spine as telemetry), and that the admin BFF has no direct write grant on any read model.

---

### Pitfall 5: Write policies missing `WITH CHECK` — cross-tenant writes succeed silently

**What goes wrong:**
Today's read models are protected by RLS `USING` predicates keyed on `app.tenant_id` — which governs which rows are **visible/affected on read/update/delete**. But `USING` does **not** validate the contents of a **new** row on `INSERT` (or the post-image of an `UPDATE`). That's the job of `WITH CHECK`. When the admin write path starts inserting/updating, a policy that has only `USING` and no `WITH CHECK` will happily let a request **insert a row stamped with a different `tenant_id`** than the caller's — a cross-tenant write that RLS was supposed to prevent. (For `ALL`/`UPDATE` policies, Postgres reuses `USING` as `WITH CHECK` only if you didn't specify one; for an `INSERT` policy with no `WITH CHECK`, there is effectively no write guard.) Compounding risk: if the admin BFF connects as the **table owner**, RLS is bypassed entirely unless the table has `FORCE ROW LEVEL SECURITY`.

**Why it happens:**
v1.0 read models were read-only, so write-side RLS (`WITH CHECK`) was never exercised — the gap is invisible until the first write phase. `USING`-only policies look complete and pass read tests.

**How to avoid:**
- Every write-capable RLS policy on tenant tables needs an explicit `WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid)` in addition to `USING`.
- Keep `FORCE ROW LEVEL SECURITY` on (the project already uses FORCE on read models) and ensure the admin BFF's DB role is **not** a bypassing superuser/owner without FORCE.
- Set `tenant_id` on inserted rows from the server-side tenant context, not from the request body — and let `WITH CHECK` be the backstop that rejects a mismatch.
- Test: as tenant A, attempt to INSERT and UPDATE a row carrying tenant B's `tenant_id`; both must be rejected by the database, not just the app layer.

**Warning signs:**
RLS policies on writable tables that specify only `USING`; an INSERT with a foreign `tenant_id` succeeds; the admin role can write rows it can't read; a migration adds a writable table without a `WITH CHECK` policy.

**Phase to address:** Admin-portal write-path phase, alongside Pitfall 4 (same migrations). Verification is a deliberate cross-tenant write attempt that the DB rejects.

---

## Moderate Pitfalls

### Pitfall 6: OIDC token handling — storage, CSRF, session fixation, JWKS rotation

**What goes wrong:**
Common, well-known web-auth mistakes, each of which is a real foothold in a multi-tenant product: storing access/refresh tokens in `localStorage` (XSS-exfiltratable); not rotating the session id on login (session fixation); skipping CSRF protection on the admin write actions; or caching JWKS forever so that when the IdP rotates signing keys, either valid tokens are rejected (outage) or — if you "fix" it by skipping verification — forged tokens are accepted.

**How to avoid:**
- Tokens in **httpOnly, Secure, SameSite** cookies, never `localStorage`; session validated server-side in `hooks.server.ts`.
- Rotate the session identifier on successful login; bind session to the validated identity.
- Rely on SvelteKit's built-in origin/CSRF check for form actions, and verify it covers every state-changing admin endpoint (custom JSON POSTs included).
- Cache JWKS but refresh on an unknown `kid`; always verify `iss`/`aud`/`exp`. Never disable verification to make rotation "work."

**Warning signs:** Tokens visible in browser storage/devtools; login doesn't change the session cookie; admin POSTs accepted from a foreign origin; a key rotation causes a login outage or, conversely, expired/forged tokens still pass.

**Phase to address:** OIDC/IdP wiring phase.

---

### Pitfall 7: Keycloak/Zitadel multi-tenant realm/org modeling chosen wrong

**What goes wrong:**
Picking **realm-per-tenant** by reflex gives hard isolation but degrades at scale (hundreds of realms = perf + duplicated users + config drift, and every new customer needs realm provisioning) — a poor fit for a solo-operated SaaS. Picking a single realm but modeling tenants only as free-text **groups** makes the tenant claim non-authoritative and easy to mis-map (see Pitfall 3).

**How to avoid:**
- Default to a **single realm with the Organizations feature** (Keycloak 25+) — org id is minted into the token and maps cleanly to `tenant_id`; one realm to operate. Reserve realm-per-tenant for customers that contractually need hard config/admin isolation.
- Map IdP roles → the existing RBAC roles explicitly; don't invent a parallel role model in the portal.

**Warning signs:** A provisioning step that creates a realm per signup; tenant identity carried as an editable group name; role checks in the portal that don't correspond to backend RBAC roles.

**Phase to address:** OIDC/IdP wiring phase (model decision up front, before wiring claims).

---

### Pitfall 8: Live map serves stale locations and churns markers

**What goes wrong:**
Two distinct failures. (a) **Staleness presented as live:** a device that went offline 20 minutes ago still shows a confident marker at its last point with no "last seen 20m ago" indication — operators trust a ghost position. (b) **Marker churn / perf:** re-creating all markers on every position update, or rendering thousands of SVG/Canvas markers (Leaflet bottlenecks above a few hundred features, struggles at 10k+), causing jank and battery/CPU burn; naive polling of every vehicle every second multiplies the load.

**How to avoid:**
- Always render a **freshness indicator** (age of last fix) and visually distinguish live vs stale vs offline; never imply a stale point is current. Source freshness from `last_seen`/heartbeat, consistent with the backend's online/offline derivation.
- **Update marker positions in place**, don't recreate; use viewport-bounded rendering and clustering; for large fleets prefer a WebGL map (MapLibre) over SVG/Canvas Leaflet.
- Choose transport deliberately: **SSE** fits one-way server→client position pushes and avoids per-second polling storms; plain polling is acceptable only at low vehicle counts / low refresh. Whatever the transport, it must still flow through the tenant-scoped BFF (don't open a raw cross-tenant stream).

**Warning signs:** Offline vehicles shown as live; map jank/high CPU as fleet size grows; network tab shows N requests/sec scaling with vehicle count; markers flicker on each update.

**Phase to address:** Customer-portal live-tracking phase. Pick the transport + map lib here; staleness indicator is a success criterion.

---

### Pitfall 9: AI/ADAS-DMS alarm ingestion — attachment coupling and alarm-type mis-mapping

**What goes wrong:**
The deferred `alert_source` seam (ALR-06 carryover) is being wired to a real AI/ADAS-DMS event source. Two specific traps: (a) **attachment-upload coupling** — ADAS/DMS alarms typically reference a media attachment (snapshot/clip) uploaded separately (JT/T 1078 attachment flow). If the alarm event is only emitted *after* the attachment finishes uploading, a failed/slow upload drops or delays a safety alarm; if it's emitted before and the attachment never arrives, you get dangling alarms. (b) **Alarm-type mis-mapping** — ADAS vs DMS alarm-type codes (forward-collision, lane-departure vs fatigue/distraction/phone-use) are easy to swap or collapse, surfacing the wrong alert to the operator. Open decision noted in memory: the AI-event *source* itself isn't settled yet.

**How to avoid:**
- **Settle the AI-event source first** (resolve the open decision) before wiring — don't build the mapping against an unconfirmed source.
- Decouple alarm from attachment: persist and emit the alarm event immediately (database-first, as with all telemetry), with the attachment as an **eventually-linked** artifact keyed by alarm id; the alarm's value doesn't depend on the media arriving. Reconcile late/failed attachments separately.
- Maintain an explicit, tested mapping table from device alarm-type codes → internal alarm types; unit-test each ADAS/DMS code; treat unknown codes as a logged "unknown alarm" rather than silently mapping to a default.
- Keep consumers idempotent (re-delivered alarm = one alert) consistent with the existing pipeline.

**Warning signs:** Safety alarms delayed until a clip uploads; alarms with permanently missing attachments; operators reporting the wrong alarm label; an unmapped alarm code silently becoming a generic/overspeed alert.

**Phase to address:** AI/ADAS ingestion phase (gated on settling the AI-event source decision first).

---

### Pitfall 10: Real email/SMS rollout — secret leakage, no rate limiting, deliverability

**What goes wrong:**
Promoting off the `LogSender` default to SMTP/SendGrid + Twilio introduces: (a) **secret leakage** — provider API keys committed to the repo, baked into images, or exposed to the SvelteKit client bundle; (b) **no rate limiting** — a noisy alert condition (e.g. a flapping device) or a compromised tenant fans out thousands of emails/SMS, burning spend and the sender reputation, and SMS cost is real money per message; (c) **deliverability** — sending from an unauthenticated domain (no SPF/DKIM/DMARC) lands transactional mail in spam, so customers miss SOS/overspeed alerts.

**How to avoid:**
- Keep all provider credentials in env/secret store only (the project mandates env-based config); never in client-visible SvelteKit env (`PUBLIC_*`), never in the repo or image. Use scoped/least-privilege API keys; plan rotation.
- The notification service already has dedup + volume limits (v1.0) — make sure the **real** sender path enforces per-tenant send caps and respects subscription entitlements before calling the provider; return/handle provider 429s with backoff.
- Authenticate the sending domain: SPF + DKIM + DMARC DNS records (providers auto-handle SPF/DKIM on domain verification; DMARC is your own DNS record). Verify the domain before go-live.

**Warning signs:** API key in git history or in a `PUBLIC_*` var; a single device generating a flood of messages; transactional mail landing in spam; no backoff on provider 429s; SMS spend spiking.

**Phase to address:** Real email/SMS provider phase. Wire into the existing dedup/volume-limit and subscription-entitlement seams rather than around them.

---

## Technical Debt Patterns

| Shortcut | Immediate Benefit | Long-term Cost | When Acceptable |
|----------|-------------------|----------------|-----------------|
| Admin BFF writes directly to read-model tables | No outbox/projector to build; form ships fast | Breaks database-first/CDC; data flickers, diverges, vanishes on replay; un-replayable | **Never** — violates a hard product invariant |
| SSR server uses a god-mode service token to call BFFs | Pages "just work", no token-forwarding plumbing | Tenant binding bypassed; cross-tenant leak risk; isolation no longer enforced at the audited seam | **Never** for tenant data |
| `tenant_id` from a header/query/cookie in prod | Matches the v1.0 dev `Authenticator`; trivial | Forgeable → trivial cross-tenant read | Dev/test only, behind a flag never enabled in prod |
| RLS write policy with `USING` only (no `WITH CHECK`) | Read tests pass; less to write | Cross-tenant INSERT/UPDATE succeeds silently | **Never** on writable tenant tables |
| Module-scoped store/singleton for "current tenant/user" in SSR | Familiar Svelte pattern; convenient | Shared across requests → data leak under load | **Never** in server files |
| Poll every vehicle every second | Simplest live map | Request storms, marker churn, jank at scale | Tiny fleets / low refresh, with a migration plan to SSE |
| Emit AI alarm only after attachment upload completes | One tidy "complete" event | Safety alarms dropped/delayed on upload failure | Never for safety-critical alarms; decouple instead |

## Integration Gotchas

| Integration | Common Mistake | Correct Approach |
|-------------|----------------|------------------|
| Keycloak/Zitadel (OIDC) | Realm-per-tenant by reflex; tenant as free-text group | Single realm + Organizations; map authoritative org-id claim → `tenant_id` via lookup; validate token before reading claims |
| SvelteKit SSR → BFF | Call BFF with a service token / query DB directly | Forward the user's session token; BFF runs `WithTenant`; SSR never touches Postgres for tenant data |
| Postgres RLS (write path) | `USING`-only policy; owner role bypasses RLS | Explicit `WITH CHECK`; keep `FORCE ROW LEVEL SECURITY`; non-owner DB role for admin BFF |
| SendGrid/SMTP | Send from unauthenticated domain; key in client/repo | SPF+DKIM+DMARC on the domain; keys in secret store; scoped keys |
| Twilio (SMS) | No per-tenant cap; cost runaway on flapping device | Per-tenant send caps + subscription gating before provider call; handle 429 backoff |
| AI/ADAS-DMS source | Couple alarm emission to attachment upload; swap ADAS/DMS codes | Emit alarm immediately, link attachment later; explicit tested code→type map; unknown codes logged not defaulted |
| Debezium/CDC (new admin entities) | Add admin tables with no capture; write read models directly | New authoritative tables captured by Debezium; read models projected by consumers only |

## Performance Traps

| Trap | Symptoms | Prevention | When It Breaks |
|------|----------|------------|----------------|
| Recreate all markers per update | Map jank, flicker, high CPU | Update marker positions in place; viewport cull | Hundreds of vehicles |
| SVG/Canvas markers for large fleets | Render bottleneck, dropped frames | WebGL map (MapLibre) + clustering | ~Hundreds (Leaflet), 10k+ definitely |
| Per-second polling of all vehicles | N requests/sec scaling with fleet | SSE one-way push; coalesce updates | Grows linearly with fleet size |
| Unbounded alert fan-out (email/SMS) | Spend spike, provider 429s, spam-flagging | Per-tenant rate caps + dedup (existing seam) | A single flapping device |
| SSR rendering full fleet on every nav | Slow page loads, BFF load | Paginate/scope server loads; cache nothing per-tenant in module scope | As fleets and concurrent operators grow |

## Security Mistakes

| Mistake | Risk | Prevention |
|---------|------|------------|
| `tenant_id` from a forgeable client value | Cross-tenant data read | Tenant only from validated signed claim, server-side |
| Module-scoped request state in SSR | Cross-tenant leak under concurrency | All request state in `event.locals` |
| SSR service token sees all tenants | Server-rendered cross-tenant HTML | Forward user token; BFF runs `WithTenant`; fail closed on missing tenant context |
| Write RLS policy without `WITH CHECK` | Cross-tenant INSERT/UPDATE | Explicit `WITH CHECK`; FORCE RLS; non-owner role |
| Tokens in `localStorage` | XSS token theft | httpOnly Secure SameSite cookies |
| No session rotation on login | Session fixation | Rotate session id on auth |
| Provider keys in client bundle/repo | Secret exfiltration, abuse | Secret store; never `PUBLIC_*`; scoped keys; rotation |
| JWKS cached forever / verification skipped to "fix" rotation | Outage or forged-token acceptance | Cache + refresh on unknown `kid`; always verify sig/iss/aud/exp |

## UX Pitfalls

| Pitfall | User Impact | Better Approach |
|---------|-------------|-----------------|
| Stale position shown as live | Operator dispatches to a ghost location | Freshness indicator (age of last fix); distinct live/stale/offline states |
| Empty dashboard from silent RLS-zero-rows | "The product is broken" / data assumed lost | Fail closed with a clear error when tenant context is missing, not silent empties |
| Wrong alarm label from code mis-map | Operator misjudges a safety event | Tested alarm-type mapping; surface unknown codes explicitly |
| Admin edit reverts after a consumer runs | "My changes don't save" | Write authoritative source + project via CDC; read-your-write from source |
| Missed SOS/overspeed email in spam | Safety alert never seen | Authenticate sending domain (SPF/DKIM/DMARC) |

## "Looks Done But Isn't" Checklist

- [ ] **SSR portal:** Often missing — concurrency-safe tenant scoping; verify with a two-tenant concurrent request test that no module-scoped state leaks.
- [ ] **SSR → BFF auth:** Often missing — user-token forwarding (not a service token); verify tenant A's page render contains zero tenant-B IDs.
- [ ] **OIDC claim mapping:** Often missing — rejection of forged/unmapped tenant claims; verify altering the tenant claim fails closed.
- [ ] **Admin write path:** Often missing — CDC capture of new writes; verify an admin create flows source→Debezium→NATS→consumer→read model (no direct read-model write grant).
- [ ] **RLS on writes:** Often missing — `WITH CHECK` on writable tables; verify a cross-tenant INSERT/UPDATE is rejected by the DB.
- [ ] **Live map:** Often missing — staleness/freshness indicator; verify an offline device is visually distinct from a live one.
- [ ] **Email/SMS:** Often missing — domain auth (SPF/DKIM/DMARC) + per-tenant rate caps; verify deliverability and that a flapping device can't fan out.
- [ ] **AI/ADAS:** Often missing — alarm emitted independent of attachment; verify a failed attachment upload does not drop the alarm.

## Recovery Strategies

| Pitfall | Recovery Cost | Recovery Steps |
|---------|---------------|----------------|
| SSR shared-state leak shipped | MEDIUM | Audit all `*.server.ts` for module-scoped state; move to `locals`; add concurrency test; rotate any exposed sessions; assess disclosure |
| SSR used god-mode token | MEDIUM | Replace with user-token forwarding; revoke the service token; re-verify tenant scoping; review access logs for cross-tenant reads |
| Forgeable `tenant_id` in prod | HIGH | Switch to validated-claim mapping immediately; invalidate sessions; audit for cross-tenant access during exposure window |
| Direct read-model writes shipped | HIGH | Stop direct writes; introduce authoritative source + outbox/projector; backfill/reconcile read models from authoritative state; re-run CDC |
| Missing `WITH CHECK` exploited | HIGH | Add `WITH CHECK`; audit affected tables for mis-stamped `tenant_id` rows; correct or quarantine; notify if cross-tenant data written |
| Email/SMS key leaked | MEDIUM | Rotate key immediately; audit provider logs for abuse; move to secret store; add send caps |
| Alarm coupled to attachment | LOW | Decouple emission from upload; reprocess recent alarms; reconcile attachments asynchronously |

## Pitfall-to-Phase Mapping

| Pitfall | Prevention Phase | Verification |
|---------|------------------|--------------|
| 1. SSR shared-state leak | SvelteKit portal foundation | Two-tenant concurrent request test shows no cross-tenant data |
| 2. SSR fetch bypasses RLS binding | SvelteKit portal foundation (→ re-verified in OIDC phase) | Tenant-A render contains zero tenant-B IDs; missing tenant context fails closed |
| 3. Forgeable/mis-mapped `tenant_id` | OIDC/IdP wiring | Forged/unmapped tenant claim rejected |
| 4. Admin write bypasses database-first/CDC | Admin-portal write-path | Admin create traced source→CDC→NATS→consumer→read model; no read-model write grant |
| 5. Missing `WITH CHECK` on writes | Admin-portal write-path (same migrations) | DB rejects cross-tenant INSERT/UPDATE |
| 6. OIDC token storage/CSRF/fixation/JWKS | OIDC/IdP wiring | Tokens in httpOnly cookies; session rotates; key rotation handled |
| 7. Keycloak realm/org modeling | OIDC/IdP wiring | Single realm + Organizations; org-id→tenant_id map; roles→RBAC |
| 8. Stale locations / marker churn | Customer-portal live-tracking | Freshness indicator present; in-place marker updates; transport chosen |
| 9. AI/ADAS coupling + mis-map | AI/ADAS ingestion (gated on settling source) | Alarm survives failed attachment; alarm-type map unit-tested |
| 10. Email/SMS secrets/rate/deliverability | Real email/SMS provider | Domain authenticated; per-tenant caps; keys in secret store |

## Sources

- [SvelteKit State management docs](https://svelte.dev/docs/kit/state-management) — module-level/store state is shared on the server; use `event.locals`. HIGH
- [Avoid shared state on the server in SvelteKit (Goplani)](https://blog.aakashgoplani.in/avoid-shared-state-on-the-server-in-sveltekit) / [DEV mirror](https://dev.to/aakashgoplani/avoid-shared-state-on-the-server-in-sveltekit-be-extra-cautious-when-using-stores-in-ssr-mode-2b99) — SSR singleton store leaks one user's data to another. HIGH
- [Sharing a global variable across requests is unsafe in SSR (kit #4339)](https://github.com/sveltejs/kit/discussions/4339) — confirms cross-request leak mechanism. HIGH
- [PostgreSQL Row Security Policies docs](https://www.postgresql.org/docs/current/ddl-rowsecurity.html) + [CREATE POLICY](https://www.postgresql.org/docs/current/sql-createpolicy.html) — `USING` vs `WITH CHECK`; INSERT needs `WITH CHECK`; FORCE RLS for owners. HIGH
- [AWS: Multi-tenant data isolation with PostgreSQL RLS](https://aws.amazon.com/blogs/database/multi-tenant-data-isolation-with-postgresql-row-level-security/) — tenant RLS pattern + write-side checks. HIGH
- [Phase Two: Multi-tenancy options in Keycloak](https://phasetwo.io/blog/multi-tenancy-options-keycloak/) + [Skycloak: Organizations feature](https://skycloak.io/blog/multitenancy-in-keycloak-using-the-organizations-feature/) — realm-per-tenant vs single-realm/Organizations; org id in token via mappers. MEDIUM
- [MapLibre: optimising performance for large datasets](https://maplibre.org/maplibre-gl-js/docs/guides/large-data/) + [Optimizing Leaflet with many markers](https://medium.com/@silvajohnny777/optimizing-leaflet-performance-with-a-large-number-of-markers-0dea18c2ec99) — SVG/Canvas vs WebGL thresholds; clustering/viewport culling. MEDIUM
- [SendGrid SPF/DKIM/DMARC + deliverability guide (Twilio)](https://support.sendgrid.com/hc/en-us/articles/17404397687323-Twilio-SendGrid-Support-Deliverability-Guide) — domain auth for transactional mail. MEDIUM
- [API rate limiting best practices (Zuplo 2026)](https://zuplo.com/learning-center/10-best-practices-for-api-rate-limiting-in-2026) + [GitGuardian API key security](https://blog.gitguardian.com/api-key-security-7/) — per-tenant limits, 429 handling, secret storage/rotation. MEDIUM
- heitsi `.claude/CLAUDE.md` + `.planning/PROJECT.md` — database-first/CDC invariant, FORCE-RLS read models, `WithTenant`/`SET LOCAL app.tenant_id`, pluggable `Authenticator`/`Sender`/`alert_source` seams, deferred AI-event source decision. HIGH (project ground truth)

---
*Pitfalls research for: heitsi v1.1 — portals + OIDC + admin writes + integrations on a multi-tenant RLS/CDC telematics backend*
*Researched: 2026-06-23*
