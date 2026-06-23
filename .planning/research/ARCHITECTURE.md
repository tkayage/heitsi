# Architecture Research

**Domain:** Multi-tenant telemetry SaaS — v1.1 "Integrations + Web Portals" (SvelteKit portals + OIDC + AI ingestion on a shipped database-first Go pipeline)
**Researched:** 2026-06-23
**Confidence:** HIGH (grounded in the v1.0 codebase: `services/device-gateway/api`, `migrations/`, `alert/`, `ingest/`, `cmd/*-bff`)

> This is a **subsequent-milestone** integration study. The pipeline and the three BFFs already exist and are verified. The job here is to identify *where the four new v1.1 capabilities attach* and *which invariants must be preserved* — not to redesign the spine. The single real architectural gap is the **admin WRITE path** (the backend is read-only today except one command route); that is answered concretely below.

---

## Standard Architecture

### System Overview (v1.1 — new components marked ★NEW, modified ✎MOD)

```
┌──────────────────────────────────────────────────────────────────────────┐
│                          BROWSER (operator / customer)                     │
│   ★NEW SvelteKit admin portal        ★NEW SvelteKit customer portal        │
│        (apps/admin-portal)                (apps/customer-portal)            │
│              │  HttpOnly session cookie (OIDC code flow, SSR)               │
└──────────────┼─────────────────────────────────────────────────────────────┘
               │  fetch() from SvelteKit server (load/actions) → Go BFF
               │  Authorization: Bearer <access_token>   (replaces X-Tenant-ID seam)
┌──────────────▼─────────────────────────────────────────────────────────────┐
│                       Go BFF layer  (cmd/{admin,customer,mobile}-bff)        │
│   shared `api` package, RouteSet-scoped, runs as heitsi_app (non-owner)     │
│   ✎MOD Authenticator: HeaderAuthenticator → ★NEW OIDCAuthenticator          │
│        (go-oidc discovery + JWKS verify → tenant_id/role claims)            │
│   TenantContext ─► RequireRole ─► handler ─► WithTenant(SET LOCAL) ─► RLS    │
│                                                  │                          │
│   READS  ────────────────────────────────────────┼──► read_model.* (FORCE   │
│                                                  │     RLS)                  │
│   WRITES ✎MOD admin command-write (exists)        │                          │
│         ★NEW admin management writes ───────────► │──► gateway.* reference   │
│              (customer/fleet/vehicle/device/      │     tables + outbox      │
│               user/subscription)  one WithTenant tx                         │
└──────────────┬───────────────────────────────────┬──────────────────────────┘
               │                                     │
   ┌───────────▼──────────┐              ┌──────────▼───────────────┐
   │  read_model schema    │              │  gateway schema           │
   │  (FORCE RLS, app role) │◄────CDC──────│  reference + event + raw  │
   └───────────▲──────────┘   Debezium    │  + outbox_event           │
               │              → NATS JS    └──────────▲───────────────┘
   ┌───────────┴──────────────────────────────────────┴───────────┐
   │  Processing consumers (tracking / alert / device-health /     │
   │  notification)  — idempotent, tenant-aware                    │
   │   ✎MOD alert: ★NEW 'ai' alert_source binding (subject         │
   │        telemetry.ai_event.created → AI detector method)       │
   │   ✎MOD notification: LogSender → ★NEW SMTP/SendGrid + Twilio   │
   └───────────▲───────────────────────────────────────────────────┘
               │  HEITSI_EVENTS stream (telemetry.*.created)
┌──────────────┴──────────────────────────────────────────────────────────────┐
│  Device Gateway (TCP, JT808/JT1078) — persist raw + normalized in one tx     │
│   ✎MOD ingest/normalize: emit device_ai_event + telemetry.ai_event.created   │
│        (the deferred AI emission; subject is ALREADY reserved in outbox.go)   │
└──────────────────────────────────────────────────────────────────────────────┘
            ▲ Device → Gateway DB → Debezium → NATS → consumers → read models

   ★NEW External: OIDC IdP (Keycloak or Zitadel), SMTP/SendGrid, Twilio
```

