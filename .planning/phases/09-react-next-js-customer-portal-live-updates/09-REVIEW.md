---
phase: 09-react-next-js-customer-portal-live-updates
reviewed: 2026-06-24T00:00:00Z
depth: standard
files_reviewed: 24
files_reviewed_list:
  - apps/customer-portal/lib/actions/alerts.ts
  - apps/customer-portal/lib/actions/alerts.test.ts
  - apps/customer-portal/app/(portal)/alerts/page.tsx
  - apps/customer-portal/app/(portal)/alerts/alerts-client.tsx
  - apps/customer-portal/app/(portal)/alerts/loading.tsx
  - apps/customer-portal/app/(portal)/alerts/error.tsx
  - apps/customer-portal/app/(portal)/trips/page.tsx
  - apps/customer-portal/app/(portal)/trips/trips-client.tsx
  - apps/customer-portal/app/(portal)/trips/RouteReplayMap.client.tsx
  - apps/customer-portal/app/(portal)/trips/loading.tsx
  - apps/customer-portal/app/(portal)/trips/error.tsx
  - apps/customer-portal/app/(portal)/health/page.tsx
  - apps/customer-portal/app/(portal)/health/health-client.tsx
  - apps/customer-portal/app/(portal)/health/loading.tsx
  - apps/customer-portal/app/(portal)/health/error.tsx
  - apps/customer-portal/app/(portal)/plan/page.tsx
  - apps/customer-portal/app/(portal)/plan/loading.tsx
  - apps/customer-portal/app/(portal)/plan/error.tsx
  - apps/customer-portal/app/(portal)/page.tsx
  - apps/customer-portal/app/(portal)/loading.tsx
  - apps/customer-portal/app/(portal)/error.tsx
  - apps/customer-portal/app/api/alerts/route.ts
  - apps/customer-portal/app/api/vehicles/[id]/trips/route.ts
  - apps/customer-portal/app/api/vehicles/[id]/route/route.ts
  - apps/customer-portal/app/api/devices/[id]/health/route.ts
findings:
  critical: 0
  warning: 5
  info: 6
  total: 11
status: issues_found
---

# Phase 9: Code Review Report

**Reviewed:** 2026-06-24
**Depth:** standard
**Files Reviewed:** 24
**Status:** issues_found

## Summary

This slice delivers the customer-portal alert inbox + ack write path, trips/GPS-route replay,
device health, plan & usage, dashboard landing, and four same-origin token-forwarding `/api`
proxies. I reviewed every listed file with the stated security model as the threat baseline:
browser holds no token; reads/writes forward the user's token server-side via `bffFetch` / the
`/api` proxies; alert ids are UUID-validated before any network call; tenant isolation is the
BFF's job.

**Security posture is sound.** I found no token-leak paths: `bffFetch` is a clean request-scoped
chokepoint with no module request state; all four new proxies gate on
`!session || session.error || !session.accessToken` (matching `requireSessionToken`) before any
upstream call, and forward only `session.accessToken` (never a service token). All path params
are UUID-validated before interpolation. The ack Server Action UUID-validates before the network
call and forwards the per-request user token. No hardcoded secrets, no `eval`/`innerHTML`, no SQL
construction. The `/route` proxy forwards only an allowlist of `after`/`limit` query params.

The substantive findings are **correctness/robustness bugs**, not security holes. The most
important is the trip-replay data mismatch (WR-01): selecting any trip replays the *vehicle's*
entire route polyline, not the selected trip's, so the "trip replay" does not actually reflect the
chosen trip. The bulk-ack UI desync (WR-02) and the optimistic-ack flicker (WR-03) are the other
notable behavioral issues.

## Warnings

### WR-01: Trip replay fetches the vehicle's full route, not the selected trip's route

**File:** `apps/customer-portal/app/(portal)/trips/trips-client.tsx:160-182`
**Issue:** `onSelectTrip(trip)` loads the polyline via
`fetch(\`/api/vehicles/${trip.vehicle_id}/route\`)` — keyed on `vehicle_id`, not `trip.id`. The
`/api/vehicles/[id]/route` proxy and the BFF endpoint it wraps are vehicle-scoped (see the proxy
header comment: "the cursor-paginated route_point polyline"). Consequence: selecting *any* trip
for a given vehicle renders the **same** polyline — the vehicle's whole route history — instead of
the route bounded to the selected trip's `started_at`/`ended_at` window. The replay marker then
animates across an arbitrary multi-trip path, and the transport clock (`REPLAY_BASE_SECONDS`) is
unrelated to the trip's real duration. The feature is mislabeled "trip replay" but is really
"vehicle route replay." This is a correctness defect against PORTAL-03's intent.
**Fix:** Scope the route read to the trip. Either pass the trip window to the proxy and forward it
to the BFF, e.g.:
```ts
const qs = new URLSearchParams();
if (trip.started_at) qs.set("after", trip.started_at);
// add an upper bound param the BFF supports, e.g. "before"
const res = await fetch(`/api/vehicles/${trip.vehicle_id}/route?${qs}`, { cache: "no-store" });
```
or use a trip-scoped BFF route (e.g. `/trips/{tripId}/route`) if/when it exists. If the BFF
genuinely has no per-trip route, this limitation must be surfaced in the UI copy and SUMMARY rather
than presented as trip replay.

