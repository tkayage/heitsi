# Phase 02: Gateway State + Sessions - Pattern Map

**Mapped:** 2026-06-20
**Files analyzed:** 10 (6 new, 4 modified)
**Analogs found:** 10 / 10

## File Classification

| New/Modified File | Role | Data Flow | Closest Analog | Match Quality |
|-------------------|------|-----------|----------------|---------------|
| `session/repository.go` (NEW) | repository | CRUD / transform | `ingest/repository.go` | exact (same role + WithTenant tx) |
| `session/service.go` (NEW) | service | event-driven (conn lifecycle) | `ingest/service.go` + `device/service.go` | role-match |
| `session/registry.go` (NEW) | store (in-memory) | request-response (socket routing) | `tcp/server.go` `conns`/`connMu` map | role-match (same map+mutex shape) |
| `session/sweeper.go` (NEW) | service (goroutine) | batch (periodic UPDATE) | `tcp/server.go` `Serve` ctx-driven loop | partial (ticker loop is new; ctx/shutdown pattern matches) |
| `queries/session.sql` (NEW) | query | CRUD | `queries/ingest.sql` + `queries/device.sql` | exact |
| `migrations/00008_session_instance_routing.sql` (NEW) | migration | DDL | `migrations/00004_event_command_session_tables.sql` | exact (same table) |
| `config.go` (MODIFY) | config | — | `config.go` (existing struct) | exact (extend in place) |
| `tcp/server.go` (MODIFY) | controller | event-driven | `tcp/server.go` `handleConn` | self (extend existing) |
| `ingest/service.go` (MODIFY) | service | request-response | `ingest/service.go` `Handle` | self (add Touch alongside) |
| `main.go` (MODIFY) | config (composition root) | — | `main.go` TCP/HTTP wiring | self (add goroutine + deps) |
| `session/*_test.go` (NEW) | test | integration | `ingest/ingest_e2e_test.go` + `internal/testsupport` | exact |

## Pattern Assignments

### `session/repository.go` (repository, CRUD via WithTenant tx)

**Analog:** `services/device-gateway/ingest/repository.go`

**Imports + struct + constructor pattern** (lines 10-35) — mirror exactly (pool + sqlc querier):
```go
import (
	"context"
	"github.com/google/uuid"
	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository struct {
	pool *pgxpool.Pool
	q    *sqlc.Queries
}
func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool, q: sqlc.New(pool)}
}
```

**Tenant-scoped multi-statement tx pattern** (lines 92-129, `PersistMessage`) — the canonical shape for `OpenSession` (supersede-then-insert in ONE tx) and `Touch` (session UPDATE + latest-state upsert in one tx):
```go
return sharedconfig.WithTenant(ctx, r.pool, tenantID, func(tx pgx.Tx) error {
	qtx := r.q.WithTx(tx)
	rawID, err := qtx.InsertDeviceRawMessage(ctx, raw)
	if err != nil {
		return err
	}
	// ... more qtx.* calls, all atomic ...
	return nil
})
```

**UUIDv7 minting + param mapping** — mint in the repository/service layer (STATE.md D-04), convert with the local `toPgUUID` helper (lines 198-202, copy verbatim):
```go
func toPgUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}
```
Mint with `uuid.NewV7()` (see `ingest_e2e_test.go:44` `uuid.Must(uuid.NewV7())` for the call form).

**Tenant-UNSCOPED method pattern (for the all-tenant Sweep)** (lines 55-81, `ResolveTenant`): the sweep `UPDATE` spans all tenants, so — exactly like `ResolveTenant` — it calls `r.q.<Method>(ctx, ...)` directly on the pooled querier, OUTSIDE `WithTenant`. This is the sanctioned non-tenant-scoped path (gateway schema is `tenant_id`-scoping only, no RLS). Return `:execrows` row count for the swept log line.

---

### `session/service.go` (service, conn-lifecycle event-driven)

**Analog:** `services/device-gateway/ingest/service.go` (sentinel errors + Service struct + NewService) and `services/device-gateway/device/service.go` (thin service-over-repository).

