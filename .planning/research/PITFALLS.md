# Pitfalls Research

**Domain:** Vehicle telemetry SaaS — JT808/JT1078 device gateway, database-first ingestion, Debezium CDC, NATS JetStream, multi-tenant Go services
**Researched:** 2026-06-20
**Confidence:** HIGH (protocol pitfalls verified against working PoC at `/home/tonny/jt808-server-go`; infra pitfalls verified against Debezium/NATS docs + field reports)

> Scope note: this milestone is **backend pipeline first** — `gateway → Postgres → Debezium → NATS → idempotent consumers`. Pitfalls are ordered by how badly they bite a solo dev shipping that path with real MC105 hardware. Several "Critical" entries are **bugs that already exist in the reference PoC** — carry the fix forward, do not inherit the bug.

---

## Critical Pitfalls

### Pitfall 1: Checksum byte read from the escaped buffer (XOR verify off-by-one)

**What goes wrong:**
The JT808 frame is `0x7e [header][body][checksum] 0x7e`, and the checksum is computed over the **unescaped** bytes. But the PoC reads the check byte from the *escaped* payload (`packet_codec.go`: `verifyCode := payload[len(payload)-1]`) while `verify()` runs on the unescaped slice. When the last data byte before the checksum — or the checksum itself — is `0x7e` or `0x7d`, the checksum byte is escaped on the wire (becomes `0x7d 0x02` / `0x7d 0x01`), so the byte you grabbed is `0x02`/`0x01`, not the real check code. Frames that escape near the tail fail verification intermittently and get dropped.

**Why it happens:**
Escaping and checksum are two separate steps and it is tempting to grab the "last byte" before fully unescaping. It passes 99% of test traffic because most checksums aren't `0x7e`/`0x7d`, so the bug hides until a real device in the field hits the 1/128 case.

**How to avoid:**
Unescape the *entire* frame first (strip the two `0x7e` flags, then `0x7d02→0x7e`, `0x7d01→0x7d`), then the last byte of the result is the checksum, the rest is `[header][body]`. XOR-verify over `[header][body]` and compare. Never index into the escaped buffer for semantic bytes. Add a unit test with a payload whose checksum is exactly `0x7e` and one whose last body byte is `0x7d`.

**Warning signs:**
Sporadic "verify failed" logs with no pattern; a specific device drops ~1% of positions; checksum failures correlate with specific coordinate/speed values (because those bytes happen to be `0x7e`).

**Phase to address:** Phase 1 (Gateway codec) — codec unit tests are the gate.

---

### Pitfall 2: Segment reassembly that nil-derefs, false-completes, and never evicts

**What goes wrong:**
Sub-packaged (分包) messages — large 0x0801 media, 0x0704 batch location, 0x0200 bursts — arrive as N fragments to be reassembled. The PoC's `CacheSegment` has three live bugs: (a) on the **first** fragment it calls `s.IsComplete()` where `s` is `nil` → panic / nil deref; (b) `IsComplete()` is `SegNo == SegTotal`, which is true whenever the *last-indexed* fragment arrives even if middle fragments are **missing or out of order** → it emits a truncated/garbled body; (c) the cache key uses `WriteRune(rune(seg.MsgID))` which mangles a `uint16` msg-id into a rune, **colliding keys** across message types and devices, and there is **no TTL/eviction** so a device that starts a 5-fragment message and dies leaves the partial forever → unbounded memory growth.

**Why it happens:**
Reassembly is the least-exercised path with a simulator that sends clean, in-order, complete fragments. Real cellular devices drop and reorder fragments. The nil-deref only fires when a fragment set actually starts.

**How to avoid:**
Key by `(phone/device_id, msgId, fragmentTotal)` using full-width fields, not a rune. Track a **bitset of received indices** (1..Total), and only complete when all are present; reassemble in index order, not arrival order. Give every partial a TTL (e.g. 60s) and a max-partial cap; evict and log on timeout. Decide explicitly whether to ACK each fragment (JT1078 §4.1 says reply 0x8001 per fragment) vs. only the assembled whole. In the DB-first design, prefer reassembling **in memory but persisting the assembled result**, or persist fragments to a `device_raw_message` staging row keyed by frag id so a gateway restart doesn't lose an in-flight multi-packet message.

**Warning signs:**
Gateway panics under field load but never with the simulator; corrupted media uploads / truncated batch locations; gateway RSS creeps upward over days; two devices' data bleeding together.

**Phase to address:** Phase 1 (Gateway codec). Reassembly correctness is a Phase-1 success criterion, tested with out-of-order and dropped-fragment inputs.

---

### Pitfall 3: Treating in-memory device/session/segment/geo caches as the source of truth

