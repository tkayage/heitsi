# Phase 06: OIDC / IdP Auth - Pattern Map

**Mapped:** 2026-06-23
**Files analyzed:** 13 (new + modified)
**Analogs found:** 12 / 13 (one new infra service has no in-repo analog)

> All paths below are absolute-relative to repo root `/home/tonny/heitsi`. The Go
> service lives at `services/device-gateway/` (note: queries live at
> `services/device-gateway/queries/`, generated code at `db/sqlc/`, migrations at
> `migrations/`, BFF binaries at `cmd/{admin,customer,mobile}-bff/`).

## File Classification

| New/Modified File | Role | Data Flow | Closest Analog | Match Quality |
|-------------------|------|-----------|----------------|---------------|
| `api/oidc_authenticator.go` (NEW) | middleware/auth | request-response | `api/auth.go` (`HeaderAuthenticator`) | exact (same `Authenticator` interface) |
| `api/oidc_authenticator_test.go` (NEW) | test | request-response | `api/middleware_test.go` + `api/bff_isolation_test.go` | exact (extends both) |
| `api/routes.go` (EDIT — add `Authenticator` field, use in `mountGlobalMiddleware`) | route/config | request-response | `api/routes.go` itself (`HandlerConfig`, `mountGlobalMiddleware`) | self (minimal additive edit) |
| `api/middleware.go` (EDIT — role vocab in RequireRole call sites is in routes.go, not here; middleware UNCHANGED) | middleware | request-response | `api/middleware.go` itself | self (no change; listed for completeness) |
| `api/routes.go` RequireRole call sites (EDIT — `admin`/`operator` → `operator`/`tenant-admin`/`viewer`) | route | request-response | existing `RequireRole(...)` calls in `routes.go` | self |
| `cmd/admin-bff/config.go` (EDIT — add AUTH_MODE/OIDC_ISSUER/OIDC_AUDIENCE) | config | — | `cmd/admin-bff/config.go` itself (caarlos0/env struct) | self |
| `cmd/admin-bff/main.go` (EDIT — build Authenticator, set on HandlerConfig) | main/wiring | request-response | `cmd/admin-bff/main.go` itself (composition root) | self |
| `cmd/customer-bff/{config,main}.go` (EDIT — same) | config/main | — | `cmd/admin-bff/{config,main}.go` | exact (siblings) |
| `cmd/mobile-bff/{config,main}.go` (EDIT — same) | config/main | — | `cmd/admin-bff/{config,main}.go` | exact (siblings) |
| `queries/idp.sql` (NEW — org-map lookup + users JIT upsert) | query | CRUD | `queries/device.sql` | exact (tenant-scoped sqlc reads/upserts) |
| `db/sqlc/idp.sql.go` (GENERATED) | model/query | CRUD | `db/sqlc/device.sql.go` | exact (sqlc regen) |
| `migrations/00019_idp_org_map_and_roles.sql` (NEW) | migration | — | `migrations/00005_users_rbac.sql` + `migrations/00002_reference_tables.sql` | exact (goose up/down, gateway schema, FK to tenants) |
| `infrastructure/docker/docker-compose.yml` (EDIT — add zitadel + its postgres) | config/infra | — | existing `postgres`/`nats`/`debezium` services in same file | role-match (new external image, established service-block shape) |
| `infrastructure/docker/zitadel/` (NEW — bootstrap config/script) | config/infra | — | (none — new external IdP) | **no analog** |

## Pattern Assignments

### `api/oidc_authenticator.go` (NEW — middleware/auth, request-response)

**Analog:** `services/device-gateway/api/auth.go` (the `Authenticator` interface + `HeaderAuthenticator`).

This is the single most important analog: `OIDCAuthenticator` MUST implement the
EXACT interface below WITHOUT changing it (changing the signature ripples into
`HeaderAuthenticator` and every middleware/route test — RESEARCH Anti-Pattern).

