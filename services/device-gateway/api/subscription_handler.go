package api

import (
	"net/http"

	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/heitsi/heitsi/services/device-gateway/subscription"
	"github.com/jackc/pgx/v5"
)

// Entitlements serves GET /entitlements: the calling tenant's resolved feature
// entitlements + limits (SUB-04). It is the thin HTTP wrapper of the subscription
// shared lib — the SAME subscription.Service.GetEntitlements that Notifications
// (05-03) and the BFFs (05-04) consult in-module; the lib stays the primary path,
// this endpoint exposes it to external callers.
//
// It reads read_model.tenant_subscription JOIN subscription_plan ONLY (BFF-01 — never
// the gateway write-path) under WithTenant(TenantFromContext): the query carries no
// explicit tenant filter, so FORCE RLS is the sole gate — only the caller tenant's
// subscription is returned (T-05-07). A tenant with no active subscription gets an
// empty-entitlements 200 (all-false features, null limits) rather than a 404, so a
// caller always receives a deny-by-default answer.
func (h *HandlerConfig) Entitlements(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := TenantFromContext(r.Context())
	if !ok {
		forbidden(w)
		return
	}

	svc := subscription.NewService()
	var ent subscription.Entitlements
	rerr := sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
		resolved, _, gerr := svc.GetEntitlements(r.Context(), sqlc.New(tx), tenantID)
		if gerr != nil {
			return gerr
		}
		ent = resolved
		return nil
	})
	if rerr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	writeJSON(w, http.StatusOK, ent)
}
