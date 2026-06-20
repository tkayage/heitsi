# Phase 1: Gateway Codec + Ingest Write-Path - Pattern Map

**Mapped:** 2026-06-20
**Files analyzed:** 16 (new packages + queries + migration + tests)
**Analogs found:** 13 / 16 (3 codec files have no in-repo analog — greenfield byte-level codec)

> Module prefix: `github.com/heitsi/heitsi/services/device-gateway/...`
> Verify with `go build github.com/heitsi/heitsi/...` and `go test -short ./...`.
> The genuinely new code is narrow: the JT/T 808 byte codec. Almost every cross-cutting
> concern (tenant tx, pooling, sqlc, migrations, test harness, UUIDs, logging) is already
> solved in Phase 0 and must be reused, not reinvented.

## File Classification

| New/Modified File | Role | Data Flow | Closest Analog | Match Quality |
|-------------------|------|-----------|----------------|---------------|
| `internal/jt808/frame.go` | utility (codec) | streaming (byte framing) | — (no analog) | none — greenfield |
| `internal/jt808/escape.go` `checksum.go` `bcd.go` | utility (codec) | transform | — (no analog) | none — greenfield |
| `internal/jt808/header.go` `decode.go` `encode.go` | utility (codec) | transform | — (no analog) | none — greenfield |
| `internal/jt808/*_test.go` (golden vectors) | test | transform | `device/repository_test.go` (structure), `internal/testsupport` (only if container) | role-match (unit, no container) |
| `ingest/service.go` | service | request-response (per-message ingest) | `device/service.go` + `device/repository.go` | role-match |
| `ingest/normalize.go` | service (transform) | transform | `device/repository.go` (sqlc-row mapping) | partial |
| `ingest/reassembly.go` | utility (in-mem buffer) | event-driven (bounded map + TTL) | — (no analog; bounded-state) | none — greenfield |
| `ingest/repository.go` (raw+event inserts) | model/repository | CRUD (write) | `device/repository.go` + `WithTenant` | exact (pattern) |
| `tcp/server.go` (TCP listener) | route/entrypoint | streaming (accept loop) | `main.go` HTTP server block + `api/routes.go` (HandlerConfig seam) | role-match |
| `cmd/simulator/main.go` (or `internal/sim`) | utility (client harness) | streaming (TCP client) | `main.go` (entrypoint shape) + `internal/jt808` encode (reuse) | partial |
| `queries/ingest.sql` (raw + event inserts) | config (sqlc source) | CRUD (write) | `queries/vehicle_location.sql` (INSERT shape) | exact |
| `queries/device.sql` (ADD `GetDeviceBySerialAny`) | config (sqlc source) | CRUD (read) | `queries/device.sql` `GetDeviceBySerial` | exact (drop tenant predicate) |
| `db/sqlc/*.sql.go` (regenerated) | model (generated) | CRUD | `db/sqlc/device.sql.go` | exact (sqlc gen) |
| `migrations/00007_*.sql` (global serial UNIQUE, IF NEEDED) | migration | DDL | `migrations/00002_reference_tables.sql` | role-match |
| `main.go` (MODIFY: wire TCP listener) | route/entrypoint | — | `main.go` (extend in place) | exact |
| `config.go` (MODIFY: add `TCPPort`) | config | — | `config.go` | exact |
| `ingest/ingest_e2e_test.go` | test (integration) | request-response | `device/repository_test.go` + `internal/testsupport` | exact |

## Pattern Assignments

### `ingest/repository.go` + `queries/ingest.sql` (model/repository, CRUD write)

**Analog:** `device/repository.go` (lines 1-25, 30-66) + `queries/vehicle_location.sql` (lines 25-28) + `packages/shared-config/tenant_tx.go` (lines 34-52).

The raw-then-normalized insert is the heart of GW-02/03/08. The platform invariant is:
**all writes go through `WithTenant`**, and the sqlc querier is rebound onto the tx via `q.WithTx(tx)`.