**Interface to satisfy** (`api/auth.go:21-23`):
```go
type Authenticator interface {
	Authenticate(r *http.Request) (tenantID uuid.UUID, role string, ok bool)
}
```

**Fail-closed return convention to copy** (`api/auth.go:39-50`, `HeaderAuthenticator.Authenticate`):
```go
func (HeaderAuthenticator) Authenticate(r *http.Request) (uuid.UUID, string, bool) {
	raw := r.Header.Get(tenantHeader)
	if raw == "" {
		return uuid.Nil, "", false   // no usable identity → tenant-less → downstream 403
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, "", false
	}
	role := r.Header.Get(roleHeader)
	return id, role, true
}
```
The OIDC impl returns `(uuid.Nil, "", false)` on: missing/empty Bearer, verify
failure, claim-decode failure, AND unmapped org (fail closed). Per RESEARCH
Pattern 2 / Open Q2, the single `ok bool` collapses 401 and 403 into "tenant-less
→ 403"; that is sufficient for AUTH-03/04. Do NOT widen the interface — if a
distinct 401 is wanted, short-circuit a `w.WriteHeader(401)` inside the impl
(RESEARCH flags this as a nicety, not a requirement).

**Construction signature to expose** (from RESEARCH Code Examples — `buildAuthenticator`):
```go
func NewOIDCAuthenticator(verifier *oidc.IDTokenVerifier, pool *pgxpool.Pool, log *slog.Logger) *OIDCAuthenticator
```

**Verify-then-map body** (RESEARCH Pattern 2 — order is load-bearing: verify sig BEFORE reading any claim):
```go
func (a *OIDCAuthenticator) Authenticate(r *http.Request) (uuid.UUID, string, bool) {
	raw := bearerToken(r.Header.Get("Authorization"))
	if raw == "" { return uuid.Nil, "", false }
	idToken, err := a.verifier.Verify(r.Context(), raw) // sig(JWKS)+iss+aud+exp
	if err != nil { return uuid.Nil, "", false }
	var claims struct {
		Sub             string                       `json:"sub"`
		ResourceOwnerID string                       `json:"urn:zitadel:iam:user:resourceowner:id"`
		ProjectRoles    map[string]map[string]string `json:"urn:zitadel:iam:org:project:roles"`
	}
	if err := idToken.Claims(&claims); err != nil { return uuid.Nil, "", false }
	tenantID, ok := a.lookupTenant(r.Context(), claims.ResourceOwnerID)
	if !ok { return uuid.Nil, "", false } // valid token, unmapped org → fail closed
	role := mapRole(claims.ProjectRoles)
	a.jitProvision(r.Context(), claims.Sub, tenantID, role)
	return tenantID, role, true
}
```

**`mapRole` precedence** (RESEARCH Pitfall 6): decode `urn:zitadel:iam:org:project:roles`
as `map[string]map[string]string`; the KEYS are role names; flatten to ONE
canonical `operator|tenant-admin|viewer` (`""` if none → `RequireRole` denies).

**Logging discipline** (Security Domain — never log the raw Authorization header
or token). Use the request-scoped slog logger; mirror the DSN-redaction discipline
the BFF mains already follow (`cmd/admin-bff/main.go:37` comment "never logs the DSN").

**DB access inside `lookupTenant` / `jitProvision`** — use `pool` + generated sqlc on
the `gateway` schema (NO RLS, system-internal, D-09). Copy the pool→sqlc call shape
from `api/tracking_handler.go:45-56` but WITHOUT `WithTenant` (gateway schema):
```go
q := sqlc.New(a.pool)
row, err := q.GetTenantByIdpOrg(ctx, idpOrgID)
```

---

### `queries/idp.sql` (NEW — query, CRUD) + regenerated `db/sqlc/idp.sql.go`

**Analog:** `services/device-gateway/queries/device.sql` (lines 9-22) — tenant/gateway-schema sqlc reads + upsert.

