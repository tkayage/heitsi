package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/jackc/pgx/v5"
)

// CreateFleet serves POST /admin/fleets (MGMT-02, operator or tenant-admin). gateway.fleets
// is under FORCE RLS WITH CHECK (00021): the row's tenant_id must equal the WithTenant
// app.tenant_id or the DB rejects the write. An operator may target a foreign tenant
// (resolveTargetTenant); a tenant-admin is pinned to its own. customer_id is the
// in-tenant parent (composite FK customer_id+tenant_id → 23503/400 if unknown). The
// PK is a server-minted UUIDv7. One WithTenant tx, tenant_id explicit (MGMT-07).
func (h *HandlerConfig) CreateFleet(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxAdminBodyBytes)
	var req createFleetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	fields := map[string]string{}
	if req.Name == "" {
		fields["name"] = "required"
	}
	customerID, cerr := uuid.Parse(req.CustomerID)
	if cerr != nil {
		fields["customer_id"] = "required valid uuid"
	}
	if len(fields) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "validation failed", "fields": fields})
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
	id, err := uuid.NewV7()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	werr := sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
		_, e := sqlc.New(tx).InsertFleet(r.Context(), sqlc.InsertFleetParams{
			ID:         pgUUID(id),
			TenantID:   pgUUID(tenantID),
			CustomerID: pgUUID(customerID),
			Name:       req.Name,
		})
		return e
	})
	if status := mapWriteError(werr); status != 0 {
		writeJSON(w, status, map[string]string{"error": writeErrorMessage(status)})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id.String()})
}

// UpdateFleet serves PATCH /admin/fleets/{id} (MGMT-02). PATCH-partial; 0 rows → 404.
func (h *HandlerConfig) UpdateFleet(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAdminBodyBytes)
	var req updateFleetRequest
	if derr := json.NewDecoder(r.Body).Decode(&req); derr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	target, perr := targetTenantFromQuery(r)
	if perr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid target_tenant_id"})
		return
	}
	tenantID, ok := resolveTargetTenant(r, target)
	if !ok {
		forbidden(w)
		return
	}
	werr := sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
		_, e := sqlc.New(tx).UpdateFleet(r.Context(), sqlc.UpdateFleetParams{
			Name:     req.Name,
			TenantID: pgUUID(tenantID),
			ID:       pgUUID(id),
		})
		return e
	})
	if errors.Is(werr, pgx.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	if status := mapWriteError(werr); status != 0 {
		writeJSON(w, status, map[string]string{"error": writeErrorMessage(status)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": id.String()})
}

// DeleteFleet serves DELETE /admin/fleets/{id} (MGMT-02). Fleets hard-delete
// (:execrows → 0 rows = 404); the route is reserved for the admin portal. It is not
// mounted in Plan 03's route set (fleets expose create/update); kept here so the
// handler surface is complete and the DeleteFleet sqlc func has a caller.
func (h *HandlerConfig) DeleteFleet(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}
	tenantID, ok := resolveTargetTenant(r, uuid.Nil)
	if !ok {
		forbidden(w)
		return
	}
	var rows int64
	werr := sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
		n, e := sqlc.New(tx).DeleteFleet(r.Context(), sqlc.DeleteFleetParams{
			TenantID: pgUUID(tenantID),
			ID:       pgUUID(id),
		})
		rows = n
		return e
	})
	if status := mapWriteError(werr); status != 0 {
		writeJSON(w, status, map[string]string{"error": writeErrorMessage(status)})
		return
	}
	if rows == 0 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": id.String()})
}
