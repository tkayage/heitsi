# Phase 4: First Consumer End-to-End — Tracking, then Alerts + Device Health - Pattern Map

**Mapped:** 2026-06-21
**Files analyzed:** 28 (new/modified)
**Analogs found:** 26 / 28 (2 with no direct analog — consumer run-loop + NATS testcontainer helper)

All new work lands inside the single existing module `services/device-gateway` (one
go.work module, multiple `cmd/` binaries per RESEARCH §Recommended Project Structure). Every
analog below is in that module or in `packages/`.

## File Classification

| New/Modified File | Role | Data Flow | Closest Analog | Match Quality |
|-------------------|------|-----------|----------------|---------------|
| `consumer/consumer.go` (durable-pull bootstrap + run loop) | service | event-driven | `broker/provision.go` (jetstream setup) + RESEARCH Pattern 1 | role-match |
| `consumer/dedup.go` (processed_event tx helper) | service | event-driven | `ingest/repository.go` PersistMessage tx body | role-match |
| `cmd/tracking/main.go` | config (composition root) | event-driven | `main.go` + `cmd/simulator/main.go` | exact |
| `cmd/alert/main.go` | config (composition root) | event-driven | `main.go` + `cmd/simulator/main.go` | exact |
| `cmd/device-health/main.go` | config (composition root) | event-driven | `main.go` + `cmd/simulator/main.go` | exact |
| `cmd/bff/main.go` (read API server) | config (composition root) | request-response | `main.go` (HTTP serve block) | exact |
| `tracking/handler.go` (position effect) | service | event-driven → CRUD | `session/repository.go` Touch (WithTenant upsert) | role+flow-match |
| `tracking/state.go` (trip/stop/idle/distance) | service | transform | (none — new state machine) | no analog |
| `tracking/config.go` (thresholds) | config | — | `config.go` | exact |
| `alert/detector.go` (overspeed/ignition/sos) | service | transform | `ingest/normalize.go` alarm-bit mapping | role-match |
| `alert/lifecycle.go` (new→ack→resolved) | service | CRUD | `session/repository.go` (state transitions) | role-match |
| `alert/sweeper.go` (offline/gps-lost/net-lost) | service | event-driven (timer) | `session/sweeper.go` | exact |
| `alert/notification.go` (severity→channel request) | service | CRUD | `ingest/outbox.go` (row-emit projection) | role-match |
| `devicehealth/handler.go` (status→snapshot) | service | event-driven → CRUD | `session/repository.go` Touch upsert | role+flow-match |
| `api/tracking_handler.go` (location/route/trips) | controller | request-response | `api/health_handler.go` + `api/middleware.go` TenantFromContext | role-match |
| `api/alert_handler.go` (list + ack) | controller | request-response | `api/routes.go` mountProtectedRoutes + middleware | role-match |
| `api/health_read_handler.go` (`GET /devices/:id/health`) | controller | request-response | `api/health_handler.go` | role-match |
| `migrations/00010_read_model_tracking.sql` (route_point, trip, track_state) | migration | CRUD | `migrations/00006_read_model_rls.sql` | exact |
| `migrations/00011_read_model_alert.sql` (alert, notification_request) | migration | CRUD | `migrations/00006_read_model_rls.sql` | exact |
| `migrations/00012_read_model_device_health.sql` | migration | CRUD | `migrations/00006_read_model_rls.sql` | exact |
| `migrations/00013_processed_event.sql` | migration | CRUD | `migrations/00006_read_model_rls.sql` | exact |
| `queries/processed_event.sql` | model (sqlc) | CRUD | `queries/outbox.sql` (INSERT) + `queries/session.sql` | role-match |
| `queries/tracking.sql` (upsert/append/list) | model (sqlc) | CRUD | `queries/vehicle_location.sql` + `queries/session.sql` upsert | exact |
| `queries/alert.sql` | model (sqlc) | CRUD | `queries/session.sql` (state UPDATE) | role-match |
| `queries/device_health.sql` | model (sqlc) | CRUD | `queries/session.sql` UpsertLatestStateSeen | role-match |
| `internal/testsupport/nats.go` (StartNATS) | test (helper) | — | `internal/testsupport/postgres.go` StartPostgres | role-match |
| `consumer/dedup_test.go` (CDC-05 twice=one) | test | event-driven | `internal/isolation_test/isolation_test.go` | role-match |
| `tracking/state_test.go`, `alert/detector_test.go` | test (unit) | transform | existing `*_test.go` in `ingest/` (table-driven) | role-match |