**Query header + lookup pattern** to copy (`queries/device.sql:9-22`):
```sql
-- name: GetDeviceByID :one
SELECT id, tenant_id, vehicle_id, serial, created_at
FROM gateway.devices
WHERE tenant_id = $1 AND id = $2;

-- name: CreateDevice :one
INSERT INTO gateway.devices (id, tenant_id, vehicle_id, serial)
VALUES ($1, $2, $3, $4)
RETURNING ...;
```
New queries (org-map lookup is NOT tenant-scoped — org id is the INPUT, tenant_id
the OUTPUT, exactly like the audited `GetDeviceBySerialAny` exception at
`queries/device.sql:24-40`):
```sql
-- name: GetTenantByIdpOrg :one
SELECT tenant_id FROM gateway.idp_org_map WHERE idp_org_id = $1;

-- name: UpsertUserBySub :exec
INSERT INTO gateway.users (id, tenant_id, email, role, idp_sub)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (idp_sub) DO UPDATE SET role = EXCLUDED.role;
```
**Generated `.sql.go` shape** is determined by sqlc — see `db/sqlc/device.sql.go:45-67`
(`:one` → `QueryRow` + `row.Scan`) and `:120-144` (`:many`). Do NOT hand-edit
generated files; run `sqlc generate` per `sqlc.yaml` (`sql_package: pgx/v5`,
`out: db/sqlc`). Params use `pgtype.UUID` (see `CreateDeviceParams`).

---

### `migrations/00019_idp_org_map_and_roles.sql` (NEW — migration)

**Analog:** `migrations/00005_users_rbac.sql` (full file) + `migrations/00002_reference_tables.sql` (FK-to-tenants shape).

**goose up/down + gateway-schema + FK + tenant-leading index pattern** (`migrations/00005_users_rbac.sql:10-23`):
```sql
-- +goose Up
CREATE TABLE gateway.users (
    id          uuid PRIMARY KEY,
    tenant_id   uuid        NOT NULL REFERENCES gateway.tenants(id),
    email       text        NOT NULL,
    role        text        NOT NULL DEFAULT 'viewer'
                CHECK (role IN ('owner', 'admin', 'operator', 'viewer')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, email)
);
CREATE INDEX users_tenant_id_idx ON gateway.users (tenant_id, id);

-- +goose Down
DROP TABLE IF EXISTS gateway.users;
```

**New table** (RESEARCH Pattern 3 — org id PK, FK to tenants, no RLS, gateway schema):
```sql
-- +goose Up
CREATE TABLE gateway.idp_org_map (
    idp_org_id  text PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES gateway.tenants(id),
    created_at  timestamptz NOT NULL DEFAULT now()
);
```

**Role-vocabulary reconciliation in the SAME migration** (RESEARCH Pitfall 5 / Open Q1 —
the recommendation is `admin→tenant-admin`, retire `owner`, canonical
`operator|tenant-admin|viewer`). This requires: (a) drop old CHECK, migrate existing
`gateway.users.role` data, add new CHECK; (b) add an `idp_sub` column to
`gateway.users` for JIT keying with a UNIQUE constraint. Mirror the `00005` CHECK
shape:
```sql
ALTER TABLE gateway.users DROP CONSTRAINT users_role_check;
UPDATE gateway.users SET role = 'tenant-admin' WHERE role IN ('owner','admin');
ALTER TABLE gateway.users
    ADD CONSTRAINT users_role_check CHECK (role IN ('operator','tenant-admin','viewer'));
ALTER TABLE gateway.users ADD COLUMN idp_sub text UNIQUE;
```
**Migrations are embedded** via `migrations/embed.go` (`//go:embed`) and run by
`db/migrate.go`; just add the numbered file (next is `00019`).

> NOTE: `00005` does NOT use RLS (D-09 gateway schema) — confirmed against
> `migrations/00006_read_model_rls.sql:1-18` which documents that NO gateway-schema
> table gets RLS. `idp_org_map` and `users` stay RLS-free.

---

### `api/routes.go` (EDIT — HandlerConfig + mountGlobalMiddleware + RequireRole call sites)

**Analog:** `api/routes.go` itself. Two edits, both minimal and additive.

