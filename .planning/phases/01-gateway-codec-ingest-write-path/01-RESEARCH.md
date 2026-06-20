# Phase 1: Gateway Codec + Ingest Write-Path - Research

**Researched:** 2026-06-20
**Domain:** JT/T 808 binary protocol codec, TCP frame handling in Go, database-first ingest write-path (pgx v5 / sqlc / testcontainers)
**Confidence:** HIGH

## Summary

This phase builds a fresh JT/T 808 codec and the database-first ingest write-path for the heitsi
gateway. The decisive advantage for this phase is that **the codec semantics are already
ground-truth-verified**: the prior PoC logged full-hex frames from the *real* MC105 device
(phone `017026293159`) alongside its own decoded JSON, and every field of the register (`0x0100`),
auth (`0x0102`), heartbeat (`0x0002`), location (`0x0200`), and batch (`0x0704`) messages has been
re-decoded by hand in this research session and matched byte-for-byte — including a successful XOR
checksum verification of the golden location frame. This removes almost all protocol ambiguity:
the planner is implementing a known-correct decode, not guessing at a spec.

The MC105 speaks **2013-style framing** (6-byte BCD phone, no protocol-version byte) — confirmed by
the decoded `versionSign:0` attribute bit despite the PoC's misleading `versionDesc:1` label. The
locked decisions correctly target 2013 as primary with structural 2019 support via the body-attribute
bit-14 "version identity" flag. The single highest-value technical caution surfaced by research:
**do not use `bufio.Scanner` for the frame reader** — on an oversized token it returns `ErrTooLong`
and stops permanently, which cannot satisfy GW-06 (bound the buffer *and keep running*). Use a manual
`bufio.Reader` loop that discards the overflow and resyncs on the next `0x7e`.

The write-path slots cleanly into the existing Phase-0 scaffolding (`WithTenant` tx helper, pgxpool,
sqlc tenant-param pattern, goose migrations, testcontainers harness). The one real gap the planner
must close: **tenant resolution is a bootstrap problem** — at ingest the gateway does not yet know
the tenant, so it needs a *non-tenant-scoped* `devices`-by-serial lookup (returning `tenant_id`),
which does not exist yet (the current `GetDeviceBySerial` requires `tenant_id` as its first param).

**Primary recommendation:** Build `internal/jt808` (manual `bufio.Reader` frame reader → unescape →
XOR-verify → per-message decoders) and an `ingest` package that, per decoded message, resolves
tenant via a new serial-only device lookup, then writes raw + normalized rows inside one `WithTenant`
transaction before ACKing. Validate every decoder against the captured MC105 golden vectors.

## User Constraints (from CONTEXT.md)

### Locked Decisions

**Codec Scope & Version Handling**
- Decode **JT808-2013-style framing as primary** (6-byte BCD phone, NO protocol-version byte after
  msg attribute). Structurally support 2019 framing (10-byte BCD phone + version byte) via the
  attribute version-flag bit; 2011 ≈ 2013.
- **Decode `0x0704` batch location** — the real MC105 emits it (the PoC rejected it).
- **Checksum policy: verify XOR over the UNESCAPED header+body; reject on mismatch.** A bad-checksum
  frame is persisted as raw with a parse-error marker and is NOT ACKed as valid data (GW-04).
  Explicitly cover the case where the checksum byte itself is `0x7e` (escaping).
- **Message set decoded→normalized:** `0x0100` register, `0x0102` auth, `0x0002` heartbeat,
  `0x0200` location (incl. status/alarm bitflags + additional-info items), `0x0704` batch location.
  Replies: `0x8001` general response / `0x8100` register response / `0x8000` general ack.
  Alarm/status/AI normalization derives from `0x0200` status+alarm signs and additional-info TLVs.

**TCP Framing & Connection Safety**
- **0x7e-delimited frame reader** over `bufio` on raw `net.Conn`; unescape `0x7d02→0x7e` and
  `0x7d01→0x7d` AFTER splitting on the `0x7e` flags (escape applies to inner payload only).
- **MaxFrameLen ≈ 64 KiB (GW-06):** a stream that never sends a closing flag is bounded — discard
  the oversized partial buffer and reset/close the connection; no panic, no unbounded growth, no leak.
- **Per-connection read deadline (~180s, ≈2× heartbeat):** reaps half-open connections.
- **ACK ordering: persist raw row FIRST, normalize in the same tx, THEN ACK** (database-first).

**Ingest Write-Path & Tenant Resolution**
- **One transaction:** insert `device_raw_message` → insert normalized event row → commit → ACK
  the device (GW-02 / GW-03 / GW-08). ACK only after commit succeeds.
- **Tenant resolution:** resolve `tenant_id` by looking up the device by its JT808 phone/serial in
  the Phase-0 reference tables. **Unregistered device → reject** (log + close connection);
  `device_raw_message.tenant_id` is `NOT NULL`, so an unknown device cannot be persisted.
- **Device time conversion:** parse device BCD timestamp as **Asia/Shanghai GMT+8 (no DST)**,
  convert to UTC, store as `timestamptz`, alongside server `received_at`.
- **Multi-packet reassembly:** in-memory buffer keyed by (device, message serial + total-packets),
  bounded entry count + TTL (~30s) eviction; drop incomplete groups on TTL — bounded memory (GW-05).

**Simulator Harness & Validation**
- **Go JT808 simulator** opening real TCP to the gateway; register→auth→location/batch/alarm/status/AI
  sequence (SIM-01 / SIM-02).
- **Codec validation via golden-vector tests** from captured real MC105 frames (GW-09).
- **Integration test:** testcontainers Postgres + gateway + simulator over real TCP; assert each
  message lands as a raw row PLUS a normalized event row in one transaction.
- **Package layout (fresh, no PoC reuse):** new `internal/jt808` codec package + an `ingest`
  write-path package inside `services/device-gateway`.

