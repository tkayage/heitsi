-- 00002_reference_tables.sql
--
-- The tenant-scoped reference hierarchy tenants -> customers -> fleets ->
-- vehicles -> devices (REF-01, RESEARCH Pattern 1). Every non-root table carries
-- a NOT NULL tenant_id (TEN-01). PKs are UUIDv7 minted in Go (D-03), so columns
-- are plain `uuid PRIMARY KEY` with no DEFAULT gen_random_uuid().
--
-- REF-02 cross-tenant safety: assignment FKs (vehicle->fleet, device->vehicle)
-- are COMPOSITE on (id, tenant_id) so a child can only reference a parent in the
-- SAME tenant. A cross-tenant assignment is rejected at the DB level. This
-- requires a UNIQUE (id, tenant_id) on each parent that is a composite-FK target.
--
-- TEN-02: tenant-leading composite indexes ((tenant_id, id), and (tenant_id,
-- serial) on devices for the D-10 ingest registry lookup).

-- +goose Up
CREATE TABLE gateway.tenants (
    id          uuid PRIMARY KEY,                 -- UUIDv7 (generated in Go, D-03)
    name        text        NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE gateway.customers (
    id          uuid PRIMARY KEY,
    tenant_id   uuid        NOT NULL REFERENCES gateway.tenants(id),
    name        text        NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    -- composite-FK target for any future tenant-scoped child reference
    UNIQUE (id, tenant_id)
);
CREATE INDEX customers_tenant_id_idx ON gateway.customers (tenant_id, id);

CREATE TABLE gateway.fleets (
    id          uuid PRIMARY KEY,
    tenant_id   uuid        NOT NULL REFERENCES gateway.tenants(id),
    customer_id uuid        NOT NULL,
    name        text        NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    -- fleet belongs to a customer WITHIN the same tenant (composite FK)
    FOREIGN KEY (customer_id, tenant_id) REFERENCES gateway.customers (id, tenant_id),
    UNIQUE (id, tenant_id)
);
CREATE INDEX fleets_tenant_id_idx ON gateway.fleets (tenant_id, id);

CREATE TABLE gateway.vehicles (
    id          uuid PRIMARY KEY,
    tenant_id   uuid        NOT NULL REFERENCES gateway.tenants(id),
    fleet_id    uuid,                              -- REF-02 vehicle->fleet (nullable)
    plate       text,
    created_at  timestamptz NOT NULL DEFAULT now(),
    -- vehicle assigns to a fleet WITHIN the same tenant (composite FK, REF-02)
    FOREIGN KEY (fleet_id, tenant_id) REFERENCES gateway.fleets (id, tenant_id),
    UNIQUE (id, tenant_id)
);
CREATE INDEX vehicles_tenant_id_idx ON gateway.vehicles (tenant_id, id);
CREATE INDEX vehicles_tenant_fleet_idx ON gateway.vehicles (tenant_id, fleet_id);

CREATE TABLE gateway.devices (
    id          uuid PRIMARY KEY,
    tenant_id   uuid        NOT NULL REFERENCES gateway.tenants(id),
    vehicle_id  uuid,                              -- REF-02 device->vehicle (nullable)
    serial      text        NOT NULL,              -- D-10 ingest registry lookup key
    created_at  timestamptz NOT NULL DEFAULT now(),
    -- device assigns to a vehicle WITHIN the same tenant (composite FK, REF-02)
    FOREIGN KEY (vehicle_id, tenant_id) REFERENCES gateway.vehicles (id, tenant_id),
    UNIQUE (tenant_id, serial)                     -- registry lookup uniqueness (D-10)
);
-- tenant-leading registry lookup index (resolve tenant_id from device serial at ingest)
CREATE INDEX devices_tenant_serial_idx ON gateway.devices (tenant_id, serial);
CREATE INDEX devices_tenant_vehicle_idx ON gateway.devices (tenant_id, vehicle_id);

-- +goose Down
DROP TABLE IF EXISTS gateway.devices;
DROP TABLE IF EXISTS gateway.vehicles;
DROP TABLE IF EXISTS gateway.fleets;
DROP TABLE IF EXISTS gateway.customers;
DROP TABLE IF EXISTS gateway.tenants;
