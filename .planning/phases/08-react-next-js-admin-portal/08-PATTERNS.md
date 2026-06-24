# Phase 8: React (Next.js) Admin Portal - Pattern Map

**Mapped:** 2026-06-24
**Files analyzed:** 33 (≈12 backend read-path files in `services/device-gateway`, ≈21 frontend files in new `apps/admin-portal`)
**Analogs found:** 12 / 33 (all backend files have strong analogs; the frontend app is greenfield — no React app exists in the repo)

> **Two layers in this phase:**
> 1. **Backend (analogs exist):** NEW admin **read** endpoints (`GET` list/detail for customers / fleets / vehicles / devices / users) added to the existing `services/device-gateway` `api` package, exposed only on the admin BFF route set. These map 1:1 to the Phase-7 admin **write** handlers + the existing read-model handlers. This is Open Q1 from RESEARCH — real backend work the CONTEXT under-specified.
> 2. **Frontend (NO analog):** the FIRST JavaScript app in the monorepo — `apps/admin-portal` (Next.js 15 App Router). There is no existing React/TS code to copy. Patterns come from RESEARCH.md (Patterns 1–3) + `08-UI-SPEC.md` (component contract) + `design/heitsi-hifi/hifi-styles.css` (design system, the ONLY locally-present design asset).

---

## File Classification

### Layer 1 — Backend read endpoints (`services/device-gateway`)

| New/Modified File | Role | Data Flow | Closest Analog | Match Quality |
|-------------------|------|-----------|----------------|---------------|
| `api/admin_customer_read_handler.go` (new) — `ListCustomers`, `GetCustomer` | controller/handler | CRUD (read) | `api/tracking_handler.go` (read+WithTenant) + `api/admin_customer_handler.go` (admin gating) | exact |
| `api/admin_fleet_read_handler.go` (new) — `ListFleets`, `GetFleet` | controller/handler | CRUD (read) | `api/tracking_handler.go` + `api/admin_fleet_handler.go` | exact |
| `api/admin_vehicle_read_handler.go` (new) — `ListVehicles`, `GetVehicle` | controller/handler | CRUD (read) | `api/tracking_handler.go` + `api/admin_vehicle_handler.go` | exact |
| `api/admin_device_read_handler.go` (new) — `ListDevices`, `GetDevice` | controller/handler | CRUD (read) | `api/tracking_handler.go` + `api/admin_device_handler.go` | exact |
| `api/admin_user_read_handler.go` (new) — `ListUsers`, `GetUser` | controller/handler | CRUD (read) | `api/tracking_handler.go` + `api/admin_user_handler.go` | exact |
| `api/routes.go` (modify) — add GET routes to `mountAdminWriteRoutes`/a new `mountAdminReadRoutes` | route | request-response | `api/routes.go` `mountAdminWriteRoutes` + `mountTrackingRoutes` (existing in same file) | exact |
| `queries/admin_customer.sql` (modify) — add `ListCustomers` / `GetCustomer` | query (SQL) | CRUD (read) | `queries/admin_customer.sql` existing `InsertCustomer`/`UpdateCustomer` | exact |
| `queries/admin_fleet.sql`, `admin_vehicle.sql`, `admin_device.sql`, `admin_user.sql` (modify) | query (SQL) | CRUD (read) | their existing write queries in the same files | exact |
| `db/sqlc/*.sql.go` (regenerated) | generated | — | regenerate via `sqlc generate` — never hand-edit | n/a |
| `api/admin_*_read_handler_test.go` (new) | test | — | `api/admin_handler_test.go`, `api/bff_isolation_test.go`, `api/tracking_handler_test.go` | exact |

> **Read-path tenant model (CRITICAL):** unlike the read-model handlers (`tracking_handler.go` reads `read_model.*` under FORCE RLS), these new reads hit the **`gateway.*` source tables** (`gateway.customers`, `gateway.fleets`, `gateway.vehicles`, `gateway.devices`, `gateway.app_users`) which (per `queries/admin_customer.sql` header + RESEARCH Open Q1) have **NO RLS** (the tenancy-root WITH-CHECK paradox). So the enforcement is the **explicit `tenant_id` leading predicate in every SELECT** + the `RequireRole` gate + `resolveTargetTenant` for the operator cross-tenant override — the SAME app-layer enforcement the Phase-7 write handlers use, NOT RLS. Do **not** assume RLS scopes these reads.

