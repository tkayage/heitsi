# Project Research Summary

**Project:** heitsi — Vehicle Telemetry SaaS Platform
**Domain:** Multi-tenant fleet-telematics SaaS — v1.1 "Integrations + Web Portals" (SvelteKit portals + OIDC + AI/ADAS ingestion + real notifications on a shipped Go/CDC/NATS backend)
**Researched:** 2026-06-23
**Confidence:** HIGH

> **STACK OVERRIDE (2026-06-23, post-research):** the web portals are built in **React / Next.js
> App Router**, not SvelteKit. The research below was written assuming SvelteKit — read every
> "SvelteKit" reference as "React (Next.js App Router)". The findings still hold: the security
> model is identical (server-side OIDC session, BFF as the authoritative tenant boundary,
> per-request context with no module-scoped/global server state). The SSR tenant-leak pitfalls
> map 1:1 from SvelteKit `*.server.ts` to Next.js server components / route handlers. Bonus: the
> imported Hi-Fi Prototype is already React, so its components port directly (no Svelte rewrite).
> The MapLibre wrapper changes from `svelte-maplibre-gl` to a React binding (`react-map-gl` or
> direct `maplibre-gl`). Alternative if preferred: a Vite React SPA with a thin OIDC frontend
> server (shifts SSR criteria to "SPA holds no service token; all tenant scoping at the BFF").

## Executive Summary

v1.1 is a **subsequent-milestone integration study, not a greenfield build.** The v1.0 telemetry spine is shipped and end-to-end verified: device → database-first gateway → Debezium CDC → NATS JetStream → idempotent tenant-aware consumers → FORCE-RLS read models → three RBAC'd BFFs. Every one of the four v1.1 capabilities (real OIDC, admin management, AI/ADAS ingestion, real email/SMS) was deliberately built as a **dormant seam** in v1.0 — a pluggable `Authenticator`, the `alert_source` column + reserved `telemetry.ai_event.created` subject + `device_ai_event` table, and a config-gated `Sender` (go-mail/twilio-go already coded). The research converges on one theme: **v1.1 activates seams and adds two SvelteKit frontends; it does not redesign the spine, and it must not re-introduce infrastructure the backend already owns** (no new broker, no Node API layer, no second auth system, no JT1078 media path).

The single genuinely new architectural surface is the **admin WRITE path.** Today the backend is read-only except one command-write route; the admin portal's reason to exist is CRUD over customers/fleets/vehicles/devices/users/subscriptions. The settled answer: writes go to **`gateway.*` reference tables** (tenant-scoped, NOT read models) inside one `WithTenant` transaction, following the existing `CreateCommand` template, with `tenant_id` passed explicitly as a sqlc param; subscription assignment additionally writes an `outbox_event` so CDC propagates it to `read_model.tenant_subscription`. The portals are two SvelteKit 2 + Svelte 5 SSR apps (admin-portal → admin-bff, customer-portal → customer-bff) with MapLibre GL for live tracking; the customer portal is almost entirely buildable on v1.0 reads plus **one** new batch endpoint `GET /vehicles/locations` (per-`:id` polling won't scale a live map).

The dominant risk is **regression of two already-working invariants** — tenant isolation and database-first/CDC — introduced by the new SSR layer and the new write path. The four highest-blast-radius pitfalls are all cross-tenant-leak or invariant-break vectors: (1) module-scoped state in SvelteKit `*.server.ts` (process-wide singleton → cross-tenant leak), (2) SSR fetching the BFF with a god-mode service token instead of forwarding the user's session, (3) `tenant_id` taken from a forgeable header/claim rather than a JWKS-verified token, and (4) the admin write path writing read models directly (un-replayable, races CDC) or shipping write RLS policies without `WITH CHECK`. The Go BFF must remain the authoritative tenant boundary — derive `tenant_id` only from the verified JWT, never from a portal-set header. The other notable risk is **protocol/product uncertainty in AI/ADAS**: the AI-event *source* is an open decision (per project memory) and the active-safety byte layout is MEDIUM confidence — both resolved by a golden-frame spike against a real MC105 ADAS/DMS frame before wiring, mirroring the v1.0 codec-validation approach. AI/ADAS in v1.1 ingests *alarm metadata* over JT808 only; the attachment/media path is deferred v2.0 video.