**Sentinel error + doc-comment style** (`ingest/service.go` lines 12-38): declare any `session`-package sentinels (e.g. a best-effort `Touch` is log-and-continue, not a sentinel) with the same `var ( ... )` block + behavior-describing comments.

**Service struct + constructor** (`ingest/service.go` lines 45-63): hold the `*Repository`, plus the `gateway_instance_id` (from config) needed on every `Open`. Provide a `NewService(repo, instanceID)` plus a test variant if a clock needs injecting (mirror `NewServiceWithReassembler` for injectable test seams — see Pitfall 5 / injectable cutoff).

**Open/supersede-then-insert (criterion 3 + Pitfall 4)** — implement `Open` as the supersede-then-insert tx documented in RESEARCH Pattern 3/4; it sets `gateway_instance_id` on the new row. Repository tx shape comes from `ingest/repository.go:92-129` above.

---

### `session/registry.go` (store, per-pod in-memory socket map)

**Analog:** `services/device-gateway/tcp/server.go` lines 56-59 (`conns map[net.Conn]struct{}` + `connMu sync.Mutex`) and its track/untrack methods (lines 153-176).

**Exact shape to mirror** (the existing per-pod conn map, re-keyed by device_id):
```go
// tcp/server.go (the analog being generalized)
wg     sync.WaitGroup
connMu sync.Mutex
conns  map[net.Conn]struct{}

func (s *Server) trackConn(conn net.Conn)   { s.connMu.Lock(); s.conns[conn] = struct{}{}; s.connMu.Unlock() }
func (s *Server) untrackConn(conn net.Conn) { s.connMu.Lock(); delete(s.conns, conn); s.connMu.Unlock() }
```
The new `Registry` is the identical lock+map idiom, keyed `map[uuid.UUID]net.Conn` (device_id → live socket), with `Bind`/`Unbind`/`Get` (RESEARCH Pattern 4). Use `sync.RWMutex` so `Get` (read) is concurrent. Co-locate with `tcp.Server` (the existing conn-tracking owner). `registry_test.go` must pass under `-race`.

---

### `session/sweeper.go` (service goroutine, periodic batch UPDATE)

**Analog:** `services/device-gateway/tcp/server.go` `Serve` (lines 116-151) for the ctx-cancellation loop + shutdown semantics, and `main.go` (lines 122-126) for how a long-lived goroutine is started under `shutdownCtx`.

**Ticker + ctx.Done loop** (RESEARCH Pattern 2, verbatim target shape):
```go
func (s *Sweeper) Run(ctx context.Context) {
	t := time.NewTicker(s.interval) // ~30s, from cfg.SweepInterval
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			cutoff := time.Now().UTC().Add(-s.timeout) // computed in Go, passed as $1 (Pitfall 5)
			n, err := s.repo.SweepStale(ctx, cutoff)
			if err != nil {
				s.log.Warn("sweep failed", "error", err)
				continue
			}
			if n > 0 {
				s.log.Info("swept stale sessions offline", "count", n)
			}
		}
	}
}
```
Cutoff is computed in Go and passed as a query param (`$1`) so the sweep is deterministic under a test clock (Pitfall 5). `SweepStale` calls the tenant-UNSCOPED repo method (see `ResolveTenant` analog above).

---

### `queries/session.sql` (query, CRUD)

**Analog:** `services/device-gateway/queries/ingest.sql` (annotation conventions, header doc) and `queries/device.sql` (`GetDeviceBySerialAny :many` for the unscoped-query annotation).

**Annotation conventions from `ingest.sql`** (lines 9-24): `tenant_id` is the FIRST column on every tenant-scoped write; `id`/`created_at`/`updated_at` are never supplied (defaults); every value is a bound `$N` placeholder (injection-safe). Header doc-comment block precedes the queries.