### Layer 2 — Frontend app (`apps/admin-portal`) — NO analog (greenfield)

| New File | Role | Data Flow | Closest Analog | Match Quality |
|----------|------|-----------|----------------|---------------|
| `package.json`, `pnpm-workspace.yaml` (root), `next.config.js`, `tsconfig.json` | config | — | none (no JS app exists) | no-analog → RESEARCH Standard Stack + Pitfall 7 |
| `lib/auth.ts` | provider/config | request-response | none → RESEARCH Pattern 1 | no-analog |
| `lib/bff.ts` (`bffFetch`) | service (data-access) | request-response | none → RESEARCH Pattern 2 (the request-scoped chokepoint) | no-analog |
| `app/api/auth/[...nextauth]/route.ts` | route | request-response | none → RESEARCH Pattern 1 | no-analog |
| `lib/actions/*.ts` (Server Actions per entity) | service (write) | request-response | none → RESEARCH Pattern 2; mirrors backend `/admin/*` write contract | no-analog |
| `app/(admin)/layout.tsx`, `app/(admin)/page.tsx`, per-entity `page.tsx` | component (RSC) | request-response | none → RESEARCH Pattern 2 + UI-SPEC Screen Set | no-analog |
| `components/kit/*` (Btn, Ico, Badge, Table, Drawer, Stat, AdminShell, HeitsiMark) | component | — | `design/heitsi-hifi/hifi-styles.css` (CSS only) + prototype `hifi-kit.jsx` (NOT local — pull/rebuild) | no-analog |
| `styles/hifi-styles.css` | config (styling) | — | copy verbatim from `design/heitsi-hifi/hifi-styles.css` | asset-copy |
| `lib/bff.concurrency.test.ts`, `lib/bff.test.ts`, `lib/actions/*.test.ts` | test | — | none → RESEARCH Pattern 3 + Validation Architecture | no-analog |
| `middleware.ts` | middleware | request-response | none → RESEARCH structure | no-analog |

---

## Pattern Assignments

### Layer 1 — Backend read endpoints

#### `api/admin_customer_read_handler.go` (controller, CRUD-read) — and the 4 sibling read handlers

**Primary analog (read mechanics):** `services/device-gateway/api/tracking_handler.go`
**Secondary analog (admin gating + tenant override):** `services/device-gateway/api/admin_customer_handler.go`

These new handlers are a *composition*: the **read body** of `tracking_handler.go` + the **operator tenant-override + role context** of the Phase-7 write handlers. The one deviation: the SELECT must carry an **explicit `tenant_id` param** (gateway.* has no RLS), so pass `tenantID` both into `WithTenant` AND as a sqlc query param.

**Imports pattern** (`tracking_handler.go` lines 1-14) — copy verbatim:
```go
import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)
```

**Tenant resolution for reads** — use `resolveTargetTenant` (NOT bare `TenantFromContext`) so an operator can list a target tenant's estate, mirroring the write handlers. `admin_common.go` lines 119-129:
```go
tenantID, ok := resolveTargetTenant(r, target)   // operator may override; tenant-admin pinned to own
if !ok {
	forbidden(w)
	return
}
```
The `?target_tenant_id=` override for GET routes parses via `targetTenantFromQuery(r)` (`admin_common.go` lines 171-173) — identical to the PATCH/deactivate routes.

**Core list-read pattern** (model on `tracking_handler.go` `VehicleTrips` lines 121-154) — WithTenant wrap, nil-slice guard, explicit `tenant_id` param added:
```go
func (h *HandlerConfig) ListCustomers(w http.ResponseWriter, r *http.Request) {
	target, perr := targetTenantFromQuery(r)
	if perr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid target_tenant_id"})
		return
	}
	tenantID, ok := resolveTargetTenant(r, target)
	if !ok {
		forbidden(w)
		return
	}
	limit := parseLimit(r, listDefaultLimit, listMaxLimit) // reuse parseLimit, tracking_handler.go:158
	var rows []sqlc.GatewayCustomer
	rerr := sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
		out, qerr := sqlc.New(tx).ListCustomers(r.Context(), sqlc.ListCustomersParams{
			TenantID: pgUUID(tenantID), // EXPLICIT — gateway.* has no RLS
			RowLimit: limit,
		})
		if qerr != nil {
			return qerr
		}
		rows = out
		return nil
	})
	if rerr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	if rows == nil {
		rows = []sqlc.GatewayCustomer{}
	}
	writeJSON(w, http.StatusOK, rows)
}
```

