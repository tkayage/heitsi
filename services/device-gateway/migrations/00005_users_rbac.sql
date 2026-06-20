-- 00005_users_rbac.sql
--
-- Thin RBAC foundation (TEN-03, RESEARCH Pattern 5): a tenant-scoped users table
-- with a single `role` enum-like column (owner|admin|operator|viewer). This is
-- the thinnest-correct v1 shape — NOT a normalized roles/permissions graph.
-- Real role enforcement (a RequireRole Chi middleware) grows in Phase 5.
--
-- PK is UUIDv7 minted in Go (D-03/D-06). tenant-leading composite index (TEN-02).

-- +goose Up
CREATE TABLE gateway.users (
    id          uuid PRIMARY KEY,                          -- UUIDv7 (D-06)
    tenant_id   uuid        NOT NULL REFERENCES gateway.tenants(id),
    email       text        NOT NULL,
    role        text        NOT NULL DEFAULT 'viewer'
                CHECK (role IN ('owner', 'admin', 'operator', 'viewer')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, email)
);
CREATE INDEX users_tenant_id_idx ON gateway.users (tenant_id, id);

-- +goose Down
DROP TABLE IF EXISTS gateway.users;