**sqlc querier rebind onto a tx** (`db/sqlc/db.go` lines 28-32 — this is the seam that joins `WithTenant` to sqlc):
```go
func (q *Queries) WithTx(tx pgx.Tx) *Queries {
    return &Queries{db: tx}
}
```

**One-tx raw-then-normalized pattern** (compose `WithTenant` from `tenant_tx.go` 34-52 with `WithTx`):
```go
// ingest/repository.go — the GW-02/03/08 atomic write. tenantID is the OUTPUT of
// the serial lookup (resolved BEFORE this call). ACK the device only after this returns nil.
func (r *Repository) PersistMessage(ctx context.Context, tenantID uuid.UUID, raw RawRow, events []PositionRow) error {
    return sharedconfig.WithTenant(ctx, r.pool, tenantID, func(tx pgx.Tx) error {
        qtx := r.q.WithTx(tx)
        rawID, err := qtx.InsertDeviceRawMessage(ctx, sqlc.InsertDeviceRawMessageParams{...})
        if err != nil {
            return err
        }
        for _, e := range events {
            e.RawMessageID = &rawID
            if _, err := qtx.InsertDevicePositionEvent(ctx, toInsertParams(e)); err != nil {
                return err // rollback; device is NOT ACKed
            }
        }
        return nil
    })
}
```

**INSERT...RETURNING query shape** (copy from `queries/vehicle_location.sql` lines 25-28; note `:one` + RETURNING to get the generated bigint `id` for `raw_message_id` linkage):
```sql
-- name: InsertDeviceRawMessage :one
INSERT INTO gateway.device_raw_message
    (tenant_id, device_id, protocol, message_type, message_sequence, raw_payload, parsed_payload, received_at, source_ip)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING id;

-- name: InsertDevicePositionEvent :one
INSERT INTO gateway.device_position_event
    (tenant_id, device_id, vehicle_id, latitude, longitude, speed, heading, altitude,
     gps_time, satellite_count, gps_fix_status, ignition_status, raw_message_id, received_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
RETURNING id;
```

**Target table columns** (from `migrations/00003_telemetry_partitioned.sql` 20-34 raw, 44-62 position; alarm/status/ai/video in `00004` 26-132). Note: `id` is a `bigint` from a sequence default, `received_at` is the partition key and is `NOT NULL`, PK is `(tenant_id, received_at, id)`. Do NOT supply `id`/`created_at` (defaulted). `tenant_id` is `NOT NULL` — an unresolved device cannot be persisted (see Shared Pattern: Tenant Resolution).

**Repository constructor** (mirror `device/repository.go` 18-25 — wrap the sqlc querier, hold the pool for `WithTenant`):
```go
type Repository struct {
    pool *pgxpool.Pool
    q    *sqlc.Queries
}
func NewRepository(pool *pgxpool.Pool) *Repository {
    return &Repository{pool: pool, q: sqlc.New(pool)}
}
```

**pgtype/uuid conversion helper** (copy `device/repository.go` 84-86 verbatim — needed for every uuid param):
```go
func toPgUUID(id uuid.UUID) pgtype.UUID { return pgtype.UUID{Bytes: id, Valid: true} }
```

---

### `queries/device.sql` — ADD `GetDeviceBySerialAny` (config/sqlc, CRUD read)

**Analog:** `queries/device.sql` lines 9-12 (`GetDeviceBySerial`). This is the ONE sanctioned tenant-unscoped read (Pitfall 4 / Q1). It drops the `tenant_id = $1` predicate because tenant is the *output*. Returns `(device_id, tenant_id)` so ingest can then enter `WithTenant`.

