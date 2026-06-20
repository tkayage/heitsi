---
phase: 00-foundations-tenant-partitioned-schema
reviewed: 2026-06-20T00:00:00Z
depth: standard
files_reviewed: 26
files_reviewed_list:
  - packages/shared-config/tenant_tx.go
  - packages/shared-events/envelope.go
  - packages/shared-logger/logger.go
  - packages/shared-logger/middleware.go
  - services/device-gateway/main.go
  - services/device-gateway/config.go
  - services/device-gateway/api/routes.go
  - services/device-gateway/api/middleware.go
  - services/device-gateway/api/health_handler.go
  - services/device-gateway/db/pool.go
  - services/device-gateway/db/migrate.go
  - services/device-gateway/device/entity.go
  - services/device-gateway/device/repository.go
  - services/device-gateway/device/service.go
  - services/device-gateway/internal/testsupport/postgres.go
  - services/device-gateway/internal/testsupport/migrate.go
  - services/device-gateway/migrations/00001_schemas_and_extensions.sql
  - services/device-gateway/migrations/00002_reference_tables.sql
  - services/device-gateway/migrations/00003_telemetry_partitioned.sql
  - services/device-gateway/migrations/00004_event_command_session_tables.sql
  - services/device-gateway/migrations/00005_users_rbac.sql
  - services/device-gateway/migrations/00006_read_model_rls.sql
  - services/device-gateway/queries/device.sql
  - services/device-gateway/queries/vehicle_location.sql
  - infrastructure/postgres/Dockerfile
  - infrastructure/postgres/init/00-extensions.sql
  - infrastructure/docker/docker-compose.yml
  - services/device-gateway/Dockerfile
findings:
  critical: 2
  warning: 6
  info: 5
  total: 13
status: issues_found
---

# Phase 0: Code Review Report

**Reviewed:** 2026-06-20
**Depth:** standard
**Files Reviewed:** 26 (28 listed including generated sqlc + sqlc.yaml inspected)
**Status:** issues_found

## Summary

Phase 0 stands up the foundational service shell, the tenant-partitioned schema, the RLS read-model mechanism, the `WithTenant` transaction helper, and the shared logger/event-envelope packages. The overall design is sound and the multi-tenancy intent is consistently expressed (tenant-leading composite PKs, composite cross-tenant FKs, `FORCE ROW LEVEL SECURITY`, mandatory tenant params on sqlc queries).

However, the adversarial review surfaces two genuine correctness/isolation defects in the RLS layer that undermine the phase's central guarantee:

1. The `tenant_isolation` RLS policy reads `current_setting('app.tenant_id')` **without the `missing_ok` argument**, so any query against `read_model.vehicle_latest_location` outside a `WithTenant` transaction does not fail closed with "no rows" — it raises a runtime error (`unrecognized configuration parameter`). This is a fragile fail-mode that also makes the read model unqueryable by any legitimate non-tenant maintenance path and produces error-leaking behavior instead of clean isolation.
2. `WithTenant` binds `app.tenant_id` via `set_config(..., true)` but performs **no validation that `fn` actually runs every statement on the same `tx`** and, more importantly, the helper's value is set as transaction-local while the device `Repository` runs entirely **outside** any `WithTenant`/transaction on the raw pool — so the two tenant-isolation mechanisms (param-scoping vs RLS) are wired to different code paths with no shared enforcement seam. Combined with the policy not being fail-closed, a read-model query accidentally issued on the bare pool errors rather than being safely empty.

Per review scope, the deferred-auth header seam (`X-Tenant-ID` / `X-Role`) is NOT reported as a finding — it is a documented, accepted Phase-0 boundary.

## Critical Issues

### CR-01: RLS policy uses `current_setting` without `missing_ok` — not fail-closed, errors instead of isolating

**File:** `services/device-gateway/migrations/00006_read_model_rls.sql:42-43`

**Issue:** The policy is defined as:

```sql
CREATE POLICY tenant_isolation ON read_model.vehicle_latest_location
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);
```

`current_setting('app.tenant_id')` with the single-argument form raises `ERROR: unrecognized configuration parameter "app.tenant_id"` whenever the GUC has never been set on the connection (e.g. a query that escaped the `WithTenant` wrapper, a fresh pooled connection, an admin/maintenance query, or a misconfigured consumer). Because RLS evaluates the `USING` clause per row, this turns a tenant-context-less read into a hard error rather than a safe empty result set.

This matters for two reasons:
- It is not fail-closed in the conventional sense — it fails *loud* with a leaking internal error, and any code path that swallows the error (or surfaces it to a client) reveals server internals (threat T-00-10 spirit).
- It couples correctness to the GUC always being present, which is exactly the brittle condition the pooled-connection guidance warns against. A single missing `set_config` anywhere in a future consumer silently becomes a 500 storm rather than clean isolation.