**Core detail-read pattern (404 on cross-tenant / unknown id)** — model on `tracking_handler.go` `VehicleLocation` lines 31-66 (the `notFound`/`pgx.ErrNoRows` shape):
```go
row, qerr := sqlc.New(tx).GetCustomer(r.Context(), sqlc.GetCustomerParams{
	TenantID: pgUUID(tenantID), ID: pgUUID(id),
})
if errors.Is(qerr, pgx.ErrNoRows) { notFound = true; return nil }
```
Then `if notFound { writeJSON(w, 404, …) }`.

**Helpers to REUSE (do not re-create):** `pgUUID` (`tracking_handler.go:180`), `parseLimit` (`tracking_handler.go:158`), `writeJSON`/`forbidden` (`routes.go:306` / `middleware.go:118`), `resolveTargetTenant` + `targetTenantFromQuery` (`admin_common.go`). Add only a new `listDefaultLimit`/`listMaxLimit` const pair if the existing route/trips ones don't fit.

---

#### `api/routes.go` (route) — add admin read routes

**Analog:** the same file — `mountAdminWriteRoutes` (lines 130-157) for the role-gate shape, `mountTrackingRoutes` (lines 230-239) for the GET-group shape.

**Role gate:** reads are **operator OR tenant-admin** (a viewer is out of scope this phase per UI-SPEC; gate on `RequireRole("operator", "tenant-admin")`, matching the in-tenant write group). Add a `mountAdminReadRoutes(r, config)` call inside `mountAdminRoutes` (lines 109-117) — admin route set ONLY, so customer/mobile BFFs 404 these (preserve the BFF-01 isolation the file already enforces). Excerpt to copy the group shape (lines 146-156):
```go
r.Group(func(r chi.Router) {
	r.Use(RequireRole("operator", "tenant-admin"))
	r.Get("/admin/customers", config.ListCustomers)
	r.Get("/admin/customers/{id}", config.GetCustomer)
	r.Get("/admin/fleets", config.ListFleets)
	r.Get("/admin/fleets/{id}", config.GetFleet)
	r.Get("/admin/vehicles", config.ListVehicles)
	r.Get("/admin/vehicles/{id}", config.GetVehicle)
	r.Get("/admin/devices", config.ListDevices)
	r.Get("/admin/devices/{id}", config.GetDevice)
	r.Get("/admin/users", config.ListUsers)
	r.Get("/admin/users/{id}", config.GetUser)
})
```

---

#### `queries/admin_customer.sql` (+ fleet/vehicle/device/user) — add list/detail SELECTs

**Analog:** the existing write queries in the same files. `queries/admin_customer.sql` `InsertCustomer`/`UpdateCustomer` show the conventions: `tenant_id` leads, every value bound (never interpolated), `:one`/`:many` annotations.

New queries follow this shape (note `tenant_id` leads the WHERE — the app-layer enforcement since gateway.* has no RLS, exactly as the header comment in that file documents):
```sql
-- name: ListCustomers :many
-- tenant_id leads (TEN-01) — the explicit scope since gateway.customers has no RLS.
SELECT id, tenant_id, name, status, created_at
FROM gateway.customers
WHERE tenant_id = @tenant_id
ORDER BY created_at DESC
LIMIT @row_limit;

-- name: GetCustomer :one
SELECT id, tenant_id, name, status, created_at
FROM gateway.customers
WHERE tenant_id = @tenant_id AND id = @id;
```
After editing the `.sql` files, **regenerate** with `sqlc generate` (do NOT hand-edit `db/sqlc/*.sql.go`). Confirm the column lists against each entity's real table (`gateway.fleets`, `gateway.vehicles`, `gateway.devices` — mono `serial` + `vehicle_id` + `status`, `gateway.app_users` — `email` + `role`).

---

#### `api/admin_*_read_handler_test.go` (test)