### Claude's Discretion
- Exact internal package/file decomposition within `internal/jt808` and `ingest`.
- Goroutine-per-connection vs worker-pool concurrency model (favor goroutine-per-conn + bounded
  reassembly memory).
- Precise additional-info TLV coverage beyond what the captured frames exercise.

### Deferred Ideas (OUT OF SCOPE)
- Durable, restart-safe device session + online/offline state (GW-07) — Phase 2.
- CDC capture + NATS publishing of normalized events — Phase 3.
- Command dispatch and the video media path — Phase 5.

## Phase Requirements

| ID | Description | Research Support |
|----|-------------|------------------|
| GW-01 | Accept device TCP connections; decode JT/T 808 across 2011/2013/2019 | Frame reader + version detection from attribute bit 14 (§Architecture Patterns; Code Examples). MC105 = 2013, verified. |
| GW-02 | Persist every inbound raw packet to `device_raw_message` before any processing | Raw-first insert inside `WithTenant` tx (Architectural Responsibility Map; ingest write-path). Table exists (Phase 0). |
| GW-03 | Normalize into position / alarm / status / AI / video event tables | Decode `0x0200`/`0x0704` → derive position + (from status/alarm/TLV) alarm/status/AI rows. Tables exist. |
| GW-04 | Verify checksum against the *unescaped* payload | XOR over unescaped header+body; verified on golden frame (Code Examples). Reject on mismatch. |
| GW-05 | Reassemble multi-packet/segmented messages, bounded memory + TTL | Body-attr bit 13 fragmentation fields; bounded map + TTL evictor (Pattern 5). No fragmented frames in capture → simulator must synthesize. |
| GW-06 | Enforce max frame length against unbounded growth | Manual `bufio.Reader` loop (NOT `bufio.Scanner`) + 64 KiB cap + resync (Pitfall 1, Don't Hand-Roll). |
| GW-08 | Send protocol ACKs promptly after persisting raw payloads | `0x8001`/`0x8100` reply encoders; ACK only post-commit (Code Examples). |
| GW-09 | Codec correctness validated against a captured real MC105 frame | Golden vectors with verified expected values (Validation Architecture). |
| GW-10 | Convert device-local timestamps to UTC during normalization | BCD[6] → `time.ParseInLocation` in `Asia/Shanghai` → UTC `timestamptz` (Pitfall 3, Code Examples). |
| SIM-01 | A JT808 simulator drives the gateway over real TCP | Go TCP client reusing codec encode path (Simulator design). |
| SIM-02 | Simulator emits position, status, alarm, and AI-event messages | Simulator encodes `0x0200` variants with status/alarm flags + AI TLVs. |

## Architectural Responsibility Map

| Capability | Primary Tier | Secondary Tier | Rationale |
|------------|-------------|----------------|-----------|
| TCP accept loop + per-conn lifecycle | Gateway (new TCP listener) | — | New device-facing entrypoint, separate from the existing HTTP health server in `main.go`. |
| Frame read / unescape / checksum | `internal/jt808` codec | — | Pure byte-level concern; no DB, no tenant — unit-testable in isolation against golden vectors. |
| Per-message decode (0x0100/0102/0002/0200/0704) | `internal/jt808` codec | — | Structural decode only; produces protocol structs, not DB rows. |
| Reply encode (0x8001/0x8100/0x8000) | `internal/jt808` codec | — | Symmetric to decode; reused by the simulator's assertions. |
| Tenant resolution (serial → tenant_id, device_id) | `ingest` (DB lookup) | reference tables | Bootstrap lookup is non-tenant-scoped (tenant is the *output*); a new query is required. |
| Raw + normalized persistence (one tx) | `ingest` write-path | `WithTenant` (shared-config) | Atomicity + tenant context are platform invariants; reuse the existing tx helper. |
| BCD-time → UTC conversion | `ingest` normalization | — | Device-local GMT+8 → UTC at normalization (GW-10). |
| Multi-packet reassembly | Gateway (per-conn or shared) | `internal/jt808` (fragment fields) | In-memory, bounded; decoder exposes fragment metadata, gateway owns the buffer + TTL. |
| Simulator | new `cmd/simulator` (or `internal/sim`) | `internal/jt808` encode | Drives real TCP; reuses the codec's encode path to avoid a second protocol implementation. |

## Standard Stack

### Core

| Library | Version | Purpose | Why Standard |
|---------|---------|---------|--------------|
| Go stdlib `net` | go1.26 | Raw TCP listener + per-conn `net.Conn` | No framework exists for JT/T 808; CLAUDE.md mandates raw `net` + custom codec. |
| Go stdlib `bufio` | go1.26 | Buffered reads on the conn (`bufio.Reader`, NOT `Scanner`) | Buffered framing; manual loop survives oversized frames (GW-06). [CITED: go.dev/pkg/bufio] |
| Go stdlib `time` | go1.26 | BCD→UTC via `time.LoadLocation("Asia/Shanghai")` + `ParseInLocation` | Correct GMT+8→UTC without DST (China has no DST). [VERIFIED: tzdata Asia/Shanghai] |
| `github.com/jackc/pgx/v5` | v5.9.2 (already in go.mod) | Tx + inserts on hot path | The Go Postgres driver; `pgx.Tx` from `WithTenant`. [VERIFIED: go.mod] |
| `sqlc` (gen) | v1.31.x mode, pgx/v5 | Typed queries for device lookup + raw/event inserts | Established Phase-0 pattern; `sqlc.yaml` already configured. [VERIFIED: sqlc.yaml] |
| `github.com/google/uuid` | v1.6.0 (already in go.sum) | UUIDv7 for any uuid PK minted in Go | `uuid.NewV7()` available since v1.6.0. [VERIFIED: go.sum] |

### Supporting

| Library | Version | Purpose | When to Use |
|---------|---------|---------|-------------|
| `log/slog` (stdlib) | go1.26 | Structured logs with correlation IDs | Every connection/ingest event; reuse `packages/shared-logger`. |
| `packages/shared-config` `WithTenant` | repo-local | One-tx tenant-context wrapper | All DB writes on the ingest path. [VERIFIED: tenant_tx.go] |
| `github.com/stretchr/testify` | v1.11.1 (go.sum) | Assertions in codec + integration tests | Golden-vector and integration assertions. [VERIFIED: go.mod indirect] |
| `testcontainers-go` + `modules/postgres` | v0.43.0 (go.mod) | Real Postgres for the integration test | Reuse `internal/testsupport.StartPostgres`. [VERIFIED: go.mod] |

### Alternatives Considered

| Instead of | Could Use | Tradeoff |
|------------|-----------|----------|
| Manual `bufio.Reader` frame loop | `bufio.Scanner` + custom `SplitFunc` | `Scanner` STOPS on `ErrTooLong` and cannot resync to the next `0x7e` — fails GW-06's "bound and keep running". Avoid. [CITED: go.dev/src/bufio/scan.go] |
| Per-row `pgx.Tx.Exec` inserts | `pgx CopyFrom` for batch | `CopyFrom` only helps for the `0x0704` batch's N position rows; the raw-then-normalized atomicity is per *message*, so plain Exec is correct for v1. Consider CopyFrom only if batch volume profiles hot. |
| New serial-only device lookup query | Reuse `GetDeviceBySerial(tenant, serial)` | The existing query *requires* tenant_id — but tenant is what we are resolving. A new non-tenant-scoped query is unavoidable (see Open Questions Q1). |
| Reuse `internal/jt808` types for the simulator | Hand-roll encode bytes in the simulator | Reusing the codec's encode path avoids a second, drifting protocol impl and lets golden vectors double as encode round-trip tests. |

**Installation:** No new external Go modules are required. All dependencies are already present in
`services/device-gateway/go.mod` / `go.sum`. New code is internal packages only.

**Version verification:** `pgx v5.9.2`, `google/uuid v1.6.0`, `testcontainers v0.43.0`,
`testify v1.11.1`, `goose v3.27.1` all confirmed present in `go.mod`/`go.sum`.

## Package Legitimacy Audit

> This phase installs **no new external packages** — all code is internal (`internal/jt808`,
> `ingest`, simulator) using stdlib + already-vendored deps. No legitimacy gate required.

| Package | Registry | Status | Disposition |
|---------|----------|--------|-------------|
| (none — internal packages only) | — | — | N/A |

**Packages removed due to [SLOP] verdict:** none
**Packages flagged as suspicious [SUS]:** none

## Architecture Patterns

### System Architecture Diagram

```
                    real MC105 device  /  Go simulator (SIM-01)
                              │  TCP (0x7e-framed JT/T 808 bytes)
                              ▼
        ┌─────────────────────────────────────────────────────┐
        │  Gateway TCP listener (new entrypoint in main.go)    │
        │  accept loop → goroutine-per-conn                    │
        └─────────────────────────────────────────────────────┘
                              │  net.Conn (read deadline ~180s)
                              ▼
        ┌─────────────────────────────────────────────────────┐
        │  internal/jt808: FrameReader                         │
        │   bufio.Reader → scan to next 0x7e → MaxFrameLen cap │  GW-06
        │   (overflow → discard partial, resync; no panic)     │
        └─────────────────────────────────────────────────────┘
                              │  raw escaped frame bytes (between flags)
                              ▼
        ┌─────────────────────────────────────────────────────┐
        │  unescape 0x7d02→0x7e, 0x7d01→0x7d                   │
        │  XOR checksum over UNESCAPED header+body  ───────────┼─► mismatch ─┐
        │  parse header: msgID, attr(bit13 frag, bit14 ver),   │  GW-04      │
        │   phone BCD, serial, [frag total/index]              │             │
        └─────────────────────────────────────────────────────┘             │
                              │ ok                                           │
                              ▼                                              │
        ┌─────────────────────────────────────────────────────┐             │
        │  reassembly buffer (if bit13): key (phone,serial,tot)│  GW-05      │
        │   bounded map + TTL ~30s; drop incomplete on timeout │             │
        └─────────────────────────────────────────────────────┘             │
                              │ complete message body                        │
                              ▼                                              │
        ┌─────────────────────────────────────────────────────┐             │
        │  per-message decode: 0100/0102/0002/0200/0704        │             │
        └─────────────────────────────────────────────────────┘             │
                              │ decoded struct (+ phone)                     │
                              ▼                                              ▼
        ┌─────────────────────────────────────────────────────┐   ┌──────────────────┐
        │  ingest: resolve tenant by serial(phone)             │   │ persist raw with │
        │   unregistered → log + close conn (reject)           │   │ parse_error      │
        └─────────────────────────────────────────────────────┘   │ marker, no ACK   │
                              │ tenant_id, device_id              └──────────────────┘
                              ▼
        ┌─────────────────────────────────────────────────────┐
        │  WithTenant(tx):                                     │  GW-02/03/08
        │   1. INSERT device_raw_message (raw bytea+jsonb)     │
        │   2. INSERT normalized event(s):                     │
        │      0x0200 → device_position_event (+ status/alarm/ │
        │              ai derived from flags+TLVs)             │
        │      0x0704 → N device_position_event rows           │
        │      BCD time → UTC timestamptz (GW-10)              │
        │   COMMIT                                             │
        └─────────────────────────────────────────────────────┘
                              │ commit ok
                              ▼
        ┌─────────────────────────────────────────────────────┐
        │  encode + write reply (0x8001 / 0x8100 / 0x8000)     │  GW-08
        │   ACK only AFTER commit succeeds                     │
        └─────────────────────────────────────────────────────┘
```

### Recommended Project Structure

```
services/device-gateway/
├── internal/jt808/          # fresh codec (Claude's discretion on file split)
│   ├── frame.go             # bufio.Reader frame reader, MaxFrameLen, resync
│   ├── escape.go            # 0x7d/0x7e escape + unescape
│   ├── checksum.go          # XOR over unescaped header+body
│   ├── header.go            # attr bitfields, version detect, phone BCD, frag
│   ├── decode.go            # 0x0100/0102/0002/0200/0704 body decoders
│   ├── encode.go            # 0x8001/0x8100/0x8000 reply encoders (reused by sim)
│   ├── bcd.go               # BCD helpers (phone, timestamp)
│   └── *_test.go            # golden-vector tests (GW-09) + property tests
├── ingest/                  # write-path
│   ├── service.go           # decode → resolve tenant → WithTenant tx → ACK
│   ├── normalize.go         # decoded message → position/alarm/status/ai rows
│   ├── reassembly.go        # bounded map + TTL multi-packet buffer (GW-05)
│   └── *_test.go
├── tcp/                     # listener + per-conn loop (or fold into ingest)
│   └── server.go
├── cmd/simulator/           # or internal/sim — SIM-01/02
│   └── main.go
└── queries/
    ├── device.sql           # + new GetDeviceBySerialAny (no tenant scope)
    └── ingest.sql           # raw + event inserts
```

### Pattern 1: Manual frame reader with resync (NOT bufio.Scanner)

**What:** Read bytes via `bufio.Reader`, accumulate until a closing `0x7e`, enforce `MaxFrameLen`,
and on overflow discard the partial buffer and keep scanning for the next flag.
**When to use:** Any `0x7e`-delimited stream that must survive malformed/oversized input (GW-06).
**Why not Scanner:** `bufio.Scanner.Buffer(buf, max)` returns `bufio.ErrTooLong` and the scanner
*halts permanently* on the first over-long token — it cannot skip to the next delimiter.
[CITED: go.dev/src/bufio/scan.go]

### Pattern 2: Version detection from the body attribute

**What:** Read the 2-byte body attribute; bit 14 = "version identity". Cleared ⇒ 2013/2011 (6-byte
phone, no version byte). Set ⇒ 2019 (protocol-version byte follows attribute, 10-byte phone).
Bit 13 = subpacket flag (fragmentation total/index WORDs present in header). Bits 0–9 = body length.
**When to use:** Header parse, before reading phone/serial/body. The MC105 always has bit 14 clear.
[VERIFIED: codeofchina JT/T808-2019 + real MC105 frame `attr=0x002e`, bit14=0]

### Pattern 3: One-transaction raw-then-normalized via `WithTenant`

**What:** `WithTenant(ctx, pool, tenantID, func(tx pgx.Tx) error { insert raw; insert event(s); return nil })`.
Both inserts commit atomically; ACK only after `WithTenant` returns nil.
**When to use:** Every successfully-decoded, registered-device message. [VERIFIED: tenant_tx.go]

### Pattern 4: Tenant-resolution bootstrap (non-tenant-scoped lookup)

**What:** A `devices`-by-serial query with NO tenant predicate, returning `(device_id, tenant_id)`.
The `UNIQUE (tenant_id, serial)` constraint does *not* guarantee global serial uniqueness; design
the query to handle 0 rows (reject) and to be deliberate about >1 row (see Open Questions Q1).
**When to use:** First step of ingest, before any `WithTenant` call (tenant is the *output*).

### Pattern 5: Bounded + TTL reassembly buffer

**What:** `map[fragKey]*partial` guarded by a mutex, with a max entry count and a background sweeper
(or lazy eviction on access) dropping entries older than ~30s. `fragKey = (phone, msgSerial-group, total)`.
On the final fragment, concat and emit; on TTL, drop silently.
**When to use:** Only when body-attr bit 13 is set. The MC105 capture contains **no** fragmented
frames, so this path must be exercised by the simulator.

### Anti-Patterns to Avoid

- **`bufio.Scanner` for the frame reader:** halts on `ErrTooLong`; cannot satisfy GW-06.
- **Unescaping before splitting on flags:** escape applies to the *inner* payload only; split on raw
  `0x7e` first, then unescape the bytes between flags.
- **Checksum over the escaped bytes:** GW-04 requires XOR over the *unescaped* header+body.
- **Session-level `SET app.tenant_id`:** always use `WithTenant` (transaction-local `set_config`).
- **Reusing the PoC's in-memory session/device cache:** PROJECT.md mandates database-first; persist
  raw before ACK.
- **Trusting `versionDesc` from the PoC log:** it is misleading; `versionSign` (attr bit 14) is the
  real version signal and is 0 (2013) for the MC105.

## Don't Hand-Roll

| Problem | Don't Build | Use Instead | Why |
|---------|-------------|-------------|-----|
| GMT+8 → UTC conversion | Manual `+8h` arithmetic | `time.LoadLocation("Asia/Shanghai")` + `time.ParseInLocation` | China has no DST so `+8h` *happens* to work, but the named location is self-documenting and correct if assumptions change; avoids off-by-hours bugs. |
| Recoverable max-length framing | `bufio.Scanner` with `Buffer` | Manual `bufio.Reader` resync loop | Scanner cannot resume after `ErrTooLong` (Pitfall 1). |
| Atomic multi-insert + tenant context | Hand-managed `pool.Begin`/`SET` | `sharedconfig.WithTenant` | Already implemented, tested, and the platform invariant; rollback/leak-safe. |
| UUIDv7 generation | Custom time-ordered UUID | `github.com/google/uuid` `NewV7()` | Already vendored; correct RFC 9562 layout. |
| Postgres test fixtures | Mock DB / sqlmock | `internal/testsupport.StartPostgres` | Real PG16+pg_partman container already wired; mocks would not exercise partitioning/NOT NULL. |
| BCD parsing | ad-hoc | small `bcd.go` helper (acceptable — trivial, protocol-specific) | No library; but isolate + unit-test it against golden phone/time vectors. |

**Key insight:** Almost every cross-cutting concern (tenant tx, pooling, migrations, test harness,
UUIDs, logging) is already solved in Phase 0. The genuinely *new* code is narrow: the JT/T 808 byte
codec and the normalize-and-insert glue. Keep it that way.

## Common Pitfalls

### Pitfall 1: `bufio.Scanner` cannot recover from an oversized frame
**What goes wrong:** A malformed stream with no `0x7e` (or a frame > MaxFrameLen) makes `Scanner.Scan`
return false with `bufio.ErrTooLong`, and the scanner is dead — no further frames are read, the
connection silently stops processing.
**Why it happens:** `Scanner` is designed for well-formed token streams, not adversarial framing.
**How to avoid:** Use a manual `bufio.Reader` loop; on exceeding MaxFrameLen, discard the buffer and
resume scanning for the next `0x7e` (and/or close the connection per the locked decision).
**Warning signs:** Connection accepts but never ingests after one large/garbage payload. [CITED: go.dev/src/bufio/scan.go]

### Pitfall 2: Escape-vs-checksum ordering
**What goes wrong:** Computing XOR over the escaped bytes, or unescaping the whole frame including the
flags, yields wrong checksums and rejects valid frames (or accepts corrupt ones).
**Why it happens:** The escape transform (`0x7d01/0x7d02`) and the flag bytes (`0x7e`) are layered;
the checksum is defined over the *logical* (unescaped) header+body, excluding the flags.
**How to avoid:** (1) split the stream on raw `0x7e`; (2) unescape the inner bytes; (3) the last
unescaped byte is the checksum; (4) XOR all preceding unescaped bytes and compare. **Verified** on the
golden `0x0200` frame: computed `0x90` == frame `0x90`. Also handle the case where the checksum byte
is `0x7e` (it gets escaped to `0x7d02` on the wire). [VERIFIED: manual decode of MC105 frame]
**Warning signs:** Sporadic rejects correlated with payloads containing `0x7d`/`0x7e` bytes.

### Pitfall 3: Wrong timezone / BCD century for device time
**What goes wrong:** Storing device-local time as UTC (8h skew) or mis-parsing the 2-digit BCD year.
**Why it happens:** BCD time is `YYMMDDhhmmss` GMT+8; `YY=26` means 2026 (century must be inferred).
**How to avoid:** Parse with `time.ParseInLocation("060102150405", bcd, shanghai)` then `.UTC()`.
**Verified:** `260507205513` (GMT+8) → `2026-05-07 12:55:13 UTC`. [VERIFIED: golden frame]
**Warning signs:** Positions 8 hours in the future; year 0026 or 1926 in stored rows.

### Pitfall 4: Tenant-resolution bootstrap deadlock
**What goes wrong:** Trying to reuse `GetDeviceBySerial(tenant_id, serial)` at ingest — but the
gateway has no tenant yet; that is exactly what it is resolving.
**Why it happens:** Every Phase-0 query is (correctly) tenant-scoped; ingest is the one place that
must look *up* the tenant from a device identifier.
**How to avoid:** Add a single, deliberately non-tenant-scoped `GetDeviceBySerialAny` returning
`(device_id, tenant_id)`. This is the *only* sanctioned tenant-unscoped read; document it as such.
**Warning signs:** Compile error needing a tenant_id you don't have; or a hard-coded tenant.

### Pitfall 5: `0x0704` batch `bodyLength` saturates at 0x3FF
**What goes wrong:** The body-length field is 10 bits (max 1023); a large batch frame can have a real
body exceeding the header's declared length. The golden frame reads `bodyLength=255` with body exactly
255 bytes (fits), but relying on the header length to bound the body read is fragile for big batches.
**Why it happens:** JT/T 808's 10-bit length field cannot express bodies >1023 bytes; some devices
fragment, some saturate.
**How to avoid:** For `0x0704`, decode by the body's own `count` field and the per-item `length`
prefixes (count=5, items 52/46/46/46/52 bytes — verified), not solely by the header length; and rely
on the `0x7e` frame boundary for the true extent. [VERIFIED: golden 0x0704 decode, consumed 255/255]
**Warning signs:** Truncated batch items; "consumed != body length" assertions firing.

## Code Examples

> All values below were re-derived from the **real** MC105 frames in this research session.

### Golden location frame (0x0200) — full verified decode
```
// Frame (hex, between flags shown unescaped — this frame has no escapes):
// 7e 0200 002e 017026293159 015c
//    [0000_0000][000c_0007][0067_0db1][0254_2288][0064][0000][00b8][26_05_07_20_55_13]
//    01 04 0000_2d48   25 04 0000_0000   30 01 17   31 01 12   [chk:90] 7e
//
// msgID   = 0x0200
// attr    = 0x002e -> body length 46, bit13(frag)=0, bit14(version)=0  => 2013 framing
// phone   = "017026293159" (BCD[6])
// serial  = 0x015c (348)
// alarm   = 0x00000000
// status  = 0x000c0007  (bits 0,1,2,18,19 set: ACC on, positioned, S-lat, +ext)
// lat     = 6753713      (deg = 6.753713)
// lon     = 39068296     (deg = 39.068296)
// altitude= 100 m
// speed   = 0            (0.1 km/h units)
// direction = 184        (degrees, north=0)
// time    = "260507205513" BCD -> 2026-05-07 12:55:13 UTC (parsed GMT+8)
// TLVs: 0x01 mileage=0x2d48 (1159.2 km), 0x25 ext-status=0, 0x30 RSSI=23, 0x31 sats=18
// checksum: XOR(unescaped header+body) = 0x90 == frame byte 0x90  [OK]
```

### Checksum verification (Go sketch)
```go
// Source: derived from JT/T 808 spec + verified on MC105 golden frame.
// inner = bytes between flags, AFTER unescaping. Last byte is the checksum.
func verifyChecksum(inner []byte) (body []byte, ok bool) {
    if len(inner) < 1 {
        return nil, false
    }
    payload, want := inner[:len(inner)-1], inner[len(inner)-1]
    var x byte
    for _, b := range payload {
        x ^= b
    }
    return payload, x == want
}
```

### BCD timestamp → UTC (Go sketch)
```go
// Source: verified — "260507205513" -> 2026-05-07T12:55:13Z
var shanghai = mustLoadLocation("Asia/Shanghai") // load once at startup
func bcdTimeToUTC(bcd string) (time.Time, error) {       // bcd = "YYMMDDhhmmss"
    t, err := time.ParseInLocation("060102150405", bcd, shanghai)
    if err != nil {
        return time.Time{}, err
    }
    return t.UTC(), nil
}
```

### 0x0704 batch decode loop
```
// body = count(2) + type(1) + [ length(2) + 0x0200-style item ]*count
// Verified golden 0x0704: count=5, type=1, item lengths 52,46,46,46,52, consumed 255/255.
// Decode by count + per-item length prefix, NOT by header bodyLength (10-bit, saturates).
```

### Register response (0x8100) — verified
```
// Reply body = ackSerial(WORD) + result(BYTE) + authCode(string).
// Verified: 8100 ... 015a 015a 00 "1147794261"  (echo serial 0x015a, result 0x00 success).
// General response (0x8001) body = ackSerial(WORD) + ackMsgID(WORD) + result(BYTE).
// Verified: 8001 ... 015b 015b 0102 00  (ack serial 0x015b, ack msg 0x0102, result 0x00).
```

### Register request (0x0100) — verified 2013 body layout
```
// body = province(WORD) city(WORD) manufacturer[5] model[20] terminalID[7] plateColor(BYTE) plate(str)
// Verified: province=0 city=0 mfr=00.. termID="1702629" color=0 plate="0", bodyLength=38.
// Auth (0x0102) body = authCode string. Verified authCode ASCII "017026293159", bodyLength=12.
// Heartbeat (0x0002) body = empty. Verified (e.g. 7e0002000001702629315900081c7e).
```

## State of the Art

| Old Approach | Current Approach | When Changed | Impact |
|--------------|------------------|--------------|--------|
| 2011 framing (no version flag) | 2013 (6-byte phone), 2019 (bit-14 version flag, 10-byte phone, version byte) | 2019 edition | Detect version from attr bit 14; MC105 is 2013 so 2013 is the hot path. |
| PoC rejected `0x0704` ("not supported") | heitsi decodes `0x0704` batch | this phase | Real device emits batches; must be normalized to N position rows. |
| `bufio.Scanner` for delimited reads (common idiom) | manual `bufio.Reader` for adversarial framing | n/a (library behavior) | Scanner's `ErrTooLong` halt is a footgun for GW-06. |

**Deprecated/outdated:**
- The PoC `versionDesc:1` label — misleading; use attr bit 14 (`versionSign`).
- PoC in-memory device/session caching — conflicts with database-first; do not port.

## Runtime State Inventory

> Greenfield write-path within an existing schema; not a rename/refactor. The only "state" concern
> is the **in-memory reassembly buffer** (GW-05), which is intentionally volatile and bounded —
> incomplete fragment groups are dropped on TTL and on process restart (durable session state is
> explicitly deferred to Phase 2 / GW-07). No external stored/registered state is renamed or migrated.
> No data migration required. No OS-registered state. No secret/env renames. No build-artifact churn
> beyond regenerated sqlc code from the new queries.

## Assumptions Log

| # | Claim | Section | Risk if Wrong |
|---|-------|---------|---------------|
| A1 | The reference `devices.serial` for the MC105 will be set to the JT808 phone `017026293159` (or the terminal-ID `1702629`) so the serial lookup resolves. | Tenant resolution | If serial is stored differently, every real-device message is rejected as unregistered. Planner must define the seeding convention (Q1). |
| A2 | AI/ADAS events for this device are conveyed via `0x0200` alarm-flag bits + additional-info TLVs (not a distinct message ID in this capture). | Normalization, GW-03 | If MC105 uses a separate AI/ADAS message (e.g. an extended 0x0200 TLV or vendor msg id), AI normalization needs another decoder. Simulator must synthesize AI events regardless (SIM-02). |
| A3 | `0x0102` auth and `0x0100` register need only an ACK in this phase; no durable auth-state is stored (deferred to Phase 2). | Reply handling | If auth must gate ingest now, scope grows. CONTEXT defers session/auth state to Phase 2. |
| A4 | No multi-packet (bit-13) frames occur from the real MC105 in normal operation (none in the capture); reassembly is validated via the simulator only. | Reassembly, GW-05 | If real fragmentation occurs and the path is undertested, large messages could drop. Mitigated by simulator coverage. |
| A5 | Plain per-row `pgx.Tx.Exec` inserts are fast enough for v1 batch (`0x0704`, ~5 items); `CopyFrom` not needed yet. | Write-path | If batch sizes are large/frequent, insert latency could pressure ACK timing. Revisit with CopyFrom if profiled. |
| A6 | Storing the device phone/terminal-ID in `device_raw_message.message_sequence`/`parsed_payload` (not a dedicated column) is acceptable; schema is not altered. | Schema | If a dedicated phone column is wanted, a migration is needed — flag, don't invent. |

## Open Questions

1. **Tenant-resolution lookup key and global uniqueness.**
   - What we know: ingest must resolve `tenant_id` from the JT808 phone/serial via a *non-tenant-scoped*
     `devices` query; `UNIQUE (tenant_id, serial)` does not guarantee a globally-unique serial.
   - What's unclear: (a) is `devices.serial` seeded with the full phone `017026293159`, or the
     terminal-ID `1702629`? (b) must serial be globally unique (add a partial/global unique index), or
     does the design tolerate the same serial across tenants (then the lookup is ambiguous)?
   - Recommendation: Planner adds `GetDeviceBySerialAny(serial) -> (device_id, tenant_id)` plus a
     decision on global serial uniqueness; seed the integration-test device with the exact value the
     decoder produces. Treat >1 match as a reject-and-log error, not a silent first-row pick.

2. **AI/ADAS event source for the MC105.**
   - What we know: the capture's telemetry is `0x0200`/`0x0704` with status/alarm flags + TLVs; the
     simulator must emit AI events (SIM-02), and GW-03 lists an AI event table.
   - What's unclear: whether the real device signals AI/ADAS via a known TLV id or a separate msg id
     (the `0x8802`/`0x0802` multimedia frames in the log hint at event-triggered media but weren't
     fully decoded here).
   - Recommendation: For v1, derive AI rows from a defined subset of `0x0200` alarm bits / a chosen
     TLV, and have the simulator emit exactly that shape; defer richer ADAS decoding until a real AI
     frame is captured. Document the chosen mapping.

3. **Bad-checksum / unregistered-device raw persistence vs NOT NULL tenant_id.**
   - What we know: GW-04 wants bad-checksum frames persisted with a parse-error marker; but
     `device_raw_message.tenant_id` is `NOT NULL`, and an unregistered or undecodable frame may have
     no resolvable tenant.
   - What's unclear: where does a raw frame with no tenant go? (Reject-and-drop vs a system/"unknown"
     tenant row.)
   - Recommendation: For v1, persist-raw-with-parse-error only when the tenant *is* resolvable
     (decoded phone → known device) but the body/checksum is bad; for truly unidentifiable frames,
     log + close (consistent with the locked "unregistered → reject"). Do not invent a sentinel tenant
     without a decision.