## Key Findings

### Recommended Stack

v1.1 adds **frontend + integration wiring only**; the Go backend (Chi/pgx/sqlc/goose/NATS/Debezium/slog) is shipped and frozen. New pieces are two SvelteKit apps, an OIDC IdP, a map stack, and the activation (credentialing) of already-coded backend seams. The "What NOT to Add" discipline is load-bearing — it prevents re-introducing a broker, a Node backend, client-side token storage, or a JT1078 media stack the platform either already has or has explicitly deferred. See `.planning/research/STACK.md`.

**Core technologies (NEW for v1.1):**
- **Svelte 5.55+ / SvelteKit 2.57+ / Vite 6**: two SSR portals — `hooks.server.ts` + `event.locals` is exactly where OIDC terminates server-side and tokens stay off the client. (HIGH)
- **MapLibre GL JS 5.24 + svelte-maplibre-gl 0.1.6**: WebGL vector map for live tracking + route history; WebGL handles many moving markers where Leaflet's SVG/Canvas bottlenecks. Pin the pre-1.0 wrapper; imperative MapLibre is the fallback. (HIGH; wrapper MEDIUM long-term)
- **Zitadel (self-hosted, Docker)**: OIDC IdP behind the existing `Authenticator` seam — Go binary, low-RAM, native multi-tenancy ("organizations") maps cleanly to tenants; standard OIDC discovery consumed unchanged by the already-chosen `coreos/go-oidc` + `golang-jwt/jwt`. (HIGH; Keycloak is the equal-footing alternative — both are standard OIDC, so the backend seam is unchanged either way)
- **@auth/sveltekit (Auth.js)** (or hand-rolled **arctic + oslo**): OIDC relying-party flow in SvelteKit; either way the server-side HttpOnly-cookie + `event.locals` pattern is identical. (HIGH)
- **go-mail 0.6.2 + twilio-go 1.20**: real SMTP + SMS behind the existing config-gated `Sender` — **credentials + config only, not new code.** (HIGH)
- **In-house JT808 active-safety codec extension**: decode 0x64 (ADAS) / 0x65 (DSM) additional-info blocks in the `0x0200` location report; no Go library exists, build fresh in the gateway, reference `yezhihao/jt808-server` (Su/Yue profiles) as spec only. (message IDs HIGH; byte layout MEDIUM — spike required)

**Already-planned backend deps that v1.1 only *activates* (not new):** `coreos/go-oidc/v3`, `golang-jwt/jwt/v5`, `aws-sdk-go-v2` (S3/R2, for later attachment reuse).

### Expected Features

The hard, novel work is **admin management = WRITES** (the current BFFs almost entirely lack them). The customer portal is mostly READS on existing v1.0 APIs. See `.planning/research/FEATURES.md`.

**Must have (table stakes, v1.1 launch):**
- **Real OIDC auth** (both portals + backend JWT verify + claim→tenant mapping) — blocks ALL portal work, plan first
- **Customer portal core reads:** live map (needs **NEW-READ** `GET /vehicles/locations` batch endpoint), route replay, trip history, alert inbox + ack, device health, entitlements — all on existing v1.0 reads
- **Admin portal core writes:** tenant CRUD (root of everything), device CRUD + serial-bind (the link that makes a real MC105 appear on the map), vehicle CRUD, plan assignment, user/role management — all **NEW-WRITE**
- **Real email/SMS delivery** — credentials/config + verification (code exists)
- **AI/ADAS ingestion** — *if* the source decision is settled in time; else defer the wiring (alert inbox already covers the frontend)

