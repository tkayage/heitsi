# Stack Research — heitsi v1.1 (Integrations + Web Portals)

**Domain:** Multi-tenant vehicle-telemetry SaaS — adding web portals + production integration wiring on a shipped Go/CDC/NATS backend
**Researched:** 2026-06-23
**Confidence:** HIGH (frontend + integration libs verified current; JT808 active-safety protocol HIGH on message IDs, MEDIUM on exact field byte layout — needs a spike against a real MC105 frame)

> **Scope discipline.** This milestone adds frontend + integration *wiring* only. The Go backend (Chi/pgx/sqlc/goose/NATS/Debezium/slog) is shipped and validated — see `.claude/CLAUDE.md`. This file recommends **only the new pieces** and the **exact seam** each one plugs into. The "What NOT to Add" section is load-bearing: it prevents re-introducing infrastructure the backend already owns.

---

## Recommended Stack

### Core Technologies (NEW for v1.1)

| Technology | Version | Purpose | Why Recommended |
|------------|---------|---------|-----------------|
| **Svelte** | 5.x (5.55+) | Reactive UI runtime for both portals | Svelte 5 is stable and the runes API (`$state`, `$derived`, `$effect`, `$props`) is now the default. Compiler-driven, no virtual DOM, tiny runtime — ideal for a solo dev maintaining two portals. Live-tracking UIs benefit from fine-grained reactivity (a moving marker updates without re-rendering the page). |
| **SvelteKit** | 2.x (2.57+) | App framework: routing, SSR, server endpoints, form actions for both portals | The SSR `hooks.server.ts` + `event.locals` + `+layout.server.ts` model is exactly the right place to terminate OIDC server-side and keep tokens off the client. One framework, two apps. |
| **Vite** | 6.x (bundled by SvelteKit 2.57) | Dev server + build | Comes with SvelteKit; no separate decision. Fast HMR for solo iteration. |
| **TypeScript** | 5.x | Type-safe portal code against BFF JSON contracts | Generate/handwrite types matching the BFF read-model JSON; catches contract drift between Go BFFs and the portals at compile time. |
| **MapLibre GL JS** | 5.x (5.24+) | WebGL vector map for live tracking + route/trip history | Free Mapbox-GL fork, no API-key lock-in, WebGL/GPU rendering handles many moving vehicle markers and dense route polylines smoothly. First-class TypeScript types, declarative JSON style spec. The right default for fleet tracking over Leaflet's canvas/DOM approach. |
| **svelte-maplibre-gl** | 0.1.x (0.1.6) | Declarative Svelte 5 wrapper for MapLibre | MIERUNE's wrapper exposes MapLibre as reactive Svelte 5 components (`<MapLibre>`, `<Marker>`, `<GeoJSONSource>`). Lets live positions flow from `$state` → marker props with no imperative `map.getSource().setData()` plumbing. Requires Svelte ≥5. **Pre-1.0 — pin the exact version**; the underlying MapLibre is stable, so worst case drop to imperative MapLibre calls. |
| **Zitadel** | latest stable (self-hosted, Docker) | OIDC Identity Provider behind the existing `Authenticator` seam | Go binary, single static process, far lighter than Keycloak's JVM (Zitadel runs comfortably where Keycloak wants ~8 GB). API-first, **native multi-tenancy ("organizations")** maps cleanly to heitsi tenants, built-in audit trail. Standard OIDC discovery + JWKS — consumed unchanged by the already-chosen `coreos/go-oidc` + `golang-jwt/jwt`. Best fit for a solo dev running multi-tenant SaaS. |

### Supporting Libraries (NEW for v1.1)