**sqlc annotations to use** (verified present in this codebase):
- `:one ... RETURNING id` — the established insert-returning-PK form (`ingest.sql:26-34`). Use for `OpenSession` if returning the row PK, or mint the UUID in Go and use `:exec`.
- `:many` — `device.sql:24` (`GetDeviceBySerialAny`).
- `:exec` / `:execrows` — RESEARCH Pattern 1/2 specifies `:exec` for `TouchLastSeen`/`UpsertLatestStateSeen` and `:execrows` for `SweepStaleSessions`/`SweepStaleLatestState` (row count → sweep log).

**Concrete query bodies:** RESEARCH §Code Examples Pattern 1 (`TouchLastSeen`, `UpsertLatestStateSeen`) and Pattern 2 (`SweepStaleSessions`, `SweepStaleLatestState`) give the exact SQL; mirror the `ON CONFLICT (tenant_id, device_id) DO UPDATE` upsert form against the `(tenant_id, device_id)` PK from `migrations/00004` lines 202-216.

After editing: run `sqlc generate` and commit `db/sqlc/*.go` (established convention — see `sqlc.yaml` and STATE.md).

---

### `migrations/00008_session_instance_routing.sql` (migration, DDL)

**Analog:** `services/device-gateway/migrations/00004_event_command_session_tables.sql` (the file that created `device_connection_session`, lines 180-216) and `migrations/00007_global_device_serial_unique.sql` (the sanctioned non-tenant-leading index precedent).

**Goose up/down + index conventions** (00004 lines 17, 193-198, 218-220):
```sql
-- +goose Up
ALTER TABLE gateway.device_connection_session
    ADD COLUMN gateway_instance_id text;  -- owning replica; rediscoverable on reconnect
-- partial index for "active session for a device" (routing) + the sweep WHERE:
CREATE INDEX device_connection_session_active_idx
    ON gateway.device_connection_session (tenant_id, device_id)
    WHERE disconnected_at IS NULL;
CREATE INDEX device_connection_session_lastseen_idx
    ON gateway.device_connection_session (last_seen_at)
    WHERE disconnected_at IS NULL;  -- the one sanctioned non-tenant-leading index (sweep support)
-- +goose Down
DROP INDEX IF EXISTS gateway.device_connection_session_lastseen_idx;
DROP INDEX IF EXISTS gateway.device_connection_session_active_idx;
ALTER TABLE gateway.device_connection_session DROP COLUMN IF EXISTS gateway_instance_id;
```
The existing index naming (`device_connection_session_*_idx`, 00004 lines 193-198) and the down-section ordering (reverse of up, 00004 lines 218-230) are the conventions to match. The non-tenant-leading `last_seen_at` partial index is justified by the all-tenant sweep, analogous to the global `UNIQUE(serial)` in 00007. Migration is applied via the `-migrate` flag (`main.go:36`, `db/migrate.go`); the goose version table lives in `public` (survives `DROP SCHEMA gateway`).

---

### `config.go` (config — extend existing struct)

**Analog:** `services/device-gateway/config.go` (the whole file, lines 9-27).

**Add three fields to the existing `Config` struct** (mirror the `env:"..." envDefault:"..."` tags on lines 11-15):
```go
HeartbeatTimeout  time.Duration `env:"HEARTBEAT_TIMEOUT" envDefault:"180s"`
SweepInterval     time.Duration `env:"SWEEP_INTERVAL" envDefault:"30s"`
GatewayInstanceID string        `env:"GATEWAY_INSTANCE_ID"` // default = os.Hostname() if empty
```
caarlos0/env parses Go `time.Duration` from strings like `180s` natively. For `GatewayInstanceID`, default to `os.Hostname()` when the env is empty (K8s sets `HOSTNAME` to the pod name — Assumption A1) — do this in `MustLoadConfig` after `env.Parse` (lines 21-27), keeping the no-side-effect composition-root convention. Confirm `HeartbeatTimeout ≥ readDeadline` (tcp `readDeadline = 180s`, `tcp/server.go:29`) so the read deadline reaps a quiet conn before the sweep offlines it (Pitfall 2).

---

### `tcp/server.go` (controller — extend handleConn)

**Analog (self):** `services/device-gateway/tcp/server.go`.

