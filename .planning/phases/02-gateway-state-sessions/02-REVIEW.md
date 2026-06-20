---
phase: 02-gateway-state-sessions
reviewed: 2026-06-20T00:00:00Z
depth: standard
files_reviewed: 16
files_reviewed_list:
  - services/device-gateway/session/repository.go
  - services/device-gateway/session/service.go
  - services/device-gateway/session/sweeper.go
  - services/device-gateway/session/registry.go
  - services/device-gateway/config.go
  - services/device-gateway/ingest/service.go
  - services/device-gateway/tcp/server.go
  - services/device-gateway/main.go
  - services/device-gateway/queries/session.sql
  - services/device-gateway/migrations/00008_session_instance_routing.sql
  - services/device-gateway/session/derive_test.go
  - services/device-gateway/session/sweeper_test.go
  - services/device-gateway/session/restart_test.go
  - services/device-gateway/session/registry_test.go
  - services/device-gateway/session/multireplica_test.go
  - services/device-gateway/ingest/ingest_e2e_test.go
findings:
  critical: 0
  warning: 4
  info: 5
  total: 9
status: issues_found
---

# Phase 02: Code Review Report

**Reviewed:** 2026-06-20
**Depth:** standard
**Files Reviewed:** 16
**Status:** issues_found

## Summary

Reviewed the Phase 02 gateway session/state write-path: the tenant-scoped
session Repository, the lifecycle Service, the offline Sweeper, the per-pod
Registry, the TCP lifecycle wiring, the SQL queries, and migration 00008.

The tenant-isolation contract holds: every per-device write
(`OpenSession`/`Touch`/`Close`/`GetActiveSession`) is composed inside
`sharedconfig.WithTenant`, which binds `app.tenant_id` as a transaction-local
parameter ($1, never interpolated), and the two `SweepStale*` queries are
correctly the only tenant-unscoped writes — they touch only liveness columns and
are idempotent set-updates. The persist-then-ACK invariant is respected:
session Open/Touch/Close are best-effort at the TCP call sites and never suppress
the device ACK or drop the connection. The Registry is race-clean (RWMutex, no
lock ordering hazards since only one lock exists), and the sweeper ticker exits
cleanly on `ctx.Done()`.

No BLOCKER-class defects (no injection, no auth bypass, no crash, no cross-tenant
leak) were found. The findings below are correctness/robustness gaps. The most
material is **WR-01**: the "at most one open session row per device" invariant is
enforced *only* by application logic in a non-serializable transaction, with no
backing partial unique index — concurrent connects (the multi-pod reconnect case
this phase explicitly targets) can leave two open rows.

## Warnings

### WR-01: "At most one open session" invariant has no DB-level enforcement — concurrent Opens can leave two open rows

**File:** `services/device-gateway/session/repository.go:56-74`, `services/device-gateway/queries/session.sql:41-47`, `services/device-gateway/migrations/00008_session_instance_routing.sql:18-30`

