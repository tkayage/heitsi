---
phase: 09-react-next-js-customer-portal-live-updates
plan: 02
subsystem: api
tags: [sse, nats, jetstream, go, chi, multi-tenancy, server-sent-events, live-updates]

# Dependency graph
requires:
  - phase: 09-01
    provides: the customer-bff route group + RouteSetCustomer surface the /events stream mounts onto
  - phase: 04 (tracking/alert consumers)
    provides: HEITSI_EVENTS JetStream stream + telemetry.position.created/telemetry.alarm.created subjects + events.Envelope contract the hub tails
  - phase: 06 (OIDC auth)
    provides: TenantFromContext + OIDCAuthenticator — the verified-token tenant that is the SSE demux key
provides:
  - "live.Hub: in-process tenant-keyed JetStream→SSE fan-out (ephemeral, read-only, ack-immediately)"
  - "GET /events SSE handler streaming text/event-stream keyed on the verified-token tenant only"
  - "customer-bff NATS wiring — the FIRST NATS consumer in a BFF process (BFF-01 inversion)"
  - "two-tenant SSE no-leak gating proof (TestHubTenantDemux + TestSSETenantIsolation)"
affects: [09-04, 09-05, customer-portal-frontend, sse-proxy-route, useLiveLocations-hook, maplibre-map]

# Tech tracking
tech-stack:
  added: []
  patterns:
    - "Ephemeral read-only JetStream tail: clones consumer.go bootstrap but inverts it (no Durable, no dedup, no DB, ack immediately)"
    - "Tenant-keyed non-blocking pub-sub fan-out: map[tenant]map[chan]struct{} + RWMutex + select-default send (slow subscriber drops frames, never stalls)"
    - "SSE handler pattern: http.NewResponseController + SetWriteDeadline(zero) per-route WriteTimeout exemption + flush-after-every-frame + 25s heartbeat comment + ctx.Done cleanup"
    - "Composition-root NATS-in-BFF: optional NATS_URL, hub gated on shutdownCtx, dual drain (srv.Shutdown + hub)"

key-files:
  created:
    - services/device-gateway/live/hub.go
    - services/device-gateway/live/hub_test.go
    - services/device-gateway/api/sse_handler.go
    - services/device-gateway/api/sse_isolation_test.go
  modified:
    - services/device-gateway/api/routes.go
    - services/device-gateway/api/routes_test.go
    - services/device-gateway/cmd/customer-bff/config.go
    - services/device-gateway/cmd/customer-bff/main.go

key-decisions:
  - "Hub uses an EPHEMERAL consumer (no Durable) + ack-immediately: read-only live tail has no DB effect to gate an ack on, the deliberate inversion of the durable+deduped write consumers it clones"
  - "NATS_URL is OPTIONAL on customer-bff (not required): empty disables SSE (/events → 503) so header-mode dev and the existing no-NATS tests start unchanged; set dials NATS and runs the hub"
  - "TestSSETenantIsolation uses a real httptest.Server (an SSE stream never returns, so httptest.Recorder cannot drive it) and injects the envelope via Hub.Broadcast (same path Hub.Run drives per JetStream message) — no Postgres/NATS needed because the assertion is the hub→stream demux"
  - "fakeOrgTenantAuthenticator stands in for the DB-backed OIDCAuthenticator org→tenant mapping (proven separately by TestBFFTenantIsolation_OIDC) so the SSE test stays focused on isolation of the fan-out"
  - "Alarm SSE frames are lightweight 'alert changed for vehicle X' nudges (event_type + vehicle_id + raw payload); the client refetches /alerts — the hub never reads the DB (RESEARCH A2)"

patterns-established:
  - "Read-only ephemeral JetStream tail (inverts durable consumers) — reuse for any future live-fan-out BFF stream"
  - "SSE-over-chi: NewResponseController write-deadline exemption + heartbeat + per-frame flush — the template for any future streaming endpoint"

requirements-completed: [SSE-01]

# Metrics
duration: 8min
completed: 2026-06-24
status: complete
---

# Phase 9 Plan 02: SSE Live-Update Backend Summary

**In-process tenant-keyed JetStream→SSE fan-out hub + chi /events handler streaming text/event-stream keyed on the verified-token tenant, with the customer-bff's first NATS wiring and a two-tenant concurrent no-leak proof.**

## Performance

- **Duration:** ~8 min
- **Started:** 2026-06-24T17:32:41Z
- **Completed:** 2026-06-24T17:40:00Z
- **Tasks:** 3
- **Files modified:** 8 (4 created, 4 modified)