| Library | Version | Purpose | When to Use |
|---------|---------|---------|-------------|
| **maplibre tile source: Protomaps PMTiles** (self-host) or **MapTiler** (hosted free tier) | n/a | Vector basemap tiles for the maps | Start with **MapTiler hosted** (free key, zero ops) to ship portals fast; migrate to **self-hosted Protomaps PMTiles** (single file behind a CDN, no API key, no per-tile billing) when traffic/cost justifies it. Both are MapLibre-native. Decision is reversible (swap the style URL). |
| **@auth/sveltekit** (Auth.js) | latest (v1.x line) | OIDC client in SvelteKit against Zitadel | Official SvelteKit Auth.js adapter with a generic OIDC/Keycloak-style provider; handles the Authorization Code + PKCE dance, token refresh, and a signed session cookie via the `handle` hook. Lets the portal obtain a token to send to the Go BFFs as `Authorization: Bearer`. **Alternative if Auth.js feels heavy:** hand-rolled flow with **arctic** (OAuth/OIDC client) + **oslo** for a few hundred lines you fully control. |
| **github.com/coreos/go-oidc/v3** | v3 (already a planned dep) | Backend: OIDC discovery + ID-token verification | Already chosen in CLAUDE.md. v1.1 *activates* it: point at the Zitadel issuer, cache JWKS, verify tokens in the BFF `Authenticator`. **Not a new dependency — a new wiring.** |
| **github.com/golang-jwt/jwt/v5** | v5 (already planned) | Backend: parse access token, extract `tenant_id`/roles claims | Already chosen. Map Zitadel claims (org/project roles, a `tenant_id` custom claim) into the existing request context the way the header-based `Authenticator` does today. |
| **github.com/wneessen/go-mail** | v0.6.x (0.6.2) | Backend: real SMTP email Sender | Already coded behind the `Sender` seam (config-gated). v1.1 credentials it. Small dep footprint (stdlib-based), Go 1.24+ ready, modern SMTP auth. Works against any SMTP relay incl. SendGrid/Mailgun/SES SMTP endpoints. |
| **github.com/twilio/twilio-go** | v1.20.x | Backend: real SMS Sender | Official Twilio helper lib, already coded behind the `Sender` seam. v1.1 credentials it. `client.Api.CreateMessage(...)` is the whole integration. |
| **JT808 active-safety codec extension** (in-house, `services/device-gateway`) | n/a | Decode ADAS/DMS alarms + handle attachment upload | **Built fresh** in the existing gateway codec (no Go library exists). Decodes additional-info **0x64 (ADAS)** / **0x65 (DSM)** alarm blocks in the `0x0200` location report, and implements the attachment-upload server (0x9208 / 0x1210 / 0x1211 / 0x1212 / 0x9212). Feeds the existing `alert_source` seam. See dedicated section below. |

### Development Tools (NEW for v1.1)

| Tool | Purpose | Notes |
|------|---------|-------|
| **sv (SvelteKit CLI)** | Scaffold each portal (`npx sv create`) | Creates Svelte 5 + SvelteKit + Vite + TS skeleton. Run twice → `apps/admin-portal`, `apps/customer-portal` in the monorepo. |
| **pnpm** (recommended) | JS package manager for the two portals | Workspace support keeps both portals + shared types in one lockfile alongside the Go `go.work`. npm works too; pnpm is leaner for a multi-app monorepo. |
| **Zitadel docker-compose** | Local IdP for dev | Add a Zitadel + its Postgres to the existing `docker-compose.yml` so `docker compose up` brings up IdP alongside the CDC loop. Configure one project + custom `tenant_id` claim mapping. |
| **PMTiles CLI / tileserver-gl** (only if self-hosting tiles) | Build/serve vector tiles | Defer until you move off MapTiler hosted. Not needed to ship portals. |
| **Playwright** (optional) | E2E test the portals (login → map → alert ack) | Satisfies DoD "visible in the relevant frontend"; one happy-path E2E per portal is enough for solo. |

## Installation

