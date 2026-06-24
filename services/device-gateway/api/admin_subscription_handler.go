package api

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/google/uuid"
	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/heitsi/heitsi/services/device-gateway/ingest"
	"github.com/jackc/pgx/v5"
)

// defaultSubscriptionStatus is the lifecycle status a freshly-assigned subscription
// row carries. The 00021 gateway.tenant_subscription column defaults to 'active'; we
// set it explicitly so the value the source row stores and the value the outbox
// envelope advertises (BuildSubscriptionOutboxParams' status arg) are the SAME — a
// consumer reading the event sees exactly what was written.
const defaultSubscriptionStatus = "active"

// allowedSubscriptionPlanCodes is the server-side allow-list of plan_code values an
// admin may assign (MGMT-05). plan_code crosses the trust boundary from the request
// body, so it is validated against this fixed vocabulary before any write — an unknown
// code is rejected with 400, never persisted. The codes mirror subscription_plan.code
// (00016); there is no cross-schema FK, so this allow-list is the integrity guard.
var allowedSubscriptionPlanCodes = map[string]bool{
	"basic":      true,
	"pro":        true,
	"enterprise": true,
}

// assignSubscriptionRequest is the subscription-assignment body. TargetTenantID is the
// operator cross-tenant override (resolveTargetTenant pins a tenant-admin to its own
// tenant); PlanCode is allow-list-validated. The outbox subject is NEVER request-derived
// — it is the server-side const subjectSubscriptionAssigned (threat T-07-17).
type assignSubscriptionRequest struct {
	TargetTenantID string `json:"target_tenant_id"`
	PlanCode       string `json:"plan_code"`
}

// AssignSubscription serves POST /admin/subscriptions (MGMT-05, operator-only via the
// route gate). It assigns (or re-assigns) a subscription plan to a tenant by writing the
// net-new gateway.tenant_subscription SOURCE table AND emitting a
// telemetry.subscription.assigned outbox_event in ONE WithTenant tx — Debezium captures
// the outbox INSERT and CDC projects the change to read_model.tenant_subscription. The
// handler NEVER writes read_model.tenant_subscription directly (success criterion #3 /
// threat T-07-16); the source write and the outbox emit commit atomically or neither
// does (threat T-07-19 — no partial source/outbox desync).
//
// Validation: the body is bounded + decoded with the stdlib decoder (no framework, per
// CLAUDE.md); plan_code must be on the server-side allow-list (→400, threat T-07-17);
// resolveTargetTenant decides the tenant the write runs under (operator may override via
// target_tenant_id, a tenant-admin is pinned to its own tenant). A missing tenant
// context → forbidden. An unknown target tenant surfaces as an FK violation → 400 via
// mapWriteError. The subscription id and the outbox event id are server-minted UUIDv7s.
func (h *HandlerConfig) AssignSubscription(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxAdminBodyBytes)
	var req assignSubscriptionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if !allowedSubscriptionPlanCodes[req.PlanCode] {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "validation failed", "fields": map[string]string{"plan_code": "required and must be a known plan"}})
		return
	}
	target, perr := parseOptionalTenant(req.TargetTenantID)
	if perr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid target_tenant_id"})
		return
	}
	tenantID, ok := resolveTargetTenant(r, target)
	if !ok {
		forbidden(w)
		return
	}

	subscriptionID, err := uuid.NewV7()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	now := time.Now().UTC()

	// ONE WithTenant tx: write the gateway source row, then emit the outbox event.
	// Both commit atomically (threat T-07-19) under WithTenant(tenantID), so the 00021
	// WITH CHECK on gateway.tenant_subscription admits the row and the app-layer
	// tenant_id param + DB-layer RLS agree. No read_model write is made here — CDC is
	// the only path to read_model.tenant_subscription (success criterion #3).
	werr := sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		if _, e := q.UpsertGatewayTenantSubscription(r.Context(), sqlc.UpsertGatewayTenantSubscriptionParams{
			TenantID: pgUUID(tenantID),
			ID:       pgUUID(subscriptionID),
			PlanCode: req.PlanCode,
			Status:   defaultSubscriptionStatus,
		}); e != nil {
			return e
		}
		ob, berr := ingest.BuildSubscriptionOutboxParams(tenantID, subscriptionID, req.PlanCode, defaultSubscriptionStatus, now)
		if berr != nil {
			return berr
		}
		return q.InsertOutboxEvent(r.Context(), ob)
	})
	if status := mapWriteError(werr); status != 0 {
		writeJSON(w, status, map[string]string{"error": writeErrorMessage(status)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"id":        subscriptionID.String(),
		"plan_code": req.PlanCode,
		"status":    defaultSubscriptionStatus,
	})
}