## Accomplishments
- `live.Hub` — a tenant-keyed pub-sub fan-out (`map[uuid.UUID]map[chan Event]struct{}` under `sync.RWMutex`) with non-blocking per-subscriber send (a slow browser drops frames, never stalls the hub) and an ephemeral, ack-immediately JetStream tail on `telemetry.position.created` + `telemetry.alarm.created`.
- `(*HandlerConfig).Events` — a chi SSE handler that resolves the tenant from `TenantFromContext` ONLY, exempts the route from the 15s server `WriteTimeout` via `http.NewResponseController.SetWriteDeadline(time.Time{})`, flushes after every frame, emits a 25s heartbeat comment, and cleans up on client disconnect.
- `GET /events` mounted in the customer-ONLY `RequireRole("tenant-admin","operator")` group — admin/gateway/mobile 404 it.
- customer-bff now dials NATS (optional `NATS_URL`), builds the hub, runs it under the shutdown ctx, threads it into `HandlerConfig`, and drains it alongside `srv.Shutdown` — the FIRST NATS consumer in a BFF process (the deliberate BFF-01 inversion).
- Gating isolation proofs: `TestHubTenantDemux` (pure unit) + `TestSSETenantIsolation` (two concurrent OIDC-token SSE clients over a real httptest server; tenant A's broadcast reaches A, NEVER B).

## Task Commits

Each task was committed atomically:

1. **Task 1: live package — tenant-keyed hub + ephemeral JetStream consumer + demux unit test** - `a8d7058` (feat, TDD red→green in one package)
2. **Task 2: SSE Events handler + WriteTimeout exemption + heartbeat + route mount + two-tenant SSE isolation test** - `014faf2` (feat)
3. **Task 3: customer-bff NATS wiring — config NATS_URL + dial/build-hub/drain in main** - `84eb19e` (feat)

**Plan metadata:** _(this commit)_ (docs: complete plan)

## Files Created/Modified
- `services/device-gateway/live/hub.go` - Tenant-keyed pub-sub Hub (Subscribe/Unsubscribe/Broadcast + SubscriberCount) + ephemeral read-only JetStream `Run` tail
- `services/device-gateway/live/hub_test.go` - `TestHubTenantDemux` (no cross-tenant leak), non-blocking broadcast, close-on-unsubscribe
- `services/device-gateway/api/sse_handler.go` - `(*HandlerConfig).Events` SSE streaming handler (write-deadline exemption, heartbeat, per-frame flush, disconnect cleanup)
- `services/device-gateway/api/sse_isolation_test.go` - `TestSSETenantIsolation` two-tenant concurrent SSE no-leak proof + test-only `fakeOrgTenantAuthenticator`
- `services/device-gateway/api/routes.go` - Added `Hub *live.Hub` to `HandlerConfig`; mounted `GET /events` in the customer-only group
- `services/device-gateway/api/routes_test.go` - Extended `TestRouteSetMounts` to assert `/events` is customer-set-only
- `services/device-gateway/cmd/customer-bff/config.go` - Added optional `NATS_URL`; replaced the "BFFs never consume events" comment with the SSE-01 inversion note
- `services/device-gateway/cmd/customer-bff/main.go` - Dial NATS + build/run hub under shutdownCtx + thread into HandlerConfig + dual drain (server + hub) on shutdown

## Decisions Made
- **Ephemeral, ack-immediately consumer** for the hub — a read-only live tail has no DB effect to gate an ack on, so it inverts the durable+deduped write consumers (`consumer.go`) it copies. No `Durable`, no `Dedup`, no DB write.
- **Optional `NATS_URL`** rather than required — keeps header-mode dev and the existing no-NATS customer-bff tests starting unchanged; an empty value runs with SSE disabled (`/events` → 503), a set value dials NATS.
- **Real `httptest.Server` + `Hub.Broadcast` injection** for the SSE isolation test — an SSE stream never returns so `httptest.Recorder` cannot drive it, and the assertion under test is the hub→stream demux (the DB-backed org→tenant mapping is already proven by `TestBFFTenantIsolation_OIDC`).

## Deviations from Plan

None — plan executed exactly as written. Two minor notes (not deviations):
- The plan's frontmatter `artifacts` named `func (h *Hub) Broadcast` (≥60 lines) and `text/event-stream`; both delivered. The plan's `min_lines: 60` for `hub.go` is far exceeded (257 lines).
- The plan assumed `/vehicles/locations` might still need adding, but 09-01/09-03 already mounted it and `VehicleLocations` + `ListVehicleLatestLocations` already exist — so Task 2 only added the `/events` route to the existing customer-only group (no batch-read work was duplicated). The `Hub` field is the only `HandlerConfig` change.

## Issues Encountered
None. The two test helpers referenced before definition (`Hub.SubscriberCount`, JWT segment decode) were added inline — `SubscriberCount` as a real observability accessor on the hub, and the segment decode via stdlib `base64.RawURLEncoding` rather than a new helper.

## User Setup Required
None for this plan's tests (no Docker needed — the SSE/demux tests are pure). For DEPLOYMENT, set `NATS_URL` on the customer-bff to enable live SSE updates; leaving it unset runs the BFF with `/events` returning 503 (SSE disabled).

## Next Phase Readiness
- The SSE backend is ready for the Next.js consumers: `app/api/stream/route.ts` (Bearer-forward proxy → `/events`), `lib/useLiveLocations.ts` (EventSource hook), and the MapLibre client component (plans 09-04/09-05).
- The `event:`/`data:` frame shape the client must parse: `event: <event_type>`, `data: {"event_type","vehicle_id","payload"}`, with `: hb` heartbeat comments and a `: connected` open frame.
- No blockers.

## Self-Check: PASSED
- All 4 created files exist on disk; all 4 modified files compiled and committed.
- All 3 task commits (`a8d7058`, `014faf2`, `84eb19e`) present in git log.
- Plan verification suite green: `go test ./live/ -run TestHubTenantDemux`, `go test ./api/ -run 'TestSSETenantIsolation|TestRouteSetMounts'`, `go build ./cmd/customer-bff/ && go vet ./cmd/customer-bff/`.
- Grep guards confirmed: hub uses the `jetstream` subpackage (no legacy `nc.JetStream()`); SSE handler calls `rc.Flush()` after frames and `SetWriteDeadline(time.Time{})`.

---
*Phase: 09-react-next-js-customer-portal-live-updates*
*Completed: 2026-06-24*