```bash
# --- Portals (run once per app: apps/admin-portal, apps/customer-portal) ---
npx sv create apps/customer-portal          # choose: SvelteKit minimal, TypeScript
cd apps/customer-portal
pnpm add -D svelte-maplibre-gl maplibre-gl   # map + svelte wrapper
pnpm add @auth/sveltekit                     # OIDC client (or: pnpm add arctic oslo)

# maplibre-gl CSS must be imported once (e.g. in +layout.svelte):
#   import 'maplibre-gl/dist/maplibre-gl.css';

# --- Backend: activate already-planned deps (go.work / services/device-gateway) ---
go get github.com/coreos/go-oidc/v3
go get github.com/golang-jwt/jwt/v5
go get github.com/wneessen/go-mail
go get github.com/twilio/twilio-go

# --- Infra (docker-compose tags) ---
#   ghcr.io/zitadel/zitadel:latest   (+ its own postgres or reuse a DB)
#   (tiles) sign up for a free MapTiler key — no container needed initially
```

## Alternatives Considered

| Recommended | Alternative | When to Use Alternative |
|-------------|-------------|-------------------------|
| **Zitadel** (IdP) | **Keycloak** | If you need **SAML federation as an SP** (Zitadel is SAML IdP-only), or the deepest plugin/SPI ecosystem and enterprise connectors. For heitsi (OIDC-only, multi-tenant, solo ops, low RAM) Zitadel wins. Both expose standard OIDC, so `go-oidc` consumes either — the choice is operational, not code-level. |
| **MapLibre GL JS** (maps) | **Leaflet** | If you wanted the simplest possible API, no WebGL, or must support very old browsers, and your map is mostly static markers. For *live fleet tracking* with many moving markers + dense route history, MapLibre's GPU rendering is the better default. |
| **svelte-maplibre-gl** wrapper | **Raw MapLibre imperative API** | If the pre-1.0 wrapper's API churns or blocks a feature, drop to plain `new maplibregl.Map(...)` inside a Svelte `$effect`. Keep the wrapper as the default for declarative ergonomics. |
| **MapTiler hosted tiles** | **Self-hosted Protomaps PMTiles** | Switch to self-hosted when per-tile cost/traffic matters or you need zero third-party dependency. Reversible (change style/source URL). |
| **@auth/sveltekit** | **arctic + oslo (hand-rolled)** | Use arctic+oslo if you want full control of the OIDC flow in a few hundred readable lines and dislike Auth.js's abstraction/magic. Either way the *server-side* session-cookie + `event.locals` pattern is the same. |
| **go-mail** (SMTP) | **SendGrid/Mailgun HTTP API SDK** | Use a provider HTTP SDK if you need rich features (templates, event webhooks, suppression lists) beyond send. For "promote off LogSender," SMTP via go-mail is the smallest change behind the existing `Sender` seam and works against SendGrid's SMTP endpoint too. |
| **In-house JT808 active-safety codec** | **Port logic from `yezhihao/jt808-server` (Java)** | That reference server implements T/JSATL12 (Su Biao) + T/GDRTA002 (Yue Biao) active-safety + the 0x9208/0x1210/0x1211/0x1212 attachment flow — use it as a **spec reference**, not a dependency. No Go library exists; build fresh in the gateway (consistent with "build the codec fresh" decision). |

## What NOT to Add (avoid re-introducing backend capabilities)