**What goes wrong:**
The PoC keeps device identity, auth state, sessions, segments, and the latest geo ring **entirely in process memory** (singletons + maps). For a single-instance PoC that is fine. For this product it is fatal: (a) a gateway restart loses all device→session mappings, so **outbound commands can't be routed** to a connected device and partial segments vanish; (b) you cannot run two gateway replicas (a device is connected to exactly one pod's TCP socket, but the other pod has no idea); (c) "device is online" computed from a local map is wrong the moment the process bounces, producing false offline alerts.

**Why it happens:**
The PoC's architecture is single-process by design. Copying its session/cache model into a database-first, Kubernetes-ready service silently re-introduces the single-point-of-failure.

**How to avoid:**
Separate the two kinds of state. **Routing state** (which pod owns which device's live TCP socket) is inherently per-pod and ephemeral — own it locally but make it rediscoverable: on (re)connect the device re-registers, and command dispatch must tolerate "device not currently connected here" (persist the command, dispatch when the device's socket lands on a pod). **Durable state** (device registration, auth code, latest position/health, online/offline) lives in Postgres / `device_latest_state`, written database-first. Online/offline should be derived from `last_seen` + a heartbeat-timeout rule evaluated by a service, not from a volatile in-memory map. Plan for sticky routing (a device reconnects to any pod) rather than assuming one gateway.

**Warning signs:**
Commands silently never reach devices after a deploy; duplicate/false offline alerts right after a gateway restart; you find yourself unable to scale the gateway past one replica.

**Phase to address:** Phase 1 (gateway state model) and Phase 2 (device session + online/offline). Bake "restart-safe, single-replica-now-multi-replica-later" into the gateway state design from the start; retrofitting is a rewrite.

---

### Pitfall 4: Debezium replication slot grows WAL until Postgres fills the disk

**What goes wrong:**
Debezium holds a logical replication slot; Postgres cannot recycle WAL past the slot's `confirmed_flush_lsn`. If the connector is down (crash, deploy, Kafka-Connect/NATS sink wedged) **or** if the captured tables are low-traffic while the rest of the DB is busy, the slot's LSN stops advancing and WAL accumulates until the disk fills and **the entire Postgres instance — gateway and all — goes down.** This is the single most common way a Debezium-CDC pipeline takes out production.

**Why it happens:**
The slot is a promise to retain WAL "until I've read it." A solo dev tests with the connector running and tables busy, never simulating "connector offline for 3 hours" or "quiet overnight on the captured tables." Confirmation LSN only advances when Debezium actually flushes offsets downstream.

**How to avoid:**
(1) Enable Debezium **heartbeat** (`heartbeat.interval.ms`) plus a heartbeat action query that touches a dedicated table, so the LSN advances even when captured tables are quiet. (2) Set `max_slot_wal_keep_size` as a hard safety net so Postgres will drop the slot rather than die (you accept a re-snapshot over an outage). (3) **Monitor** `pg_replication_slots` lag and disk free as a first-class alert. (4) Have a runbook to drop/recreate the slot. (5) Never leave orphaned slots from deleted connectors.

**Warning signs:**
`pg_wal` directory size climbing; `pg_replication_slots.confirmed_flush_lsn` not moving; growing `restart_lsn` lag; disk-usage alert on the DB volume.

**Phase to address:** Phase 3 (Debezium CDC). Heartbeat + `max_slot_wal_keep_size` + slot-lag monitoring are Phase-3 acceptance criteria, not afterthoughts.

---

### Pitfall 5: High-frequency position inserts cause write amplification, WAL bloat, and raw-table explosion

**What goes wrong:**
A fleet of N devices reporting every 5–30s writes to `device_raw_message` **and** `device_position_event` (plus updating `device_latest_state`). At 1,000 devices @ 10s that's ~100 rows/s into raw + ~100 into position + 100 hot-row updates, every second, forever. Three failure modes stack: (a) every insert is also WAL Debezium must ship — **doubling** write pressure; (b) `device_raw_message` grows without bound (it stores full payloads) and unpartitioned it becomes un-vacuumable and unqueryable; (c) `UPDATE device_latest_state` on the same row per device creates dead tuples and HOT-update / autovacuum churn on a tiny hot set.

**Why it happens:**
Database-first means *everything* lands in Postgres first. It's invisible at 5 test devices and a wall at 500 real ones. Retention/partitioning feels like "later" until the disk is full and `DELETE` can't keep up.

**How to avoid:**
(1) **Partition `device_raw_message` and `device_position_event` by time** (daily/weekly range partitions via `pg_partman`) from day one — retention becomes `DROP PARTITION`, which is instant and vacuum-free, instead of `DELETE`. (2) Define retention per tenant (`retention_days` is already a subscription entitlement) and enforce it as partition dropping. (3) For `device_latest_state`, accept the hot-row update but tune autovacuum aggressively for that table, or consider an upsert-light pattern. (4) Keep `device_raw_message` lean — store the raw bytes + minimal metadata, not re-parsed JSON duplicated across tables. (5) Capacity-plan WAL: every captured table doubles as CDC traffic; only capture tables you actually fan out.