## Environment Availability

| Dependency | Required By | Available | Version | Fallback |
|------------|------------|-----------|---------|----------|
| Go toolchain | All code | ✓ | go1.26 (go.mod) | — |
| Docker | testcontainers integration test (criterion 1) | assumed (Phase 0 used it) | — | `-short` skips container tests; codec golden-vector unit tests need no Docker |
| Postgres 16 + pg_partman image | integration test | ✓ (built by `internal/testsupport`) | pg16 | — |
| `Asia/Shanghai` tzdata | BCD→UTC (GW-10) | ✓ (Linux system tzdata) | — | embed `time/tzdata` via blank import if running in a scratch/distroless image without zoneinfo |

**Missing dependencies with no fallback:** none.
**Missing dependencies with fallback:** A scratch/distroless runtime image may lack the zoneinfo DB;
if so, blank-import `_ "time/tzdata"` so `LoadLocation("Asia/Shanghai")` works in-container. Flag for
the Dockerfile step.

## Validation Architecture

> `workflow.nyquist_validation` = true (config.json) — section included.

### Test Framework
| Property | Value |
|----------|-------|
| Framework | Go stdlib `testing` + `github.com/stretchr/testify` v1.11.1 |
| Config file | none (Go convention); container harness in `internal/testsupport` |
| Quick run command | `go test -short ./...` (codec golden + property tests; no Docker) |
| Full suite command | `go test ./...` (adds testcontainers Postgres integration test) |