| Avoid | Why | Use Instead |
|-------|-----|-------------|
| **A new Node/JS backend or API layer** (Express, tRPC server, Prisma, a DB in the portal) | The Go BFFs already serve tenant-isolated read-model JSON. The portals are **pure consumers**. SvelteKit `+server.ts`/load functions should call the existing BFFs, never a DB. | SvelteKit `fetch` → existing admin/customer BFF endpoints. |
| **Client-side token storage / SPA-only auth (tokens in `localStorage`)** | Leaks tokens to JS, breaks the server-side tenant-isolation model, and bypasses the BFF `Authenticator`. | Terminate OIDC **server-side** in `hooks.server.ts`; store a signed **HttpOnly** session cookie; attach the bearer to BFF calls from the SvelteKit server. |
| **A second auth system / rolling your own user store** | Zitadel + the existing `go-oidc`/`golang-jwt` seam already cover discovery, JWKS, claims. | Map Zitadel org/roles → existing `tenant_id`/role context the header `Authenticator` already expects. |
| **Mapbox GL JS** (the proprietary one) | API-key + usage billing + restrictive license; MapLibre is the free fork with the same engine. | MapLibre GL JS. |
| **Google Maps / paid SaaS map** | Per-load billing, vendor lock-in, weaker self-host story for a cost-sensitive solo SaaS. | MapLibre + MapTiler/Protomaps tiles. |
| **A new message broker / queue for AI events** | AI/ADAS alarms must flow through the **existing** database-first → CDC → NATS path like every other event. | Gateway persists the normalized AI alarm row; Debezium → NATS; existing alert consumer reads it via the `alert_source` seam. |
| **A separate microservice for OIDC/email/SMS** | These are seams already inside the gateway/notification code; new services add ops burden for a solo dev. | Credential/configure the existing `Authenticator` and `Sender` implementations. |
| **A Go JT808 "library" dependency** | None is production-grade for active-safety; PROJECT.md mandates a fresh codec. | Extend the in-house gateway codec; reference Java servers for the spec only. |
| **A new attachment-storage stack** | `aws-sdk-go-v2` (S3/R2) is already the chosen object-store SDK. | Reuse it to persist ADAS/DMS attachment files received over the attachment-upload channel. |

## JT/T 808 / JT/T 1078 Active-Safety (ADAS+DMS) Ingestion Detail

This is the most domain-specific addition and the one with real protocol risk. It wires the deferred `alert_source` seam.

**Two parts:**

1. **Alarm flagging inside the normal location report (`0x0200`).** The active-safety standards add **additional-information items** to the standard location report:
   - **Additional-info ID `0x64`** → **ADAS alarm** (e.g. forward-collision, lane-departure). Alarm "type code" is `{peripheral-id}{module-alarm-type}`, e.g. forward-collision ≈ `6401`.
   - **Additional-info ID `0x65`** → **DSM/DMS alarm** (driver monitoring: fatigue, phone use, smoking, distraction).
   - These blocks carry an **alarm ID, flag/serialization, alarm/event type, level, speed, altitude, lat/long, time**, and an **attachment-count** indicating media (image/video) will follow.
   - Video **channel `0x64` = ADAS module**, **channel `0x65` = DSM module** (JT1078 channel numbering).

2. **Attachment (media) upload — a separate flow:**
   - Platform sends **`0x9208` — alarm-attachment-upload command**, carrying the **attachment server IP/port + an alarm identifier**. The device opens a **separate connection to that attachment server** (distinct from its main JT808 session/port) to upload media.
   - Device → **`0x1210` alarm-attachment-info** (lists the files for this alarm), **`0x1211` file-info** (per-file metadata), file data, then **`0x1212` file-upload-complete**; platform replies **`0x9212` file-upload-complete response** (with retransmit requests for missing fragments).

**Standards:** **T/JSATL12 ("Su Biao", on JT/T 808-2013)** and **T/GDRTA002 ("Yue Biao", on JT/T 808-2019)** are the regional active-safety profiles that define the 0x64/0x65 items and the attachment flow on top of base JT/T 808 + JT/T 1078. **The MC105's exact profile (Su vs Yue vs vendor variant) and byte layout must be confirmed against a real captured frame** — treat the byte offsets as MEDIUM confidence until a golden ADAS/DMS frame is decoded (mirror the v1.0 codec-validation approach that used real MC105 golden frames).