```sql
-- name: GetDeviceBySerialAny :one
-- THE single sanctioned non-tenant-scoped read (tenant is the OUTPUT, not an input).
-- Resolves a JT808 terminal phone/serial to its owning tenant at ingest bootstrap.
-- 0 rows -> reject+close; >1 rows must be impossible -> enforce global UNIQUE (serial)
-- (see migration note below). Document this as the audited tenant-isolation exception (V4).
SELECT id, tenant_id, vehicle_id, serial, created_at
FROM gateway.devices
WHERE serial = $1;
```

After editing the `.sql`, regenerate with sqlc. The generated method will look exactly like `GetDeviceBySerial` in `db/sqlc/device.sql.go` (69-99) but with a single `serial string` arg and no `TenantID` field — confirm `sqlc.yaml` config (`sql_package: pgx/v5`, `emit_pointers_for_null_types: true`) is unchanged.

---

### `migrations/00007_global_device_serial_unique.sql` — DDL (only if needed, Q1)

**Analog:** `migrations/00002_reference_tables.sql` lines 58-69 (the `gateway.devices` table). The current schema has only `UNIQUE (tenant_id, serial)` (line 66) — it does NOT guarantee global serial uniqueness, so `GetDeviceBySerialAny` could return >1 row across tenants. The locked decision requires a global unique on the gateway connection identity.

**Pattern** (goose Up/Down with the +goose markers, matching every existing migration):
```sql
-- +goose Up
-- Global uniqueness on the gateway-facing device identity so GetDeviceBySerialAny
-- resolves to exactly one (device_id, tenant_id). Phase-0 left only UNIQUE(tenant_id, serial).
ALTER TABLE gateway.devices ADD CONSTRAINT devices_serial_global_unique UNIQUE (serial);

-- +goose Down
ALTER TABLE gateway.devices DROP CONSTRAINT IF EXISTS devices_serial_global_unique;
```
> Note `migrations/embed.go` embeds the dir; no code change needed to pick up a new file. Confirm goose ordering by the `00007_` numeric prefix.

---

### `ingest/service.go` (service, request-response)

**Analog:** `device/service.go` (lines 20-53). The service owns business rules / orchestration and depends only on a Repository (+ codec). Mirror the sentinel-error pattern and the validate-then-delegate shape. For ingest, the orchestration is: decode-result → resolve tenant (`GetDeviceBySerialAny`) → reject-if-unregistered → `repo.PersistMessage` → return ACK frame.

**Sentinel errors + constructor** (copy the shape from `device/service.go` 13-29):
```go
var (
    ErrUnregisteredDevice = errors.New("ingest: device serial not registered")
    ErrAmbiguousDevice    = errors.New("ingest: device serial resolves to multiple tenants")
)
type Service struct {
    repo  *Repository
    codec *jt808.Codec // for reply encode (GW-08)
}
func NewService(repo *Repository, codec *jt808.Codec) *Service { return &Service{repo: repo, codec: codec} }
```

**UUIDv7 minting** (any uuid PK minted in Go uses `uuid.NewV7()`, never v4 — `device/service.go` line 40):
```go
id, err := uuid.NewV7()
```

**BCD→UTC conversion** lives here at normalization (GW-10). Use the verified sketch from RESEARCH (load `Asia/Shanghai` once at startup, `time.ParseInLocation("060102150405", bcd, shanghai).UTC()`); store as `timestamptz`. There is no in-repo analog — it is new code, but the `time` stdlib usage is standard.

---

### `tcp/server.go` (route/entrypoint, streaming accept loop)

**Analog:** `main.go` lines 77-114 (the `*http.Server` construction + graceful-shutdown select) and `api/routes.go` lines 24-47 (the `HandlerConfig` dependency-struct seam). There is no TCP listener yet; this is a NEW entrypoint wired ALONGSIDE the HTTP server. Reuse the same hardening discipline (read deadline ≈180s per RESEARCH, bounded frame reader) and the same graceful-shutdown signal pattern.