### Component Responsibilities

| Component | Responsibility | Implementation / status |
|-----------|----------------|-------------------------|
| ★NEW SvelteKit admin portal (`apps/admin-portal`) | Operator UI: CRUD customers/fleets/vehicles/devices, assign subscriptions, manage users, issue commands | SvelteKit **SSR (adapter-node)**; OIDC relying party; calls **admin-bff** |
| ★NEW SvelteKit customer portal (`apps/customer-portal`) | Tenant UI: live map, route/trip history, alerts + ack, device health, entitlements | SvelteKit SSR; OIDC relying party; calls **customer-bff** (read + ack only) |
| ✎MOD admin-bff (`cmd/admin-bff`) | Read models + **command write** today; gains **management write endpoints** | Go/Chi, `api.RouteSetAdmin`, `heitsi_app` role |
| ✎MOD `api` package | Add admin write handlers + `OIDCAuthenticator`; reuse `WithTenant`/`RequireRole` | One shared package, RouteSet-gated |
| ★NEW OIDC IdP | User auth, issue JWT access tokens carrying `tenant_id` + `role` claims | **Keycloak** (recommended) or Zitadel, self-hosted in `infrastructure/` |
| ✎MOD alert consumer | Add `'ai'` alert_source: bind `telemetry.ai_event.created`, AI detector method | seam already present (schema default `'telemetry'`, migration 00013) |
| ✎MOD gateway ingest | Emit `device_ai_event` rows + the **already-reserved** `telemetry.ai_event.created` subject | `ingest/normalize.go` (deferred), `ingest/outbox.go` (subject reserved) |
| ✎MOD notification `Sender` | LogSender → real SMTP/SendGrid + Twilio | pluggable `Sender` seam already exists |

---

## Recommended Project Structure

```
apps/                              # ★NEW — was empty (.gitkeep) in v1.0
├── admin-portal/                  # SvelteKit, adapter-node, SSR
│   ├── src/
│   │   ├── hooks.server.ts        # OIDC handle() hook: session cookie → locals
│   │   ├── lib/server/
│   │   │   ├── oidc.ts            # code-flow exchange + token refresh
│   │   │   └── bff.ts             # typed fetch wrapper → admin-bff (Bearer)
│   │   ├── routes/
│   │   │   ├── +layout.server.ts  # gate: require session, expose claims
│   │   │   ├── auth/callback/     # OIDC redirect handler
│   │   │   ├── customers/         # +page.server.ts load + form actions (writes)
│   │   │   ├── fleets/ vehicles/ devices/ users/ subscriptions/
│   │   └── app.d.ts               # locals.session typing
│   └── svelte.config.js
└── customer-portal/               # SvelteKit, SSR — read + alert-ack only
    └── src/ … (map, trips, alerts, health, entitlements)

services/device-gateway/
├── api/
│   ├── auth.go                    # ✎ add OIDCAuthenticator (same interface)
│   ├── routes.go                  # ✎ add mountManageWriteRoutes (admin only)
│   ├── manage_handler.go          # ★NEW admin write handlers (customer/fleet/…)
│   └── manage_handler_test.go     # ★NEW
├── manage/                        # ★NEW domain pkg: write services + sqlc queries
│   └── service.go                 # CreateCustomer/Fleet/Vehicle/Device, AssignSub, User CRUD
├── alert/
│   └── detector.go                # ✎ add EvaluateAIEvent (alert_source='ai')
├── ingest/
│   ├── normalize.go               # ✎ emit device_ai_event (remove deferral)
│   └── outbox.go                  # subjectAIEvent already defined — wire it
├── notification/                  # ✎ SMTPSender / TwilioSender behind Sender
└── migrations/
    ├── 00019_manage_audit.sql     # ★NEW optional: created_by/updated_by, audit
    └── 00020_users_oidc_subject.sql # ★NEW map IdP 'sub' → gateway.users

infrastructure/
├── keycloak/                      # ★NEW realm export, compose service
└── docker/                        # ✎ add keycloak + portals to compose
```

