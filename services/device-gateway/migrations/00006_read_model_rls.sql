-- 00006_read_model_rls.sql
--
-- The read_model schema's RLS mechanism (TEN-04, RESEARCH Pattern 4). A
-- representative read_model.vehicle_latest_location table that Phase 4 will
-- populate is created here so the RLS mechanism is provably exercised in Phase 0.
--
-- Both ENABLE and FORCE ROW LEVEL SECURITY are applied: FORCE is mandatory — a
-- bare ENABLE does NOT police the table owner (the role the migrations run as),
-- so the owner would silently bypass RLS (RESEARCH Pitfall 4 / threat T-00-04).
-- The tenant_isolation policy keys on current_setting('app.tenant_id'), which the
-- application sets per-transaction via SET LOCAL / set_config(...,true) (never
-- session-level on a pooled connection — threat T-00-06). Migrations themselves
-- never set a session-scope app.tenant_id.
--
-- D-09: NO gateway-schema table gets RLS — the gateway is the single trusted
-- writer on the hot insert path and tenant_id-scoping in queries is sufficient.

-- +goose Up
CREATE TABLE read_model.vehicle_latest_location (
    tenant_id        uuid        NOT NULL,
    vehicle_id       uuid        NOT NULL,
    device_id        uuid,
    latitude         double precision,
    longitude        double precision,
    speed            double precision,
    heading          double precision,
    last_position_at timestamptz,
    updated_at       timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, vehicle_id)                      -- tenant-leading (TEN-02)
);
CREATE INDEX vehicle_latest_location_tenant_idx
    ON read_model.vehicle_latest_location (tenant_id, vehicle_id);

-- The non-owner application role reads/writes via RLS; grant the full DML set so
-- the single FOR-ALL tenant_isolation policy governs every command uniformly
-- (CR-02). DELETE is included deliberately: the table is an upserted snapshot and
-- Phase-4 read-model reconciliation may need to remove stale rows under tenant
-- scope — withholding DELETE would surface as a permission error that looks like
-- an isolation bug. RLS still polices every row it touches (FORCE applies even to
-- owners).
GRANT SELECT, INSERT, UPDATE, DELETE ON read_model.vehicle_latest_location TO heitsi_app;

ALTER TABLE read_model.vehicle_latest_location ENABLE ROW LEVEL SECURITY;
ALTER TABLE read_model.vehicle_latest_location FORCE  ROW LEVEL SECURITY;

-- Fail-closed (CR-01): use the two-arg current_setting('app.tenant_id', true) so an
-- UNSET GUC returns NULL instead of raising ERROR "unrecognized configuration
-- parameter". NULLIF(..., '') maps the empty-string case to NULL too. With a NULL
-- right-hand side, `tenant_id = NULL` is NULL (never true), so a context-less query
-- sees ZERO rows — silent, safe isolation rather than a leaking 500.
CREATE POLICY tenant_isolation ON read_model.vehicle_latest_location
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

-- +goose Down
DROP TABLE IF EXISTS read_model.vehicle_latest_location;
