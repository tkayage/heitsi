# Phase 4: First Consumer End-to-End — Tracking, then Alerts + Device Health - Research

**Researched:** 2026-06-21
**Domain:** Idempotent NATS JetStream consumers (Go) → read models → BFF read APIs; tracking/alert state machines; multi-tenant RLS
**Confidence:** HIGH (stack + patterns are in-repo ground truth; thresholds/algorithms are MEDIUM by design — Claude's discretion)

## Summary

Phase 4 is the first time the heitsi spine is closed end-to-end: a real device frame already lands in `gateway.outbox_event`, Debezium tails it onto `HEITSI_EVENTS`, and now **per-concern durable pull consumers** drain those subjects, write **read-model** tables under RLS, and a Chi BFF serves them. The entire technical stack already exists in the repo — `nats.go v1.52.0`'s `jetstream` package, `pgx v5`/`sqlc`/`goose`, the `events.Envelope` contract, the `WithTenant` RLS helper, the `read_model.vehicle_latest_location` + FORCE-RLS pattern, the service-template composition root, and the Phase-2 `Sweeper` for the offline alert. There is almost nothing to invent at the library level; the work is **writing three consumers + their read models + read APIs correctly** on rails that are already laid.

The two load-bearing correctness problems are (1) **idempotency** — ack only after the effect *and* the `processed_event` dedup row commit in the SAME transaction, so redelivery (JetStream is at-least-once) produces exactly one effect (CDC-05, the spine proof), and (2) **stateful detection** — overspeed-sustained-N, ignition transitions, stop/idle/trip, and distance accumulation all require ordering by `received_at` and remembering prior state, which lives in the consumer's read model, not in a SQL query. SOS must bypass every dedup/debounce drop path. The offline/GPS-lost/network-lost alerts are *absence-of-event* detections driven by a timer/sweep, reusing the exact `Sweeper` shape already proven in `session/sweeper.go`.

**Primary recommendation:** Build the **Tracking slice first** as the spine proof (position consumer → `vehicle_latest_location` upsert + `route_point` append + `processed_event` dedup, all in one `WithTenant` tx, with a testcontainers Postgres+NATS "deliver twice = one row" test), then clone that consumer skeleton for Alerts and Device-Health. Add each consumer as a new `cmd/<name>` entrypoint inside the existing `services/device-gateway` module (one go.work module, multiple binaries) — do NOT spin up new Go modules.

## Architectural Responsibility Map

| Capability | Primary Tier | Secondary Tier | Rationale |
|------------|-------------|----------------|-----------|
| Consume `telemetry.*.created` from NATS | Consumer service (Go) | — | Database-first rule: only consumers write read models; gateway never calls services |
| Idempotency / dedup (CDC-05) | Consumer + Postgres (`processed_event`, same tx) | — | At-least-once redelivery is a broker fact; dedup MUST be transactional with the effect |
| Latest location / route / trip / distance | Consumer (stateful compute on ingest) | Read API (pure read) | Trip/stop/idle need prior-event state; computing on read would re-scan history every request |
| Alert detection (overspeed/ignition/SOS/GPS-lost) | Consumer (event-driven) | — | Stateful across events; lives where the event stream is consumed |
| Offline / absence-of-event alert | Timer/sweep over `last_seen_at` (Go ticker) | Postgres | Cannot be event-driven — it fires on the *absence* of events (ALR-04); reuse Phase-2 Sweeper |
| Notification request (severity→channel) | Alert consumer writes `notification_request` row | — | This phase only REQUESTS; delivery is Phase 5 (NTF-*) |
| Read APIs (location/route/trips/alerts/health) | BFF (Chi, read-model-only) | Postgres RLS | BFF-01: never read raw gateway tables; RLS + WithTenant = defense in depth |
| Tenant isolation | Postgres RLS (FORCE) + `WithTenant` tx | App `tenant_id` from envelope | D-09 pattern; read models get FORCE RLS, consumers set context per write tx |

## Standard Stack

### Core
| Library | Version | Purpose | Why Standard |
|---------|---------|---------|--------------|
| `github.com/nats-io/nats.go` (`/jetstream` subpkg) | v1.52.0 (installed) | Durable pull consumers + explicit ack | Stack mandate (CLAUDE.md); modern `jetstream` pkg already used in `broker/provision.go` `[VERIFIED: go.mod + go.sum]` |
| `github.com/jackc/pgx/v5` (+ `pgxpool`) | v5.9.2 (installed) | DB driver + pool; tx for effect+dedup | Stack mandate; already the only DB path `[VERIFIED: go.mod]` |
| `sqlc` (codegen) | v1.31.x (`sql_package: pgx/v5`) | Typed queries, tenant_id-as-param compile gate | Established in `sqlc.yaml`; every new read-model query goes here `[VERIFIED: sqlc.yaml]` |
| `github.com/pressly/goose/v3` | v3.27.1 (installed) | Read-model + `processed_event` migrations | Established migration tool; embedded + `-migrate` flag `[VERIFIED: go.sum]` |
| `github.com/go-chi/chi/v5` | v5.3.0 (installed) | Read API router | Service-template router `[VERIFIED: go.sum]` |
| `github.com/caarlos0/env/v11` | v11.4.1 (installed) | Env config for thresholds | `config.go` pattern; expose all tunables here `[VERIFIED: go.mod]` |
| `github.com/google/uuid` | v1.6.0 (installed) | UUIDv7 alert/trip PKs | UUIDv7 PK convention `[VERIFIED: go.mod]` |
| `log/slog` (+ `shared-logger`) | stdlib | Correlation-ID logging | OBS-02 `[VERIFIED: repo]` |

### Supporting
| Library | Version | Purpose | When to Use |
|---------|---------|---------|-------------|
| `github.com/testcontainers/testcontainers-go` | v0.43.0 (installed) | Real Postgres in tests | Already used via `internal/testsupport` `[VERIFIED: go.mod]` |
| `github.com/testcontainers/testcontainers-go/modules/nats` | **v0.43.0 (must add)** | Real NATS+JetStream in tests | **NOT yet in go.mod** — required for the "deliver twice = one effect" proof. `nats.Run(ctx, "nats:2.11.x")`, JetStream on by default `[CITED: github.com/testcontainers/testcontainers-go/modules/nats/nats.go]` |
| `github.com/stretchr/testify` | v1.11.1 (installed) | Assertions | Test convention `[VERIFIED: go.sum]` |

### Alternatives Considered
| Instead of | Could Use | Tradeoff |
|------------|-----------|----------|
| `cons.Consume(handler)` (push-style callback over pull) | `cons.Fetch(n)` batch loop | `Consume` is the ergonomic continuous API; `Fetch` gives tighter backpressure control. Recommend `Consume` for the per-concern consumers (simpler); `Fetch` only if you need explicit batch sizing. `[CITED: nats.go/jetstream/README.md]` |
| Separate `cmd/` binaries in one module | One module per consumer | One-module-multi-cmd matches the go.work workspace already in place (single `services/device-gateway` module); new modules add go.work + go.mod churn for a solo dev. CONTEXT leaves this to discretion → pick multi-`cmd/`. |
| Compute trip/stop on ingest (in consumer) | Compute on read (query-time) | On-read re-scans route history every request and can't debounce cheaply; on-ingest keeps a running state row. Consumer-side wins (CONTEXT: computation lives in consumer). |

**Installation:**
```bash
# from services/device-gateway (the existing module)
go get github.com/testcontainers/testcontainers-go/modules/nats@v0.43.0
# nats.go, pgx, sqlc, goose, chi, env, uuid, testify already present
```

**Version verification:** All core libs confirmed present at the listed versions via `go.mod`/`go.sum` (in-repo authoritative source). `nats.go` latest = v1.52.0 (installed, current). `testcontainers-go/modules/nats` latest available = v0.43.0, exactly matching the installed core `testcontainers-go v0.43.0` (version-locked — add at v0.43.0). `[VERIFIED: go list -m -versions]`

## Package Legitimacy Audit

> All packages are pre-existing, vetted dependencies in the repo's `go.mod`/`go.sum` (authoritative source), except the NATS testcontainers module which is a sibling artifact of an already-trusted module at the identical version.

| Package | Registry | Age | Downloads | Source Repo | Verdict | Disposition |
|---------|----------|-----|-----------|-------------|---------|-------------|
| nats-io/nats.go | Go (proxy) | mature | very high | github.com/nats-io/nats.go | OK | Approved (installed) |
| jackc/pgx/v5 | Go | mature | very high | github.com/jackc/pgx | OK | Approved (installed) |
| pressly/goose/v3 | Go | mature | high | github.com/pressly/goose | OK | Approved (installed) |
| go-chi/chi/v5 | Go | mature | high | github.com/go-chi/chi | OK | Approved (installed) |
| caarlos0/env/v11 | Go | mature | high | github.com/caarlos0/env | OK | Approved (installed) |
| testcontainers-go/modules/nats | Go | mature | high | github.com/testcontainers/testcontainers-go | OK | Approved — add at v0.43.0 (sibling of installed core v0.43.0) |

**Packages removed due to [SLOP] verdict:** none
**Packages flagged as suspicious [SUS]:** none

## Architecture Patterns

### System Architecture Diagram

```
                         ┌─────────────────────────────────────────────────┐
  MC105 device ──TCP──▶  │  device-gateway (existing): persist raw → normalize │
                         │  → gateway.outbox_event (same WithTenant tx)        │
                         └───────────────────────┬─────────────────────────┘
                                                 │ Debezium (pgoutput → Outbox SMT)
                                                 ▼
                                   ┌──────────────────────────────┐
                                   │  NATS JetStream HEITSI_EVENTS  │
                                   │  subjects: telemetry.>, device.>│
                                   └───┬───────────┬───────────┬───┘
              telemetry.position.created│  telemetry.alarm.created│  telemetry.status.created
                                        ▼           ▼               ▼
                            ┌───────────────┐ ┌──────────────┐ ┌────────────────┐
                            │ TRACKING cons │ │  ALERT cons   │ │ DEVICE-HEALTH  │
                            │ (durable pull)│ │ (durable pull)│ │ cons (pull)    │
                            └──────┬────────┘ └──────┬───────┘ └──────┬─────────┘
   per msg, ONE WithTenant tx:     │                 │                │
   ┌─ processed_event INSERT ON CONFLICT DO NOTHING ─┤ (skip if dup, ack) │
   │  ▼ effect (upsert/append/insert)                │                │
   │  COMMIT  → only THEN msg.Ack()                  │                │
   ▼                                ▼                 ▼                ▼
 read_model.vehicle_latest_location │  read_model.alert            read_model.device_health
 read_model.route_point             │  read_model.notification_request
 read_model.trip                    │
                                    │  ┌──────────────────────────────────┐
   ALERT offline/gps-lost/net-lost ◀┘  │ Sweep ticker over device session/  │
   (absence-of-event, ALR-04/05)       │ last_seen_at (reuse Phase-2 Sweeper)│
                                        └──────────────────────────────────┘
                                                 │
                         ┌───────────────────────▼─────────────────────────┐
                         │  BFF read APIs (Chi, read-model-ONLY, RLS+WithTenant)│
                         │  GET /vehicles/:id/location|route|trips             │
                         │  GET /alerts  POST /alerts/:id/ack                  │
                         │  GET /devices/:id/health                            │
                         └─────────────────────────────────────────────────┘
```

The diagram traces the primary use case (TRK): device frame → outbox → JetStream → tracking consumer → read model → `GET /vehicles/:id/location`. Each consumer binds only its subject(s) via `FilterSubject`.

### Recommended Project Structure
```
services/device-gateway/                 # ONE module (go.work), multiple binaries
├── cmd/
│   ├── simulator/        # exists
│   ├── tracking/         # NEW: main.go composition root for tracking consumer
│   ├── alert/            # NEW: alert consumer + sweep ticker
│   └── device-health/    # NEW: device-health snapshot consumer
├── consumer/             # NEW shared: durable-pull bootstrap, dedup tx helper, run loop
├── tracking/             # NEW: position handler + trip/stop/idle/distance state machine
├── alert/                # NEW: detectors (overspeed/ignition/sos/...), lifecycle, notif-rule match
├── devicehealth/         # NEW: status → snapshot upsert
├── api/                  # extend: add read-model handlers (NOT in cmd/* — could be its own bff cmd)
├── migrations/           # add 00010+ read-model + processed_event tables
└── queries/              # add read-model sqlc queries
```

> Decision point for the planner: the **read APIs** can live behind a single `cmd/bff` HTTP binary (one Chi server reading all read models), OR be folded into the gateway's existing HTTP server. CONTEXT says "BFFs read from read models only; consumers are sole writers" — a dedicated `cmd/bff` keeps the write-path (consumers) and read-path (BFF) as separate processes, which is cleaner. Recommend a `cmd/bff` HTTP binary cloning the `api/` template.

### Pattern 1: Idempotent durable pull consumer (the spine)
**What:** A durable pull consumer filtered to one subject; per message, do effect + dedup in one `WithTenant` tx, ack only after commit.
**When to use:** Every consumer in this phase.
**Example:**
```go
// Source: nats.go/jetstream/README.md (CITED) + repo broker/provision.go shape
js, _ := jetstream.New(nc)
stream, _ := js.Stream(ctx, "HEITSI_EVENTS")
cons, _ := stream.CreateOrUpdateConsumer(ctx, jetstream.ConsumerConfig{
    Durable:       "tracking",                          // survives restarts; resumes where it left off
    FilterSubject: "telemetry.position.created",        // bind ONLY this subject
    AckPolicy:     jetstream.AckExplicitPolicy,          // app controls ack (CONTEXT)
    AckWait:       30 * time.Second,                     // redeliver if no ack in window
    MaxDeliver:    -1,                                   // never give up (SOS path must not be Term'd away)
    MaxAckPending: 256,                                  // backpressure bound
})

consumeCtx, _ := cons.Consume(func(msg jetstream.Msg) {
    var env events.Envelope
    if err := json.Unmarshal(msg.Data(), &env); err != nil {
        msg.Term(); return                                // unparseable = poison; Term (NOT for SOS-derived)
    }
    err := sharedconfig.WithTenant(ctx, pool, env.TenantID, func(tx pgx.Tx) error {
        ins, err := q.WithTx(tx).InsertProcessedEvent(ctx, env.EventID) // ON CONFLICT DO NOTHING ... RETURNING
        if err != nil { return err }
        if ins == 0 {                                     // already processed → exactly-once effect
            return nil                                    // commit no-op; ack below
        }
        return applyEffect(ctx, tx, env)                  // upsert/append/insert — the actual work
    })
    if err != nil {
        msg.Nak()                                         // transient: redeliver (at-least-once)
        return
    }
    msg.Ack()                                             // ONLY after the tx (effect+dedup) committed
})
defer consumeCtx.Stop()
```
**Critical ordering:** `processed_event` insert + effect + commit FIRST, `msg.Ack()` LAST. Ack-before-commit is the cardinal bug (see Pitfalls).

### Pattern 2: `processed_event` dedup table (CDC-05)
```sql
-- migration 00010 (read_model schema, FORCE RLS like vehicle_latest_location)
CREATE TABLE read_model.processed_event (
    tenant_id    uuid        NOT NULL,
    event_id     uuid        NOT NULL,
    consumer     text        NOT NULL,        -- "tracking" | "alert" | "device-health": each consumer dedups independently
    processed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, consumer, event_id)   -- tenant-leading (TEN-02)
);
-- + ENABLE/FORCE RLS + tenant_isolation policy (mirror 00006 exactly)
```
```sql
-- queries/processed_event.sql
-- name: InsertProcessedEvent :execrows
INSERT INTO read_model.processed_event (tenant_id, event_id, consumer)
VALUES (@tenant_id, @event_id, @consumer)
ON CONFLICT (tenant_id, consumer, event_id) DO NOTHING;
```
`:execrows` returns rows-affected: `0` = duplicate (skip effect, still ack), `1` = first time (do effect). **The `consumer` column is essential** — the same `event_id` is delivered to all three consumers; each must dedup against its own processing, not collide.

### Pattern 3: Stateful tracking compute (trip/stop/idle/distance)
**What:** Order by `received_at`; keep a per-vehicle running state in the read model; on each accepted point update state.
- **GPS-jump filter:** reject a point if implied speed `dist/Δt > GPS_JUMP_MAX_KMH` (default ~200) OR `satellite_count`/`gps_fix_status` fails the fix gate — *before* it touches route/trip/distance.
- **Stop:** speed ≈ 0 for ≥ `STOP_DEBOUNCE_SECONDS` (default 180s).
- **Trip:** movement segment between two stops; open on motion-after-stop, close on stop-confirmed.
- **Idle:** ignition-on while stopped.
- **Distance:** haversine accumulated over *accepted* points only.
**Where state lives:** a `vehicle_track_state` row (or columns on `vehicle_latest_location`) + the open `trip` row. Compute in the consumer, persist the running totals; the read API just SELECTs.

### Pattern 4: Read-model table + RLS (clone 00006 exactly)
Every new read-model table: tenant-leading PK, `GRANT SELECT,INSERT,UPDATE,DELETE TO heitsi_app`, `ENABLE` + **`FORCE`** RLS, `tenant_isolation` policy `USING/WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)`. The consumer writes under `WithTenant(env.TenantID)`; the BFF reads under `WithTenant(ctxTenant)`. Both pass through the same FORCE-RLS gate.

### Pattern 5: Absence-of-event alerts (offline/GPS-lost/network-lost)
**What:** A Go ticker (clone `session.Sweeper`) that scans `last_seen_at` / latest status and emits derived alerts. ALR-04 explicitly says offline is "via a timer/sweep, not pure event consumption."
- **device-offline:** reuse the Phase-2 sweep cutoff over `device_connection_session.last_seen_at` (already proven, `device_connection_session_lastseen_idx` exists).
- **GPS-lost / network-lost:** derive from the latest `device_status_event` snapshot (`gps_status`/`network_status`) — these CAN be event-driven off `telemetry.status.created`, but a sweep also catches "stopped reporting." Use the status-consumer path for the transition + the sweep as backstop.

### Anti-Patterns to Avoid
- **Ack before commit:** acking then crashing before the DB commit loses the event silently (at-least-once becomes at-most-once). Always commit first.
- **`msg.Term()` on an SOS-derived event:** SOS must NEVER be dropped (CONTEXT, ALR-03). Term/poison-drop logic must exclude any SOS alarm; on parse-fail of an SOS-bearing alarm, prefer Nak + alert-on-poison over Term.
- **Deduping the alert away:** dedup is keyed on `event_id` for *processing idempotency*, NOT for collapsing distinct SOS presses. Two SOS frames = two events = two alerts (or one open alert that stays open) — never silently swallowed.
- **Session-scope `SET app.tenant_id`:** must use `WithTenant` (SET LOCAL via `set_config(...,true)`) on pooled connections — never session-level (leaks across borrowers, threat T-00-06).
- **Computing trip/stop on read:** re-scans history per request; keep running state on ingest.
- **Per-tenant consumers/streams:** one shared `HEITSI_EVENTS` stream + tenant_id from the envelope (CLAUDE.md: shared schema + tenant_id scoping).

## Don't Hand-Roll

| Problem | Don't Build | Use Instead | Why |
|---------|-------------|-------------|-----|
| At-least-once + ack control | Custom offset tracking | JetStream durable pull + `AckExplicitPolicy` | Already the stack; reinventing offsets is a new failure point |
| Idempotency | In-memory seen-set | `processed_event` ON CONFLICT (per tenant+consumer) | Survives restart; transactional with the effect |
| Tenant isolation | Hand-written `WHERE tenant_id=` everywhere | FORCE RLS + `WithTenant` | Defense in depth; D-09 pattern proven by TEN-05 |
| Offline detection | Event-driven "missing heartbeat" logic | Reuse `session.Sweeper` ticker | ALR-04 mandates sweep; Phase-2 code already does it idempotently |
| Real NATS in tests | Mock JetStream | `testcontainers-go/modules/nats` | The "deliver twice = one effect" proof needs a real broker redelivery |
| Migrations | Ad-hoc SQL | goose + embedded `-migrate` | Established; reversible up/down |
| Distance math | (this you DO write) haversine | small helper | Trivial + no good reason to pull a geo lib for great-circle only |

**Key insight:** This phase has almost no new infrastructure — the value is in *correctly composing* primitives that already exist. The only genuinely new test capability is a NATS testcontainer.

## Runtime State Inventory

> Not a rename/refactor phase — greenfield consumers. This phase CREATES runtime state (durable consumers) rather than migrating it. Noted for completeness:

| Category | Items Found | Action Required |
|----------|-------------|------------------|
| Stored data | NEW read-model tables (`route_point`, `trip`, `alert`, `device_health`, `notification_request`, `processed_event`) | goose migrations 00010+ |
| Live service config | NEW JetStream **durable consumers** (`tracking`,`alert`,`device-health`) created via `CreateOrUpdateConsumer` at consumer startup — idempotent, version-controlled in Go (mirrors `broker.EnsureStream`) | create-on-boot, idempotent |
| OS-registered state | None — consumers are long-running processes, not OS-registered tasks | none |
| Secrets/env vars | NEW thresholds (`GPS_JUMP_MAX_KMH`, `STOP_DEBOUNCE_SECONDS`, `OVERSPEED_SUSTAIN_SECONDS`, `OFFLINE_CUTOFF`) via caarlos0/env; reuse `NATS_URL`,`DATABASE_URL` | add to each consumer's Config |
| Build artifacts | NEW `cmd/tracking`,`cmd/alert`,`cmd/device-health`(,`cmd/bff`) binaries | add to Dockerfile/compose |

## Common Pitfalls

### Pitfall 1: Ack-before-commit (lost event)
**What goes wrong:** Consumer acks the JetStream message, then the DB commit fails or the process crashes → the effect never happened and JetStream will never redeliver.
**Why:** Ack tells JetStream "done, advance"; ordering ack before the durable effect inverts the guarantee.
**How to avoid:** `WithTenant` tx (processed_event + effect) commits, *then* `msg.Ack()`. On tx error, `msg.Nak()` for redelivery.
**Warning signs:** Read model missing rows that exist in `outbox_event`; consumer "caught up" but data short.

### Pitfall 2: Duplicate effect on redelivery (CDC-05 failure)
**What goes wrong:** AckWait expires (slow tx) → JetStream redelivers → effect applied twice (two route points, double-counted distance).
**Why:** At-least-once is guaranteed; without transactional dedup you get at-least-once *effects*.
**How to avoid:** `processed_event` ON CONFLICT in the SAME tx; `:execrows == 0` ⇒ skip effect but still ack. Test it: publish the same envelope twice, assert exactly one row.
**Warning signs:** Distance/route counts drift high under retry/load.

### Pitfall 3: SOS dropped by a dedup/debounce/poison path
**What goes wrong:** Generic "skip duplicate" or "Term unparseable" logic silently discards an SOS.
**Why:** SOS reuses the same envelope/alarm machinery as overspeed; a blanket drop rule catches it.
**How to avoid:** Branch on `alarm_type == "sos"` (or the SOS bit) *before* any debounce/dedup-collapse; SOS always creates/keeps an open alert. Never `Term()` an SOS-bearing message; Nak + escalate instead. Make this an explicit, tested code path (CONTEXT success criterion).
**Warning signs:** SOS test frame produces no `read_model.alert` row.

### Pitfall 4: RLS hides the consumer's own write (or owner bypasses it)
**What goes wrong:** Either (a) the consumer writes without `WithTenant` and FORCE-RLS rejects it (looks like a permission bug), or (b) it runs as the table owner with only `ENABLE` (not `FORCE`) and silently bypasses isolation.
**Why:** FORCE RLS polices even the owner; `set_config('app.tenant_id', …, true)` must be set per write tx.
**How to avoid:** Consumer writes go through `WithTenant(env.TenantID, …)` exactly like the BFF reads. New read-model tables get `ENABLE` **and** `FORCE` (clone 00006). The consumer connects as `heitsi_app` (non-owner), not the migration owner.
**Warning signs:** Writes succeed in dev (owner, ENABLE-only) but vanish/erroring once FORCE/role-correct.

### Pitfall 5: Ordering / device-time vs received-at confusion
**What goes wrong:** Trip/stop logic ordered by `occurred_at` (device clock, can be wrong/zero — see WR-06 in commits) instead of `received_at`.
**Why:** Device clocks drift; the envelope carries both; tracking must order by `received_at` (CONTEXT decision + success criterion).
**How to avoid:** Sort and debounce on `received_at`. JetStream delivers per-subject in publish order, but treat ordering as the consumer's responsibility (out-of-order redelivery is possible).
**Warning signs:** Trips fragment or distance spikes when a device reports a bad clock.

### Pitfall 6: NATS testcontainer version skew
**What goes wrong:** Adding `modules/nats` at a version != the installed `testcontainers-go` core → conflicting `testcontainers.ContainerCustomizer` types, build break.
**How to avoid:** Pin `modules/nats@v0.43.0` to match core `v0.43.0`. `[VERIFIED: go list -m -versions matched both at v0.43.0]`

## Code Examples

### Multi-subject alert consumer (overspeed + ignition + sos all off alarm)
```go
// Source: nats.go ConsumerConfig (CITED: jetstream/consumer_config.go) — FilterSubjects is []string, exclusive with FilterSubject
cons, _ := stream.CreateOrUpdateConsumer(ctx, jetstream.ConsumerConfig{
    Durable:       "alert",
    FilterSubjects: []string{"telemetry.alarm.created", "telemetry.position.created", "telemetry.status.created"},
    AckPolicy:     jetstream.AckExplicitPolicy,
    AckWait:       30 * time.Second,
    MaxDeliver:    -1,
})
```
> Alert needs position (overspeed/ignition derive from position fields `speed`/`ignition_status`) AND alarm (SOS) AND status (gps/network-lost). `FilterSubjects` (plural) binds several subjects to one durable consumer. Use `FilterSubject` (singular) for tracking/device-health.

### Offline sweep (clone of session.Sweeper)
```go
// Source: repo services/device-gateway/session/sweeper.go (VERIFIED) — same idempotent ticker shape
func (s *OfflineSweeper) Run(ctx context.Context) {
    t := time.NewTicker(s.interval); defer t.Stop()
    for {
        select {
        case <-ctx.Done(): return
        case <-t.C:
            cutoff := time.Now().UTC().Add(-s.offlineCutoff)
            // tenant-UNSCOPED scan over last_seen_at (sanctioned exception, like SweepStale);
            // for each newly-offline device, emit a read_model.alert under WithTenant(tenantID)
            _ = s.emitOfflineAlerts(ctx, cutoff)
        }
    }
}
```

### Read API handler (read-model only, RLS, cursor by received_at)
```go
// Source: repo api/middleware.go TenantFromContext + queries/vehicle_location.sql pattern (VERIFIED)
func (h *HandlerConfig) RouteHistory(w http.ResponseWriter, r *http.Request) {
    tenantID, ok := api.TenantFromContext(r.Context())
    if !ok { forbidden(w); return }
    vehicleID := uuid.MustParse(chi.URLParam(r, "id"))
    cursor := r.URL.Query().Get("after") // received_at cursor (RFC3339)
    _ = sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
        // sqlc query: SELECT ... FROM read_model.route_point
        //   WHERE vehicle_id=$1 AND received_at > $2 ORDER BY received_at LIMIT $3
        // NO explicit tenant filter — FORCE RLS scopes it (clone vehicle_location.sql comment)
        return nil
    })
}
```

## State of the Art

| Old Approach | Current Approach | When Changed | Impact |
|--------------|------------------|--------------|--------|
| `nc.JetStream()` legacy API | `nats.go/jetstream` package (`jetstream.New`) | nats.go ≥ 1.x modern | Already adopted in `broker/provision.go`; consumers use the same `[VERIFIED: repo]` |
| Push consumers | Durable **pull** consumers + explicit ack | NATS 2.9+ | Fine-grained ack/backpressure; CONTEXT mandate |
| ENABLE RLS only | ENABLE **+ FORCE** RLS | (project decision D-09) | Owner can't bypass; mandatory for read models `[VERIFIED: 00006]` |

**Deprecated/outdated:** Legacy `nc.JetStream()` API — do not use; `jetstream` subpkg only.

## Assumptions Log

| # | Claim | Section | Risk if Wrong |
|---|-------|---------|---------------|
| A1 | `overspeed` derives from position `speed` field + a per-vehicle/limit threshold; no per-vehicle speed-limit table exists yet (use a configurable global default this phase) | Alert engine | If per-vehicle limits are required, needs a reference table — but CONTEXT defers custom rules; global default is acceptable for MVP |
| A2 | `ignition_status` on position/status events is the authoritative ignition source (exists in `positionBody`/`statusBody`) | ALR-02 / idle | If ignition only arrives on status not position, ignition-transition detection must consume status too (already bound in the multi-subject example) |
| A3 | SOS is identifiable by `alarm_type`/`alarm_code` on `telemetry.alarm.created` (the JT808 alarm bitfield maps to it) | ALR-03 | If SOS maps to a different bit/field than assumed, the SOS branch keys on the wrong value — verify the gateway's alarm normalization mapping during planning |
| A4 | Threshold defaults (GPS-jump ~200 km/h, stop debounce 180s, overspeed sustain N s, offline cutoff) are Claude's discretion | Tracking/Alert | CONTEXT explicitly grants discretion; low risk |
| A5 | `notification_request` is a new outbox-style read-model table the alert consumer writes; delivery is Phase 5 | ALR-08 | Phase 5 (NTF-01) consumes it; shape must carry severity+channel+alert_id |
| A6 | Read APIs live in a dedicated `cmd/bff` (or extend gateway HTTP) — both honor read-model-only | Service layout | CONTEXT grants discretion; either is acceptable |
| A7 | One `processed_event` table partitioned by `(tenant_id, consumer, event_id)` serves all three consumers | Idempotency | If volume demands, could split per-consumer; PK includes `consumer` so shared table is safe |

## Open Questions

1. **SOS alarm-type/code mapping**
   - What we know: alarms arrive on `telemetry.alarm.created` with `alarm_type`/`alarm_code`/`severity` (see `alarmBody`).
   - What's unclear: the exact value the gateway normalizes an SOS/panic JT808 alarm bit into.
   - Recommendation: planner reads the gateway's alarm normalization (ingest path) to pin the SOS predicate; this is the one spot a wrong assumption silently drops SOS.

2. **Overspeed limit source**
   - What we know: position carries `speed`; no per-vehicle speed-limit reference exists.
   - What's unclear: whether MVP wants a fixed global limit or per-vehicle.
   - Recommendation: ship a configurable global `OVERSPEED_LIMIT_KMH` default; per-vehicle is a v2/RULE-01 concern (out of scope).

3. **AI alarm pluggability (DEFERRED — keep seam open)**
   - What we know: `telemetry.ai_event.created` subject defined but unwired; `device_ai_event` table exists; `emitAIEvents()` is an inert stub.
   - Recommendation: alert lifecycle/schema must accept an `alert_source`/`alert_type` dimension so an AI-alarm consumer plugs in later by adding a subject binding + a detector — NO ingestion built now (ALR-06 stays Pending; CONTEXT defers).

## Environment Availability

| Dependency | Required By | Available | Version | Fallback |
|------------|------------|-----------|---------|----------|
| NATS JetStream | Consumers | ✓ (compose) | server 2.11.x | — |
| PostgreSQL (logical) | Read models | ✓ | 16.x | — |
| Debezium Server | Already publishing outbox | ✓ | 3.5.x | — |
| Docker (testcontainers) | "twice=one effect" test | assumed ✓ (used in Phase 0–3) | — | tests `t.Skip` in `-short` |
| `testcontainers-go/modules/nats` | NATS in tests | ✗ — **not in go.mod** | add v0.43.0 | none — must add |

**Missing dependencies with no fallback:** `testcontainers-go/modules/nats` — add at v0.43.0 (matches core).
**Missing dependencies with fallback:** none.

## Validation Architecture

### Test Framework
| Property | Value |
|----------|-------|
| Framework | Go `testing` + `testify` (require) + testcontainers |
| Config file | none (Go convention); `internal/testsupport` provides `StartPostgres`/`Migrate` |
| Quick run command | `go test -short ./...` (skips container tests) |
| Full suite command | `go test ./...` (from each module; or `go test github.com/heitsi/heitsi/...`) |

### Phase Requirements → Test Map
| Req ID | Behavior | Test Type | Automated Command | File Exists? |
|--------|----------|-----------|-------------------|-------------|
| CDC-05 | deliver same event twice → exactly one effect | integration (PG+NATS) | `go test ./consumer/... -run TestDedupTwiceOneEffect` | ❌ Wave 0 |
| TRK-01 | latest location upsert from position | integration | `go test ./tracking/... -run TestLatestLocation` | ❌ Wave 0 |
| TRK-02 | route point append | integration | `go test ./tracking/... -run TestRouteAppend` | ❌ Wave 0 |
| TRK-03 | trip detect w/ jitter debounce | unit (state machine) | `go test ./tracking/... -run TestTripDebounce` | ❌ Wave 0 |
| TRK-04 | stop/idle thresholds | unit | `go test ./tracking/... -run TestStopIdle` | ❌ Wave 0 |
| TRK-05 | distance w/ GPS-jump filter | unit | `go test ./tracking/... -run TestDistanceJumpFilter` | ❌ Wave 0 |
| TRK-06 | read APIs location/route/trips | integration (RLS) | `go test ./api/... -run TestTrackingReadAPIs` | ❌ Wave 0 |
| ALR-01 | overspeed sustained-N | unit | `go test ./alert/... -run TestOverspeedSustained` | ❌ Wave 0 |
| ALR-02 | ignition transitions | unit | `go test ./alert/... -run TestIgnitionTransition` | ❌ Wave 0 |
| ALR-03 | SOS never dropped/deduped | integration | `go test ./alert/... -run TestSOSNeverDropped` | ❌ Wave 0 |
| ALR-04 | offline via sweep | unit (clock) | `go test ./alert/... -run TestOfflineSweep` | ❌ Wave 0 |
| ALR-05 | gps-lost/network-lost | unit | `go test ./alert/... -run TestGPSNetworkLost` | ❌ Wave 0 |
| ALR-07 | lifecycle new→ack→resolved + ack API | integration | `go test ./alert/... -run TestAlertLifecycle` | ❌ Wave 0 |
| ALR-08 | notification-rule match → request | unit | `go test ./alert/... -run TestNotificationRequest` | ❌ Wave 0 |
| DH-01 | latest health snapshot | integration | `go test ./devicehealth/... -run TestHealthSnapshot` | ❌ Wave 0 |
| DH-02 | health read API | integration (RLS) | `go test ./api/... -run TestHealthReadAPI` | ❌ Wave 0 |
| (TEN) | consumer write + BFF read isolated by tenant | integration | `go test ./internal/isolation_test/... ` (extend) | partial (Phase 0) |

> ALR-06 (AI alarms) is DEFERRED — no test this phase; lifecycle test should assert the schema accepts a future `alert_source`.

### Sampling Rate
- **Per task commit:** `go test -short ./...` (unit state-machine tests run without containers)
- **Per wave merge:** `go test ./...` (full, container-backed)
- **Phase gate:** full suite green incl. the CDC-05 twice-one-effect test before `/gsd-verify-work`

### Wave 0 Gaps
- [ ] `internal/testsupport/nats.go` — `StartNATS(t)` helper using `modules/nats` (returns connection string); **add `modules/nats@v0.43.0` to go.mod**
- [ ] `consumer/dedup_test.go` — the CDC-05 "deliver twice = one effect" proof (publish same envelope twice via real JetStream redelivery)
- [ ] `tracking/state_test.go`, `alert/detector_test.go` — pure state-machine unit tests (no containers; run in `-short`)
- [ ] migrations 00010+ for read-model tables + `processed_event` (with FORCE RLS)
- [ ] extend `internal/isolation_test` to cover the new read-model tables (TEN-05 style)

## Security Domain

> `security_enforcement: true`, ASVS Level 1, block on `high`.

### Applicable ASVS Categories
| ASVS Category | Applies | Standard Control |
|---------------|---------|-----------------|
| V2 Authentication | no (Phase 5 — OIDC deferred; header seam X-Tenant-ID/X-Role still unauthenticated) | — |
| V3 Session Management | no | — |
| V4 Access Control | yes | `RequireRole` gate + FORCE RLS tenant isolation on every read-model table |
| V5 Input Validation | yes | Validate envelope (`json.Unmarshal` + nil-checks on pointer fields); validate path/query params (uuid.Parse, cursor parse) before query |
| V6 Cryptography | no (no new secrets minted; reuse DSN/NATS creds) | — |

### Known Threat Patterns for Go consumers + Chi BFF
| Pattern | STRIDE | Standard Mitigation |
|---------|--------|---------------------|
| Cross-tenant read/write via missing context | Information Disclosure / Elevation | `WithTenant` on EVERY consumer write and BFF read; FORCE RLS backstop |
| Poison message DoS (unparseable floods redelivery) | Denial of Service | `MaxDeliver` bound + `Term()` for non-SOS poison; log+alert; SOS exempted (Nak, not Term) |
| Subject injection | Tampering | N/A here — consumers only *read* fixed `FilterSubject(s)`; subjects already server-side allow-listed at the gateway (Phase 3) |
| SQL injection via cursor/id params | Tampering | sqlc parameterized queries only; `uuid.Parse` path params; never interpolate |
| Tenant-id spoof via X-Tenant-ID header (BFF) | Spoofing | KNOWN/accepted for this milestone (T-00-09, OIDC is Phase 5); RLS still scopes data to whatever tenant is asserted — document the residual |

## Sources

### Primary (HIGH confidence — in-repo ground truth)
- `services/device-gateway/broker/provision.go`, `ingest/outbox.go`, `main.go`, `api/{routes,middleware}.go`, `config.go`, `session/sweeper.go` — established patterns, subjects, service template, sweep
- `migrations/00003,00004,00006,00008,00009` — telemetry/event/read-model/session/outbox schema + RLS pattern
- `packages/shared-events/envelope.go`, `packages/shared-config/tenant_tx.go` — envelope + WithTenant contracts
- `sqlc.yaml`, `queries/*.sql`, `go.mod`/`go.sum` — codegen config + verified dependency versions
- `.planning/{REQUIREMENTS,STATE,PROJECT}.md`, `04-CONTEXT.md` — requirements, locked decisions

### Secondary (MEDIUM confidence — official docs)
- `nats.go/jetstream/README.md` + `consumer_config.go` — durable pull consumer API, `FilterSubject`/`FilterSubjects` mutual exclusion, ack ops `[CITED]`
- `testcontainers-go/modules/nats/nats.go` — `nats.Run` API, JetStream-on-by-default `[CITED]`

### Tertiary (LOW confidence)
- none — all claims grounded in repo or official docs.

## Metadata

**Confidence breakdown:**
- Standard stack: HIGH — every lib verified in go.mod/go.sum; NATS testcontainer version-matched
- Architecture/patterns: HIGH — cloning proven in-repo patterns (RLS, sweep, outbox, envelope)
- Consumer API: MEDIUM-HIGH — nats.go jetstream API confirmed against official README + source
- Thresholds/detection algorithms: MEDIUM — Claude's discretion by CONTEXT; defaults proposed
- SOS mapping: MEDIUM — predicate must be confirmed against gateway alarm normalization (Open Q1)

**Research date:** 2026-06-21
**Valid until:** 2026-07-21 (stable stack; in-repo grounding does not drift)