**Edit 1 — add `Authenticator` field to `HandlerConfig`** (`api/routes.go:24-39`) and
use it in `mountGlobalMiddleware` (currently hard-codes `HeaderAuthenticator{}` at
`api/routes.go:159`). Per RESEARCH Code Examples, nil-default to preserve existing tests:
```go
type HandlerConfig struct {
	Logger        *slog.Logger
	Pool          *pgxpool.Pool
	RouteSet      RouteSet
	Authenticator Authenticator // NEW; nil → HeaderAuthenticator{}
}

func mountGlobalMiddleware(r chi.Router, config *HandlerConfig) {
	r.Use(correlationMiddleware(config.Logger))
	auth := config.Authenticator
	if auth == nil { auth = HeaderAuthenticator{} } // preserve pre-phase behavior
	r.Use(TenantContext(auth))                       // TenantContext UNCHANGED
}
```

**Edit 2 — role vocab at the `RequireRole(...)` call sites** (RESEARCH Pitfall 5).
Current gates to reconcile to `operator|tenant-admin|viewer`:
- `api/routes.go:134` `RequireRole("admin", "operator")` (mobile)
- `api/routes.go:167` `RequireRole("admin")` (admin/ping)
- `api/routes.go:183` `RequireRole("admin", "operator")` (tracking)
- `api/routes.go:200` `RequireRole("admin", "operator")` (alerts)
- `api/routes.go:217` `RequireRole("admin", "operator")` (device-health)
- `api/routes.go:231` `RequireRole("admin")` (command-write, admin-only)
- `api/routes.go:247` `RequireRole("admin", "operator")` (subscription)

Map `admin → tenant-admin` per Open Q1 recommendation (confirm with planner).
`api/middleware.go` (`RequireRole`, `TenantContext`) is **UNCHANGED** — only the
call-site role STRINGS change.

---

### `cmd/admin-bff/config.go` + `cmd/admin-bff/main.go` (EDIT) — and identical edits for customer-bff, mobile-bff

**Analog:** `cmd/admin-bff/config.go` (full) + `cmd/admin-bff/main.go` (full). The
three BFFs are clones differing only by `RouteSet` and default `Port`.

**Config — caarlos0/env struct extension** (`cmd/admin-bff/config.go:12-26`):
```go
type Config struct {
	DatabaseURL string `env:"DATABASE_URL,required"`
	Port        string `env:"PORT" envDefault:"8082"`
	LogLevel    string `env:"LOG_LEVEL" envDefault:"info"`
	// NEW:
	AuthMode    string `env:"AUTH_MODE" envDefault:"header"` // default header → existing tests/dev unchanged
	OIDCIssuer  string `env:"OIDC_ISSUER"`
	OIDCAudience string `env:"OIDC_AUDIENCE"`
}
```

**Main — composition root, build authenticator, set on HandlerConfig**
(`cmd/admin-bff/main.go:31-51`). Insert a `buildAuthenticator(...)` step between the
pool (step 3) and HandlerConfig (step 4):
```go
pool := db.MustPool(ctx, cfg.DatabaseURL)
defer pool.Close()

auth := buildAuthenticator(ctx, cfg, pool, logger) // NEW (fail-closed: os.Exit on oidc discovery error)

router := api.Handler(&api.HandlerConfig{
	Logger:        logger,
	Pool:          pool,
	RouteSet:      api.RouteSetAdmin, // RouteSetCustomer / RouteSetMobile in the siblings
	Authenticator: auth,             // NEW
})
```
`buildAuthenticator` body is in RESEARCH Code Examples: `switch cfg.AuthMode`,
`"oidc"` → `oidc.NewProvider` + `provider.Verifier(&oidc.Config{ClientID: cfg.OIDCAudience})`
+ `api.NewOIDCAuthenticator(...)`; `os.Exit(1)` on discovery error (fail closed,
never serve without a verifier); default → `api.HeaderAuthenticator{}`. Place
`buildAuthenticator` in each `cmd/*-bff/main.go` (or a shared helper) — it needs the
`oidc` import which the BFF mains don't yet have.

