-- queries/command.sql
--
-- The outbound-command write + in-gateway dispatch + response-correlation path
-- (CMD-01/02/03/04). Unlike the read_model queries (alert.sql), gateway.device_command
-- and gateway.device_command_response are NOT under RLS (D-09 — gateway tables are
-- tenant_id-scoped only, with NO FORCE-RLS backstop). Every query here therefore
-- carries `tenant_id = @tenant_id` EXPLICITLY: the WithTenant SET LOCAL is used for the
-- GUC discipline, but the explicit predicate is the ONLY tenant gate on gateway.* rows.
-- Every value is a bound @-param (injection-safe).

-- name: InsertDeviceCommand :exec
-- CMD-01: persist an outbound command in status='pending' BEFORE any dispatch. id is a
-- UUIDv7 minted by the caller and is ALSO the correlation_id (one identity for the
-- command and its eventual response). expires_at bounds the dispatch window (Pitfall 6 —
-- an expired command claims 0 rows and is never written to the wire). Runs inside the
-- SAME WithTenant tx as InsertOutboxEvent (device.command.created) so the command row and
-- its outbox row commit atomically (Write→Outbox spine).
INSERT INTO gateway.device_command
    (id, tenant_id, device_id, vehicle_id, command_type, command_payload, status, requested_by, expires_at, correlation_id)
VALUES (@id, @tenant_id, @device_id, @vehicle_id, @command_type, @command_payload, 'pending', @requested_by, @expires_at, @correlation_id);

-- name: ClaimCommandForDispatch :one
-- CMD-02 no-double-dispatch: a guarded UPDATE that atomically flips status
-- 'pending'→'dispatching' and RETURNs the row ONLY when this caller won the claim.
-- A concurrent claimer (or a JetStream redelivery) finds status already 'dispatching'/
-- 'acknowledged' → 0 rows → pgx.ErrNoRows (the idempotency proof: exactly one wire
-- write). The `expires_at > now()` predicate skips an expired command (Pitfall 6).
-- gateway.device_command has NO RLS (D-09) so the claim MUST carry tenant_id explicitly.
UPDATE gateway.device_command
SET status = 'dispatching', sent_at = now(), updated_at = now()
WHERE tenant_id = @tenant_id AND id = @id AND status = 'pending' AND expires_at > now()
RETURNING id, device_id, command_type, command_payload, correlation_id;

-- name: RecordDispatchSerial :exec
-- CMD-03 spine: record the platform-message serial the dispatcher wrote on the wire for
-- this command, so the device's inbound 0x0001 general-response (whose ackSerial equals
-- this serial) can be resolved back to correlation_id. Set ONLY after the conn.Write
-- succeeds (a video skeleton no-op never records a serial). Tenant-scoped explicitly (D-09).
UPDATE gateway.device_command
SET dispatch_serial = @dispatch_serial, updated_at = now()
WHERE tenant_id = @tenant_id AND id = @id;

-- name: ResolveCommandByDispatchSerial :one
-- CMD-03: resolve an inbound device ackSerial back to the originating command's
-- correlation_id, scoped to (tenant_id, device_id, dispatch_serial) AND status='dispatching'
-- (threat T-05-07 — a serial never dispatched to THIS device, or already acknowledged,
-- resolves 0 rows → pgx.ErrNoRows → no false acknowledgement). ORDER BY sent_at DESC LIMIT 1
-- picks the most recent dispatch for the (device, serial) pair (serials wrap mod 2^16).
SELECT id, correlation_id
FROM gateway.device_command
WHERE tenant_id = @tenant_id AND device_id = @device_id AND dispatch_serial = @dispatch_serial AND status = 'dispatching'
ORDER BY sent_at DESC
LIMIT 1;

-- name: InsertCommandResponse :exec
-- CMD-03: store the device's response to a command. command_id == the originating
-- command's correlation_id (one identity). id is a UUIDv7 minted by the caller. Runs in
-- the SAME WithTenant tx as the inbound-frame persist + MarkCommandAcknowledged.
INSERT INTO gateway.device_command_response
    (id, tenant_id, device_id, command_id, response_status, response_payload)
VALUES (@id, @tenant_id, @device_id, @command_id, @response_status, @response_payload);

-- name: MarkCommandAcknowledged :execrows
-- CMD-03: flip the originating command 'dispatching'→'acknowledged'. :execrows returns 1
-- when the transition fired (the command was 'dispatching'), 0 otherwise (idempotent — a
-- redelivered response, or one for a command no longer 'dispatching', is a no-op).
-- Tenant-scoped explicitly (D-09); correlation_id is the command identity.
UPDATE gateway.device_command
SET status = 'acknowledged', updated_at = now()
WHERE tenant_id = @tenant_id AND correlation_id = @correlation_id AND status = 'dispatching';

-- name: GetDeviceCommand :one
-- Test/diagnostic read of a single command by id, tenant-scoped (D-09). Used by the
-- correlation/dispatch integration tests to assert status transitions and the recorded
-- dispatch_serial. pgx.ErrNoRows when absent / wrong tenant.
SELECT id, tenant_id, device_id, vehicle_id, command_type, command_payload, status,
       requested_by, requested_at, sent_at, expires_at, correlation_id, dispatch_serial,
       created_at, updated_at
FROM gateway.device_command
WHERE tenant_id = @tenant_id AND id = @id;
