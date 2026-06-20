-- queries/session.sql
--
-- The durable, tenant-scoped session + latest-state write-path (GW-07). These
-- back session.Repository's Open/Touch/Close, each composed inside a single
-- WithTenant transaction so every write runs under the transaction-local
-- app.tenant_id (no cross-tenant session/state read or write is expressible).
--
-- Conventions (must hold for every tenant-scoped write here):
--   * tenant_id is the FIRST parameter on every query — a caller that omits the
--     tenant context cannot compile against the generated method signature.
--   * id / created_at / connected_at are NEVER supplied by Touch/Close — id is a
--     UUIDv7 minted in the service layer (D-04) and supplied only on OpenSession;
--     connected_at/created_at default to now(); status defaults to 'online'.
--   * Every value is a bound $N placeholder (injection-safe).
--   * The status vocabulary is 'online' / 'offline' / 'superseded' (Assumption
--     A3): a frame keeps a session 'online', a reconnect 'superseded's the prior
--     open row, a clean disconnect or sweep flips it 'offline'.
--
-- online_status in device_latest_state is DERIVED from last_seen_at and stored in
-- Postgres (crit 1): a frame writes 'online' + a fresh last_seen_at; the plan-02
-- sweep flips stale rows 'offline'. There is no in-memory map of liveness.
--
-- EXCEPTION: the SweepStale* queries below are the ONE sanctioned tenant-UNSCOPED
-- write in this file (mirroring GetDeviceBySerialAny / ResolveTenant, the one
-- sanctioned unscoped read). They deliberately span all tenants because the
-- heartbeat-timeout sweep is a system-internal maintenance write on the gateway
-- schema (tenant_id-scoping only, no RLS). They are idempotent set-updates safe to
-- run concurrently from every replica with NO leader election / advisory lock /
-- SKIP LOCKED. The cutoff ($1) is computed in Go (now()-timeout) and bound as a
-- parameter so the same SQL is deterministic under the test clock (Pitfall 5).

-- name: OpenSession :exec
-- Insert a new open session row for a device. id is the UUIDv7 minted in the
-- service layer; last_seen_at is stamped to the connect time so the very first
-- frame's Touch is not required to mark the device online. gateway_instance_id
-- records the owning replica (gateway-controlled, never device-supplied).
INSERT INTO gateway.device_connection_session
    (id, tenant_id, device_id, source_ip, gateway_instance_id, last_seen_at)
VALUES ($1, $2, $3, $4, $5, $6);

-- name: SupersedeOpenSessions :exec
-- Close any still-open session for this device before a reconnect inserts a new
-- one, so at most one row per device has disconnected_at IS NULL. Also reconciles
-- a crashed pod's orphaned-open row on the device's next reconnect.
UPDATE gateway.device_connection_session
SET disconnected_at = now(), status = 'superseded'
WHERE tenant_id = $1 AND device_id = $2 AND disconnected_at IS NULL;

-- name: CloseSession :exec
-- Mark a session offline on a clean disconnect.
UPDATE gateway.device_connection_session
SET disconnected_at = now(), status = 'offline'
WHERE id = $1 AND tenant_id = $2;

-- name: TouchLastSeen :exec
-- Bump the active session's last_seen_at on every inbound frame. The active
-- session is the latest open row for the device under this tenant.
UPDATE gateway.device_connection_session
SET last_seen_at = $3, status = 'online'
WHERE tenant_id = $1 AND device_id = $2 AND disconnected_at IS NULL;

-- name: UpsertLatestStateSeen :exec
-- Keep the per-device snapshot fresh; online_status derived = online on a frame.
INSERT INTO gateway.device_latest_state (tenant_id, device_id, online_status, last_seen_at, updated_at)
VALUES ($1, $2, 'online', $3, now())
ON CONFLICT (tenant_id, device_id)
DO UPDATE SET online_status = 'online', last_seen_at = EXCLUDED.last_seen_at, updated_at = now();

-- name: GetActiveSession :one
-- Rediscovery read (GW-07 crit 3): return the active (disconnected_at IS NULL)
-- session for a device — including id and gateway_instance_id (the owning replica)
-- — so a dispatcher can rediscover WHICH pod owns the live socket purely from the
-- durable state (the net.Conn itself is never persisted). TENANT-SCOPED: tenant_id
-- is the FIRST parameter (it returns a device's private session), so this read is
-- composed inside WithTenant exactly like every other tenant-scoped query —
-- distinct from the SweepStale* maintenance writes which are the sanctioned
-- unscoped path. ORDER BY connected_at DESC LIMIT 1 picks the single active row
-- and is served by device_connection_session_active_idx (migration 00008).
SELECT id, gateway_instance_id, last_seen_at, status
FROM gateway.device_connection_session
WHERE tenant_id = $1 AND device_id = $2 AND disconnected_at IS NULL
ORDER BY connected_at DESC
LIMIT 1;

-- name: SweepStaleSessions :execrows
-- TENANT-UNSCOPED (sanctioned): flip every still-open session whose last_seen_at
-- is older than the caller-supplied cutoff ($1 = now()-timeout, computed in Go) to
-- offline and stamp disconnected_at. COALESCE keeps an already-set disconnected_at
-- so a re-run is a no-op on already-swept rows (idempotent). Backed by the
-- non-tenant-leading partial index on (last_seen_at) WHERE disconnected_at IS NULL
-- (migration 00008), so it is one bounded UPDATE with no per-row locking.
UPDATE gateway.device_connection_session
SET status = 'offline', disconnected_at = COALESCE(disconnected_at, now())
WHERE disconnected_at IS NULL AND last_seen_at < $1;

-- name: SweepStaleLatestState :execrows
-- TENANT-UNSCOPED (sanctioned): flip every device whose latest-state snapshot is
-- still online but whose last_seen_at is older than the cutoff ($1) to offline.
-- The online_status = 'online' predicate makes a re-run touch zero rows once a
-- device has been flipped (idempotent).
UPDATE gateway.device_latest_state
SET online_status = 'offline', updated_at = now()
WHERE online_status = 'online' AND last_seen_at < $1;