### Phase Requirements → Test Map
| Req ID | Behavior | Test Type | Automated Command | File Exists? |
|--------|----------|-----------|-------------------|-------------|
| GW-09 | 0x0200 golden frame decodes to known lat/lon/time/version | unit (golden) | `go test -short -run TestDecode0200Golden ./internal/jt808/` | ❌ Wave 0 |
| GW-01 | 0x0100/0102/0002/0200/0704 decode; version=2013 from attr | unit (golden) | `go test -short -run TestDecodeMessages ./internal/jt808/` | ❌ Wave 0 |
| GW-04 | XOR over unescaped payload; reject on mismatch; checksum byte == 0x7e case | unit + property | `go test -short -run TestChecksum ./internal/jt808/` | ❌ Wave 0 |
| GW-06 | oversized/no-flag stream bounded by MaxFrameLen; reader resyncs, no leak | unit | `go test -short -run TestFrameReaderMaxLen ./internal/jt808/` | ❌ Wave 0 |
| GW-05 | out-of-order / dropped multi-packet reassembly; TTL drop; bounded map | unit | `go test -short -run TestReassembly ./ingest/` | ❌ Wave 0 |
| GW-10 | BCD GMT+8 → UTC timestamptz | unit | `go test -short -run TestBCDTimeUTC ./internal/jt808/` | ❌ Wave 0 |
| escape roundtrip | escape(unescape(x)) == x incl. 0x7d/0x7e | property | `go test -short -run TestEscapeRoundtrip ./internal/jt808/` | ❌ Wave 0 |
| GW-02/03/08 + crit.1 | sim drives real TCP; each msg → 1 raw row + 1 event row in one tx, then ACK | integration | `go test -run TestIngestEndToEnd ./ingest/` | ❌ Wave 0 |
| SIM-01/02 | simulator emits position/status/alarm/AI over real TCP | integration | (covered by TestIngestEndToEnd) | ❌ Wave 0 |

