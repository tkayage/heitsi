---
phase: 01-gateway-codec-ingest-write-path
plan: 02
subsystem: database
tags: [postgres, goose, sqlc, pgx, multi-tenancy, jt808, ingest, testcontainers]

# Dependency graph
requires:
  - phase: 00-foundation
    provides: "gateway.devices (UNIQUE(tenant_id, serial)), partitioned device_raw_message/device_position_event + device_alarm_event/device_status_event tables, sqlc pgx/v5 config, goose migration harness, testsupport container helpers (StartPostgres/Migrate/MigrateAndRollback)"
  - phase: 01-gateway-codec-ingest-write-path
    provides: "Plan 01-01 JT/T 808 codec (decode → normalized fields) that produces the values these inserts persist"
provides:
  - "Migration 00007: global UNIQUE(serial) on gateway.devices (devices_serial_global_unique)"
  - "GetDeviceBySerialAny(serial) → (id, tenant_id, vehicle_id, serial, created_at): the one sanctioned tenant-unscoped read"
  - "InsertDeviceRawMessage (:one RETURNING bigint id) raw-packet persistence query"
  - "InsertDevicePositionEvent / InsertDeviceAlarmEvent / InsertDeviceStatusEvent (:one RETURNING id) normalized-event inserts"
  - "Regenerated db/sqlc/{device,ingest}.sql.go typed methods (compile-checked)"
affects: [01-03 ingest write-path, 01-04, processing-consumers]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "Tenant-unscoped bootstrap read (GetDeviceBySerialAny) backed by a global UNIQUE so serial→tenant resolves to exactly one row"
    - "Raw-then-normalized insert contract: raw insert RETURNs its bigint id, threaded into the event's raw_message_id"

key-files:
  created:
    - services/device-gateway/migrations/00007_global_device_serial_unique.sql
    - services/device-gateway/internal/schema_test/device_serial_unique_test.go
    - services/device-gateway/queries/ingest.sql
    - services/device-gateway/db/sqlc/ingest.sql.go
  modified:
    - services/device-gateway/queries/device.sql
    - services/device-gateway/db/sqlc/device.sql.go

key-decisions:
  - "Global UNIQUE(serial) added as a NEW constraint alongside the kept UNIQUE(tenant_id, serial) — the per-tenant uniqueness and its index still serve the tenant-scoped GetDeviceBySerial path"
  - "GetDeviceBySerialAny deliberately omits the tenant_id predicate (tenant is the OUTPUT) — the single audited V4 isolation exception, documented inline"
  - "All event inserts are :one RETURNING id (not :exec) so downstream id linkage is uniform; the raw id specifically feeds raw_message_id"
  - "AI/ADAS insert (InsertDeviceAiEvent) intentionally NOT added this phase (deferred); device_ai_event stays write-ready"

patterns-established:
  - "Bootstrap tenant resolution: a serial→(device_id, tenant_id) lookup with no tenant input, made unambiguous by a DB-level global UNIQUE (zero/multiple matches ⇒ reject)"
  - "Ingest insert convention: tenant_id first column, never supply id/created_at (defaults), always supply received_at (partition key, NOT NULL), every value a bound $N placeholder"

requirements-completed: [GW-02, GW-03]

# Metrics
duration: 3min
completed: 2026-06-20
status: complete
---

# Phase 01 Plan 02: Ingest Schema + Query Gap Summary

**Global UNIQUE(serial) migration + the tenant-unscoped GetDeviceBySerialAny lookup + raw/position/alarm/status sqlc insert queries (raw insert RETURNs its bigint id) that form the Plan 01-03 write-path data contract**

## Performance

- **Duration:** ~3 min
- **Started:** 2026-06-20T15:07:55Z
- **Completed:** 2026-06-20T15:10:52Z
- **Tasks:** 2
- **Files modified:** 6 (4 created, 2 modified)

## Accomplishments
- Migration 00007 adds `devices_serial_global_unique` (global UNIQUE on `gateway.devices.serial`) so the serial→tenant bootstrap lookup resolves to exactly one row; proven reversible (goose Down drops it cleanly).
- `GetDeviceBySerialAny(serial)` added — the one sanctioned tenant-unscoped read; no tenant predicate, documented inline as the audited V4 isolation exception.
- `queries/ingest.sql` created with `InsertDeviceRawMessage` (`:one RETURNING id`) plus position/alarm/status event inserts, all `:one RETURNING id`.
- sqlc regenerated `db/sqlc/ingest.sql.go` and `device.sql.go`; `go build github.com/heitsi/heitsi/...` passes.
- Container-backed schema test proves the cross-tenant duplicate-serial insert is rejected (T-01-05) and migration 00007 round-trips.

## New sqlc method signatures (for Plan 01-03)

