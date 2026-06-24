-- queries/admin_subscription.sql
--
-- Admin write-path query for the SOURCE-of-truth gateway.tenant_subscription table
-- (MGMT-05), introduced in migration 00021. This is DISTINCT from
-- read_model.tenant_subscription (00016, the same base name in a different schema —
-- RESEARCH Pitfall 4): the gateway table is the source of truth this phase
-- introduces, and CDC projects it to the read model. The read model is NEVER written
-- directly (CONTEXT / success criterion #3). gateway.tenant_subscription is under
-- FORCE ROW LEVEL SECURITY WITH CHECK (00021): a write whose tenant_id ≠ the
-- WithTenant app.tenant_id is rejected by the DB. The explicit tenant_id parameter is
-- the app-layer enforcement (TEN-01 / threat T-07-08); RLS is the DB backstop. The
-- assignment row is written in the SAME WithTenant tx as the outbox_event
-- (BuildSubscriptionOutboxParams), so the source write + CDC emit commit atomically.
-- Every value is a bound parameter (injection-safe, threat T-07-07). Schema-qualified
-- everywhere to disambiguate from the read-model table.

-- name: UpsertGatewayTenantSubscription :one
-- Assign (or re-assign) a plan to a tenant. ON CONFLICT (tenant_id, plan_code) keeps
-- Named distinctly from subscription.sql's UpsertTenantSubscription (which targets the
-- read_model table for the entitlement-read seed path) — this one targets the gateway
-- SOURCE table and is the only admin write-path assignment query.
-- a single assignment per (tenant, plan) and refreshes status + updated_at on
-- re-assignment (idempotent change-plan). id is a Go-minted UUIDv7. Returns the
-- resulting row so the handler can echo the assignment and so the outbox builder
-- carries the subscription id as aggregate_id.
INSERT INTO gateway.tenant_subscription (tenant_id, id, plan_code, status)
VALUES ($1, $2, $3, $4)
ON CONFLICT (tenant_id, plan_code)
DO UPDATE SET status = EXCLUDED.status, updated_at = now()
RETURNING tenant_id, id, plan_code, status, started_at, updated_at;
