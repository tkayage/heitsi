-- 00011_read_model_tracking.sql
--
-- The Tracking read model (TRK-01/TRK-02 + the plan-04-02 state machine's home).
-- Two new read_model tables, BOTH cloning migration 00006's FORCE-RLS pattern
-- exactly (tenant-leading PK, full DML grant to heitsi_app, ENABLE + FORCE ROW
-- LEVEL SECURITY, fail-closed two-arg tenant_isolation policy):
--
--   * route_point        — append-only position history (this plan writes it).
--   * vehicle_track_state — the per-vehicle running trip/stop/idle/distance state
--                           (created now so plan 04-02's state machine has its
--                           home; this plan only creates the table).
--
-- Both carry ENABLE *and* FORCE RLS so the consumer (connecting as the non-owner
-- heitsi_app role under WithTenant(env.TenantID)) and any later owner-role access
-- are policed identically (RESEARCH Pitfall 4 / threat T-04-01). The fail-closed
-- NULLIF(current_setting('app.tenant_id', true), '') form means a context-less
-- query sees zero rows rather than raising (CR-01).
--
-- read_model rows reference vehicle_id/device_id as bare uuids (NO cross-schema
-- FK to gateway.*): the read model is intentionally decoupled from the gateway
-- write-path so it can be rebuilt/repartitioned independently.

-- +goose Up
CREATE TABLE read_model.route_point (
    tenant_id   uuid             NOT NULL,
    received_at timestamptz      NOT NULL,          -- server observation time (ordering key, TRK)
    id          uuid             NOT NULL,          -- UUIDv7 minted in the consumer
    vehicle_id  uuid             NOT NULL,
    device_id   uuid,
    latitude    double precision,
    longitude   double precision,
    speed       double precision,
    heading     double precision,
    gps_time    timestamptz,                        -- device-reported time (may be NULL)
    PRIMARY KEY (tenant_id, received_at, id)         -- tenant-leading (TEN-02)
);
-- Cursor read index: route history for a vehicle ordered by received_at.
CREATE INDEX route_point_tenant_vehicle_received_idx
    ON read_model.route_point (tenant_id, vehicle_id, received_at);

GRANT SELECT, INSERT, UPDATE, DELETE ON read_model.route_point TO heitsi_app;

ALTER TABLE read_model.route_point ENABLE ROW LEVEL SECURITY;
ALTER TABLE read_model.route_point FORCE  ROW LEVEL SECURITY;

CREATE POLICY tenant_isolation ON read_model.route_point
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

CREATE TABLE read_model.vehicle_track_state (
    tenant_id        uuid             NOT NULL,
    vehicle_id       uuid             NOT NULL,
    open_trip_id     uuid,                                  -- the currently-open trip, if moving
    distance_m       double precision NOT NULL DEFAULT 0,   -- accumulated over accepted points
    last_received_at timestamptz,                           -- last accepted point's received_at
    last_lat         double precision,
    last_lon         double precision,
    stopped_since    timestamptz,                           -- when speed dropped to ~0 (debounce)
    moving           boolean          NOT NULL DEFAULT false,
    ignition_on      boolean          NOT NULL DEFAULT false,
    updated_at       timestamptz      NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, vehicle_id)                      -- tenant-leading (TEN-02)
);

GRANT SELECT, INSERT, UPDATE, DELETE ON read_model.vehicle_track_state TO heitsi_app;

ALTER TABLE read_model.vehicle_track_state ENABLE ROW LEVEL SECURITY;
ALTER TABLE read_model.vehicle_track_state FORCE  ROW LEVEL SECURITY;

CREATE POLICY tenant_isolation ON read_model.vehicle_track_state
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

-- +goose Down
DROP TABLE IF EXISTS read_model.vehicle_track_state;
DROP TABLE IF EXISTS read_model.route_point;