**Warning signs:**
Autovacuum constantly running on `device_latest_state`; `device_raw_message` is the largest table by 10x; `DELETE` retention jobs running for hours; query latency on position history climbing; WAL generation rate alarming.

**Phase to address:** Phase 1 (schema/migrations — partitioning must be in the original DDL; retrofitting partitioning onto a huge table is painful). Retention enforcement in Phase 3/subscription phase.

---

### Pitfall 6: Postgres-table-as-a-queue antipattern for command dispatch

**What goes wrong:**
The gateway needs to pick up rows from `device_command` (status=`pending`) and dispatch them. The naive pattern — `SELECT ... WHERE status='pending'` then `UPDATE status='sent'` on a polling loop — becomes a queue-in-a-table: with multiple gateway pods, two pods grab the same command (double dispatch → device reboots twice); the index on `status` bloats with dead tuples as rows churn through states; polling either lags (slow) or hammers the DB (fast).

**Why it happens:**
It's the obvious thing and it works with one pod and a 1s poll. Note the architecture *correctly* routes commands **through** the DB (commands persisted before dispatch — a good rule), but the **dispatch read** is where the antipattern sneaks in.

**How to avoid:**
Commands are *created* in `device_command` (persist-before-dispatch is correct and required), but **delivery is driven by CDC**, not by polling the table: Debezium already captures `device_command` inserts → `device.command.created` on NATS → the gateway that owns the device's socket consumes it and dispatches. For the claim/lock when you do read the table, use `SELECT ... FOR UPDATE SKIP LOCKED` so two pods never grab the same row. Add `expires_at` so stale commands don't dispatch to a device that reconnected hours later. Correlate response via `correlation_id` (already in schema), not row order.

**Warning signs:**
A device executes a command twice; `device_command` index bloat; dispatch latency spikes under load; commands fire against long-disconnected devices.

**Phase to address:** Phase 4/5 (command path). The `SKIP LOCKED` + CDC-driven dispatch decision should be made when the command path is designed, before video commands pile on.

---

### Pitfall 7: Non-idempotent consumers + at-least-once redelivery = duplicate alerts and corrupt aggregates

**What goes wrong:**
Both Debezium→NATS **and** NATS JetStream consumers are **at-least-once**. The same `position.created` event *will* be delivered more than once (Debezium re-snapshots after a slot reset and re-emits; JetStream redelivers when `AckWait` expires before your handler acks; a slow consumer gets a message redelivered to another instance). If the tracking/alert handler isn't idempotent: route history gets duplicate points, distance-travelled double-counts, an overspeed event fires **two SMS notifications**, trip detection splits.

**Why it happens:**
"Exactly-once" is assumed by default. With NATS, `AckWait` (default 30s) elapsing on a slow DB write triggers redelivery *while the first attempt is still running* → concurrent duplicate processing. Notifications make duplicates user-visible and expensive (real SMS cost, alert fatigue).

**How to avoid:**
Make every consumer idempotent on a **stable event identity**, not on arrival. Use the source row's identity (`source_table` + `source_record_id`, or `event_id` carried in the envelope) as a dedup key: `INSERT ... ON CONFLICT DO NOTHING` into the read model, or a processed-events table checked first in the same transaction. For notifications specifically, dedup on `(alert_id, channel)` before sending. Size `AckWait` larger than your worst-case handler latency, or use `InProgress` acks for long work. Cap `MaxDeliver` and route exhausted messages to a DLQ subject instead of redelivering forever.

**Warning signs:**
Duplicate points on route replay; distance/odometer drifting high; users complain of double notifications; alert counts exceed event counts; redelivery-rate metric climbing on a consumer.

**Phase to address:** Phase 4 (consumers). Idempotency is a per-consumer success criterion and an integration-test scenario ("deliver the same event twice, assert one effect"). This is explicitly in PROJECT.md ("processing consumers must be idempotent") — make the test prove it.

---

### Pitfall 8: Forgetting `tenant_id` in a query, index, or NATS consumer filter → cross-tenant leak

**What goes wrong:**
A single `SELECT ... WHERE device_id = $1` that forgets `AND tenant_id = $2` returns another tenant's vehicle's live location. In a multi-tenant telemetry SaaS this is the worst-case incident: one fleet operator sees another's vehicles. The leak can hide in: a read-model query, a composite index that omits `tenant_id` (so the planner scans across tenants), a Debezium-routed subject that isn't tenant-scoped, or a consumer that writes to a read model keyed only by `device_id` when `device_id` is only unique *within* a tenant.

**Why it happens:**
`device_id`/`vehicle_id` feel globally unique so `tenant_id` seems redundant — until two tenants have overlapping device IDs, or a junior query skips it. The gateway is the riskiest spot: it receives a raw TCP connection with **no tenant context** — tenant must be resolved from device registration, and a misattributed device writes telemetry under the wrong tenant at the source.