Repeat verbatim for `cmd/customer-bff/` (Port 8083, RouteSetCustomer) and
`cmd/mobile-bff/` (Port 8084, RouteSetMobile).

---

### `api/oidc_authenticator_test.go` (NEW — test) + extend `bff_isolation_test.go`, `middleware_test.go`

**Analogs:**
- `api/middleware_test.go:18-49` (`TestRequireRole` — table-driven role cases via `roleKey{}` context) → extend for new `operator|tenant-admin|viewer` vocab (AUTH-05).
- `api/bff_isolation_test.go` (full — two-tenant testcontainers proof) → extend with REAL minted tokens through the OIDC authenticator (AUTH-03).

**Two-tenant testcontainers harness to reuse** (`api/bff_isolation_test.go:36-95`):
```go
adminDSN, appDSN := testsupport.StartPostgres(t)
testsupport.Migrate(t, ctx, adminDSN)
// adminPool seeds gateway rows (no RLS); appPool (heitsi_app, non-owner) drives Handler
h := Handler(&HandlerConfig{Logger: ..., Pool: appPool, RouteSet: RouteSetMobile})
// request as tenant A → 200 own row; same id as tenant B → 404 (FORCE RLS)
```
For the OIDC variant: build `Handler` with `Authenticator: NewOIDCAuthenticator(verifier, appPool, log)`
where `verifier` points at the in-process mock issuer, seed `gateway.idp_org_map`
rows for tenants A/B, and set `Authorization: Bearer <minted token>` instead of the
`X-Tenant-ID`/`X-Role` headers used at `bff_isolation_test.go:73-74`.