### Sampling Rate
- **Per task commit:** `go test -short ./...` (codec + property; sub-second, no Docker)
- **Per wave merge:** `go test ./...` (full, incl. testcontainers integration)
- **Phase gate:** Full suite green + `go build github.com/heitsi/heitsi/...` before `/gsd-verify-work`

### Nyquist sample points (golden vectors + property edges)
- **Golden vectors (from real MC105):** `0x0100` register (bodyLen 38), `0x0102` auth (bodyLen 12),
  `0x0002` heartbeat (empty), `0x0200` location (lat 6753713 / lon 39068296 / time
  2026-05-07T12:55:13Z / checksum 0x90), `0x0704` batch (count 5, item lens 52/46/46/46/52).
- **Property edges:** escape↔unescape roundtrip over random bytes including `0x7d`/`0x7e`;
  checksum-byte == `0x7e` (must be escaped to `0x7d02` on the wire); frame exactly at MaxFrameLen vs
  MaxFrameLen+1 (bound, no panic); no-closing-flag stream (resync/close); out-of-order and
  dropped-fragment reassembly (TTL drop, no leak); a frame from a payload containing literal `0x7e`
  bytes (must round-trip through escaping).

### Wave 0 Gaps
- [ ] `internal/jt808/golden_test.go` — golden vectors (GW-01, GW-09) + hex fixtures from the capture
- [ ] `internal/jt808/checksum_test.go`, `escape_test.go`, `frame_test.go`, `bcd_test.go` — unit/property (GW-04/06/10)
- [ ] `ingest/reassembly_test.go` — TTL + bounded-map (GW-05)
- [ ] `ingest/ingest_e2e_test.go` — testcontainers + simulator-over-TCP (criterion 1); fills the
      `testsupport.RunMigrations` seam (or calls `db.Migrate`) to apply goose migrations to the container