**Fix:** Use the three-argument `missing_ok=true` form and coerce the empty/absent case to a non-matching sentinel so an un-set context yields zero rows (true fail-closed), not an error:

```sql
CREATE POLICY tenant_isolation ON read_model.vehicle_latest_location
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);
```

With `missing_ok=true` an unset GUC returns `NULL`; `tenant_id = NULL` is `NULL` (not true), so no row is visible and no error is raised. Confirm the integration test asserts the *no-context* case returns zero rows, not an error.

### CR-02: RLS policy and grants omit `DELETE`/full-command coverage; `WITH CHECK` + default `FOR ALL` interaction unverified for the seed path

**File:** `services/device-gateway/migrations/00006_read_model_rls.sql:36-43`

**Issue:** Two coupled gaps in the read-model isolation surface:

1. The grant is `GRANT SELECT, INSERT, UPDATE ... TO heitsi_app` — `DELETE` is omitted. The single `tenant_isolation` policy is `FOR ALL` (the default), so it *would* police a DELETE, but the role cannot DELETE at all. If any Phase-4 read-model reconciliation needs to remove stale rows under tenant scope, it will fail with a permission error that looks like an isolation bug. More importantly, the asymmetry (can INSERT/UPDATE but not DELETE) is undocumented and likely unintentional given the table is an upserted snapshot.

2. The policy relies on a single `FOR ALL` policy to cover SELECT/INSERT/UPDATE. The `WITH CHECK` on UPDATE is evaluated against the *new* row only; the `USING` clause gates which existing rows are visible to update. This is correct, but there is no test-visible assertion that a cross-tenant UPDATE (read tenant A's row id while in tenant B's context) is blocked — only the SELECT negative case is described in `queries/vehicle_location.sql`. An UPDATE that targets a row by `vehicle_id` without a tenant predicate relies entirely on `USING` hiding the row; this should be explicitly proven.

**Fix:** Make the command coverage explicit and intentional:

```sql
GRANT SELECT, INSERT, UPDATE, DELETE ON read_model.vehicle_latest_location TO heitsi_app;
```

(or document why DELETE is deliberately withheld). Add an integration assertion that an UPDATE issued under tenant B's context against tenant A's `vehicle_id` affects zero rows. If finer control is wanted, split into per-command policies (`FOR SELECT`, `FOR INSERT WITH CHECK`, `FOR UPDATE USING ... WITH CHECK`) so the intent is self-documenting.

## Warnings

### WR-01: `runMigrations` ignores `ctx` cancellation for the `sql.Open` handle and silent multi-instance migration race risk

**File:** `services/device-gateway/main.go:54-61, 82-90`

**Issue:** `-migrate` is the documented explicit migration path, which is good. But `db.Migrate` runs `goose.UpContext` with no advisory lock or single-flight guard. The comment claims migrations are "never silently at boot in a multi-instance deploy," yet nothing prevents two operators (or two CI jobs) running `-migrate` concurrently against the same database. goose does not take a session advisory lock by default across all versions; concurrent `create_parent`/DDL in 00003 can deadlock or partially apply. For a solo-dev deploy this is low-probability, but the code asserts a safety property it does not enforce.

**Fix:** Wrap the migration run in a Postgres advisory lock so concurrent runners serialize:

```go
// before goose.UpContext
if _, err := sqlDB.ExecContext(ctx, "SELECT pg_advisory_lock(hashtext('heitsi_migrations'))"); err != nil {
    return err
}
defer sqlDB.ExecContext(context.Background(), "SELECT pg_advisory_unlock(hashtext('heitsi_migrations'))")
```

### WR-02: `http.ListenAndServe` has no timeouts — slow-loris / resource exhaustion exposure

**File:** `services/device-gateway/main.go:73`

**Issue:** The server is started with the package-level `http.ListenAndServe`, which builds an `http.Server` with **no `ReadTimeout`, `ReadHeaderTimeout`, `WriteTimeout`, or `IdleTimeout`**. A single slow client can hold a connection (and goroutine) open indefinitely. For an internet-adjacent gateway this is a denial-of-service vector and is trivially avoidable. There is also no graceful-shutdown path (no `Shutdown(ctx)` on SIGTERM), so in-flight requests are dropped on deploy.

**Fix:** Construct an explicit `*http.Server` with timeouts and wire `Shutdown`:

