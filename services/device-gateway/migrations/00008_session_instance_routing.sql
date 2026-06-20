-- 00008_session_instance_routing.sql
--
-- Phase 2 (GW-07) fills gateway.device_connection_session with durable session
-- state. This migration adds the routing column + the partial indexes the
-- session write-path and the all-tenant offline sweep rely on:
--   * gateway_instance_id — the gateway replica that owns the live socket;
--     gateway-controlled (GATEWAY_INSTANCE_ID / os.Hostname()), never
--     device-supplied. Nullable; rediscoverable on reconnect (plan 03).
--   * device_connection_session_active_idx — the "active session for a device"
--     lookup (tenant_id, device_id) used by Open's supersede + Touch and by
--     plan-03 rediscovery.
--   * device_connection_session_lastseen_idx — the ONE sanctioned
--     non-tenant-leading index: the all-tenant sweep (plan 02) scans by
--     last_seen_at across every tenant, so a tenant-leading index would not
--     serve it. This is analogous to the global UNIQUE(serial) in 00007 — a
--     deliberate, audited exception to the tenant_id-leading index rule.

-- +goose Up
ALTER TABLE gateway.device_connection_session
    ADD COLUMN gateway_instance_id text;  -- owning replica; rediscoverable on reconnect

CREATE INDEX device_connection_session_active_idx
    ON gateway.device_connection_session (tenant_id, device_id)
    WHERE disconnected_at IS NULL;

-- The one sanctioned non-tenant-leading index: supports the all-tenant offline
-- sweep (plan 02), analogous to the global UNIQUE(serial) in migration 00007.
CREATE INDEX device_connection_session_lastseen_idx
    ON gateway.device_connection_session (last_seen_at)
    WHERE disconnected_at IS NULL;

-- +goose Down
DROP INDEX IF EXISTS gateway.device_connection_session_lastseen_idx;
DROP INDEX IF EXISTS gateway.device_connection_session_active_idx;
ALTER TABLE gateway.device_connection_session DROP COLUMN IF EXISTS gateway_instance_id;