### WR-02: Bulk ack mid-batch failure leaves already-acked rows shown as still-open

**File:** `apps/customer-portal/app/(portal)/alerts/alerts-client.tsx:177-196` (and `lib/actions/alerts.ts:73-87`)
**Issue:** `acknowledgeAll` iterates per-row POSTs and **short-circuits on the first failure**,
returning that error envelope. The BFF acks are real and idempotent, so rows *before* the failing
one are already acknowledged server-side. But `onAckAll` only updates client state inside the
`if (res.ok)` branch — on a mid-batch failure it updates **nothing**, so the UI still shows the
already-acked rows as open. The local view now disagrees with server state until the next SSE
refetch happens to fire. The action also discards which ids succeeded, so the client cannot
reconcile.
**Fix:** Have `acknowledgeAll` report progress so the client can mark the succeeded prefix, e.g.
return `{ ok: false, error, acked: string[] }`, and in `onAckAll` apply the `acked` set even on
failure:
```ts
const res = await acknowledgeAll(ids);
const acked = new Set(res.ok ? ids : res.acked ?? []);
setAlerts((d) => d.map((x) => acked.has(x.id) ? { ...x, status: "acknowledged", acknowledged_at: new Date().toISOString() } : x));
if (!res.ok) toast.toast(res.error, { variant: "crit" });
```
Alternatively, refetch `/api/alerts` after a partial failure to resync.

### WR-03: SSE live-refetch wholesale-replaces state and can revert an optimistic ack

**File:** `apps/customer-portal/app/(portal)/alerts/alerts-client.tsx:120-138, 157-196`
**Issue:** On each alarm frame the client refetches `/api/alerts` and does `setAlerts(rows)`
(wholesale replace). Acks are applied **optimistically** (`onAck`/`onAckAll` set
`status:"acknowledged"` locally before/independent of the read model catching up). The alert read
model is fed via CDC → NATS and is eventually consistent, so a refetch triggered by an unrelated
alarm frame can return a row the user just acked still in `status:"new"`, visibly reverting the
badge from "Ack" back to "Acknowledge" until the projection catches up. With the alarm stream
active this flicker is observable.
**Fix:** Merge instead of replace — preserve any locally-acked status that is "ahead" of the server
row, or track a set of locally-acked ids and re-apply it after each refetch. Minimal version:
```ts
setAlerts((prev) => {
  const ackedLocally = new Set(prev.filter((p) => p.status === "acknowledged").map((p) => p.id));
  return rows.map((r) => ackedLocally.has(r.id) && r.status === "new"
    ? { ...r, status: "acknowledged" } : r);
});
```

### WR-04: New-alert count in the aria-live announcer can be wrong after an ack-driven refetch

**File:** `apps/customer-portal/app/(portal)/alerts/alerts-client.tsx:126-134`
**Issue:** `added` is computed as `rows.filter((r) => !prevIds.has(r.id)).length` — ids present in
the new feed but absent from the previous one. This is fine for genuinely new alarms, but the same
refetch path runs for *any* alarm frame, and the diff is purely id-based. If the BFF feed window
("last 24 hours") rolls and an old id drops then reappears, or pagination differs between calls,
the announcer can claim "N new alerts" for rows that are not actually new to the user. The count is
also announced even when the new rows are non-critical/filtered out of the current tab, so a user
on the "Open" tab hears "1 new alert" while seeing no change.
**Fix:** Base the announced count on alerts that match the current `tab` filter, and/or only count
rows whose `opened_at` is newer than the newest previously-seen `opened_at`, rather than a raw
id-set difference.

### WR-05: RouteReplayMap registers a fresh `map.once("load", draw)` per points change before load