**Should have (competitive differentiators, v1.x after validation):**
- Geofences + enter/exit alerts — highest-value differentiator but a full new write+consumer+UI slice; **defer past v1.1** given the write-API backlog already loaded
- Operator-wide fleet-health dashboard (devices online / alert volume / ingestion lag) — ties directly to the stated success metric; NEW-READ aggregates
- Live-ish map updates via SSE — only if polling (5–15s) proves insufficient

**Defer (v2.0+):**
- Live/recorded video (JT1078 media path) — most complex subsystem, explicitly out of scope
- Flutter mobile app — responsive web covers v1.1
- Billing/payment checkout — plan **assignment** only in v1.1, no money movement
- Custom role / permission-matrix editor — ship a fixed role set (operator/tenant-admin/viewer)
- Reports/CSV export, analytics, ELD/compliance, shareable tracking links

### Architecture Approach

The pipeline and three BFFs already exist; the job is to attach four capabilities at their pre-built seams while preserving every invariant. Two SSR SvelteKit apps sit at the edge as OIDC relying parties (HttpOnly session cookie), forwarding the access token as `Authorization: Bearer` to their respective Go BFF; the BFF's new `OIDCAuthenticator` drops into the existing `Authenticator` interface and verifies the JWT (go-oidc discovery + cached JWKS), extracting `tenant_id`/`role` claims with **zero change** to `TenantContext`, `RequireRole`, `WithTenant`, or any handler. See `.planning/research/ARCHITECTURE.md`.

**Major components:**
1. **SvelteKit admin portal (`apps/admin-portal`)** — operator CRUD UI; OIDC relying party; calls admin-bff; writes via CSRF-checked form actions
2. **SvelteKit customer portal (`apps/customer-portal`)** — tenant read UI (map/trips/alerts/health/entitlements) + alert-ack; calls customer-bff
3. **`OIDCAuthenticator` (✎MOD `api/auth.go`)** — JWKS-verified JWT → `tenant_id`/`role`; replaces `HeaderAuthenticator` in deployed BFFs (header kept for tests/dev)
4. **Admin write path (★NEW `manage/` pkg + `api/manage_handler.go`)** — generalizes `CreateCommand`; writes `gateway.*` reference tables in one `WithTenant` tx; mounts **only** under `RouteSetAdmin`; subscription assignment also writes an `outbox_event`
5. **OIDC IdP (★NEW, Zitadel/Keycloak in `infrastructure/`)** — mints `tenant_id` + `role` claims; map `sub` → `gateway.users`
6. **AI/ADAS ingestion (✎MOD gateway ingest + alert consumer)** — emit `device_ai_event` + reserved `telemetry.ai_event.created` subject; alert consumer binds it via the `alert_source='ai'` seam
7. **Real notification Senders (✎MOD)** — LogSender → SMTP/SendGrid + Twilio behind the existing `Sender`

### Critical Pitfalls

All four Critical pitfalls are invariant-regression / cross-tenant-leak vectors introduced by the new SSR + write surfaces. They are phase gates, not nice-to-haves. See `.planning/research/PITFALLS.md`.

1. **SSR module-scoped state leaks tenant data** — a top-level `let`/store/cached client in a `*.server.ts` is one process-wide singleton shared across all concurrent requests → tenant B sees tenant A's fleet. **Avoid:** keep all request state in `event.locals` set from the validated session in `hooks.server.ts`; lint/grep for mutable top-level bindings in server files; verify with a two-tenant concurrent-request test.
2. **SSR fetch bypasses the per-request RLS tenant binding** — SSR `load` calling the BFF with a god-mode service token (or querying Postgres directly) → either silent empty dashboards or cross-tenant HTML. **Avoid:** SSR always forwards the logged-in user's token; never query Postgres directly for tenant data; fail closed when tenant context is missing.
3. **`tenant_id` from a forgeable value or mis-mapped claim** — surviving the v1.0 header seam into prod, or mapping a non-authoritative/non-unique IdP claim, lets a customer switch tenants. **Avoid:** derive `tenant_id` ONLY from a JWKS-verified signed claim (validate sig/iss/aud/exp first); map an authoritative org-id → internal `tenant_id` via lookup; reject unmapped claims (fail closed). The Go BFF, not the portal, is the trust boundary.
4. **Admin write path breaks database-first / missing `WITH CHECK`** — writing read models directly (un-replayable, races CDC, vanishes on replay), or shipping write RLS policies with only `USING` (no `WITH CHECK` → cross-tenant INSERT succeeds silently). **Avoid:** write to `gateway.*` source tables, never read models; every writable tenant table gets explicit `WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid)` + narrow grants + FORCE RLS; set `tenant_id` from server context, not request body.