- [ ] Test fixtures: copy representative hex frames from
      `/home/tonny/jt808-server-go/logs/jt808-server-go.log` into a committed testdata file (do NOT
      depend on the external PoC log at test time)

## Security Domain

> `security_enforcement` = true (config.json) — section included.

### Applicable ASVS Categories

| ASVS Category | Applies | Standard Control |
|---------------|---------|-----------------|
| V2 Authentication | partial | Device `0x0102` auth is ACK-only this phase; durable auth/session state deferred to Phase 2 (A3). No human auth here. |
| V3 Session Management | no | Device sessions are Phase 2 (GW-07). |
| V4 Access Control | yes | Tenant isolation: every write goes through `WithTenant`; the single non-tenant-scoped read (serial→tenant lookup) is the explicit, audited exception. Unregistered device → reject. |
| V5 Input Validation | yes (primary) | All input is **untrusted device bytes**: enforce MaxFrameLen (GW-06), validate checksum (GW-04), bound body-length reads, validate BCD digits, cap reassembly memory/TTL (GW-05), bound `0x0704` item count. |
| V6 Cryptography | no | JT/T 808 transport is not encrypted at this layer; no crypto implemented. (TLS/transport security out of scope this phase.) |

### Known Threat Patterns for {Go TCP binary codec / multi-tenant ingest}

