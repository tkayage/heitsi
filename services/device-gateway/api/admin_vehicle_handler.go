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
	"github.com/jackc/pgx/v5/pgtype"
)

// CreateVehicle serves POST /admin/vehicles (MGMT-03, operator or tenant-admin).
// gateway.vehicles is under FORCE RLS WITH CHECK (00021). fleet_id is the optional
// in-tenant parent (composite FK fleet_id+tenant_id → 23503/400 if unknown). plate is
// optional. PK is a server-minted UUIDv7. One WithTenant tx, tenant_id explicit.
func (h *HandlerConfig) CreateVehicle(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxAdminBodyBytes)
	var req createVehicleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	fleetID, ferr := optionalUUID(req.FleetID)
	if ferr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "validation failed", "fields": map[string]string{"fleet_id": "invalid uuid"}})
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
		_, e := sqlc.New(tx).InsertVehicle(r.Context(), sqlc.InsertVehicleParams{
			ID:       pgUUID(id),
			TenantID: pgUUID(tenantID),
			FleetID:  fleetID,
			Plate:    req.Plate,
		})
		return e
	})
	if status := mapWriteError(werr); status != 0 {
		writeJSON(w, status, map[string]string{"error": writeErrorMessage(status)})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id.String()})
}

// UpdateVehicle serves PATCH /admin/vehicles/{id} (MGMT-03). PATCH-partial (plate +
// fleet_id optional); 0 rows → 404.
func (h *HandlerConfig) UpdateVehicle(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAdminBodyBytes)
	var req updateVehicleRequest
	if derr := json.NewDecoder(r.Body).Decode(&req); derr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	fleetID, ferr := optionalUUID(req.FleetID)
	if ferr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "validation failed", "fields": map[string]string{"fleet_id": "invalid uuid"}})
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
		_, e := sqlc.New(tx).UpdateVehicle(r.Context(), sqlc.UpdateVehicleParams{
			Plate:    req.Plate,
			FleetID:  fleetID,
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

// DeleteVehicle serves DELETE /admin/vehicles/{id} (MGMT-03). Hard-delete (:execrows
// → 0 rows = 404). Reserved for the admin portal; not mounted in Plan 03's route set
// (kept for handler-surface completeness + a caller for the DeleteVehicle sqlc func).
func (h *HandlerConfig) DeleteVehicle(w http.ResponseWriter, r *http.Request) {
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
		n, e := sqlc.New(tx).DeleteVehicle(r.Context(), sqlc.DeleteVehicleParams{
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

// optionalUUID parses an optional *string UUID field into a pgtype.UUID. A nil or
// empty pointer yields a NULL pgtype.UUID (Valid=false); a malformed value errors so
// the handler can reject with 400.
func optionalUUID(s *string) (pgtype.UUID, error) {
	if s == nil || *s == "" {
		return pgtype.UUID{}, nil
	}
	id, err := uuid.Parse(*s)
	if err != nil {
		return pgtype.UUID{}, err
	}
	return pgUUID(id), nil
}
