-- 00007_global_device_serial_unique.sql
--
-- GW-02 tenant-resolution enabler. Phase 0 (00002_reference_tables.sql) gave
-- gateway.devices only UNIQUE (tenant_id, serial) — uniqueness WITHIN a tenant.
-- The ingest write-path resolves a device's tenant from its serial BEFORE any
-- tenant context exists (GetDeviceBySerialAny, the one sanctioned tenant-unscoped
-- read), so the serial must be GLOBALLY unique or that lookup could resolve to
-- more than one (device_id, tenant_id) — a cross-tenant spoofing vector (T-01-05).
--
-- This constraint makes >1 match physically impossible: an unknown serial yields
-- 0 rows (Plan 01-03 rejects + closes the connection), and a known serial yields
-- exactly 1 (device_id, tenant_id). The existing UNIQUE (tenant_id, serial) and
-- its index are kept (still serve the tenant-scoped GetDeviceBySerial path).

-- +goose Up
-- Global uniqueness on the gateway-facing device identity so GetDeviceBySerialAny
-- resolves to exactly one (device_id, tenant_id).
ALTER TABLE gateway.devices ADD CONSTRAINT devices_serial_global_unique UNIQUE (serial);

-- +goose Down
ALTER TABLE gateway.devices DROP CONSTRAINT IF EXISTS devices_serial_global_unique;
