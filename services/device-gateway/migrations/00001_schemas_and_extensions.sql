-- 00001_schemas_and_extensions.sql
--
-- Creates the two logical schemas (gateway, read_model) that separate the
-- single-trusted-writer hot path from the RLS-policed read models (D-09), plus
-- the partman schema + pg_partman extension used for declarative monthly
-- partition maintenance (D-08).
--
-- The image's first-boot init (infrastructure/postgres/init/00-extensions.sql)
-- already creates the `partman` schema + extension and the heitsi_app role on a
-- fresh data dir, so every statement here is IF NOT EXISTS / idempotent so the
-- migration also applies cleanly on a database where init has NOT run.
--
-- The goose version table is intentionally left in `public` (goose's default)
-- so it survives `DROP SCHEMA gateway CASCADE` on Down.

-- +goose Up
CREATE SCHEMA IF NOT EXISTS gateway;
CREATE SCHEMA IF NOT EXISTS read_model;
CREATE SCHEMA IF NOT EXISTS partman;

-- pg_partman 5.x — declarative partition maintenance (D-08). Idempotent so this
-- migration is the single source of truth even on an image where init did not run.
CREATE EXTENSION IF NOT EXISTS pg_partman SCHEMA partman;

-- The non-owner application role (heitsi_app) is provisioned by the image init
-- on first boot. Re-create it defensively so migrations applied to a plain
-- postgres database (no init script) still produce a usable RLS test role.
-- goose needs StatementBegin/End around a dollar-quoted PL/pgSQL block (it
-- otherwise splits on the inner semicolons).
-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'heitsi_app') THEN
        CREATE ROLE heitsi_app LOGIN PASSWORD 'heitsi_app_dev'
            NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS;
    END IF;
END
$$;
-- +goose StatementEnd

-- The app role needs USAGE on the schemas it reads. Table-level grants for
-- read_model are issued alongside the table in 00006; gateway grants are not
-- needed (gateway is written only by the trusted owner/migration role).
GRANT USAGE ON SCHEMA gateway TO heitsi_app;
GRANT USAGE ON SCHEMA read_model TO heitsi_app;
GRANT USAGE ON SCHEMA partman TO heitsi_app;

-- +goose Down
DROP SCHEMA IF EXISTS read_model CASCADE;
DROP SCHEMA IF EXISTS gateway CASCADE;
-- partman schema + extension are owned by the image, not this migration set;
-- leave them in place on Down (dropping the extension would break the image).
