package api

import (
	"net/http"

	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// alertsDefaultLimit / alertsMaxLimit bound the alert list page size so the read is
// always bounded (V5 DoS guard), mirroring the tracking handler's limit clamps.
const (
	alertsDefaultLimit = 200
	alertsMaxLimit     = 1000
)

// ListAlerts serves GET /alerts?status=<status>&limit=<n>: the tenant's alerts,
// most-recent-first, optionally filtered by status (ALR-07 API). It reads
// read_model.alert ONLY (BFF-01 — never the gateway write-path) under
// WithTenant(TenantFromContext): the query carries no explicit tenant filter, so
// FORCE RLS is the sole gate — only the caller tenant's alerts are returned (T-04-13).
func (h *HandlerConfig) ListAlerts(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := TenantFromContext(r.Context())
	if !ok {
		forbidden(w)
		return
	}

	var status *string
	if raw := r.URL.Query().Get("status"); raw != "" {
		status = &raw
	}
	limit := parseLimit(r, alertsDefaultLimit, alertsMaxLimit)

	var alerts []sqlc.ReadModelAlert
	rerr := sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
		rows, qerr := sqlc.New(tx).ListAlerts(r.Context(), sqlc.ListAlertsParams{
			Status:   status,
			RowLimit: limit,
		})
		if qerr != nil {
			return qerr
		}
		alerts = rows
		return nil
	})
	if rerr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	if alerts == nil {
		alerts = []sqlc.ReadModelAlert{}
	}
	writeJSON(w, http.StatusOK, alerts)
}

// AcknowledgeAlert serves POST /alerts/{id}/ack: transition the caller's own 'new'
// alert to 'acknowledged' (ALR-07 API). It is a WRITE that STILL goes through
// WithTenant(TenantFromContext) so RLS WITH CHECK admits ONLY the caller tenant's
// alert — a cross-tenant id sees zero rows and returns 404 (threat T-04-13). The
// :id path param is uuid.Parse'd before the query (400 on a bad uuid; never
// interpolated — threat T-04-15). AcknowledgeAlert :execrows returns:
//   - 1 → the 'new'→'acknowledged' transition fired → 200 with the acknowledged alert
//   - 0 → not found for this tenant (RLS-hidden / wrong id) OR not in 'new' state
//     (already acknowledged/resolved). We disambiguate with a follow-up RLS-scoped
//     GET: row absent → 404; row present but not 'new' → 409 (idempotent no-op).
func (h *HandlerConfig) AcknowledgeAlert(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := TenantFromContext(r.Context())
	if !ok {
		forbidden(w)
		return
	}
	alertID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid alert id"})
		return
	}

	var (
		acked     bool
		alertRow  sqlc.ReadModelAlert
		rowExists bool
	)
	rerr := sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		n, aerr := q.AcknowledgeAlert(r.Context(), pgUUID(alertID))
		if aerr != nil {
			return aerr
		}
		acked = n == 1
		// Re-read under the SAME tenant tx (RLS-scoped) to disambiguate 0-rows and to
		// return the acknowledged row. A cross-tenant id is RLS-hidden ⇒ no row.
		row, gerr := q.GetAlertByID(r.Context(), pgUUID(alertID))
		if gerr != nil {
			if gerr == pgx.ErrNoRows {
				return nil // rowExists stays false ⇒ 404
			}
			return gerr
		}
		rowExists = true
		alertRow = row
		return nil
	})
	if rerr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	if !rowExists {
		// No alert with this id is visible to the caller's tenant (not found / RLS-hidden).
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	if !acked {
		// The alert exists for this tenant but was not in 'new' (already
		// acknowledged/resolved) — idempotent no-op, surfaced as 409.
		writeJSON(w, http.StatusConflict, map[string]string{"error": "alert not in 'new' state"})
		return
	}
	writeJSON(w, http.StatusOK, alertRow)
}