**Issue:** `OpenSession` runs `SupersedeOpenSessions` (UPDATE … WHERE disconnected_at IS NULL) then `OpenSession` (INSERT) inside one `WithTenant` transaction. The doc comments (repository.go:52-55, service.go:11-17, queries/session.sql:16-17) and three tests (`derive_test.go:114-119`, `restart_test.go`, `multireplica_test.go:65-71`) all assert the invariant "at most one row per device has `disconnected_at IS NULL`". But pgx/Postgres default isolation is READ COMMITTED, and there is **no partial unique index** on `(tenant_id, device_id) WHERE disconnected_at IS NULL` (migration 00008 creates `device_connection_session_active_idx` as a non-unique index). Two connections for the same device that race — the exact multi-pod reconnect scenario `multireplica_test.go` exercises sequentially — can each run the supersede (neither yet sees the other's not-yet-committed INSERT), then each INSERT, committing **two** open rows. After that, `TouchLastSeen` (session.sql:55-60, no LIMIT) updates *both*, `GetActiveSession`'s `ORDER BY connected_at DESC LIMIT 1` masks the duplicate, and the supposedly-unique-owner indirection (`gateway_instance_id`) becomes ambiguous — a real defect for the Phase-5 dispatcher this substrate exists to serve. The single-threaded tests cannot catch this.

**Fix:** Make the index a partial UNIQUE index so the DB enforces the invariant the code relies on, and handle the conflict in `OpenSession`:
```sql
-- migration 00008 (Up)
CREATE UNIQUE INDEX device_connection_session_one_open_idx
    ON gateway.device_connection_session (tenant_id, device_id)
    WHERE disconnected_at IS NULL;
```
With the unique index, the losing concurrent INSERT fails with a unique violation; `OpenSession` should retry the supersede+insert (the supersede will now see the committed row) or surface the error to the best-effort caller. Alternatively, document explicitly that duplicate open rows are tolerated and make `GetActiveSession`/`TouchLastSeen` duplicate-safe by design — but the current code claims the strong invariant without enforcing it.

### WR-02: `TouchLastSeen` upserts an online `device_latest_state` even when the device has no open session

**File:** `services/device-gateway/session/repository.go:81-97`, `services/device-gateway/queries/session.sql:55-67`

**Issue:** `Touch` runs `TouchLastSeen` (UPDATE WHERE disconnected_at IS NULL) followed by `UpsertLatestStateSeen` (unconditional INSERT … ON CONFLICT DO UPDATE → 'online'). The two are not coupled: if a device's session was already closed/superseded/swept-offline (so `TouchLastSeen` matches 0 rows), `UpsertLatestStateSeen` *still* writes `online_status='online'` with a fresh `last_seen_at`. In the ingest path (`tcp/server.go:281` → `ingest/service.go:148-152`) `Touch` is called on every resolvable frame regardless of whether `Open` succeeded, so a frame arriving after the sweep flipped the device offline (e.g. a Touch error suppressed the session open, or a delayed frame after Close) resurrects it to 'online' in `device_latest_state` without a corresponding open session row. The session table and the snapshot can disagree — contradicting the comment at repository.go:78-80 ("a frame can never leave the session and the snapshot disagreeing"). The 0-row UPDATE is silently ignored (`:exec` discards rows-affected).

**Fix:** Either gate the latest-state upsert on an existing open session (do the upsert only when `TouchLastSeen` affected a row — change it to `:execrows` and branch), or accept the snapshot-can-lead-session semantics and remove the disagreement claim from the doc comment. If the intent is "any resolvable frame means online," the session-row UPDATE matching 0 rows should at least be logged so a silent divergence is observable.

### WR-03: Session lifecycle writes use the request-scoped `ctx`, so an in-flight Open/Touch is cancelled by client disconnect or shutdown

**File:** `services/device-gateway/tcp/server.go:281,288`, `services/device-gateway/ingest/service.go:149`

**Issue:** `Open` and `Touch` are invoked with the connection/serve `ctx`, which is cancelled on shutdown and (via the read-deadline path) when the connection is torn down. Only `Close` is deliberately protected with `context.WithoutCancel(ctx)` (server.go:236). This is inconsistent: the persist-then-ACK design treats these as best-effort, but an Open/Touch transaction that is mid-commit when `shutdownCtx` cancels will be rolled back, losing the online-state write for a device that *did* connect — precisely the "telemetry must land" durability the platform prioritizes. Because the writes are best-effort the connection isn't dropped, but the durable online state is silently lost on every shutdown for devices connecting in that window.

**Fix:** Use `context.WithoutCancel(ctx)` for the best-effort `Open`/`Touch` writes too (matching `Close`), or give the session writes their own short bounded context so a normal connection-close does not abort a last_seen_at bump that should persist. main.go already gates `pool.Close()` on `tcpDone`/`sweepDone`, so detaching these writes from request cancellation is safe.

### WR-04: Sweeper swallows the cancellation distinction — a shutdown-aborted sweep logs a misleading "sweep failed" Warn

**File:** `services/device-gateway/session/sweeper.go:46-51`

**Issue:** On each tick `SweepStale` is called with the cancellable `ctx`. If `shutdownCtx` cancels while a `SweepStale*` UPDATE is in flight, pgx returns a context-cancelled error, which the Run loop logs as `"sweep failed"` (Warn) and then loops back to the `select`, where `ctx.Done()` finally wins and it returns. The operational signal is a spurious error log on every shutdown that races a tick. main.go waits for `sweepDone`, but the aborted UPDATE rolled back (harmless, since the sweep is idempotent and re-runs next boot) — the issue is purely the misleading log, which will train operators to ignore real sweep failures.

**Fix:** Distinguish cancellation from a real failure:
```go
n, err := s.repo.SweepStale(ctx, cutoff)
if err != nil {
    if ctx.Err() != nil {
        return // shutdown cancelled the sweep; not a failure
    }
    s.log.Warn("sweep failed", "error", err)
    continue
}
```

## Info

### IN-01: `GetActiveSession` uses `r.q.WithTx(tx)` inline instead of binding `qtx` once like the sibling methods

**File:** `services/device-gateway/session/repository.go:136`

**Issue:** Every other method binds `qtx := r.q.WithTx(tx)` then uses it; `GetActiveSession` inlines `r.q.WithTx(tx).GetActiveSession(...)`. Harmless but inconsistent with the established pattern in the same file (OpenSession:58, Touch:83, Close:102), making the tenant-scoping boundary slightly less uniform to scan.

**Fix:** `qtx := r.q.WithTx(tx)` then `row, qerr := qtx.GetActiveSession(ctx, ...)`.

### IN-02: `ActiveSession.LastSeenAt`/`Status` read without checking `Valid`/null

**File:** `services/device-gateway/session/repository.go:148-154`

**Issue:** `out.LastSeenAt = row.LastSeenAt.Time` and `out.GatewayInstanceID = *row.GatewayInstanceID` (guarded) — but `last_seen_at` is a nullable column (migration 00004:189 has no NOT NULL). For a session inserted with a NULL `last_seen_at` (not possible on the current Open path, which always stamps it, but the column permits it), `row.LastSeenAt.Time` yields the zero time silently. Defensive only; not currently reachable.

**Fix:** None required given the Open path always stamps `last_seen_at`; if the column is meant to be non-null, add `NOT NULL` in a future migration to match the code's assumption.

### IN-03: `config.go` `tcpReadDeadline` duplicates `tcp.readDeadline` as an un-linked constant

**File:** `services/device-gateway/config.go:37-41`, `services/device-gateway/tcp/server.go:30`

**Issue:** `tcpReadDeadline = 180 * time.Second` is hand-copied into the config package "to avoid importing the tcp package" and used only for a startup Warn. If `tcp.readDeadline` changes, this silently drifts and the heartbeat-vs-deadline guard checks a stale value. The comment acknowledges the duplication.

**Fix:** Export `tcp.ReadDeadline` and reference it (config importing tcp is acceptable; main.go already imports tcp), or move the constant to a shared location both packages consume.

### IN-04: `MustLoadConfig` does not fail when `os.Hostname()` errors and `GATEWAY_INSTANCE_ID` is unset

**File:** `services/device-gateway/config.go:52-56`

**Issue:** If `GATEWAY_INSTANCE_ID` is empty and `os.Hostname()` returns an error, `GatewayInstanceID` stays `""`. `OpenSession` then stamps `gateway_instance_id = NULL` (toPgText("") → nil), defeating the crit-3 rediscovery substrate silently — the owning replica becomes unknowable. The error from `os.Hostname()` is discarded.

**Fix:** Treat an empty resolved `GatewayInstanceID` as a fatal misconfiguration (panic/exit) or log a Warn so the operator knows rediscovery is degraded:
```go
if c.GatewayInstanceID == "" {
    if h, err := os.Hostname(); err == nil && h != "" {
        c.GatewayInstanceID = h
    } else {
        slog.Warn("GATEWAY_INSTANCE_ID unset and hostname unavailable; session rows will not record an owning replica")
    }
}
```

### IN-05: Registry `Unbind` is keyed on the captured `sessDevice` only when `sessionOpen`, but Bind/Unbind asymmetry is benign-by-luck

**File:** `services/device-gateway/tcp/server.go:247-253,298-300`

**Issue:** `Bind` happens inside the `!sessionOpen` open branch *only after* `Open` succeeds; the deferred `Unbind` also runs only when `sessionOpen`. This is correct today, but the pairing depends on `Bind` and the `sessionOpen=true` assignment being in the same branch (server.go:292-300). If a future edit binds the conn before/independent of the session-open success flag, the deferred unbind (gated on `sessionOpen`) would leak the Registry entry. The coupling is implicit, not asserted.

**Fix:** Bind/Unbind should be gated on the same explicit condition, or track a separate `bound bool` mirroring `sessionOpen` so the bind/unbind lifecycle is self-contained and not coupled to the session-open flag by coincidence.

---

_Reviewed: 2026-06-20_
_Reviewer: Claude (gsd-code-reviewer)_
_Depth: standard_