**Analogs:** `api/bff_isolation_test.go` (the two-tenant cross-leak proof — mirror its structure for the read path), `api/admin_handler_test.go` (admin handler/role-gate test harness), `api/tracking_handler_test.go` (read-handler + WithTenant test setup). Reuse the `admin_common_test.go` helpers. A read-path cross-tenant test (operator listing tenant A vs B, tenant-admin pinned to own) is the backend analog of the frontend ADMIN-06 concurrent test.

---

### Layer 2 — Frontend (`apps/admin-portal`) — patterns from RESEARCH + UI-SPEC (no code analog)

> There is no existing React/Next.js/TS code in this repo to copy. Every excerpt below is sourced from **RESEARCH.md** (verified patterns) and **08-UI-SPEC.md** (component contract). The planner should treat RESEARCH.md Patterns 1–3 as the authoritative templates.

#### `lib/auth.ts` — Auth.js v5 Zitadel OIDC session
**Source:** RESEARCH Pattern 1 (lines 209-249). Generic `type:"oidc"` provider against `OIDC_ISSUER` (reuse the Phase-6 issuer); persist `account.access_token` + `expires_at` in the `jwt` callback; expose via `session`. The portal needs its OWN confidential Zitadel client (RESEARCH Runtime Inventory / Open Q2) — distinct from the Phase-6 `heitsi-bff` JWT app.

#### `lib/bff.ts` — request-scoped `bffFetch` chokepoint (THE ADMIN-06 spine)
**Source:** RESEARCH Pattern 2 (lines 255-279) + the `{error,code,fields}` envelope reader (lines 410-419). The token is a **function argument**, never module state; `cache: "no-store"` on every call; `ADMIN_BFF_URL` is the only module-level constant. This single helper is what the frontend concurrent-leak test must exercise.

#### `app/(admin)/<entity>/page.tsx` — RSC reads
**Source:** RESEARCH Pattern 2 (lines 282-292). `await auth()` per-request → `bffFetch("/admin/customers", { token })` → render the UI-SPEC `.table`. These call the **Layer-1 read endpoints** this phase adds — the two layers meet here.

#### `lib/actions/<entity>.ts` — Server Action writes
**Source:** RESEARCH Pattern 2 (lines 295-306). `"use server"`, `await auth()`, `bffFetch(path, { token, method:"POST"/"PATCH", body })` → the Phase-7 `/admin/*` **write** endpoints (already shipped). Path/method/body per entity must match the Phase-7 routes in `routes.go` `mountAdminWriteRoutes` (lines 130-157) — that file is the contract the actions target.

#### `components/kit/*` — design-system primitives
**Source:** `08-UI-SPEC.md` Component Inventory (each row cites the canonical `.hs` CSS class) + `design/heitsi-hifi/hifi-styles.css` (adopt verbatim). The prototype `hifi-kit.jsx` (`Btn`, `Ico`, `Badge`, `AdminShell`, `HeitsiMark`) is **NOT present locally** — only `hifi-styles.css`, `index.html`, `tweaks-panel.jsx`, `README.md` are in `design/heitsi-hifi/`. Pull the JSX from the Claude Design project (link in `design/heitsi-hifi/README.md`) or rebuild against the CSS classes per the UI-SPEC.

> **REUSABLE-COMPONENT REQUIREMENT (user flag):** the kit primitives must be built as **shared, portable** components so the Phase-9 customer portal can consume them. Recommended home: a **shared workspace package** (e.g. `packages/ui` as a JS/TS package added to `pnpm-workspace.yaml`, kept SEPARATE from the Go `packages/` modules in `go.work` — RESEARCH Pitfall 7), OR `apps/admin-portal/components/kit` in Phase 8 with an explicit note to promote it to `packages/ui` when Phase 9 starts. The planner should decide the package boundary now and avoid baking admin-only assumptions (routes, role copy) into the kit. The prototype already ships both `AdminShell` AND `CustomerShell` in `hifi-kit.jsx`, confirming the shell/primitives are meant to be shared across both portals.

#### Tests — `lib/bff.concurrency.test.ts` (ADMIN-06 no-leak)
**Source:** RESEARCH Pattern 3 (lines 308-332) + Validation Architecture (lines 497-530). Vitest `Promise.all` over the REAL `bffFetch` path (not hand-stubbed). This is the success-criterion-#3 phase gate.