| Pattern | STRIDE | Standard Mitigation |
|---------|--------|---------------------|
| Malformed/no-flag stream exhausts memory | Denial of Service | MaxFrameLen (~64 KiB) + discard-and-resync; read deadline ~180s reaps half-open conns (GW-06). |
| Unbounded reassembly state (fragment flood) | Denial of Service | Bounded entry count + TTL eviction on the reassembly map (GW-05). |
| Slice-bounds panic on truncated/forged body | Denial of Service | Length-checked reads everywhere (`if len(b) < n { return err }`); never index past `len`; fuzz the decoders. |
| Spoofed device serial → cross-tenant write | Spoofing / Tampering | Serial resolves to exactly one `(device_id, tenant_id)`; unknown → reject; `WithTenant` scopes the write; resolve global-serial-uniqueness (Q1). |
| SQL injection via decoded fields | Tampering | All inserts are sqlc parameterized; no string-built SQL. |
| Oversized `0x0704` batch (count field forged) | Denial of Service | Bound item count and per-item length against the actual frame extent; reject overruns (Pitfall 5). |
| Integer/BCD parse abuse (bad year/coords) | Tampering | Validate BCD digits; range-check lat/lon/speed; store as-is but mark implausible — don't crash. |

## Sources

### Primary (HIGH confidence)
- Real captured MC105 frames + PoC decodes: `/home/tonny/jt808-server-go/logs/jt808-server-go.log`
  (`frame_payload=` hex + `incoming={...}` JSON) — re-decoded and checksum-verified by hand this session.
  Ground truth for GW-01/04/09/10.