| Method | Signature | Returns |
|--------|-----------|---------|
| `GetDeviceBySerialAny` | `(ctx, serial string)` | `GatewayDevice` (id, tenant_id, vehicle_id, serial, created_at) — tenant is the OUTPUT |
| `InsertDeviceRawMessage` | `(ctx, InsertDeviceRawMessageParams{TenantID, DeviceID, Protocol *string, MessageType *string, MessageSequence *int64, RawPayload []byte, ParsedPayload []byte, ReceivedAt, SourceIp *netip.Addr})` | `int64` (raw bigint id → raw_message_id) |
| `InsertDevicePositionEvent` | `(ctx, InsertDevicePositionEventParams{TenantID, DeviceID, VehicleID, Latitude, Longitude, Speed, Heading, Altitude, GpsTime, SatelliteCount, GpsFixStatus, IgnitionStatus, RawMessageID, ReceivedAt})` | `int64` |
| `InsertDeviceAlarmEvent` | `(ctx, InsertDeviceAlarmEventParams{TenantID, DeviceID, VehicleID, AlarmType, AlarmCode, Severity, Latitude, Longitude, Speed, EventTime, RawPayload, RawMessageID, ReceivedAt})` | `int64` |
| `InsertDeviceStatusEvent` | `(ctx, InsertDeviceStatusEventParams{TenantID, DeviceID, VehicleID, NetworkType, NetworkStatus, GpsStatus, RecordingStatus, StorageStatus, StorageCapacity, StorageAvailable, FirmwareVersion, BatteryOrPowerStatus, IgnitionStatus, ReceivedAt})` | `int64` |

Nullable columns are emitted as pointer types (`*string`, `*float64`, `*int64`, `*netip.Addr`) per `emit_pointers_for_null_types: true`. `tenant_id`/`device_id` are `pgtype.UUID`; `received_at`/`gps_time`/`event_time` are `pgtype.Timestamptz`. No `id`/`created_at` params (defaults).

## Task Commits

Each task was committed atomically:

1. **Task 1: Migration 00007 — global UNIQUE(serial) + reversibility test** - `402de4b` (feat)
2. **Task 2: GetDeviceBySerialAny + raw/event insert queries + sqlc regen** - `cd605aa` (feat)

**Plan metadata:** committed with state/roadmap/requirements updates (docs).

## Files Created/Modified
- `services/device-gateway/migrations/00007_global_device_serial_unique.sql` - global UNIQUE(serial) with goose Up/Down
- `services/device-gateway/internal/schema_test/device_serial_unique_test.go` - cross-tenant rejection + reversibility tests (container-backed, `-short`-skipped)
- `services/device-gateway/queries/device.sql` - added `GetDeviceBySerialAny` (no tenant predicate)
- `services/device-gateway/queries/ingest.sql` - raw + position/alarm/status inserts (`:one RETURNING id`)
- `services/device-gateway/db/sqlc/ingest.sql.go` - generated typed insert methods
- `services/device-gateway/db/sqlc/device.sql.go` - regenerated (now includes GetDeviceBySerialAny)

## Decisions Made
- Kept the existing `UNIQUE(tenant_id, serial)` constraint and its index; added the global constraint as a separate one so the tenant-scoped lookup path is unaffected.
- Modeled `GetDeviceBySerialAny` directly on `GetDeviceBySerial` with the tenant predicate dropped (per plan prohibition: tenant is the output, never an input).
- Used `:one RETURNING id` on every event insert for uniformity even though only the raw id is strictly required for `raw_message_id` linkage.

## Deviations from Plan

None - plan executed exactly as written.

## Issues Encountered
- `sqlc` was not on `$PATH`; it is installed at `/home/tonny/go/bin/sqlc`. Invoked with `$GOPATH/bin` prepended to `PATH`. No code impact.

## Threat Mitigations Verified
- **T-01-05** (cross-tenant serial spoofing): the global UNIQUE(serial) makes >1 match physically impossible; schema test asserts the second-tenant duplicate insert is rejected by `devices_serial_global_unique`.
- **T-01-06** (SQL injection via decoded fields): all inserts are sqlc-parameterized `$N` placeholders; no string-built SQL.

## Next Phase Readiness
- Plan 01-03 can now compose `GetDeviceBySerialAny` → `WithTenant` → `InsertDeviceRawMessage` (RETURNING id) → event insert(s) in one transaction. All typed methods compile.
- No AI insert path exists by design (deferred); `device_ai_event` table remains write-ready for a later phase.

---
*Phase: 01-gateway-codec-ingest-write-path*
*Completed: 2026-06-20*

## Self-Check: PASSED
- FOUND: services/device-gateway/migrations/00007_global_device_serial_unique.sql
- FOUND: services/device-gateway/internal/schema_test/device_serial_unique_test.go
- FOUND: services/device-gateway/queries/ingest.sql
- FOUND: services/device-gateway/db/sqlc/ingest.sql.go
- FOUND commit: 402de4b (Task 1)
- FOUND commit: cd605aa (Task 2)