**Wiring seam** (`ServerConfig`, lines 34-42): add `Session *session.Service`, `Registry *session.Registry`, and `InstanceID string` to `ServerConfig` (same shape as the existing `Ingest *ingest.Service` field) and thread into `Server` (lines 45-59) + `NewServer` (lines 62-74).

**Connection lifecycle hooks** (`handleConn`, lines 182-248): `session.Open` is called on the first resolvable frame (tenant must be resolved first — the resolve happens inside `ingest.Handle`, so `Open` is wired where the tenant/device becomes known, then `Registry.Bind(deviceID, conn)`); `session.Close` + `Registry.Unbind` go in the `defer` block alongside the existing `defer conn.Close()` / `defer s.untrackConn(conn)` (lines 183-184). A session-write error must NOT drop the conn or suppress the ACK — follow the existing `connLog.Warn(...)` + `continue`/best-effort idiom (lines 218-246, Pitfall 3).

---

### `ingest/service.go` (service — add Touch alongside the write-path)

**Analog (self):** `services/device-gateway/ingest/service.go` `Handle` (lines 80-214).

**Touch on every frame** (criterion 1): `Handle` is the single per-frame chokepoint (incl. 0x0002 heartbeat — the heartbeat case is lines 115-121). Wire a `session.Touch(ctx, tenantID, deviceID, serverTime)` call after the tenant is resolved (line 94) so EVERY message type bumps `last_seen_at`. Keep it best-effort: a `Touch` error logs-and-continues and never suppresses the existing ACK return (lines 208-213) — same persist-then-ACK invariant the file already enforces. Decide synchronous vs best-effort-on-error per Open Question 1 (recommendation: synchronous + best-effort-on-error).

---

### `main.go` (composition root — construct deps + start sweeper)

**Analog (self):** `services/device-gateway/main.go` (TCP/HTTP wiring, lines 79-126).

**Construction order** (mirror lines 84-89 where `ingest.NewRepository → ingest.NewService → tcp.NewServer` are chained):
```go
sessionRepo := session.NewRepository(pool)
registry := session.NewRegistry()
sessionSvc := session.NewService(sessionRepo, cfg.GatewayInstanceID)
sweeper := session.NewSweeper(sessionRepo, logger, cfg.SweepInterval, cfg.HeartbeatTimeout)
```
Pass `sessionSvc` + `registry` + `cfg.GatewayInstanceID` into the `tcp.ServerConfig` (lines 85-89). Start the sweeper as a goroutine under the SAME `shutdownCtx` the TCP/HTTP listeners use (lines 122-126 is the exact pattern):
```go
go sweeper.Run(shutdownCtx) // cancelled by the shared shutdown context
```
The sweeper holds no in-flight tx that blocks `pool.Close`, but if it can be mid-`UPDATE` at shutdown, gate `pool.Close` on its completion the way `tcpDone` gates it (lines 122-157).

---

### `session/*_test.go` (test, integration via testcontainers)

**Analog:** `services/device-gateway/ingest/ingest_e2e_test.go` (lines 1-90) + `internal/testsupport/postgres.go` (`StartPostgres`, lines 51-114) + `testsupport.Migrate`.

**Harness boilerplate** (`ingest_e2e_test.go` lines 30-50):
```go
if testing.Short() {
	t.Skip("skipping container-backed ... in -short mode")
}
adminDSN, _ := testsupport.StartPostgres(t)
testsupport.Migrate(t, ctx, adminDSN)
pool, err := pgxpool.New(ctx, adminDSN)
require.NoError(t, err)
defer pool.Close()
// seed tenant + device (serial == devicePhone)
```
Seed pattern (lines 44-50): mint `uuid.Must(uuid.NewV7())` for tenant/device, `seedTenant(...)`, INSERT into `gateway.devices`. Assert state with direct `pool.QueryRow("SELECT count(*) ...")` against `gateway.device_connection_session` / `gateway.device_latest_state` (lines 79-88 form).