```go
srv := &http.Server{
    Addr:              addr,
    Handler:           router,
    ReadHeaderTimeout: 5 * time.Second,
    ReadTimeout:       15 * time.Second,
    WriteTimeout:      15 * time.Second,
    IdleTimeout:       60 * time.Second,
}
// ... ListenAndServe in a goroutine; signal.NotifyContext + srv.Shutdown(ctx) on SIGTERM
```

### WR-03: `MustPool` does not configure pool sizing, health-check, or connection lifetime

**File:** `services/device-gateway/db/pool.go:19-29`

**Issue:** `pgxpool.New(ctx, dsn)` is used with defaults. The CLAUDE.md stack guidance explicitly says "Configure `MaxConns`, health-check, and `lifecycle` per service." Defaults give `MaxConns = max(4, numCPU)` and no `MaxConnLifetime`/`MaxConnIdleTime`/`HealthCheckPeriod`. On the gateway's hot path this risks connection pile-ups and stale connections after a DB failover. Also, `pgxpool.New` accepts the *startup* `ctx` (here `context.Background()`), which is fine, but no `pgxpool.ParseConfig` is used so there is no place to set RLS-relevant `AfterConnect`/`BeforeAcquire` hooks later — a seam the RLS design will eventually need to guarantee `app.tenant_id` is reset.

**Fix:** Parse a config and set explicit lifecycle bounds:

```go
poolCfg, err := pgxpool.ParseConfig(dsn)
// poolCfg.MaxConns = 10; poolCfg.MaxConnLifetime = time.Hour
// poolCfg.MaxConnIdleTime = 30*time.Minute; poolCfg.HealthCheckPeriod = time.Minute
pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
```

### WR-04: `WithTenant` cannot guarantee `fn` runs on `tx` — RLS context can be silently bypassed by a caller using the pool

**File:** `packages/shared-config/tenant_tx.go:34-52`

**Issue:** `WithTenant` sets `app.tenant_id` transaction-locally and passes the `pgx.Tx` to `fn`. The isolation guarantee holds **only if every statement in `fn` is executed on that exact `tx`**. Nothing in the type system prevents `fn` from closing over the original `*pgxpool.Pool` and issuing a query on a *different* pooled connection — which would run with no tenant GUC set and (per CR-01) error out, or under another borrower's leftover GUC. The doc comment asserts strong isolation ("a row belonging to any other tenant is invisible") but that property is only as strong as caller discipline. The device `Repository` (`repository.go:23`) is in fact constructed over the bare `pool`, demonstrating the two code paths already diverge.

**Fix:** This is partly a design seam for later phases, but at minimum: (a) document that `fn` MUST use only the provided `tx`; (b) consider exposing a `*sqlc.Queries` built from `tx` to `fn` rather than a raw `pgx.Tx`, so the closure has no easy handle to the pool; (c) ensure the read-model repository constructor takes a `pgx.Tx`/`DBTX` and is never handed the pool directly.

**Resolution:** Accepted — gateway repo correctly uses explicit tenant_id params; WithTenant is for RLS read_model paths only. The device `Repository` queries the GATEWAY schema (no RLS, D-09) using explicit `tenant_id` sqlc parameters (TEN-01), which is correct by design and deliberately NOT routed through `WithTenant`. Left as-is.

### WR-05: `Ready` probe timeout derives from request context but liveness path has no upper bound on JSON encode failure

**File:** `services/device-gateway/api/health_handler.go:21-33`; `api/routes.go:82-86`

**Issue:** Minor robustness gaps in the response helper used by health/ready and all handlers: `writeJSON` calls `w.WriteHeader(status)` then `json.NewEncoder(w).Encode(body)` and discards the encode error (`_ =`). For the fixed maps used here this never fails, but the pattern will be copied (this file is explicitly "THE template every later service is cloned from"). Once domain handlers encode arbitrary structs, a marshal failure after `WriteHeader` produces a truncated/!corrupt 200 body with no log. Because this is the canonical template, the swallowed error will propagate as a latent defect across services.

**Fix:** In the template helper, marshal first, then write, and log on failure via the request-scoped logger:

```go
b, err := json.Marshal(body)
if err != nil { /* log via LoggerFromContext, write 500 */ return }
w.Header().Set("Content-Type", "application/json")
w.WriteHeader(status)
_, _ = w.Write(b)
```

### WR-06: `go mod download all || true` masks dependency-resolution failures in the build

**File:** `services/device-gateway/Dockerfile:22`

**Issue:** `RUN go mod download all || true` unconditionally succeeds even when module download fails. This defeats the purpose of the dependency-cache layer: a genuine resolution failure (typo in go.mod, unreachable proxy, checksum mismatch) is hidden until the later `go build`, producing a confusing failure far from the cause and potentially a partially-populated cache. The `|| true` is a code smell that suppresses a meaningful error.

