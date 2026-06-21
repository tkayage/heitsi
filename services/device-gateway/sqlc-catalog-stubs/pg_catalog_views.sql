-- sqlc-catalog-stubs/pg_catalog_views.sql
--
-- NOT A MIGRATION. This file exists only so sqlc can type-check queries that read
-- Postgres system catalog views (e.g. pg_replication_slots), which sqlc's parser
-- does not know about on its own ("relation pg_replication_slots does not exist").
-- goose NEVER applies this file — it lives outside the migrations/ dir; only
-- sqlc.yaml's schema list points at it. At runtime the REAL pg_catalog view is
-- provided by Postgres; this stub merely declares the column shape the CDC-04 slot
-- monitor probe (queries/slotmon.sql) selects.
--
-- Keep the columns sqlc must resolve in sync with the real view:
--   slot_name, active, wal_status, restart_lsn (+ the functions used in the probe
--   are built-ins sqlc already knows: pg_current_wal_lsn, pg_wal_lsn_diff,
--   pg_size_pretty).
CREATE TABLE pg_replication_slots (
    slot_name   text,
    active      boolean,
    wal_status  text,
    restart_lsn pg_lsn
);