**Per-criterion tests** (RESEARCH Validation Architecture, all Wave 0):
- `restart_test.go` — crit 2: open session, build a NEW Service/Sweeper against the SAME DB inside the window → assert still online + mapping intact; advance cutoff past timeout → assert sweep offlines.
- `multireplica_test.go` — crit 3: two `gateway_instance_id`s; assert active session records owning instance, rediscoverable on reconnect.
- `sweeper_test.go` — idempotent sweep, injectable cutoff (Pitfall 5).
- `registry_test.go` — Bind/Unbind/Get under `-race`.
- Extend `ingest/ingest_e2e_test.go` — assert a session + `device_latest_state` row with fresh `last_seen_at` after the heartbeat-bearing sequence.

## Shared Patterns

### Tenant-scoped write (WithTenant tx)
**Source:** `packages/shared-config/tenant_tx.go` (lines 34-52) + `services/device-gateway/ingest/repository.go` (lines 101-128)
**Apply to:** `session/repository.go` `OpenSession`, `Touch`, `Close` (every per-device write).
```go
func WithTenant(ctx context.Context, pool *pgxpool.Pool, tenantID uuid.UUID, fn func(pgx.Tx) error) error {
	// Begin → SET LOCAL app.tenant_id (transaction-local, $1 param) → fn(tx) → Commit/Rollback
}
```
Usage: `sharedconfig.WithTenant(ctx, r.pool, tenantID, func(tx pgx.Tx) error { qtx := r.q.WithTx(tx); ... })`. NOTE the one exception: the all-tenant `SweepStale*` runs UNSCOPED on the pooled querier (mirror `ResolveTenant`, `ingest/repository.go:55-81`).

### sqlc querier rebound onto the tx
**Source:** `services/device-gateway/ingest/repository.go` (line 102: `qtx := r.q.WithTx(tx)`)
**Apply to:** Every multi-statement session tx (supersede-then-insert, touch + upsert).

### pgtype conversion helper
**Source:** `services/device-gateway/ingest/repository.go` (lines 198-202, `toPgUUID`) — itself copied from `device/repository.go`.
**Apply to:** Every `uuid.UUID` / nullable column crossing into sqlc params (`pgtype.UUID`, `pgtype.Timestamptz`, `pgtype.Text` for `gateway_instance_id`/`source_ip`).

### Structured logging with correlation
**Source:** `services/device-gateway/tcp/server.go` (line 188, `s.logger.With("correlation_id", cid, "remote_addr", remoteAddr)`)
**Apply to:** Session open/close logs reuse the per-conn child logger; the sweeper logs `"count"` of swept rows (RESEARCH Pattern 2).

### ctx-driven graceful shutdown
**Source:** `services/device-gateway/main.go` (lines 122-157) + `tcp/server.go` `Serve` (lines 116-151)
**Apply to:** `session/sweeper.go` `Run(ctx)` (started under `shutdownCtx`, exits on `ctx.Done()`).

### testcontainers harness gating
**Source:** `services/device-gateway/internal/testsupport/postgres.go` (`StartPostgres`, lines 51-55 `testing.Short()` skip) + `ingest/ingest_e2e_test.go` (lines 31-41)
**Apply to:** All `session/*_test.go` integration tests (`-short` skips Docker).

## No Analog Found

None. Every Phase-2 file maps to an established Phase-0/1 analog in `services/device-gateway`. The only genuinely NEW Go shape is the `time.Ticker` loop in `session/sweeper.go`, whose ctx-cancellation + shutdown wiring still mirror `tcp/server.go` `Serve` and `main.go` — the loop body itself is specified verbatim in RESEARCH §Code Examples Pattern 2.

## Metadata

**Analog search scope:** `services/device-gateway/` (ingest, tcp, device, db, config, main, queries, migrations, internal/testsupport), `packages/shared-config/`
**Files scanned:** 13 read in full/part (ingest/repository.go, ingest/service.go, tcp/server.go, main.go, config.go, queries/ingest.sql, queries/device.sql, migrations/00004, packages/shared-config/tenant_tx.go, sqlc.yaml, ingest/ingest_e2e_test.go, internal/testsupport/postgres.go, device/repository.go, db/migrate.go)
**Pattern extraction date:** 2026-06-20