**Moderate (phase-scoped):** OIDC token storage/CSRF/JWKS rotation; IdP realm/org modeling (single realm + Organizations, not realm-per-tenant); live-map staleness + marker churn (freshness indicator + in-place updates + WebGL); AI/ADAS attachment coupling + alarm-type mis-mapping; email/SMS secret leakage + rate caps + SPF/DKIM/DMARC deliverability.

## Implications for Roadmap

Research converges on a **hard-dependency build order**: OIDC unblocks both portals (so it goes first); the admin write-path API must precede the admin portal UI; the two portals parallelize once auth lands; AI/ADAS and real notifications are independent parallel tracks; verification debt closes last.

### Phase 1: OIDC / IdP wiring
**Rationale:** OIDC blocks ALL portal work — no real session, no portal. It also fixes the highest-severity security pitfall (forgeable `tenant_id`). Must come first.
**Delivers:** Self-hosted IdP (Zitadel rec.) in `infrastructure/`; `tenant_id`+`role` claim mappers; `sub`→`gateway.users` migration; `OIDCAuthenticator` dropped into the existing `Authenticator` interface; decommission `HeaderAuthenticator` in deployed BFFs.
**Addresses:** Real OIDC login, role-gated UI, logout/refresh (table stakes).
**Uses:** Zitadel, coreos/go-oidc, golang-jwt/jwt (activate already-planned deps).
**Avoids:** Pitfall 3 (forgeable/mis-mapped claim), Pitfall 6 (token storage/JWKS rotation), Pitfall 7 (realm/org modeling).

### Phase 2: Admin WRITE-path API
**Rationale:** The single genuinely new backend surface and the largest lift; the admin portal UI has nothing to call without it. Must precede the admin portal.
**Delivers:** `manage/` Go pkg + `api/manage_handler.go` generalizing `CreateCommand`; tenant/fleet/vehicle/device/user/subscription CRUD writing `gateway.*` in one `WithTenant` tx with explicit `tenant_id`; subscription assignment writes an `outbox_event`; new narrow `heitsi_app` write grants on reference tables; `WITH CHECK` policies on writable tables.
**Addresses:** Admin tenant/device/vehicle CRUD, plan assignment, user/role management (NEW-WRITE).
**Implements:** Architecture Pattern 2 (command-write template generalized).
**Avoids:** Pitfall 4 (database-first break + missing `WITH CHECK`).

### Phase 3: SvelteKit admin portal
**Rationale:** Depends on Phase 1 (login) and Phase 2 (write endpoints to call).
**Delivers:** `apps/admin-portal` SSR app over the new write endpoints; CSRF-checked form actions; operator list/search views (NEW-READ admin endpoints, operator-scoped).
**Uses:** Svelte 5 / SvelteKit 2 / adapter-node.
**Avoids:** Pitfall 1 (module-scoped state), Pitfall 2 (SSR token forwarding), Pitfall 4 (no direct read-model writes from the UI).

### Phase 4: SvelteKit customer portal
**Rationale:** Depends on Phase 1 only — **parallelizable with Phase 3** once auth lands. Almost entirely on v1.0 reads.
**Delivers:** `apps/customer-portal` SSR app: live map (+ the one NEW-READ `GET /vehicles/locations` batch endpoint), route replay, trip history, alert inbox + ack, device health, entitlements.
**Uses:** MapLibre GL + svelte-maplibre-gl; MapTiler hosted tiles initially.
**Avoids:** Pitfall 1/2 (same SSR foundation), Pitfall 8 (stale-location/marker-churn — freshness indicator + in-place updates + WebGL + 5–15s polling).