**Dependency-struct seam** (mirror `HandlerConfig` from `api/routes.go` 24-32 — carry logger + pool + ingest service):
```go
type ServerConfig struct {
    Logger  *slog.Logger
    Ingest  *ingest.Service
    Addr    string // from cfg.TCPPort
}
```

**Per-connection logging** (use the same structured-log discipline as `shared-logger/middleware.go` 27-44 — derive a per-conn child logger with a correlation id + remote addr; this is exactly the "structured-log-and-drop" path for unregistered/unparseable frames per CONTEXT GW-02 reconciliation):
```go
cid := uuid.NewString()
connLog := s.logger.With("correlation_id", cid, "remote_addr", conn.RemoteAddr().String())
// on unregistered phone / unparseable header: connLog.Warn("dropping frame", "hex", hex.EncodeToString(frame)); close
```

---

### `main.go` — MODIFY: wire the TCP listener (entrypoint)

**Analog:** `main.go` lines 66-114 (existing composition root). Add the TCP listener at the seam the file itself documents (lines 4-8 comment: "the JT808 ingest path ... added by later phases at the seams left here"). Construct `ingest.Repository → ingest.Service → tcp.Server` after the pool (line 51-52) and run it in its own goroutine next to the HTTP `serveErr` goroutine (92-96), folding both into the shutdown `select` (98-114).

```go
// after pool := db.MustPool(...) :
ingestRepo := ingest.NewRepository(pool)
ingestSvc  := ingest.NewService(ingestRepo, jt808.NewCodec())
tcpSrv     := tcp.NewServer(&tcp.ServerConfig{Logger: logger, Ingest: ingestSvc, Addr: ":" + cfg.TCPPort})
go func() { serveErr <- tcpSrv.ListenAndServe(shutdownCtx) }()
```

---

### `config.go` — MODIFY: add `TCPPort` (config)

**Analog:** `config.go` lines 9-15. Add one field following the exact struct-tag convention (`env:"..." envDefault:"..."`):
```go
TCPPort string `env:"TCP_PORT" envDefault:"6808"` // JT/T 808 device listener
```

---

### `cmd/simulator/main.go` (utility, TCP client harness — SIM-01/02)

**Analog:** `main.go` (entrypoint/flag/config shape, 29-39) + `internal/jt808` ENCODE path (reuse, do NOT hand-roll bytes — RESEARCH Alternatives). The simulator is a `main` package opening a real TCP conn and writing codec-encoded frames (`0x0100`→`0x0102`→`0x0200`/`0x0704`/alarm/status). Reusing `jt808.Encode*` makes golden vectors double as encode round-trip tests. AI-event emission is "path ready, deferred" (CONTEXT deferred ideas) — leave a seam, do not synthesize AI frames yet.

---

### `internal/jt808/*.go` (codec — frame.go/escape.go/checksum.go/header.go/decode.go/encode.go/bcd.go)

**No in-repo analog.** This is the greenfield byte-level codec (PROJECT.md mandates fresh, PoC is reference-only). Use the verified RESEARCH sketches directly:
- `checksum.go` — RESEARCH "Checksum verification (Go sketch)" (XOR over UNESCAPED payload; last byte is checksum; verified `0x90` on golden frame).
- `frame.go` — manual `bufio.Reader` resync loop, NOT `bufio.Scanner` (Pitfall 1); 64 KiB `MaxFrameLen`; discard+resync on overflow.
- `bcd.go` — BCD phone + `bcdTimeToUTC` (RESEARCH sketch; `Asia/Shanghai`).
- `header.go` — version detect from attr bit 14 (Pattern 2); bit 13 fragmentation.
- `decode.go` — 0x0100/0102/0002/0200/0704 (golden layouts in RESEARCH Code Examples).
- `encode.go` — 0x8001/0x8100/0x8000 replies (verified bodies in RESEARCH).