**Integration into the existing pipeline (no new infra):**
- Extend the **gateway codec** to parse 0x64/0x65 additional-info → normalized **AI/ADAS alarm rows** (the AI tables are already present, emission was deferred).
- Stand up an **attachment-upload listener** in the gateway (or a dedicated port) to handle 0x9208-triggered uploads; persist media via the existing **`aws-sdk-go-v2` S3/R2** SDK; store attachment metadata rows.
- The normalized alarm row flows **database-first → Debezium → NATS** like all telemetry; the **existing alert consumer** picks it up through the **`alert_source` seam** (ALR-06 carryover). Idempotency via the existing `event_id` dedupe.
- **Open decision to settle first (per MEMORY):** the authoritative AI-event source — direct device additional-info vs an upstream aggregator — must be fixed before wiring. Default recommendation: **device additional-info 0x64/0x65 + attachment upload**, since the MC105 emits it natively.

## Stack Patterns by Variant

**If you want to ship portals fastest:**
- Use **MapTiler hosted tiles** + **@auth/sveltekit** with Zitadel.
- Because both are zero-ops; you defer self-hosting tiles and avoid hand-rolling OAuth.

**If cost/lock-in or air-gap matters later:**
- Self-host **Protomaps PMTiles** behind a CDN and keep MapLibre style local.
- Because there's no per-tile billing and no third-party key; the swap is just a source URL.

**If Auth.js abstraction frustrates you:**
- Replace it with **arctic + oslo** for an explicit Authorization-Code-+-PKCE flow you fully own.
- Because a few hundred readable lines beat debugging a framework you don't control — and the server-side cookie/`event.locals` pattern is identical.

**If the active-safety byte layout fights you:**
- Run a **codec-validation spike** against a real MC105 ADAS/DMS golden frame before building consumers.
- Because v1.0 proved real-frame validation de-risks the codec; the active-safety profile (Su/Yue/vendor) is the open variable.

## Version Compatibility

| Package A | Compatible With | Notes |
|-----------|-----------------|-------|
| Svelte 5.55+ | SvelteKit 2.57+, Vite 6 | Runes are default; `sv create` wires all three. |
| svelte-maplibre-gl 0.1.6 | Svelte ≥5.0, maplibre-gl 5.x | Pre-1.0 wrapper — pin exact version; underlying MapLibre is stable. |
| maplibre-gl 5.24 | Modern WebGL browsers | TypeScript types shipped; WebGPU in progress (not required). |
| @auth/sveltekit (v1.x) | SvelteKit 2.x, any OIDC IdP incl. Zitadel/Keycloak | Generic OIDC/Keycloak provider; server-side `handle` hook. |
| Zitadel (latest) | OIDC discovery → coreos/go-oidc v3 + golang-jwt/jwt v5 | Standard `/.well-known/openid-configuration` + JWKS; map org/roles + custom `tenant_id` claim. Needs its own Postgres. |
| go-mail 0.6.2 | Go 1.24+ | Stdlib-based SMTP; works vs SendGrid/SES/Mailgun SMTP endpoints. |
| twilio-go 1.20 | Go modules | `client.Api.CreateMessage`; env-based creds fit the config-gated `Sender`. |
| go-oidc v3 + golang-jwt v5 | Go 1.25/1.26 backend (already in tree) | Already chosen in CLAUDE.md; v1.1 only activates/wires them. |

## Confidence Assessment

| Area | Confidence | Notes |
|------|------------|-------|
| Svelte 5 / SvelteKit 2 / Vite versions | HIGH | Verified current (Svelte 5.55, SvelteKit 2.57, May 2026). |
| MapLibre GL JS 5.24 + svelte-maplibre-gl 0.1.6 | HIGH (wrapper MEDIUM long-term) | Versions verified; wrapper is pre-1.0 so pin + have imperative fallback. |
| Zitadel vs Keycloak choice | HIGH | Zitadel = Go/low-RAM/multi-tenant-native; both standard OIDC so backend seam unchanged. |
| SvelteKit server-side OIDC pattern | HIGH | `hooks.server.ts` + signed HttpOnly cookie + `event.locals` is the established 2026 pattern; @auth/sveltekit and arctic+oslo both fit. |
| go-mail 0.6.2 / twilio-go 1.20 | HIGH | Current; both already coded behind `Sender`. |
| JT808 active-safety message IDs (0x64/0x65/0x9208/0x1210-12/0x9212) | HIGH | Confirmed across protocol refs + the yezhihao reference server. |
| JT808 active-safety exact byte layout for MC105 | MEDIUM | Su vs Yue vs vendor variant unconfirmed; validate against a real ADAS/DMS golden frame before building consumers. |