**How to avoid:**
(1) **Resolve `tenant_id` at device registration** and stamp it on every raw/normalized row; never let a packet be persisted without a resolved tenant. (2) Make `tenant_id` the **leading column** of every index and every PK/unique constraint on tenant-scoped tables (`(tenant_id, device_id, ...)`), so a missing tenant predicate is a full-scan you'll notice, not a silent cross-tenant match. (3) Enforce at the DB with **Row-Level Security** as defense-in-depth so an app bug can't leak. (4) Make tenant context a non-optional parameter in the repository layer (a query builder that *requires* tenant), not a convention. (5) Carry `tenant_id` in the event envelope and assert it in every consumer write. (6) Add an integration test that provisions two tenants with the **same device_id** and asserts isolation.

**Warning signs:**
A query references `device_id` without `tenant_id`; an index definition lacks a leading `tenant_id`; a read-model upsert keyed only on `device_id`; two tenants can't reuse a device id in tests.

**Phase to address:** Phase 0/1 (tenant model + schema + repository layer) and every phase thereafter. RLS and tenant-leading indexes are Phase-1 schema decisions. The "same device_id, two tenants" isolation test should exist before any consumer is written.

---

## Moderate Pitfalls

### Pitfall 9: Version 2011/2013/2019 header differences (BCD phone length, protocol-version byte)

**What goes wrong:**
The header layout differs by version: 2013 uses a **6-byte BCD** phone number; 2019 adds a 1-byte **protocol version** field after the body-attribute and uses a **10-byte BCD** phone number; 2011 predates the version bit entirely. The version is signalled by **bit 14 of the body-attribute word**, *not* a standalone field. The PoC's `header.Decode` returns an error for anything that isn't 2013/2019 (it rejects 2011) and decides length purely from the version-sign bit. If a real MC105 negotiates 2019 but your decoder assumed 2013, every field after the phone number is shifted by 4 bytes (10 vs 6 BCD) plus the extra protocol-version byte — silent garbage coordinates, not a clean error.

**Why it happens:**
The MC105 may speak 2019 while examples and the simulator default to 2013. The length difference is small enough that the message still "decodes" into plausible-looking numbers.

**How to avoid:**
Branch strictly on the version-sign bit for BCD length (6 vs 10) and the presence of the protocol-version byte, exactly as the PoC's `MsgBodyAttr.Decode` does — but **add explicit 2011 handling or an explicit unsupported-version error** rather than mis-decoding. Capture one real MC105 frame early and assert the decoder reproduces known-good coordinates. Log the detected version per device.

**Warning signs:**
Coordinates that are plausible but wrong (off by a constant); fields "work" for the simulator but not the real device; phone number decodes with extra/missing digits.

**Phase to address:** Phase 1 (codec) — validate against a captured real-device frame as a Phase-1 gate, since the simulator can mask this.

---

### Pitfall 10: BCD phone/device-id handling — leading zeros, padding, and identity

**What goes wrong:**
The terminal phone number is **BCD-encoded**, zero-padded to 6 or 10 bytes. Treated as an integer it loses leading zeros (`013...` → `13...`); treated inconsistently (sometimes string, sometimes trimmed) it fails to match the registered device, so telemetry can't be attributed and lands tenant-less or device-less. The MC105 device identity used as the join key across all tables must be byte-for-byte stable.

**Why it happens:**
BCD is unusual; it's tempting to parse to int for convenience. Padding rules differ 2013 vs 2019.