The ONLY repo conventions that apply: package doc-comment style (see any package header), `github.com/google/uuid` for any minted id, and length-checked reads everywhere (V5 — `if len(b) < n { return err }`; never index past `len`).

---

### `internal/jt808/golden_test.go` + unit/property tests (test)

**Analog:** `device/repository_test.go` (lines 1-12, 22-30) for Go test scaffolding + testify. These are **unit/golden tests — NO container, NO testsupport** (they must run under `go test -short`). Structure: table-driven golden vectors with hex fixtures copied into a committed `testdata/` file (do NOT depend on the external PoC log at test time — RESEARCH Wave 0 Gaps). Use `github.com/stretchr/testify/require` (already vendored). Each test guards nothing on `testing.Short()` (they are the short suite).

**testify import + require shape** (from `repository_test.go` 11, 46-50):
```go
import "github.com/stretchr/testify/require"
got, err := jt808.DecodeLocation(goldenBody)
require.NoError(t, err)
require.Equal(t, int32(6753713), got.Latitude)   // verified golden value
```

---

### `ingest/ingest_e2e_test.go` (test, integration — criterion 1)

**Analog:** `device/repository_test.go` lines 22-49 (the canonical container test) + `internal/testsupport/postgres.go` (`StartPostgres`, 51-114) + `internal/testsupport/migrate.go` (`Migrate`, 20-34). This is the template for the full integration test: boot Postgres via the harness, apply migrations, seed a tenant+device, drive the gateway over real TCP with the simulator, assert 1 raw row + 1 event row per message in one tx.

**Harness boot + migrate + short-skip** (copy `repository_test.go` 23-34 verbatim shape):
```go
func TestIngestEndToEnd(t *testing.T) {
    if testing.Short() {
        t.Skip("skipping container-backed ingest e2e in -short mode")
    }
    ctx := context.Background()
    adminDSN, _ := testsupport.StartPostgres(t)   // postgres.go:51 — pg16+pg_partman, wal_level=logical
    testsupport.Migrate(t, ctx, adminDSN)         // migrate.go:20 — goose up via db.Migrate
    pool, err := pgxpool.New(ctx, adminDSN)
    require.NoError(t, err)
    defer pool.Close()
    // seed tenant + device with serial == the EXACT value the decoder produces (Assumption A1)
    seedTenant(t, ctx, pool, tenantID)            // repository_test.go:71
    // ... start tcp.Server on an ephemeral port, dial it with the simulator, assert rows
}
```

**Seed helper** (copy `repository_test.go` 70-75); the device serial MUST equal the decoder's output for `017026293159` (or terminal-ID `1702629`) per Assumption A1, or every frame is rejected as unregistered.

## Shared Patterns

### Tenant Resolution (the audited tenant-unscoped exception)
**Source:** new `GetDeviceBySerialAny` in `queries/device.sql` (analog: existing `GetDeviceBySerial`, lines 9-12).
**Apply to:** `ingest/service.go` — FIRST step of every message, before any `WithTenant` call.
Resolve `serial → (device_id, tenant_id)`; 0 rows → reject+close+structured-log (NOT persisted); >1 rows → `ErrAmbiguousDevice` (prevented by the global UNIQUE migration). `device_raw_message.tenant_id` is `NOT NULL` (`00003` line 23), so an unresolved device physically cannot be persisted.

### One-Transaction Tenant-Scoped Write
**Source:** `packages/shared-config/tenant_tx.go` lines 34-52 (`WithTenant`) + `db/sqlc/db.go` 28-32 (`WithTx`).
**Apply to:** `ingest/repository.go` — every successfully-decoded, registered-device message. Compose `WithTenant(ctx, pool, tenantID, fn)` with `q.WithTx(tx)` inside `fn`. NEVER session-level `SET app.tenant_id` (Anti-Patterns); the `true` 3rd arg makes it `SET LOCAL`. ACK the device only after `WithTenant` returns nil.