---

## Shared Patterns

### Backend: tenant scoping for gateway.* reads (NO RLS)
**Source:** `api/admin_common.go` `resolveTargetTenant` (lines 119-129) + `targetTenantFromQuery` (lines 171-173); `queries/admin_customer.sql` header comment.
**Apply to:** ALL Layer-1 read handlers + their SQL.
**Rule:** pass `tenantID` BOTH to `WithTenant` AND as an explicit sqlc `tenant_id` param; lead every SELECT WHERE with `tenant_id`. The role gate + explicit param ARE the enforcement — RLS does not cover gateway.* tenancy-root tables.

### Backend: WithTenant + nil-slice + ErrNoRows→404 read shape
**Source:** `api/tracking_handler.go` (`VehicleLocation` 31-66 detail; `VehicleTrips` 121-154 list).
**Apply to:** every Layer-1 read handler.

### Backend: role gate + BFF route-set isolation
**Source:** `api/middleware.go` `RequireRole` (lines 95-114) + `routes.go` `mountAdminRoutes` (109-117).
**Apply to:** new GET routes — `RequireRole("operator","tenant-admin")`, mounted in the admin set ONLY so customer/mobile 404 them.

### Backend: response + error helpers
**Source:** `routes.go` `writeJSON` (306-310), `middleware.go` `forbidden` (118-120), `admin_common.go` `mapWriteError`/`writeErrorMessage` (reads need only `writeJSON`/`forbidden` + `pgx.ErrNoRows`→404). `pgUUID`/`parseLimit` in `tracking_handler.go`.
**Apply to:** all Layer-1 read handlers.

### Frontend: per-request token forwarding (NEVER module state)
**Source:** RESEARCH Pattern 2 + Pitfalls 1-4.
**Apply to:** EVERY RSC read and EVERY Server Action write. The single chokepoint is `lib/bff.ts`. This is the frontend mirror of the backend's "tenant from verified context, never client-set" rule.

### Frontend: design system adoption (no Tailwind)
**Source:** RESEARCH Code Examples (lines 422-437) + UI-SPEC.
**Apply to:** `app/layout.tsx` — wrap in `.hs app` + `data-theme`; `@import`/copy `hifi-styles.css` verbatim. Ship the `[data-theme]` light/dark toggle.

---

## No Analog Found

| File | Role | Data Flow | Reason / Source to use instead |
|------|------|-----------|--------------------------------|
| All `apps/admin-portal/**` (Next.js app, Auth.js, Server Actions, RSC pages, kit components, Vitest tests) | frontend | request-response | **First JS app in the monorepo** — no React/TS code exists to copy. Use RESEARCH.md Patterns 1-3 + 08-UI-SPEC.md + `design/heitsi-hifi/hifi-styles.css`. |
| Root `package.json` / `pnpm-workspace.yaml` | config | — | No JS workspace exists (`go.work` is Go-only; `apps/` has only `.gitkeep`). Scaffold per RESEARCH Installation + Pitfall 7 (scope to `apps/*`, leave `go.work` untouched). |
| `components/kit/*` design primitives | component | — | Prototype `hifi-kit.jsx` is NOT local (only `hifi-styles.css` is). Pull from the Claude Design project (link in `design/heitsi-hifi/README.md`) or rebuild against the CSS classes per UI-SPEC. Build as a SHARED package for Phase-9 reuse. |

---

## Metadata

**Analog search scope:** `services/device-gateway/api/`, `services/device-gateway/queries/`, `services/device-gateway/db/sqlc/`, `services/device-gateway/cmd/admin-bff/`, `apps/`, `design/heitsi-hifi/`, repo root.
**Files scanned:** ~15 (read in full: `admin_customer_handler.go`, `admin_device_handler.go`, `admin_common.go`, `tracking_handler.go`, `routes.go`, `middleware.go`; inspected: `queries/admin_customer.sql`, query/sqlc dir listings, `design/heitsi-hifi/` contents, root workspace files).
**Key finding confirmed:** backend read endpoints have strong same-repo analogs (Phase-7 write handlers + existing read-model handlers); the frontend is fully greenfield with `hifi-styles.css` as the only local design asset and the prototype JSX still in the design project.
**Pattern extraction date:** 2026-06-24