### Phase 5: AI/ADAS ingestion
**Rationale:** Independent of the portals; **parallelizable after a golden-frame spike**. Activates the dormant `alert_source` seam. Gated on settling the open AI-event-source decision (per memory).
**Delivers:** Spike a real MC105 ADAS/DMS frame to settle source + byte layout; wire `normalize.go` to emit `device_ai_event` + `telemetry.ai_event.created`; add the alert consumer subject binding + `EvaluateAIEvent`; AI alerts surface in the existing inbox via `alert_source='ai'`. **No JT1078 attachment/media path** (nullable `media_ref` placeholder for v2.0).
**Addresses:** AI/ADAS-DMS alarm ingestion (ALR-06 carryover).
**Avoids:** Pitfall 9 (attachment coupling — emit alarm immediately; alarm-type code→type map unit-tested, unknowns logged not defaulted), Anti-Pattern 3 (building JT1078 to "complete" AI).

### Phase 6: Real notification providers
**Rationale:** Independent, config-gated; **parallelizable** with the portal/AI tracks. Credentials + config + verification, not new code.
**Delivers:** SMTP/SendGrid + Twilio behind the existing `Sender`; wire into the existing dedup/volume-limit + subscription-entitlement seams; SPF/DKIM/DMARC domain auth; per-tenant send caps; secrets in env/secret store.
**Addresses:** Real email/SMS delivery (table stakes).
**Avoids:** Pitfall 10 (secret leakage, no rate limiting, deliverability).

### Phase 7: Verification debt
**Rationale:** Carryover, not architectural; close last.
**Delivers:** Phase-02 retroactive `VERIFICATION.md`; Phase-03 disk-gated live WAL cap-breach test (needs ≥8 GiB free disk).

### Phase Ordering Rationale

- **Hard deps:** OIDC (1) before portals (3,4) — portals need real login. Admin write-path (2) before admin portal (3) — UI needs endpoints. AI spike before wiring `normalize.go` (5).
- **Parallelism:** (3) and (4) parallelize after (1). (5) and (6) are independent tracks parallelizable with the portal work (5 only after its spike).
- **Pitfall grouping:** the two SSR-foundation pitfalls (1,2) are established once in the first portal phase and re-verified in the OIDC phase; the two write-path pitfalls (4,5) share Phase 2's migrations.
- **Scope guard:** Geofences and the fleet-health dashboard are real new work and are explicitly deferred past v1.1 given the write-API backlog already loaded.

### Research Flags

Phases likely needing deeper research / a spike during planning:
- **Phase 1 (OIDC):** MEDIUM-confidence claim mapping — the authoritative org→`tenant_id` mapping and Zitadel/Keycloak organization modeling need pinning against the chosen IdP version. Run `--research-phase`.
- **Phase 5 (AI/ADAS):** the AI-event *source* is an OPEN product decision (per memory) and the active-safety byte layout is MEDIUM confidence. **Front-load a golden-frame spike** against a real MC105 ADAS/DMS frame before any wiring. Run `--research-phase`.

Phases with standard patterns (skip research-phase):
- **Phase 2 (admin write-path):** the `CreateCommand` template + RLS `WITH CHECK` + outbox pattern are all established in-tree.
- **Phase 3 / 4 (portals):** SvelteKit SSR + OIDC-cookie + BFF-fetch pattern is well-documented 2026 practice; MapLibre is stable.
- **Phase 6 (notifications):** providers already coded behind `Sender`; credentials/config only.

## Confidence Assessment

