-- First-boot initialization for the heitsi Postgres image.
--
-- Runs once when the data directory is empty (via docker-entrypoint-initdb.d).
-- It installs pg_partman into a dedicated `partman` schema and provisions the
-- non-owner application role used by the TEN-04/TEN-05 RLS isolation tests.
--
-- The application role (heitsi_app) is deliberately:
--   * NOT SUPERUSER  — superusers bypass RLS,
--   * NOT BYPASSRLS  — so FORCE ROW LEVEL SECURITY genuinely applies (RESEARCH
--                      Pitfall 4 / threat T-00-03),
--   * a plain LOGIN role distinct from the owner/migration role,
-- so downstream RLS tests exercise the same trust level the app runs as.

-- Dedicated schema for pg_partman objects (keeps it out of public/gateway).
CREATE SCHEMA IF NOT EXISTS partman;

-- pg_partman 5.x — declarative partition maintenance (D-08).
CREATE EXTENSION IF NOT EXISTS pg_partman SCHEMA partman;

-- Non-owner application role for RLS-enforced access. Password is dev-only; the
-- testcontainers harness connects with it to prove RLS is not silently bypassed.
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'heitsi_app') THEN
        CREATE ROLE heitsi_app LOGIN PASSWORD 'heitsi_app_dev'
            NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS;
    END IF;
END
$$;

-- Allow the app role to connect to the default database created by the image.
-- (Schema/table grants for read_model arrive with the schema migrations in
-- later plans; here we only need a usable LOGIN that can authenticate.)
GRANT USAGE ON SCHEMA partman TO heitsi_app;