**Mock-JWKS harness** (RESEARCH Code Examples / Don't-Hand-Roll): golang-jwt v5 RS256
mint + `httptest.Server` serving JWKS + `/.well-known/openid-configuration`; build
the REAL `oidc.NewProvider` against that issuer. Cases: valid→200/maps;
forged-key→401(sig fail); valid-sig-unmapped-org→403(fail closed); expired→401;
rotated-kid→still verifies (AUTH-04). New shared test helper to mint tokens + serve
JWKS — no in-repo analog (golang-jwt is currently indirect; this is its first direct use).

`-short` skip pattern for container tests: copy `bff_isolation_test.go:37-39`.

---

### `infrastructure/docker/docker-compose.yml` (EDIT) + `infrastructure/docker/zitadel/` (NEW)

**Analog (compose service block):** the existing `postgres` (lines 9-46), `nats`
(48-69), and `debezium` (143+) service blocks in the SAME file. Copy the block shape:
pinned `image:` (use `ghcr.io/zitadel/zitadel:v4.12.3`, NOT `:latest` — RESEARCH
Anti-Pattern), `environment:`, `ports:`, `volumes:` (add a named volume like the
existing `heitsi_pgdata`/`heitsi_natsdata` at lines 159-161), `healthcheck:`, and
`depends_on:` gating (the compose already uses one-shot gating services like
`provision-stream`).

Zitadel needs `ZITADEL_MASTERKEY` (exactly 32 chars, never commit — secret/env)
and a PostgreSQL backend (PG 14–18; can be a dedicated service or reuse the heitsi
`postgres` image flavor — decide in planning, RESEARCH Environment Availability).

**`infrastructure/docker/zitadel/` bootstrap — NO in-repo analog.** This is the
reproducible two-Organization + project + roles + app(Auth Token Type=JWT) setup
(RESEARCH Open Q3). Closest *conceptual* precedent is the compose's one-shot
`provision-stream` service (a `depends_on`-gated init container) — model the
bootstrap as an idempotent init step/script in the same spirit. Mechanism
(`ZITADEL_FIRSTINSTANCE` config block vs post-start Management-API script) is a
planning-spike decision.

## Shared Patterns

### Authentication seam (the whole point of this phase)
**Source:** `services/device-gateway/api/auth.go:21-23` (`Authenticator` interface)
**Apply to:** `OIDCAuthenticator` + every `cmd/*-bff/main.go` wiring.
The interface is FROZEN. New behavior goes inside the impl, never in the signature
or in `TenantContext`/`RequireRole`/`WithTenant`. (RESEARCH Anti-Pattern: "Changing
the `Authenticator` interface signature".)

### Tenant context + role gating (UNCHANGED — reuse as-is)
**Source:** `services/device-gateway/api/middleware.go:71-114` (`TenantContext`, `RequireRole`)
**Apply to:** all BFFs. `OIDCAuthenticator` returns `(tenant_id, role, ok)` and the
existing chain does the rest. The role STRINGS at the `RequireRole(...)` call sites
in `routes.go` change; the middleware code does not.

### Tenant-scoped DB access via WithTenant + sqlc (read models)
**Source:** `services/device-gateway/api/tracking_handler.go:45-56` (`sharedconfig.WithTenant` + `sqlc.New(tx)`)
**Apply to:** unchanged read handlers. **Exception for this phase:** `OIDCAuthenticator`'s
`idp_org_map` lookup + `users` upsert run on the `gateway` schema, which has NO RLS
(D-09), so they use `sqlc.New(a.pool)` directly WITHOUT `WithTenant`.

### Env-sourced typed config
**Source:** `services/device-gateway/cmd/admin-bff/config.go:12-26` (caarlos0/env struct tags + `MustLoadConfig` panic-on-missing)
**Apply to:** all three BFF configs. Default `AUTH_MODE=header` so existing tests/dev
are unaffected unless explicitly flipped (RESEARCH Runtime State Inventory).

### Migration shape (goose up/down, gateway schema, UUIDv7 PK, FK to tenants, no RLS)
**Source:** `services/device-gateway/migrations/00005_users_rbac.sql:10-23` and `migrations/00002_reference_tables.sql:17-31`
**Apply to:** `00019_idp_org_map_and_roles.sql`. Embedded via `migrations/embed.go`.

### Secret / token hygiene (no secrets in logs)
**Source:** `cmd/admin-bff/main.go:37-38` (the "never logs the DSN" discipline)
**Apply to:** `OIDCAuthenticator` (never log Bearer/token) + `ZITADEL_MASTERKEY` from
secret store, never committed. (Security Domain V8.)

## No Analog Found

| File | Role | Data Flow | Reason |
|------|------|-----------|--------|
| `infrastructure/docker/zitadel/` bootstrap (config block / API script) | config/infra | — | No external IdP service exists in the repo yet. Closest *spirit* is the one-shot `provision-stream` init service in docker-compose.yml; bootstrap mechanism is a planning-spike decision (RESEARCH Open Q3). Use RESEARCH §"Runtime State Inventory" + Zitadel docs, not an in-repo pattern. |
| Mock-JWKS test helper (golang-jwt RS256 mint + httptest issuer/JWKS) | test util | — | golang-jwt is currently an INDIRECT dep with no existing use; first direct use. Pattern is in RESEARCH Code Examples ("Mock-JWKS test harness"), not in the codebase. Reuse only the surrounding two-tenant testcontainers scaffold from `bff_isolation_test.go`. |

## Metadata

**Analog search scope:** `services/device-gateway/{api,cmd,queries,db/sqlc,migrations}/`, `infrastructure/docker/`
**Files scanned (read in full or targeted):** `api/auth.go`, `api/middleware.go`, `api/routes.go`, `api/tracking_handler.go`, `api/bff_isolation_test.go`, `api/middleware_test.go`, `cmd/admin-bff/{main,config}.go` (+ customer/mobile grepped), `queries/device.sql`, `db/sqlc/device.sql.go`, `migrations/00002`, `migrations/00005`, `migrations/00006` (header), `sqlc.yaml`, `go.mod`, `infrastructure/docker/docker-compose.yml`
**Pattern extraction date:** 2026-06-23
</content>
</invoke>