## Sources

- [Svelte 5 is alive (svelte.dev)](https://svelte.dev/blog/svelte-5-is-alive) + [Introducing runes](https://svelte.dev/blog/runes) — Svelte 5 stable + runes API. HIGH
- [sveltejs/kit releases](https://github.com/sveltejs/kit/releases) + SvelteKit tutorial 2026 — SvelteKit 2.57 / Svelte 5.55 currency. HIGH
- [maplibre-gl npm](https://www.npmjs.com/package/maplibre-gl) + [maplibre-gl-js releases](https://github.com/maplibre/maplibre-gl-js/releases) — MapLibre 5.24. HIGH
- [MIERUNE/svelte-maplibre-gl](https://github.com/MIERUNE/svelte-maplibre-gl) + [npm](https://www.npmjs.com/package/svelte-maplibre-gl) — wrapper 0.1.6, requires Svelte ≥5. HIGH
- [Mapbox vs Leaflet vs MapLibre 2026 (PkgPulse)](https://www.pkgpulse.com/guides/mapbox-vs-leaflet-vs-maplibre-interactive-maps-2026) + [MapLibre vs Leaflet (Jawg)](https://blog.jawg.io/maplibre-gl-vs-leaflet-choosing-the-right-tool-for-your-interactive-map/) — MapLibre default for dynamic data. HIGH
- [Keycloak vs Zitadel (Skycloak)](https://skycloak.io/blog/keycloak-vs-zitadel-comparison/) + [Zitadel vs Keycloak (zitadel.com)](https://zitadel.com/blog/zitadel-vs-keycloak) — Zitadel Go/low-RAM/multi-tenant, SAML-IdP-only caveat. HIGH
- [@auth/sveltekit Keycloak provider (Auth.js)](https://authjs.dev/getting-started/providers/keycloak) + [tushar10sh/sveltekit-oidc](https://github.com/tushar10sh/sveltekit-oidc) — server-side OIDC + cookie session pattern. HIGH
- [Self-hosted mapping / PMTiles (ogbe.net)](https://ogbe.net/blog/self-hosted-maps) + [Protomaps](https://protomaps.com/about) — tile-source options. HIGH
- [wneessen/go-mail releases](https://github.com/wneessen/go-mail/releases) — go-mail 0.6.2. HIGH
- [twilio/twilio-go](https://github.com/twilio/twilio-go) — twilio-go 1.20, send-SMS snippet. HIGH
- [yezhihao/jt808-server](https://github.com/yezhihao/jt808-server) — T/JSATL12 (Su) + T/GDRTA002 (Yue) active-safety + 0x9208/0x1210/0x1211/0x1212 reference. HIGH (reference-only)
- [flespi JT808 protocol](https://flespi.com/protocols/jt808) + [部标主动安全 ADAS+DMS docking (CSDN)](https://blog.csdn.net/qq_17486399/article/details/142590731) — 0x64 ADAS / 0x65 DSM channels + alarm-type encoding (`6401`), attachment flow. MEDIUM (byte layout to verify vs MC105 frame)
- [JT/T 808-2019 English standard (chinesestandard)](https://www.chinesestandard.us/products/jtt808-2019) — base standard reference. HIGH

---
*Stack research for: heitsi v1.1 — web portals + integration wiring on a shipped Go/CDC/NATS telemetry backend*
*Researched: 2026-06-23*
