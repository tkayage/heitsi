-- 00018_command_dispatch_serial.sql
--
-- CMD-02/CMD-03 dispatch + response-correlation support for the in-gateway
-- command dispatcher (plan 05-01). gateway.device_command (00004) carries no
-- way to record WHICH platform-message serial the dispatcher wrote on the wire
-- for a given command. The device's inbound 0x0001 general-response answers a
-- platform message by its serial (body: ackSerial WORD + ackMsgID WORD +
-- result BYTE), so the gateway must persist the serial it used at dispatch time
-- to resolve an inbound ackSerial back to the originating command's
-- correlation_id (Response Correlation, RESEARCH Pattern 3).
--
-- This migration is PURELY additive on gateway.device_command:
--   * dispatch_serial integer (nullable) — set ONLY when a frame is actually
--     written to the device socket (a video skeleton no-op never sets it, a
--     command that loses the SKIP-LOCKED claim never sets it).
--   * a (tenant_id, device_id, dispatch_serial) index so the inbound-response
--     lookup is a tenant+device+serial point read.
--
-- gateway.device_command is NOT under RLS (D-09 — gateway tables are tenant_id-
-- scoped only, no FORCE-RLS backstop). No policy / grant changes are needed.

-- +goose Up
ALTER TABLE gateway.device_command
    ADD COLUMN dispatch_serial integer;

CREATE INDEX device_command_tenant_device_dispatch_serial_idx
    ON gateway.device_command (tenant_id, device_id, dispatch_serial);

-- +goose Down
DROP INDEX IF EXISTS gateway.device_command_tenant_device_dispatch_serial_idx;
ALTER TABLE gateway.device_command
    DROP COLUMN IF EXISTS dispatch_serial;