### Structured Logging with Correlation ID
**Source:** `packages/shared-logger/logger.go` 21-30 (`New`) + `middleware.go` 27-44 (correlation-id child logger).
**Apply to:** `tcp/server.go` (per-connection child logger), and the unregistered/bad-frame drop path. Pattern: `base.With("correlation_id", cid, "remote_addr", addr)`. Never log the DSN or raw secrets; the device hex IS loggable (it is the drop-path evidence).
`slog.SetDefault(logger)` is already called in `main.go` (line 47), so `LoggerFromContext` fallback works.

### UUIDv7 Minting
**Source:** `device/service.go` line 40, `device/repository.go` import (7).
**Apply to:** any uuid PK minted in Go (`uuid.NewV7()`, never `uuid.New()`/v4). The gateway event tables use `bigint` sequence PKs (`00003`/`00004`) so most ingest rows need NO Go-minted id; UUIDv7 is only for any uuid-keyed row (e.g. sessions, deferred).

### pgtype Conversion
**Source:** `device/repository.go` 83-86 (`toPgUUID`) and the sqlc params structs (`db/sqlc/device.sql.go` 20-25). Nullable columns use `emit_pointers_for_null_types: true` → `*float64`, `*int32` etc (see `InsertVehicleLocationParams`, `vehicle_location.sql.go` `Latitude *float64`). Copy `toPgUUID` into `ingest/repository.go`.

### Container Test Harness
**Source:** `internal/testsupport/postgres.go` `StartPostgres` (51) + `migrate.go` `Migrate` (20). Always guard with `if testing.Short() { t.Skip(...) }` so the quick suite needs no Docker. The harness already applies real pg16+pg_partman + the partitioned tables; do not mock the DB.

## No Analog Found

| File | Role | Data Flow | Reason |
|------|------|-----------|--------|
| `internal/jt808/frame.go` | utility | streaming | No byte-framing code exists; greenfield codec (manual bufio.Reader resync, GW-06). Use RESEARCH Pattern 1 sketch. |
| `internal/jt808/escape.go` `checksum.go` `bcd.go` `header.go` `decode.go` `encode.go` | utility | transform | No JT/T 808 codec in repo (PoC is reference-only per PROJECT.md). Use verified RESEARCH Code Examples + golden vectors. |
| `ingest/reassembly.go` | utility | event-driven | No bounded-map/TTL state holder exists in repo. Greenfield (RESEARCH Pattern 5: mutex-guarded map + max-entry cap + ~30s TTL sweeper). |

> For these, the planner uses RESEARCH.md Code Examples / Patterns (all hand-verified against the
> real MC105 frames) instead of an in-repo analog. The repo conventions that still apply: package
> doc comments, `google/uuid`, length-checked reads (V5 input validation), and `log/slog` logging.

## Metadata

**Analog search scope:** `services/device-gateway/{device,db,api,internal,queries,migrations}`, `packages/{shared-config,shared-logger,shared-events}`.
**Files scanned:** 18 Go/SQL source files read in full or targeted.
**Key invariants confirmed:**
- `gateway.devices` has only `UNIQUE (tenant_id, serial)` (`00002` line 66) — NOT global → migration `00007` needed for `GetDeviceBySerialAny` to be unambiguous (Q1).
- `device_raw_message.tenant_id` and event-table `tenant_id` are `NOT NULL` → tenant must be resolved before any persist.
- Event PKs are `bigint` sequence defaults (`00003`/`00004`); `raw_message_id` (bigint) links normalized rows to the raw row → `InsertDeviceRawMessage` must be `:one ... RETURNING id`.
- `WithTenant` + `Queries.WithTx(tx)` is the only sanctioned write composition; no session-level GUC.
- No new external Go modules required (all deps vendored: pgx v5.9.2, uuid v1.6.0, testify v1.11.1, testcontainers v0.43.0).
**Pattern extraction date:** 2026-06-20
