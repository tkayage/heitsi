-- 00012_read_model_trip.sql
--
-- The Tracking trip read model (TRK-03/TRK-04/TRK-05). One row per trip — a motion
-- segment between two confirmed stops. The tracking consumer's state machine
-- (tracking/state.go) opens a trip on motion-after-stop and closes it on the next
-- confirmed stop, persisting the running distance and the start/end fix. The read
-- API (GET /vehicles/:id/trips) only SELECTs from here.
--
-- Clones migration 00006's FORCE-RLS pattern EXACTLY (tenant-leading PK, full DML
-- grant to heitsi_app, ENABLE + FORCE ROW LEVEL SECURITY, fail-closed two-arg
-- tenant_isolation policy): the consumer writes under WithTenant(env.TenantID) as
-- the non-owner heitsi_app role, so FORCE polices every write; a context-less read
-- sees zero rows rather than raising (CR-01, RESEARCH Pitfall 4 / threat T-04-01).
--
-- trip rows reference vehicle_id/device_id as bare uuids (NO cross-schema FK to
-- gateway.*): the read model is intentionally decoupled from the gateway
-- write-path so it can be rebuilt/repartitioned independently (mirrors 00011).

-- +goose Up
CREATE TABLE read_model.trip (
    tenant_id  uuid             NOT NULL,
    id         uuid             NOT NULL,          -- UUIDv7 minted in the consumer
    vehicle_id uuid             NOT NULL,
    device_id  uuid,
    started_at timestamptz      NOT NULL,          -- received_at of the point that opened the trip
    ended_at   timestamptz,                        -- received_at of the confirming stop (NULL while open)
    distance_m double precision NOT NULL DEFAULT 0, -- haversine accumulated over accepted points
    status     text             NOT NULL DEFAULT 'open', -- 'open' | 'closed'
    start_lat  double precision,
    start_lon  double precision,
    end_lat    double precision,
    end_lon    double precision,
    PRIMARY KEY (tenant_id, id)                     -- tenant-leading (TEN-02)
);
-- List index: a vehicle's trips most-recent-first.
CREATE INDEX trip_tenant_vehicle_started_idx
    ON read_model.trip (tenant_id, vehicle_id, started_at);

GRANT SELECT, INSERT, UPDATE, DELETE ON read_model.trip TO heitsi_app;

ALTER TABLE read_model.trip ENABLE ROW LEVEL SECURITY;
ALTER TABLE read_model.trip FORCE  ROW LEVEL SECURITY;

CREATE POLICY tenant_isolation ON read_model.trip
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

-- +goose Down
DROP TABLE IF EXISTS read_model.trip;
