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

-- Command-dispatch / response-correlation grants (mirrors 00014_alert_sweep_grants
-- for the command path). The in-gateway command dispatcher and the inbound-0x0001
-- response-correlation branch run on the consumer-spine effect pool as the non-owner
-- heitsi_app role (the same role + WithTenant discipline as every other consumer).
-- gateway.device_command has NO RLS (D-09) — tenant isolation is the EXPLICIT
-- tenant_id predicate carried by every command query, NOT a policy — so these grants
-- give heitsi_app the table-scoped DML the dispatcher/correlator need:
--   * device_command:          SELECT (resolve/get), UPDATE (guarded claim + record
--                              serial + mark acknowledged), INSERT (the admin write API
--                              persists the command on this same role in deployment).
--   * device_command_response: INSERT (store the device response) + SELECT (diagnostics).
--   * devices:                 SELECT (resolve the terminal serial to encode the frame).
-- No write access beyond these is granted; gateway.* stays owner-written elsewhere.
GRANT SELECT, INSERT, UPDATE ON gateway.device_command          TO heitsi_app;
GRANT SELECT, INSERT         ON gateway.device_command_response TO heitsi_app;
GRANT SELECT                 ON gateway.devices                 TO heitsi_app;
-- The admin command-write API (CMD-01, mounted on the admin BFF in 05-04, which
-- connects as heitsi_app) inserts the device_command row AND its outbox_event row in
-- ONE tx. heitsi_app therefore needs INSERT on the shared outbox table (Debezium keeps
-- its own SELECT grant from 00009; this adds only the producer-side INSERT).
GRANT INSERT                 ON gateway.outbox_event            TO heitsi_app;

-- +goose Down
REVOKE INSERT                 ON gateway.outbox_event            FROM heitsi_app;
REVOKE SELECT                 ON gateway.devices                 FROM heitsi_app;
REVOKE SELECT, INSERT         ON gateway.device_command_response FROM heitsi_app;
REVOKE SELECT, INSERT, UPDATE ON gateway.device_command          FROM heitsi_app;
DROP INDEX IF EXISTS gateway.device_command_tenant_device_dispatch_serial_idx;
ALTER TABLE gateway.device_command
    DROP COLUMN IF EXISTS dispatch_serial;