**Fix:** Drop the `|| true`. If the intent is to tolerate the workspace not having all go.sum files yet, use a targeted command (e.g. download per-module with the workspace) and let real failures surface:

```dockerfile
RUN go mod download all
```

## Info

### IN-01: `InsertVehicleLocation` query / params omit `received_at`/`speed`/`heading` columns the SELECTs return

**File:** `services/device-gateway/queries/vehicle_location.sql:25-28`

**Issue:** The INSERT writes only `(tenant_id, vehicle_id, device_id, latitude, longitude)` but `RETURNING` (and the list/get queries) include `speed, heading, last_position_at`. For the Phase-0 isolation proof this is fine (those columns are nullable), but as a seed/upsert path it silently drops fields a caller might expect to persist, and there is no `ON CONFLICT` despite the table being a `(tenant_id, vehicle_id)` upsert snapshot — a second insert for the same key will raise a PK violation rather than upserting.

**Fix:** When Phase 4 fills this, make it `INSERT ... ON CONFLICT (tenant_id, vehicle_id) DO UPDATE SET ...` and include the full column set.

### IN-02: Hardcoded dev credentials in init script and Dockerfile-built role

**File:** `infrastructure/postgres/init/00-extensions.sql:25`; `services/device-gateway/migrations/00001_schemas_and_extensions.sql:34`

**Issue:** `CREATE ROLE heitsi_app LOGIN PASSWORD 'heitsi_app_dev'` is duplicated in both the image init and the migration. These are explicitly dev-only and documented as such, so this is not a production-secret leak — but the password literal now lives in two places that must stay in sync, and the migration creating a LOGIN role with a fixed password will also run against staging/prod databases if those migrations are applied there, planting a known-password role outside dev. 

**Fix:** Make the migration's role creation conditional on a dev flag, or create the role without a password in the migration (let the operator set it), so production migration runs don't plant `heitsi_app` with a published password. At minimum document that migration 00001 must not be applied to environments where `heitsi_app_dev` is unacceptable.

### IN-03: Migration 00001 `Down` drops `read_model`/`gateway` but `GRANT USAGE` on `partman` to `heitsi_app` is never revoked, and role is never dropped

**File:** `services/device-gateway/migrations/00001_schemas_and_extensions.sql:44-53`

**Issue:** The `Down` is asymmetric: `Up` creates the `heitsi_app` role and grants USAGE on three schemas; `Down` drops only `read_model` and `gateway` schemas (CASCADE) but leaves the `heitsi_app` role and its `partman` USAGE grant behind. The reversibility test (`MigrateAndRollback`) will pass because dropping schemas implicitly drops their grants, but the role persists across a full down-migration, so a subsequent `Up` hits the `IF NOT EXISTS` role branch — benign, but "rolls every migration back to the empty state" (migrate.go:43) is not literally true.

**Fix:** Either document that the role is intentionally image-scoped and not migration-owned (consistent with the partman comment), or drop the role in 00001 Down guarded by existence. Prefer documenting, since the role is shared with the image init.

### IN-04: `dockerfileContextDir` hardcodes "four levels up" path arithmetic

**File:** `services/device-gateway/internal/testsupport/postgres.go:124-134`

**Issue:** The Dockerfile build-context path is computed as `filepath.Join(dir, "..","..","..","..")`. This is brittle: any move of the testsupport package breaks the path silently at runtime (test failure far from the cause). It is correct today but is a magic relative-depth that will rot.

**Fix:** Resolve the repo root via a stable anchor (e.g. walk up to the directory containing `go.work`) instead of a fixed `../../../..`.

### IN-05: `envelope.go` `Envelope` is defined but unused in Phase 0; `VehicleID` omitempty vs non-pointer `DeviceID`

**File:** `packages/shared-events/envelope.go:24-49`

**Issue:** The envelope is a forward-compat contract (intentionally unused in Phase 0, acceptable). One consistency note for when it is wired: `DeviceID uuid.UUID` is a non-pointer with no `omitempty`, so a not-yet-resolved device serializes as the all-zero UUID `00000000-...` rather than being omitted, while `VehicleID` is a pointer with `omitempty`. If a device-less event is ever valid, the zero-UUID will be indistinguishable from "unset" on the wire. Not a Phase-0 defect; flag for the publishing phase.

**Fix:** Decide whether `DeviceID` is always present (current assumption) and document it, or make it a pointer for symmetry when the publish path lands.

---

_Reviewed: 2026-06-20_
_Reviewer: Claude (gsd-code-reviewer)_
_Depth: standard_