- Existing Phase-0 codebase: `services/device-gateway/migrations/00002..00004*.sql` (target tables),
  `packages/shared-config/tenant_tx.go` (WithTenant), `services/device-gateway/queries/device.sql`,
  `internal/testsupport/postgres.go`, `go.mod`/`go.sum` (verified dep versions).
- [codeofchina JT/T 808-2019](https://www.codeofchina.com/standard/JTT808-2019.html) — header layout,
  bit-14 version identity, phone-length change.
- [go.dev bufio scan.go](https://go.dev/src/bufio/scan.go) — `bufio.ErrTooLong` / Scanner halt behavior.

### Secondary (MEDIUM confidence)
- [SmallChi/JT808 (2011/2013/2019 support)](https://github.com/SmallChi/JT808) — version-handling reference.
- [roadragon 808 protocol PDF](https://www.roadragon.com/uploads/808-Communication-Protocol.pdf) — 0x0200 body + additional-info IDs.
- [EMQX JT/T 808 gateway docs](https://docs.emqx.com/en/emqx/latest/gateway/jt808_data_exchange.html) — version auto-detect from header flag.

### Tertiary (LOW confidence)
- General Go `bufio` tutorials (Medium/pkg.go.dev) — SplitFunc signature, corroborated by stdlib source.

## Metadata

**Confidence breakdown:**
- Standard stack: HIGH — all deps already vendored and version-verified; no new packages.
- Codec semantics: HIGH — every field re-decoded against real device frames + checksum verified.
- Architecture / write-path: HIGH — slots into verified Phase-0 helpers (WithTenant, sqlc, harness).
- Frame-reader pitfall (Scanner): HIGH — confirmed in Go stdlib source.
- Tenant-resolution bootstrap: MEDIUM — design is clear, but serial seeding + global-uniqueness is an
  open decision (Q1).
- AI/ADAS source: MEDIUM — derived from 0x0200 flags/TLVs; no isolated AI frame captured (Q2).

**Research date:** 2026-06-20
**Valid until:** 2026-07-20 (stable protocol + pinned deps; the golden vectors do not expire).