| Area | Confidence | Notes |
|------|------------|-------|
| Stack | HIGH | Frontend + integration libs verified current (Svelte 5.55, SvelteKit 2.57, MapLibre 5.24, go-mail 0.6.2, twilio-go 1.20). Wrapper svelte-maplibre-gl is pre-1.0 (pin + imperative fallback). JT808 active-safety message IDs HIGH; byte layout MEDIUM. |
| Features | MEDIUM-HIGH | Domain feature landscape HIGH; per-feature backend-gap mapping HIGH from v1.0 artifacts; auth/map implementation specifics MEDIUM. |
| Architecture | HIGH | Grounded in the v1.0 codebase (`api/`, `migrations/`, `alert/`, `ingest/`, `cmd/*-bff`); seams confirmed present; write-path answer is concrete. |
| Pitfalls | HIGH | The two hard invariants (FORCE-RLS + `WithTenant`, database-first/CDC) are settled constraints with well-documented failure modes. OIDC claim-mapping + live-map transport specifics MEDIUM (pinned per-phase). |

**Overall confidence:** HIGH

### Gaps to Address

- **AI-event source (OPEN product decision, per memory):** whether AI/ADAS arrives as JT808 alarm-bit extensions on existing messages or a distinct ADAS-DMS message type. **Handle:** settle via a golden-frame spike against a real MC105 ADAS/DMS frame at the start of Phase 5, before wiring `normalize.go`. Determines the parser branch, not the architecture.
- **Active-safety byte layout (MEDIUM):** Su (T/JSATL12) vs Yue (T/GDRTA002) vs vendor variant for the MC105 is unconfirmed. **Handle:** same Phase 5 spike; treat byte offsets as MEDIUM until a real frame is decoded.
- **OIDC claim mapping (MEDIUM):** authoritative org→`tenant_id` mapping + Zitadel/Keycloak organization modeling. **Handle:** pin during Phase 1 planning; acceptance test rejects forged/unmapped tenant claims.
- **Batch latest-location endpoint:** `GET /vehicles/locations` is a confirmed NEW-READ the live map depends on. **Handle:** scope it inside Phase 4; confirm whether the entitlements API already returns live usage counts or needs them added.
- **IdP final choice (Zitadel vs Keycloak):** operational, not code-level — both are standard OIDC. **Handle:** decide in Phase 1; backend seam is unchanged either way.

## Sources

### Primary (HIGH confidence)
- heitsi v1.0 codebase (ground truth) — `services/device-gateway/api/{auth,routes,command_handler}.go`, `alert/detector.go`, `ingest/{normalize,outbox}.go`, `migrations/00002,00004,00013`, `packages/shared-config/tenant_tx.go`, `cmd/*-bff` — seams, write template, reserved AI subject, RLS/`WithTenant`.
- `.planning/PROJECT.md` + `.claude/CLAUDE.md` — database-first/CDC invariant, FORCE-RLS, multi-tenancy, deferrals, pluggable seams.
- heitsi MEMORY — globally-unique serial → tenant resolution; AI-event source open decision.
- Svelte 5 / SvelteKit releases, MapLibre GL / svelte-maplibre-gl, Zitadel vs Keycloak comparisons, go-mail / twilio-go releases, PostgreSQL RLS (`USING` vs `WITH CHECK`, FORCE RLS), SvelteKit state-management docs (module-state SSR leak).

### Secondary (MEDIUM confidence)
- SvelteKit + Keycloak/OIDC server-side session walkthroughs (phasetwo.io, authjs.dev, tushar10sh/sveltekit-oidc).
- Fleet-telematics portal feature norms (Samsara, Motive, Geotab, Wialon, Fleetio); multi-tenant RBAC patterns (WorkOS, EnterpriseReady).
- Keycloak/Zitadel Organizations multi-tenancy; MapLibre/Leaflet large-dataset perf; SendGrid SPF/DKIM/DMARC + API rate-limiting best practices.

### Tertiary (LOW confidence — needs validation)
- JT808 active-safety byte layout (0x64 ADAS / 0x65 DSM, 0x9208/0x1210-12/0x9212 attachment flow) via `yezhihao/jt808-server` (Su/Yue profiles), flespi, CSDN docking notes — reference-only; **validate against a real MC105 frame** in the Phase 5 spike.

---
*Research completed: 2026-06-23*
*Ready for roadmap: yes*