**How to avoid:**
Keep the phone/device id as a **canonical zero-padded string** end to end (the PoC's `ReadBCD`/`WriteBCD` already do string BCD — keep it). Store it as `text`, not a numeric type. Map device-phone → `(tenant_id, device_id)` once at registration and use that internal `device_id` as the FK everywhere; don't scatter raw phone strings.

**Warning signs:**
Devices whose ids start with `0` go missing; intermittent "device not found"; mismatches between registration id and position id.

**Phase to address:** Phase 1 (codec) + Phase 2 (device identity mapping).

---

### Pitfall 11: Time-zone and clock/ordering confusion (GMT+8 BCD time vs UTC, device clock skew)

**What goes wrong:**
JT808 position time (0x0200) is **BCD `YYMMDDhhmmss` in GMT+8** (China standard) regardless of where the vehicle is. If stored as-is or naively labelled UTC, every timestamp is off by 8 hours — trips, route order, retention windows, and overspeed-window logic all break. Separately, device clocks drift or reset to epoch after power loss, so `gps_time` can be wildly wrong or go backwards; ordering telemetry by device-reported time produces tangled routes.

**Why it happens:**
The standard's GMT+8 assumption is easy to miss; "it's a time, store it" hides the 8-hour offset until someone in another timezone looks at a trip.

**How to avoid:**
Convert the GMT+8 BCD time to **UTC at ingest**, store UTC with explicit `timestamptz`. Keep both `gps_time` (device-reported, UTC-normalized) and `received_at` (server clock). **Order route history and trip detection by `received_at` or a monotonic server sequence**, not solely by device time; sanity-clamp device times that are in the future or implausibly old, and flag clock-skew. Make the GMT+8→UTC conversion a single tested function.

**Warning signs:**
Trips appear 8 hours off; route replay zig-zags backward in time; some devices report year 2000 or future timestamps; retention deletes too much/too little.

**Phase to address:** Phase 1 (codec time parsing) + Phase 4 (tracking/trip ordering).

---

### Pitfall 12: TCP framing — partial reads, no max-length guard, byte-at-a-time perf

**What goes wrong:**
TCP is a stream: one `read()` may contain half a frame, two frames, or a frame split across packets. Framing on `0x7e` boundaries is correct (the PoC does this), but two issues remain: (a) **no maximum-frame guard** — a malformed/malicious stream that never sends a closing `0x7e` makes `Recv` loop and grow the buffer unbounded (the `MaxFrameLen` constant exists but isn't enforced as a cap in the read loop); (b) reading **one byte at a time** through `bufio.Reader` is slow at fleet scale (a syscall-light but allocation/throughput cost per byte).

**Why it happens:**
Byte-at-a-time framing is the simplest correct thing and works fine for a few simulated devices.

**How to avoid:**
Enforce `MaxFrameLen`: if `inMessage` and the buffer exceeds the cap before a closing flag, drop the frame and resync (or close the connection). Set TCP read deadlines so a silent/half-open connection is reaped (ties into online/offline). Buffered scanning (a split function on `0x7e`) over `bufio.Scanner` reads in chunks instead of per byte for throughput. Always loop `Write` until all bytes are sent (the PoC's `Send` does this correctly — keep it).

**Warning signs:**
A single bad device pins a goroutine and grows memory; gateway CPU dominated by read loops at scale; half-open connections never time out.

**Phase to address:** Phase 1 (gateway TCP server).

---

### Pitfall 13: Command/response correlation races and missing timeouts

**What goes wrong:**
A command (start live stream, reboot, set params) is sent and the device replies asynchronously — sometimes via a generic 0x0001 response, sometimes a typed response, sometimes **never** (device offline, dropped). If correlation relies on message sequence number alone, a redelivered or out-of-order response maps to the wrong command; if there's no timeout, `device_command` rows sit in `sent` forever and the UI shows "pending" indefinitely. The serial number is **per-session** and wraps at 16 bits — it is not a durable correlation id.

**Why it happens:**
The happy path (immediate clean ack) is what gets built. Devices on cellular links produce the messy paths.

**How to avoid:**
Use the schema's `correlation_id` as the durable key and map device serial-number→correlation_id at dispatch time within the owning session; store the mapping with the command, not in volatile memory only. Set `expires_at`; a sweeper transitions un-acked commands to `timed_out`. Treat the 0x8001/0x0001 general response's `answer_serial_number` + `answer_message_id` as the join back to the originating command. Make response handling idempotent (a device may resend a response).

**Warning signs:**
Commands stuck "sent" forever; a reboot ack credited to a different command; UI shows perpetual pending; serial-number wrap after 65,535 messages on a long-lived session.

**Phase to address:** Phase 5 (command/response path).

---

### Pitfall 14: Debezium snapshot storms and schema-change breakage

**What goes wrong:**
(a) A connector reset / slot loss / `snapshot.mode=initial` re-trigger causes Debezium to **re-snapshot whole tables**, flooding NATS with millions of "created" events that look like fresh telemetry — consumers re-process the entire history, double-counting unless idempotent. (b) A schema change (new column via migration) without coordination can stall or break the connector, or downstream consumers parsing a fixed schema choke on the new shape.

**Why it happens:**
Snapshots feel like a one-time thing; in practice any slot/offset loss re-snapshots. Migrations are routine and CDC schema coupling is invisible until a column changes.

**How to avoid:**
Choose `snapshot.mode` deliberately (`never`/`when_needed`) for high-volume telemetry tables — you usually do **not** want to replay all historical positions on every connector restart. Rely on Pitfall-7 idempotency so an accidental re-snapshot is a cost (throughput) not a correctness bug. Carry `schema_version` in the event envelope (already in the design) and make consumers tolerant of additive changes. Test a migration against a running connector before prod.

**Warning signs:**
A connector restart produces a huge backlog of "created" events; consumers suddenly reprocess old data; connector status `FAILED` after a migration.

**Phase to address:** Phase 3 (Debezium) for snapshot mode; Phase 4 for consumer schema tolerance.

---

### Pitfall 15: NATS JetStream stream retention/limits mis-sized → silent message loss or unbounded storage

**What goes wrong:**
A JetStream stream with `MaxBytes`/`MaxAge`/`MaxMsgs` set too low **drops the oldest telemetry** to stay under the limit — losing events a consumer hadn't read yet (silent data loss). Set with no limits and a backed-up consumer, the stream grows until it fills disk. With `WorkQueue`/`Interest` retention and a misconfigured consumer, messages are removed before all intended consumers see them (multiple services consume the same `telemetry.position.created`).

**Why it happens:**
Defaults and limits are easy to set wrong with no immediate symptom; loss only shows when a consumer falls behind past the retention window.

**How to avoid:**
Use **Limits** retention for telemetry with `MaxAge` matched to your worst-case consumer-downtime tolerance (e.g. hold N hours so a consumer can be down for a deploy without losing data), and `MaxBytes` capacity-planned to fleet rate. Because tracking/alert/health **all** consume position events, use independent **durable consumers** (each tracks its own ack position) over one stream — not a work-queue that deletes on first ack. Monitor consumer pending/lag and stream usage vs limits.

**Warning signs:**
A consumer that was down for a deploy comes back missing events; stream byte-usage near `MaxBytes`; growing consumer "pending" count; alert/tracking diverge because one consumer lost messages the other got.

**Phase to address:** Phase 3 (NATS JetStream stream/consumer design).

---

### Pitfall 16: High-cardinality fleet — per-device goroutines/timers, connection storms, hot partitions

**What goes wrong:**
At thousands of devices: (a) one keepalive **timer per device** (PoC pattern) plus a goroutine per connection multiplies into tens of thousands of timers/goroutines; (b) all devices reconnecting after a network blip or gateway restart is a **thundering-herd** registration storm that hammers Postgres at once; (c) per-device hot rows (`device_latest_state`) and per-device subject cardinality stress indices and the broker.

**Why it happens:**
Per-device resources are linear and invisible at demo scale; the herd only forms with a real fleet and a real outage.

**How to avoid:**
Prefer read deadlines + a single sweep over a heartbeat table to per-device timers where feasible; if per-connection goroutines, keep them lean. Add reconnection **jitter/backoff** expectation and rate-limit registration handling so a herd degrades gracefully. Batch where possible. Keep NATS subject cardinality bounded (subject per *type*, with device/tenant in the payload — the design already does `telemetry.position.created`, not per-device subjects — keep it that way).

**Warning signs:**
Goroutine/timer count scales 1:1 with devices; Postgres connection saturation right after a gateway restart; CPU spikes on reconnect waves.

**Phase to address:** Phase 1/2 (gateway scaling model); revisit under load test before onboarding large fleets.

---

## Technical Debt Patterns

| Shortcut | Immediate Benefit | Long-term Cost | When Acceptable |
|----------|-------------------|----------------|-----------------|
| In-memory device/session cache as source of truth (PoC pattern) | Fast to build, no DB round-trips | Restart loses routing; can't scale gateway; false offline alerts | Never for durable state; OK only for per-pod live-socket routing that's rediscoverable |
| `device_raw_message`/`position` unpartitioned | Simpler initial DDL | Un-vacuumable giant table; retention via slow `DELETE`; painful retrofit | Never — partition from the first migration |
| Polling `device_command` for dispatch instead of CDC-driven | Obvious, works single-pod | Double dispatch on multi-pod, index bloat | Only with `FOR UPDATE SKIP LOCKED` and single pod, as a stopgap |
| Skipping idempotency "because exactly-once" | Less code per consumer | Duplicate alerts/SMS, corrupt aggregates on first redelivery | Never — at-least-once is guaranteed by both Debezium and NATS |
| No Debezium heartbeat / no `max_slot_wal_keep_size` | One less config | Whole Postgres down when connector stalls or tables go quiet | Never in production |
| Storing GMT+8 device time without UTC conversion | Skip a conversion | 8-hour-wrong everything; expensive backfill | Never |
| `tenant_id` omitted from an index / made optional in repo | Slightly shorter queries | Cross-tenant leak (worst-case incident) | Never |
| Capturing every gateway table in Debezium | Uniform config | Doubled WAL + NATS volume on tables nothing fans out | Only capture tables with real downstream consumers |

## Integration Gotchas

| Integration | Common Mistake | Correct Approach |
|-------------|----------------|------------------|
| MC105 over JT808 | Assuming 2013 when device speaks 2019 (BCD len + protocol-version byte) | Branch on version-sign bit; validate against a captured real frame |
| JT808 escaping | Grabbing checksum byte from escaped buffer | Unescape whole frame first, then split checksum/body; XOR over unescaped |
| Debezium → Postgres | Leaving slot to grow WAL; re-snapshotting on every restart | Heartbeat + `max_slot_wal_keep_size` + deliberate `snapshot.mode`; monitor slot lag |
| Debezium → NATS | One work-queue consumed by many services (deletes on first ack) | Limits-retention stream + independent durable consumers per service |
| NATS JetStream | `AckWait` shorter than handler latency → redelivery mid-flight | Size `AckWait` > worst-case latency or use InProgress; cap MaxDeliver + DLQ |
| Postgres command table | Two pods grab same pending row | `SELECT ... FOR UPDATE SKIP LOCKED` + CDC-driven dispatch + `expires_at` |
| Device clocks | Trusting device `gps_time` for ordering | Order by server `received_at`; clamp/flag skewed device times; store both |

## Performance Traps

| Trap | Symptoms | Prevention | When It Breaks |
|------|----------|------------|----------------|
| Unpartitioned raw/position tables | Slow history queries; retention `DELETE` runs for hours; bloat | Time-range partitioning + `DROP PARTITION` retention from day one | ~hundreds of devices over weeks |
| WAL bloat from CDC + high insert rate | `pg_wal` growth; slot lag; disk alerts | Heartbeat, capture only fanned-out tables, capacity-plan WAL | Connector stall, or quiet captured tables, or fleet growth |
| Hot-row updates on `device_latest_state` | Autovacuum thrash on a small table | Aggressive per-table autovacuum tuning; consider append-then-view | Continuous at any real device count |
| Byte-at-a-time TCP framing | High CPU in read loops | Buffered/chunked scanning on `0x7e` split | ~thousands of devices |
| Per-device timers + goroutines | Timer/goroutine count tracks device count | Sweep-based heartbeat timeout; lean per-conn goroutines | Tens of thousands of timers |
| Reconnect thundering herd | Postgres connection saturation after gateway restart | Registration rate-limit; expect device jitter/backoff | Any fleet-wide network blip or deploy |
| Consumer slower than ingest | JetStream pending climbs; messages age out | Independent durable consumers; size `MaxAge`/`MaxBytes`; scale consumers | Sustained ingest > consume rate |

## Security Mistakes

| Mistake | Risk | Prevention |
|---------|------|------------|
| Query/index without `tenant_id` | Cross-tenant location/telemetry leak (worst-case) | `tenant_id`-leading indexes + RLS + required-tenant repository layer |
| Persisting telemetry before resolving tenant/device | Mis-attributed or tenant-less data at the source | Resolve `(tenant_id, device_id)` at registration; reject unattributable packets |
| Weak/derivable device auth code | Spoofed device injects fake telemetry/alarms | Strong per-device auth (PoC's FNV hash of id/plate/phone is guessable — replace); validate registration |
| Trusting device-reported alarm/position blindly | Spoofed SOS/overspeed triggers false alerts/notifications (real SMS cost) | Authenticate device before accepting events; rate-limit; sanity-bound values |
| Logging full raw payloads / phone numbers in plaintext logs | PII (vehicle location, SIM/phone) exposure | Redact device phone/PII in structured logs; gate raw-frame hex logging to debug only |
| Unbounded frame/buffer from a malicious stream | Memory-exhaustion DoS via one connection | Enforce `MaxFrameLen` + read deadlines; close abusive connections |

## "Looks Done But Isn't" Checklist

- [ ] **JT808 codec:** Often missing escaped-checksum and 2019-version handling — verify with a frame whose checksum is `0x7e` and a captured real MC105 frame.
- [ ] **Segment reassembly:** Often missing out-of-order/missing-fragment handling and TTL eviction — verify with shuffled and dropped fragments, and a never-completed set.
- [ ] **Idempotent consumer:** Often missing real dedup — verify by delivering the *same* event twice and asserting exactly one effect (one route point, one notification).
- [ ] **Tenant isolation:** Often missing on at least one query/index — verify two tenants with the **same device_id** stay isolated; grep for `device_id` without `tenant_id`.
- [ ] **Debezium slot safety:** Often missing heartbeat + WAL cap — verify by stopping the connector and watching WAL stay bounded (slot dropped, not disk filled).
- [ ] **Retention:** Often missing actual partition dropping — verify a partition older than `retention_days` is dropped, not just `DELETE`d.
- [ ] **Time handling:** Often missing GMT+8→UTC — verify a known device timestamp lands as correct UTC and trips aren't 8h off.
- [ ] **Command timeout:** Often missing `expires_at` sweep — verify an un-acked command transitions to `timed_out`, not perpetual `sent`.
- [ ] **Online/offline:** Often computed from in-memory map — verify a gateway restart doesn't fire false offline alerts.
- [ ] **NATS retention:** Often mis-sized — verify a consumer down for a deploy window loses no events.

## Recovery Strategies

| Pitfall | Recovery Cost | Recovery Steps |
|---------|---------------|----------------|
| Debezium slot filled WAL → Postgres down | HIGH | Drop the slot to free WAL (accept re-snapshot), restart Postgres, recreate connector with heartbeat + `max_slot_wal_keep_size`, add monitoring |
| Non-idempotent consumer corrupted read model | MEDIUM | Add dedup key; rebuild affected read model by replaying from `device_*_event` source-of-truth tables (DB-first means raw/normalized data survives) |
| Cross-tenant leak shipped | HIGH | Incident response + notify; add RLS + tenant-leading indexes; audit all queries; rotate trust; the leak itself may be unrecoverable (data already seen) |
| Unpartitioned giant raw table | MEDIUM–HIGH | Create partitioned table, migrate in batches or partition-attach existing data, swap; do during low traffic |
| Segment cache memory leak / panic | LOW–MEDIUM | Add TTL + bitset completion + correct key; restart gateway (partials lost — acceptable) |
| Duplicate notifications sent | LOW (correctness) / reputational | Add `(alert_id, channel)` dedup; can't unsend, but stop the bleed immediately |
| Wrong timezone backfill | MEDIUM | Re-derive UTC from stored device time + known GMT+8 rule across history; only works if original device time was preserved |

## Pitfall-to-Phase Mapping

| Pitfall | Prevention Phase | Verification |
|---------|------------------|--------------|
| Escaped-checksum / version / BCD / time codec bugs (1, 9, 10, 11) | Phase 1 (codec) | Unit tests incl. `0x7e` checksum, 2019 frame, leading-zero id, GMT+8→UTC; validate vs captured real MC105 frame |
| Segment reassembly bugs (2) | Phase 1 (codec) | Out-of-order + dropped-fragment + never-complete tests; no panic, no leak |
| In-memory-as-truth / restart safety (3) | Phase 1–2 (gateway state, sessions) | Restart gateway mid-flight; commands still route; no false offline |
| TCP framing guards (12) | Phase 1 (TCP server) | Malicious no-flag stream is bounded; half-open reaped |
| Tenant isolation (8) | Phase 0–1 (schema, repo, RLS) + all phases | Two-tenants-same-device_id test; grep audit; RLS on |
| Write amplification / partitioning / retention (5) | Phase 1 (DDL) + Phase 3 (retention) | Partitions exist in first migration; `DROP PARTITION` retention works |
| Replication slot / WAL / snapshot (4, 14) | Phase 3 (Debezium) | Connector-down test keeps WAL bounded; deliberate `snapshot.mode`; heartbeat on |
| NATS retention/redelivery sizing (15) | Phase 3 (JetStream) | Consumer-down-during-deploy loses nothing; independent durable consumers |
| Idempotent consumers (7) | Phase 4 (consumers) | Deliver same event twice → one effect |
| Postgres-as-queue command dispatch (6) | Phase 5 (command path) | Two pods, one dispatch; `SKIP LOCKED`; `expires_at` honored |
| Command/response correlation + timeout (13) | Phase 5 (command path) | Out-of-order response maps correctly; un-acked → `timed_out` |
| High-cardinality fleet scaling (16) | Phase 1–2 + load test | Goroutine/timer growth bounded; reconnect herd survivable |

## Sources

- Working PoC at `/home/tonny/jt808-server-go` — direct inspection of real JT808 framing, escaping, version, BCD, and segment-reassembly code (HIGH confidence; bugs 1, 2, 3, 12 are live in that code).
  - `internal/protocol/packet_codec.go` (escape/unescape/verify, checksum-from-escaped-buffer bug)
  - `internal/protocol/frame_handler.go` (byte-at-a-time framing, unenforced `MaxFrameLen`)
  - `internal/protocol/model/header.go` + `segment.go` (version/BCD branching; segment `IsComplete` flaw)
  - `internal/storage/segment_cache.go` (nil-deref on first fragment, rune-key collision, no TTL)
  - `internal/protocol/msg_processor.go` (in-memory device/session/geo caches, per-device keepalive timers)
- README.md gateway table/CDC/subject design and coding rules; PROJECT.md constraints (DB-first, idempotent consumers, tenant-aware).
- [Is Debezium Eating Your Disk Space? — Medium](https://medium.com/@mohitkundu1212/is-debezium-eating-your-disk-space-here-are-5-ways-to-fix-it-f18b9c007d02)
- [Optimizing Debezium CDC: Preventing PostgreSQL WAL Accumulation — Medium](https://medium.com/@shimont85/optimizing-debezium-cdc-preventing-postgresql-wal-accumulation-c15a6ab8d854)
- [Debezium PostgreSQL Replication Slot Issues: Causes and Fixes — Streamkap](https://streamkap.com/resources-and-guides/debezium-replication-slot-issues)
- [Preventing PostgreSQL Replication Lag with Debezium Heartbeat — DBAGlobe](https://www.dbaglobe.com/2026/03/preventing-postgresql-replication-lag.html)
- [NATS Redelivery Critical — Synadia](https://www.synadia.com/insights/checks/nats-redelivery-critical)
- [NATS JetStream Consumers — NATS Docs](https://docs.nats.io/nats-concepts/jetstream/consumers)
- [NATS JetStream Model Deep Dive — NATS Docs](https://docs.nats.io/using-nats/developer/develop_jetstream/model_deep_dive)
- [NATS JetStream Playbook: Exactly-Once, Minus the Bloat — Medium](https://medium.com/@hadiyolworld007/nats-jetstream-playbook-exactly-once-minus-the-bloat-02fd9d5a051c)

---
*Pitfalls research for: JT808/JT1078 vehicle telemetry SaaS (DB-first gateway + CDC + NATS + multi-tenant)*
*Researched: 2026-06-20*
