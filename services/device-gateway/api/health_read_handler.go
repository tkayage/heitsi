package api

import (
	"errors"
	"net/http"

	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// DeviceHealth serves GET /devices/{id}/health: the latest health snapshot for the
// tenant's device, read from read_model.device_health ONLY (BFF-01 — never the gateway
// device_status_event write-path). The read runs under WithTenant(TenantFromContext): the
// query carries no explicit tenant filter, so FORCE RLS is the sole gate — a cross-tenant
// device id returns 404 because the policy hides the row (DH-02 / threat T-04-17). 404
// when no health snapshot exists for the device.
//
// The method is named DeviceHealth (not Health) so it does NOT collide with the service
// liveness handler (*HandlerConfig).Health, which serves the distinct /health route. The
// :id path param is uuid.Parse'd before the query (400 on a bad uuid; never interpolated
// — threat T-04-18).
func (h *HandlerConfig) DeviceHealth(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := TenantFromContext(r.Context())
	if !ok {
		forbidden(w)
		return
	}
	deviceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid device id"})
		return
	}

	var snapshot sqlc.ReadModelDeviceHealth
	var notFound bool
	rerr := sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
		row, qerr := sqlc.New(tx).GetDeviceHealth(r.Context(), pgUUID(deviceID))
		if errors.Is(qerr, pgx.ErrNoRows) {
			notFound = true
			return nil
		}
		if qerr != nil {
			return qerr
		}
		snapshot = row
		return nil
	})
	if rerr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	if notFound {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	writeJSON(w, http.StatusOK, snapshot)
}