**File:** `apps/customer-portal/app/(portal)/trips/RouteReplayMap.client.tsx:82-104, 143-147`
**Issue:** The map is assigned to `mapRef.current` **synchronously** at line 97, but `readyRef`
only flips to `true` inside the async `load` handler (line 94). The draw effect (line 143) checks
`readyRef.current`; before load it takes the `map.once("load", draw)` branch. If `points` changes
more than once before the style finishes loading (e.g. fast trip selection on a cold map), each run
registers another one-shot `load` listener, so `draw()` fires multiple times on load. Each `draw`
re-runs `fitBounds`/`easeTo`; the redundant runs are wasted and the last-registered closure wins,
which may not reflect the final `points`. There is also no guard that the captured `coords` matches
the latest state when the deferred `draw` finally runs.
**Fix:** Guard the deferred registration so only one pending draw exists, and always read the
latest points inside the handler:
```ts
if (readyRef.current) {
  draw();
} else {
  map.once("load", () => { readyRef.current = true; draw(); });
}
```
Better: gate the draw/marker effects on a `ready` state flag (via `useState` set in the `load`
handler) so the effects re-run cleanly once the map is ready, instead of using imperative
`map.once`.

## Info

### IN-01: Magic number `3` for "active" speed threshold

**File:** `apps/customer-portal/app/(portal)/page.tsx:74`
**Issue:** `activeCount = locations.filter((v) => (v.speed ?? 0) > 3).length` — the `3` (km/h? m/s?)
is an undocumented magic number; its unit is ambiguous and it is duplicated knowledge with whatever
the map screen uses for "moving."
**Fix:** Extract `const MOVING_SPEED_THRESHOLD = 3; // km/h` with a unit comment, ideally shared
with the map screen's staleness/motion logic.

### IN-02: `deltaDirection` on the dashboard KPIs is hardcoded, implying trends that don't exist

**File:** `apps/customer-portal/app/(portal)/page.tsx:114, 121`
**Issue:** "Active now" always passes `deltaDirection="up"` and "Open alerts" passes
`down`/`flat` based only on whether the count is >0. These render trend affordances (arrows) that
do not reflect any real delta — there is no prior-period comparison. This can mislead the operator.
**Fix:** Omit `deltaDirection` until a real delta is available (Phase-13 aggregates), or pass it
only when a genuine comparison exists.

### IN-03: Storage-used percentage can read negative / >100 if available exceeds capacity

**File:** `apps/customer-portal/app/(portal)/health/health-client.tsx:106-111`
**Issue:** `storagePct = round((capacity - available) / capacity * 100)` is computed without
clamping. If the device reports `storage_available > storage_capacity` (stale/garbage telemetry),
the tile shows a negative percentage; transient inconsistencies show >100%.
**Fix:** Clamp: `Math.max(0, Math.min(100, Math.round(...)))`.

### IN-04: `fmtBytes` uses `1 << 30` (signed 32-bit) — overflows above ~2 GiB threshold logic

**File:** `apps/customer-portal/app/(portal)/health/health-client.tsx:60-65`
**Issue:** `1 << 30` is fine (1073741824), but bit-shift operators coerce to signed 32-bit; the
pattern is fragile if a future edit uses `1 << 40` (TB), which wraps. The threshold comparisons are
correct today but the idiom invites a future overflow bug.
**Fix:** Use explicit numeric constants `2 ** 30` / `2 ** 40` (or `1024 ** n`) to avoid 32-bit
bit-shift semantics.

### IN-05: `tripList = useMemo(() => trips, [trips])` is a no-op memo

**File:** `apps/customer-portal/app/(portal)/trips/trips-client.tsx:230`
**Issue:** Memoizing the identity of `trips` provides no benefit — `tripList` is referentially
identical to `trips` and recomputes whenever `trips` changes anyway. Dead abstraction.
**Fix:** Remove the memo and use `trips` directly.

### IN-06: `console.error(error)` in every error boundary logs to the browser console in production

**File:** `apps/customer-portal/app/(portal)/error.tsx:17`, `alerts/error.tsx:17`, `trips/error.tsx:17`, `health/error.tsx:16`, `plan/error.tsx:16`
**Issue:** Each per-segment error boundary calls `console.error(error)` unconditionally. This is the
standard Next.js pattern, but in production it logs the (possibly sensitive) error message/digest to
the browser console. Low risk since the BFF returns generic envelopes, but worth routing through a
real client logger or gating on `NODE_ENV !== "production"`.
**Fix:** Send to a logging sink (or no-op in production) rather than raw `console.error`, consistent
across all five boundaries.

---

_Reviewed: 2026-06-24_
_Reviewer: Claude (gsd-code-reviewer)_
_Depth: standard_