### Structure Rationale

- **`apps/admin-portal` + `apps/customer-portal` as two SvelteKit apps, not one:** they have disjoint audiences, route sets, and BFFs (admin-bff vs customer-bff). Two thin apps keep the RouteSet split honest at the network edge and let admin ship CSRF-protected write forms without leaking write affordances into the customer bundle. They are **not** added to `go.work` (that is Go-only); they are independent Node packages built/served via `adapter-node` and added to docker compose.
- **New `manage/` Go package (sibling of `alert/`, `tracking/`):** mirrors the existing per-domain package convention so admin writes get their own sqlc queries + service, tested in isolation — instead of bloating `api/`.
- **Write handlers live in `api/manage_handler.go` but only mount under `RouteSetAdmin`:** preserves the existing "admin is the only set with a write route" guarantee (`TestRouteSetMounts`), exactly like `mountCommandRoutes`.

---

## Architectural Patterns

### Pattern 1: OIDC at the SvelteKit edge, JWT verification at the Go BFF (single source of truth)

**What:** The SvelteKit server is the OIDC **relying party** (authorization-code/confidential flow): it runs the redirect dance, stores tokens in an **HttpOnly, Secure, SameSite=Lax cookie**, and exposes claims via `event.locals` for SSR. On every call to the Go BFF it forwards the **access token as `Authorization: Bearer`**. The Go BFF's new `OIDCAuthenticator` (coreos/go-oidc discovery + cached JWKS, golang-jwt v5) **verifies the token and extracts `tenant_id` + `role` claims** — replacing the `X-Tenant-ID`/`X-Role` header read with no change to `TenantContext`, `RequireRole`, `WithTenant`, or any handler.

**When to use:** Always in v1.1. The seam was designed for exactly this drop-in (`api/auth.go`: "a future OIDCAuthenticator implements the SAME interface so it drops in WITHOUT touching TenantContext, RequireRole, or any handler").

**Trade-offs:** The Go BFF remains the authoritative tenant-isolation boundary (defence in depth: SvelteKit could be bypassed, the BFF cannot). Cost: the SvelteKit layer handles token refresh; the Go side fetches/caches JWKS. Do **not** trust the SvelteKit layer to assert tenant_id — the BFF must derive it from the verified JWT, never from a header the portal sets.

**Example:**
```go
// api/auth.go — new, same interface as HeaderAuthenticator
type OIDCAuthenticator struct{ verifier *oidc.IDTokenVerifier } // JWKS-backed
func (a OIDCAuthenticator) Authenticate(r *http.Request) (uuid.UUID, string, bool) {
    tok := bearer(r) ; idt, err := a.verifier.Verify(r.Context(), tok)
    if err != nil { return uuid.Nil, "", false }
    var c struct{ TenantID string `json:"tenant_id"`; Role string `json:"role"` }
    _ = idt.Claims(&c)
    id, err := uuid.Parse(c.TenantID)
    if err != nil { return uuid.Nil, "", false }
    return id, c.Role, true
}
```
```ts
// hooks.server.ts — SvelteKit relying party
export const handle = async ({ event, resolve }) => {
  const sess = await readSessionCookie(event); // {access_token, claims, exp}
  if (sess && !expired(sess)) event.locals.session = sess;
  return resolve(event);
};
```

### Pattern 2: Admin WRITE path = the "command-write template" generalized (THE answer to the main gap)

**What:** The backend is read-model-only **except** `CreateCommand` — and that handler is the exact template for all admin management writes. Management entities (`gateway.customers / fleets / vehicles / devices / users`, plus the subscription source) live in the **`gateway` schema reference tables**, which use **`tenant_id` scoping only, NO RLS** (per CLAUDE.md: "Gateway raw tables: tenant_id scoping only — system-internal, single trusted writer"). So admin writes:

1. Mount **only under `RouteSetAdmin`**, `RequireRole("admin")` (like `mountCommandRoutes`).
2. Run inside **one `WithTenant(ctx, pool, tenantID, fn)` transaction** — `SET LOCAL app.tenant_id` is set even when writing gateway tables, so the **same tenant context flows everywhere** and any future RLS backstop is honoured.
3. **Pass `tenant_id` explicitly as a sqlc query parameter** on every INSERT/UPDATE/DELETE (compile-time tenant enforcement — a query without the param won't compile). The composite FKs already guarantee a child can only reference a same-tenant parent (migration 00002), so cross-tenant assignment is rejected at the DB.
4. Mint **UUIDv7 PKs in Go** (project convention, D-03).

**Where to write — decision:** **Write to the `gateway` reference tables, NOT to read models.** Read models are CDC-derived projections owned by consumers (the sole read-model writers); writing to them from a BFF would violate the database-first invariant and create a second writer. Management state is *source* data that belongs in `gateway.*`. **No new CDC event is required** for entities the portal reads straight back from `gateway.*` via the admin-bff (admin reads its own writes). Two cases DO need propagation:
   - **Subscription assignment** must reach `read_model.tenant_subscription` (the customer-bff and notification gating read it) → write the gateway source row **plus an `outbox_event` row in the same tx** (the project already wires the outbox + Outbox-Event-Router for commands). The outbox row keeps the subject explicit and reuses the existing CDC spine — preferred over relying on raw table-name CDC for anything a consumer must react to.
   - **Device/vehicle registry changes** propagate naturally because the gateway ingest path reads `gateway.devices` live (serial→tenant lookup); no event needed.

**When to use:** All of v1.1 admin management.

**Trade-offs:** Reusing `gateway.*` keeps a single source of truth and avoids a parallel "config DB," but the admin-bff (running as `heitsi_app`) now needs **INSERT/UPDATE/DELETE grants on the gateway reference tables** — a new grant surface (today the BFF role is read-mostly). Scope grants narrowly (reference tables only; never raw/event tables) and keep every write behind `RequireRole("admin")`.

**Example:**
```go
// api/manage_handler.go — generalizes CreateCommand
func (h *HandlerConfig) CreateCustomer(w http.ResponseWriter, r *http.Request) {
    tenantID, ok := TenantFromContext(r.Context()); if !ok { forbidden(w); return }
    // … validate body, cap size (like maxCommandPayloadBytes) …
    id, _ := uuid.NewV7()
    err := sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
        q := sqlc.New(tx)
        return q.InsertCustomer(r.Context(), sqlc.InsertCustomerParams{
            ID: pgUUID(id), TenantID: pgUUID(tenantID), Name: req.Name, // tenant_id explicit
        })
    })
    // … 201 / 500 …
}
```

### Pattern 3: AI/ADAS ingestion = activate the dormant seam, no new transport

**What:** Every layer for AI alarms already exists as a *seam*: the `gateway.device_ai_event` table (migration 00004), the **reserved subject `telemetry.ai_event.created`** (`ingest/outbox.go:33`), and the **`alert_source` schema column** (migration 00013, default `'telemetry'`; `alert/detector.go`: "a future 'ai' source plugs in by adding a subject binding + a detector method"). Activation has three edits, no new infra:

1. **Gateway `ingest/normalize.go`:** stop deferring — when a JT808 alarm/ADAS-DMS message carries AI/ADAS bits, normalize it into a `device_ai_event` row **in the same persist-raw-first tx** and write the `telemetry.ai_event.created` outbox row (subject already defined).
2. **Alert consumer:** add the `telemetry.ai_event.created` subject binding and an `EvaluateAIEvent` detector method that emits `Detected{AlertSource: "ai", …}`. The lifecycle/notification machinery (`UpsertOpenAlert`, severity→channel rules) is reused unchanged.
3. **`alert_source='ai'`** flows through to `read_model.alert` so portals can filter AI vs telemetry alerts.

**Does it need the JT1078 attachment-upload path?** **NO for v1.1.** AI/ADAS *alarm metadata* (event_type, severity, location, time) arrives over **JT808** (alarm/ADAS-DMS extension messages) and is fully sufficient to raise an alert. The **media attachment** (the snapshot/clip an ADAS event references, uploaded via the JT/T 1078 / 808 attachment-upload protocol) is part of the **video media path explicitly deferred to v2.0** (PROJECT.md Out of Scope). v1.1 ingests AI *events* and raises AI *alerts*; it does **not** fetch or store the associated media. Design `device_ai_event` to later carry an attachment reference (a nullable `media_ref` pointer) without a schema break.

**Open decision (from MEMORY — "AI events deferred"):** the AI-event *source* is unsettled — whether AI/ADAS arrives as JT808 alarm-bit extensions on existing messages or as a distinct ADAS-DMS message type. **Resolve with a short spike against a real MC105 ADAS frame before wiring `normalize.go`.** It determines the parser branch but not the architecture (the seam is the same either way).

**Trade-offs:** Reusing the alarm pipeline gives AI alerts the same SOS-grade durability and dedup for free. The only real risk is parser ambiguity (which JT808 bits/messages encode ADAS) — contained to `normalize.go`, spike-able.

---

## Data Flow

### Admin management WRITE flow (★NEW)

```
operator (browser)
  → SvelteKit admin form action (+page.server.ts, CSRF-checked)
  → fetch admin-bff  Authorization: Bearer <jwt>
  → OIDCAuthenticator verifies JWT → tenant_id, role=admin
  → RequireRole("admin")
  → handler: WithTenant(tenant_id) { INSERT gateway.customers (tenant_id explicit) }
              [+ outbox_event row IFF a consumer must react — e.g. subscription]
  → 201; admin-bff reads it back from gateway.* on next load (reads-own-writes)
       └─(subscription only)→ Debezium → NATS → read_model.tenant_subscription
```

### Customer portal READ flow (★NEW frontend over existing reads)

```
customer (browser)
  → SvelteKit customer load (+page.server.ts)
  → fetch customer-bff  Bearer <jwt>
  → OIDCAuthenticator → tenant_id, role
  → RequireRole("admin","operator")
  → WithTenant(tenant_id) { SELECT read_model.vehicle_latest_location … }  (FORCE RLS)
  → SSR-render map / trips / alerts / health / entitlements
```

### AI alert flow (✎activated seam)

```
MC105 ADAS/DMS over JT808
  → gateway: persist raw + INSERT device_ai_event + outbox(telemetry.ai_event.created)  [one tx]
  → Debezium → NATS HEITSI_EVENTS
  → alert consumer (new binding) → EvaluateAIEvent → Detected{source:'ai'}
  → lifecycle → read_model.alert (alert_source='ai') + notification_request
  → notification consumer → SMTP/SendGrid|Twilio (real Sender)
```

---

## Scaling Considerations

| Scale | Architecture adjustments |
|-------|--------------------------|
| 0–1k devices / few tenants | Current single-gateway + per-binary BFFs + one Keycloak is ample. SvelteKit SSR `adapter-node` behind one reverse proxy. |
| 1k–100k devices | First pressure is **read-model query latency** under the portal map (live-location polling). Add read replicas for the read_model schema; keep tenant-leading composite indexes hot. Run multiple stateless BFF replicas. Cache JWKS aggressively in the BFF. |
| 100k+ devices | Partition the position read models by tenant/time (gateway is already partitioned). Consider SSE/WebSocket push for the live map instead of polling. Keycloak HA cluster. The CDC spine (Debezium Server → NATS) is the throughput ceiling to watch — unchanged by v1.1. |

### Scaling Priorities

1. **First bottleneck:** live-tracking read load from the customer portal map (many small `vehicle_latest_location` reads). Fix: read replica + index discipline + sane poll interval, push later.
2. **Second bottleneck:** OIDC token verification per request. Fix: cache JWKS in `OIDCAuthenticator` (go-oidc does this); validate locally, never call the IdP per request.

---

## Anti-Patterns

### Anti-Pattern 1: BFF writes directly to read-model tables

**What people do:** Have the admin BFF UPDATE `read_model.*` so the portal "sees changes instantly."
**Why it's wrong:** Read models are CDC-derived projections owned by consumers (the *only* read-model writers). A second writer breaks the database-first invariant, races CDC, and corrupts idempotency assumptions.
**Do this instead:** Write management state to the `gateway.*` reference source tables; let CDC (or an outbox row) project anything a consumer must react to. Admin reads its own writes from `gateway.*` directly.

### Anti-Pattern 2: Trusting a header/claim set by the SvelteKit layer for tenant_id

**What people do:** Have SvelteKit set `X-Tenant-ID` from its session and let the Go BFF trust it (just like the v1.0 dev seam).
**Why it's wrong:** That keeps the unauthenticated seam (threat T-00-09) in production — anything that can reach the BFF can assert any tenant. The portal is not a trust boundary.
**Do this instead:** The Go BFF's `OIDCAuthenticator` derives tenant_id **only** from a JWKS-verified JWT claim. Decommission the `HeaderAuthenticator` in deployed BFFs (keep it for tests/dev).

### Anti-Pattern 3: Building the JT1078 attachment/media path to "complete" AI ingestion

**What people do:** Assume AI/ADAS alerts require fetching the event's snapshot/clip via the JT1078 attachment-upload protocol.
**Why it's wrong:** Pulls the deferred v2.0 video subsystem (stream sessions, S3 clips, subscription gating) into v1.1 and blows the milestone. AI *alarm metadata* over JT808 is sufficient to raise the alert.
**Do this instead:** Ingest AI event metadata only; leave a nullable `media_ref` on `device_ai_event` for v2.0; defer media to the video milestone.

### Anti-Pattern 4: One SvelteKit SPA hitting all BFFs with a public token

**What people do:** A single CSR/SPA holding the access token in JS, calling admin + customer BFFs.
**Why it's wrong:** Token exposed to XSS; blurs the admin/customer RouteSet boundary; no SSR auth gate.
**Do this instead:** Two SSR apps, confidential code flow, HttpOnly cookie, server-side token storage, one BFF per app.

---

## Integration Points

### External Services

| Service | Integration Pattern | Notes / gotchas |
|---------|---------------------|-----------------|
| ★NEW OIDC IdP (Keycloak rec., Zitadel alt.) | go-oidc discovery + cached JWKS in BFF; SvelteKit confidential code flow | **Claim mapping is the work:** the IdP must mint a `tenant_id` claim (Keycloak protocol mapper from a user attribute / group) and a `role` claim. Map IdP `sub` → `gateway.users` (new migration). Self-host in `infrastructure/keycloak`, add to compose. |
| ★NEW SMTP/SendGrid | `notification.Sender` impl behind existing seam | Config-gated promotion off `LogSender`; per-tenant from-address optional. Dedup/volume limits already exist. |
| ★NEW Twilio (SMS) | second `Sender` impl | Same seam; channel routing already in `notification.go` severity→channel rules. |
| SvelteKit ↔ Go BFF | server-side `fetch` with Bearer; never browser→BFF direct for writes | All writes go through SvelteKit form actions (CSRF) → BFF; browser never holds a write token. |

### Internal Boundaries

| Boundary | Communication | Notes |
|----------|---------------|-------|
| admin-portal ↔ admin-bff | HTTPS + Bearer JWT | Only admin-bff exposes management writes (`RouteSetAdmin`). |
| customer-portal ↔ customer-bff | HTTPS + Bearer JWT | Read + alert-ack only (`RouteSetCustomer`). |
| admin-bff ↔ gateway.* reference tables | direct SQL via `WithTenant` tx, tenant_id explicit | NEW write grants on reference tables for `heitsi_app`; NO writes to raw/event tables. |
| admin-bff ↔ read_model.* | read-only via `WithTenant` + FORCE RLS | Unchanged from v1.0. |
| subscription assignment → consumers | outbox_event row in the write tx → CDC → NATS → `read_model.tenant_subscription` | Reuse the existing outbox / Outbox-Router spine; explicit subject. |
| gateway ingest → alert (AI) | `telemetry.ai_event.created` (subject reserved) → durable pull consumer | New subject binding on the alert consumer; detector method added. |

---

## Suggested Build Order (respects dependencies)

1. **OIDC auth seam first (`OIDCAuthenticator` + IdP).** Stand up Keycloak in `infrastructure/`, define `tenant_id`/`role` claim mappers, map `sub`→`gateway.users`, implement `OIDCAuthenticator`. *Everything that needs real login depends on this.* Keep `HeaderAuthenticator` for tests.
2. **Admin WRITE-path design + endpoints (`manage/` pkg + `api/manage_handler.go`).** Generalize the `CreateCommand` template; add `heitsi_app` write grants on reference tables; subscription-assignment outbox row. *Must precede the admin portal UI — the UI needs endpoints to call.*
3. **SvelteKit admin portal** (`apps/admin-portal`) over the new write endpoints. Depends on (1) for login and (2) for writes.
4. **SvelteKit customer portal** (`apps/customer-portal`) over existing read APIs + alert-ack. Depends on (1) only; can parallelize with (3) once auth lands.
5. **AI/ADAS ingestion** (spike the MC105 ADAS frame → wire `normalize.go` + alert `'ai'` binding). Independent of the portals; can run in parallel after the spike. No JT1078 media path.
6. **Real notification providers** (SMTP/SendGrid + Twilio behind `Sender`). Independent; config-gated; do alongside.
7. **Verification debt:** Phase-02 retroactive `VERIFICATION.md` + Phase-03 disk-gated WAL cap-breach test (carryover, not architectural).

**Critical ordering constraints:** (1) before (3)/(4) — portals need real login. (2) before (3) — admin UI needs write endpoints. The spike in (5) before wiring AI normalize. (5)/(6) parallelizable with the portal track.

---

## Invariants Preserved (quality gate)

- **Database-first:** admin writes go to `gateway.*` source tables, never to CDC-derived read models; consumers remain the sole read-model writers.
- **Tenant isolation:** `WithTenant` (`SET LOCAL app.tenant_id`) wraps every write/read; read_model stays under FORCE RLS; gateway reference writes pass `tenant_id` explicitly as a sqlc param and rely on composite FKs for cross-tenant safety.
- **Auth seam unchanged downstream:** `OIDCAuthenticator` drops into the existing `Authenticator` interface — `TenantContext`, `RequireRole`, `WithTenant`, and every handler are untouched.
- **RouteSet boundary intact:** management writes mount **only** under `RouteSetAdmin`; customer/mobile 404 them (the existing `TestRouteSetMounts` guarantee extends to the new routes).
- **CDC spine unchanged:** AI ingestion reuses the reserved `telemetry.ai_event.created` subject and the existing Debezium→NATS path; no new transport.

---

## Sources

- v1.0 codebase (ground truth, HIGH): `services/device-gateway/api/{auth,middleware,routes,command_handler}.go`, `alert/detector.go`, `ingest/{normalize,outbox}.go`, `migrations/00002,00004,00013`, `packages/shared-config/tenant_tx.go`, `cmd/admin-bff/main.go`.
- `.planning/PROJECT.md` + `.claude/CLAUDE.md` (architecture/multi-tenancy invariants, deferrals) — HIGH.
- MEMORY: tenant-resolution/serial model; AI-events-deferred (open AI-source decision) — HIGH (project memory).
- [SvelteKit + Keycloak OIDC server-side session pattern (hooks.server.ts, HttpOnly cookie, code flow)](https://skycloak.io/blog/keycloak-sveltekit-authentication-guide/) — MEDIUM.
- [Securing SvelteKit Apps with Keycloak (Phase Two)](https://phasetwo.io/docs/securing-applications/sveltekit/) — MEDIUM.
- [tushar10sh/sveltekit-oidc — confidential flow + SSR auth reference](https://github.com/tushar10sh/sveltekit-oidc) — MEDIUM.

---
*Architecture research for: heitsi v1.1 (Integrations + Web Portals)*
*Researched: 2026-06-23*