## Pattern Assignments

### `consumer/consumer.go` (durable-pull bootstrap + run loop) — NO direct analog for the run loop

**Analog:** `broker/provision.go` for the jetstream connect/context shape; RESEARCH §Pattern 1 for the loop body.

**Imports + connect pattern** (clone `broker/provision.go:13-21,136-158`):
```go
import (
    "github.com/nats-io/nats.go"
    "github.com/nats-io/nats.go/jetstream"
)
// connect-with-timeout, fail-fast, honor ctx (provision.go:142-158)
nc, _ := nats.Connect(natsURL, nats.Timeout(connectTimeout), nats.RetryOnFailedConnect(false))
js, _ := jetstream.New(nc)
```

**Consumer create** — use `stream.CreateOrUpdateConsumer` (idempotent, mirrors `EnsureStream`'s
`CreateOrUpdateStream` at `provision.go:94-101`). `Durable` per concern, `FilterSubject` (singular)
for tracking/device-health, `FilterSubjects` (plural) for alert. `AckPolicy: AckExplicitPolicy`,
`MaxDeliver: -1` (SOS must never be Term'd away). See RESEARCH §Pattern 1 + §Code Examples.

> Note: `broker/provision.go` deliberately closes the NATS conn after provisioning (gateway never
> publishes from Go). Consumers INVERT this — they hold a long-lived connection and run
> `cons.Consume(handler)` under the shared shutdown ctx. Wire the goroutine + `consumeCtx.Stop()`
> exactly like `main.go:179-193` wires the sweeper/monitor goroutines under `shutdownCtx`.

---

### `consumer/dedup.go` (processed_event + effect in one tx) — the spine (CDC-05)

**Analog:** `ingest/repository.go:92-109` `PersistMessage` — the canonical "everything in ONE
`WithTenant` tx then the caller acts on success" shape. Consumers reuse it verbatim, substituting
`InsertProcessedEvent` + the effect for the raw+normalized inserts.

**Tx body to clone** (`ingest/repository.go:101-108`):
```go
return sharedconfig.WithTenant(ctx, r.pool, tenantID, func(tx pgx.Tx) error {
    qtx := r.q.WithTx(tx)
    // Phase-4: processed_event INSERT ... ON CONFLICT DO NOTHING (:execrows)
    n, err := qtx.InsertProcessedEvent(ctx, ...)
    if err != nil { return err }
    if n == 0 { return nil }            // duplicate → commit no-op, ack anyway
    return applyEffect(ctx, qtx, env)   // upsert/append/insert
})
// msg.Ack() ONLY after this returns nil (RESEARCH Pitfall 1: never ack before commit)
```

`WithTenant` contract: `packages/shared-config/tenant_tx.go:34-52` — sets `app.tenant_id` via
`set_config(...,true)` (transaction-local), commit/rollback resets it. Consumers pass
`env.TenantID` from the unmarshalled envelope.

**Envelope decode:** `packages/shared-events/envelope.go:24-49` — `json.Unmarshal(msg.Data(), &env)`
the bare body (no wrapper, confirmed Phase 3). `env.EventID` is the dedup key; `env.Payload` is the
event-type body (`positionBody`/`alarmBody`/`statusBody` shapes defined in `ingest/outbox.go:92-130`).

---

### `cmd/tracking|alert|device-health/main.go` (composition roots)

**Analog:** `main.go` (the canonical composition root) + `cmd/simulator/main.go:25-43` (the
small-cmd shape). Wire top-to-bottom, no DI framework:

1. `flag` parse + `MustLoadConfig()` (`main.go:38-44`, `config.go:55-70`).
2. `sharedlogger.New(cfg.LogLevel)` + `slog.SetDefault` (`main.go:49-52`).
3. `db.MustPool(ctx, cfg.DatabaseURL)` + `defer pool.Close()` (`main.go:56-57`).
4. `-migrate` flag branch calling `db.Migrate` (`main.go:62-69`, `db/migrate.go`).
5. Build consumer → `cons.Consume` goroutine under `signal.NotifyContext` shutdown ctx, mirror the
   sweeper goroutine + `*Done` channel drain gating before `pool.Close` (`main.go:154-241`).

Each `cmd/*/main.go` gets its own `Config` struct (clone `config.go`) adding the discretionary
thresholds (`GPS_JUMP_MAX_KMH`, `STOP_DEBOUNCE_SECONDS`, `OVERSPEED_SUSTAIN_SECONDS`,
`OFFLINE_CUTOFF`, `OVERSPEED_LIMIT_KMH`) as `env:"...,envDefault:"..."` fields — exactly the
`HeartbeatTimeout`/`SweepInterval` duration-field pattern at `config.go:27-29`.

---

### `cmd/bff/main.go` + `api/*_handler.go` (read APIs, read-model ONLY)

**Analog:** `main.go:86-150` (the `api.Handler(&api.HandlerConfig{...})` + hardened `*http.Server`
block) and `api/routes.go` for the mount seam.

**Handler shape** (`api/middleware.go:35-41` + RESEARCH §Code Examples):
```go
func (h *HandlerConfig) RouteHistory(w http.ResponseWriter, r *http.Request) {
    tenantID, ok := api.TenantFromContext(r.Context())   // middleware.go:35
    if !ok { forbidden(w); return }                       // middleware.go:111
    vehicleID, err := uuid.Parse(chi.URLParam(r, "id"))   // validate path param (V5)
    if err != nil { /* 400 */ }
    _ = sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
        // sqlc query with NO explicit WHERE tenant_id — FORCE RLS scopes it
        // (clone vehicle_location.sql:5-8 comment + GetVehicleLocationByVehicleID)
        return nil
    })
}
```

**Route mounting:** add a role-gated group like `api/routes.go:70-77` (`r.Use(RequireRole(...))`).
The acknowledge endpoint is `POST /alerts/:id/ack` — a write that still goes through `WithTenant`
(RLS WITH CHECK admits only the tenant's own alert). Reuse `writeJSON` (`api/routes.go:82-86`).

**Read query analog:** `queries/vehicle_location.sql:15-23` — note the deliberate **no
`WHERE tenant_id`** comment; cursor-by-`received_at` route query adds `WHERE vehicle_id=$1 AND
received_at > $2 ORDER BY received_at LIMIT $3` (still no tenant filter, RLS does it).

---

### `tracking/handler.go` / `devicehealth/handler.go` (effect = upsert/append)

**Analog:** `session/repository.go:81-97` `Touch` — the per-event `WithTenant` upsert. The
latest-location upsert clones `UpsertLatestStateSeen` (`queries/session.sql`):
```sql
INSERT INTO read_model.vehicle_latest_location (...) VALUES (...)
ON CONFLICT (tenant_id, vehicle_id) DO UPDATE SET ... = EXCLUDED...., updated_at = now();
```
`route_point` is append-only (plain INSERT). `pgtype`/uuid conversion helpers: copy `toPgUUID`
(`session/repository.go:193-195`), `toPgText` (200-205) verbatim — they are already duplicated
per-package by house convention.

---

### `alert/detector.go` (overspeed / ignition / SOS) — SOS predicate RESOLVED

**Analog:** `ingest/normalize.go:70-134` — the alarm-bit → `alarm_type` mapping. **SOS predicate is
now pinned (closes RESEARCH Open Q1):** JT808 alarm bit 0 normalizes to `alarm_type` containing
`"emergency"` with `severity == "critical"` (`normalize.go:75`). The alarm `payload.alarm_type` is a
comma-joined string (`normalize.go:118`), so the SOS branch is `strings.Contains(alarmType,
"emergency")` — check this BEFORE any dedup/debounce drop path (RESEARCH Pitfall 3).

Overspeed/ignition derive from `positionBody.Speed` / `positionBody.IgnitionStatus`
(`ingest/outbox.go:92-103`); ignition also on `statusBody.IgnitionStatus` (`outbox.go:118-130`) — the
alert consumer binds `FilterSubjects: [alarm, position, status]` (RESEARCH §Code Examples).

---

### `alert/sweeper.go` (offline / gps-lost / network-lost)

**Analog:** `session/sweeper.go:38-57` — clone the ticker EXACTLY (ctx-cancel select, Go-computed
cutoff for test-clock determinism, Warn-and-continue on error, no boot-time work). The offline
detection reuses the Phase-2 sweep substrate: `session.Repository.SweepStale`
(`session/repository.go:178-189`) reads `last_seen_at` over `device_latest_state`. For alert
emission per newly-offline device, wrap each in `WithTenant(tenantID)` (the sweep SCAN is the one
sanctioned tenant-unscoped read, like `SweepStale`; the alert WRITE is tenant-scoped).

---

### `migrations/00010-00013` (read-model tables + processed_event)

**Analog:** `migrations/00006_read_model_rls.sql` — clone EXACTLY for every new read-model table:
- tenant-leading PK (`PRIMARY KEY (tenant_id, ...)`, line 29)
- `GRANT SELECT, INSERT, UPDATE, DELETE ... TO heitsi_app` (line 41)
- `ENABLE` **and** `FORCE ROW LEVEL SECURITY` (lines 43-44)
- `tenant_isolation` policy `USING/WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id',
  true), '')::uuid)` (lines 51-53) — the fail-closed two-arg form
- `+goose Up` / `+goose Down` with `DROP TABLE IF EXISTS` (lines 18, 55-56)

**`processed_event` schema** (RESEARCH §Pattern 2): PK `(tenant_id, consumer, event_id)` — the
`consumer` column is mandatory (same event_id reaches all three consumers; each dedups
independently). Add to the embedded FS automatically via `migrations/embed.go` (`//go:embed *.sql`
— no change needed).

---

### `queries/processed_event.sql` + `queries/tracking|alert|device_health.sql`

**Analog:** `queries/outbox.sql` (explicit-id INSERT) and `queries/session.sql`
(`UpsertLatestStateSeen` ON CONFLICT, `SweepStale* :execrows`). House conventions enforced by
`sqlc.yaml` (`sql_package: pgx/v5`, `emit_pointers_for_null_types`): tenant_id is the FIRST param,
every value a bound `$N`, `:execrows` for rows-affected counts.

**InsertProcessedEvent** (RESEARCH §Pattern 2):
```sql
-- name: InsertProcessedEvent :execrows
INSERT INTO read_model.processed_event (tenant_id, event_id, consumer)
VALUES (@tenant_id, @event_id, @consumer)
ON CONFLICT (tenant_id, consumer, event_id) DO NOTHING;
```
`:execrows` → `0` = duplicate (skip effect, still ack), `1` = first delivery. Mirrors the
`:execrows` idiom proven in `queries/session.sql` SweepStaleSessions.

After writing queries, regenerate with `sqlc generate` (output to `db/sqlc/`, per `sqlc.yaml`).

---

### `internal/testsupport/nats.go` (StartNATS) — partial analog

**Analog:** `internal/testsupport/postgres.go:51-114` `StartPostgres` — the `t.Skip` on
`testing.Short()`, `t.Cleanup` container terminate, return-a-connection-string shape. Clone it for
NATS using `testcontainers-go/modules/nats` (**must add `@v0.43.0` to match core
`testcontainers-go v0.43.0`** — RESEARCH Pitfall 6). `nats.Run(ctx, "nats:2.11.x")`, JetStream on
by default; return the connection URL like `StartPostgres` returns the DSN.

---

### `consumer/dedup_test.go` (CDC-05 deliver-twice = one effect)

**Analog:** `internal/isolation_test/isolation_test.go:36-70` — the container-backed integration
test shape: `testing.Short()` skip, `StartPostgres` + `Migrate`, owner pool (seed reference) +
`heitsi_app` non-owner pool (RLS-policed effect), `require` assertions. Extend with `StartNATS`,
publish the same envelope twice through real JetStream redelivery, assert exactly one read-model row
+ one `processed_event` row.

**Unit tests** (`tracking/state_test.go`, `alert/detector_test.go`): table-driven, no containers
(run in `-short`); follow the existing `ingest/normalize_*_test.go` style.

## Shared Patterns

### Tenant Isolation (apply to EVERY consumer write + EVERY BFF read)
**Source:** `packages/shared-config/tenant_tx.go:34-52`
```go
sharedconfig.WithTenant(ctx, pool, tenantID, func(tx pgx.Tx) error {
    qtx := q.WithTx(tx)        // rebind sqlc querier onto the tenant-scoped tx
    // all SELECT/INSERT/UPDATE here are RLS-scoped to tenantID
    return nil
})
```
Consumers pass `env.TenantID` (from the envelope); BFF passes `api.TenantFromContext(...)`. Both hit
the same FORCE-RLS gate. Connect as `heitsi_app` (non-owner) in prod/tests, never the migration owner
(RESEARCH Pitfall 4).

### Idempotency (apply to all three consumers)
**Source:** RESEARCH §Pattern 2 + the tx shape of `ingest/repository.go:101-108`
processed_event INSERT ON CONFLICT DO NOTHING in the SAME tx as the effect; ack LAST. SOS branch
bypasses every dedup/debounce drop (RESEARCH Pitfall 3). Never `msg.Term()` an SOS-bearing message.

### Correlation-ID logging (apply to all binaries + handlers)
**Source:** `packages/shared-logger` via `main.go:49-52` (`sharedlogger.New` + `slog.SetDefault`) and
`api/middleware.go:57-59` (`correlationMiddleware` wrapping `sharedlogger.CorrelationID`). Consumers
log per-message with `event_id`/`tenant_id` fields; never log the DSN (threat T-00-10).

### Composition root + graceful shutdown (apply to all `cmd/*`)
**Source:** `main.go:154-241` — `signal.NotifyContext(ctx, os.Interrupt, SIGTERM)`, run background
loops under that ctx, `*Done` channels gate the deferred `pool.Close` so no in-flight tx/ack is
aborted at shutdown. Clone for each consumer's `cons.Consume` + sweeper goroutines.

### Migration embedding (no code change)
**Source:** `migrations/embed.go` (`//go:embed *.sql`) + `db/migrate.go` `Migrate`/`MigrateDown`.
New `00010+` files are picked up automatically; the `-migrate` flag (`main.go:62-69`) applies them.

## No Analog Found

| File | Role | Data Flow | Reason |
|------|------|-----------|--------|
| `consumer/consumer.go` (the `cons.Consume` run loop itself) | service | event-driven | No existing JetStream CONSUMER in repo — `broker/provision.go` only creates the STREAM and closes the conn. Loop body comes from RESEARCH §Pattern 1 (CITED nats.go README). Connect/jetstream-context shape IS cloned from provision.go. |
| `tracking/state.go` (trip/stop/idle/distance state machine) | service | transform | Genuinely new stateful compute; no telemetry state machine exists. Algorithm + thresholds are Claude's discretion (RESEARCH §Pattern 3, A4). Haversine is a small hand-written helper (RESEARCH §Don't Hand-Roll: "this you DO write"). |

## Metadata

**Analog search scope:** `services/device-gateway/{broker,ingest,session,api,cmd,db,migrations,queries,internal/testsupport,internal/isolation_test}`, `packages/{shared-events,shared-config,shared-logger}`
**Files scanned:** ~22 source files read in full or targeted
**Pattern extraction date:** 2026-06-21
**Open question resolved during mapping:** SOS predicate (RESEARCH Open Q1) — JT808 alarm bit 0 →
`alarm_type` contains `"emergency"`, `severity="critical"` (`ingest/normalize.go:75`).
