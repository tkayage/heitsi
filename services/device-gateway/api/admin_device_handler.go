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

// RegisterDevice serves POST /admin/devices (MGMT-04, operator-only). Registration is
// by GLOBALLY-unique serial (00007): RegisterDeviceBySerial inserts ON CONFLICT
// (serial) DO NOTHING, so a replayed register (serial already exists, possibly in
// another tenant) RETURNs 0 rows (pgx.ErrNoRows) — treated as a 409 conflict, NOT a
// 500 (T-07-14). A brand-new serial registers and returns 201. The PK is a
// server-minted UUIDv7. Binding to a vehicle is the separate /bind route.
func (h *HandlerConfig) RegisterDevice(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxAdminBodyBytes)
	var req registerDeviceRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if req.Serial == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "validation failed", "fields": map[string]string{"serial": "required"}})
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
		_, e := sqlc.New(tx).RegisterDeviceBySerial(r.Context(), sqlc.RegisterDeviceBySerialParams{
			ID:       pgUUID(id),
			TenantID: pgUUID(tenantID),
			Serial:   req.Serial,
		})
		return e
	})
	if errors.Is(werr, pgx.ErrNoRows) {
		// ON CONFLICT (serial) DO NOTHING returned 0 rows: the serial is already
		// registered (idempotent register / true duplicate) → 409, never a 500.
		writeJSON(w, http.StatusConflict, map[string]string{"error": "serial already registered"})
		return
	}
	if status := mapWriteError(werr); status != 0 {
		writeJSON(w, status, map[string]string{"error": writeErrorMessage(status)})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id.String()})
}

// BindDevice serves POST /admin/devices/{id}/bind (MGMT-04, operator or tenant-admin).
// It sets vehicle_id under WithTenant so the bound serial becomes resolvable to the
// tenant (the end-to-end MC105 link). 0 rows (unknown device in tenant) → 404.
func (h *HandlerConfig) BindDevice(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAdminBodyBytes)
	var req bindDeviceRequest
	if derr := json.NewDecoder(r.Body).Decode(&req); derr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	vehicleID, verr := uuid.Parse(req.VehicleID)
	if verr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "validation failed", "fields": map[string]string{"vehicle_id": "required valid uuid"}})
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
		_, e := sqlc.New(tx).BindDeviceToVehicle(r.Context(), sqlc.BindDeviceToVehicleParams{
			TenantID:  pgUUID(tenantID),
			ID:        pgUUID(id),
			VehicleID: pgUUID(vehicleID),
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
	writeJSON(w, http.StatusOK, map[string]string{"id": id.String(), "vehicle_id": vehicleID.String()})
}

// UnbindDevice serves POST /admin/devices/{id}/unbind (MGMT-04, operator or
// tenant-admin). It clears vehicle_id under WithTenant. 0 rows → 404.
func (h *HandlerConfig) UnbindDevice(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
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
		_, e := sqlc.New(tx).UnbindDevice(r.Context(), sqlc.UnbindDeviceParams{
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

// DeactivateDevice serves POST /admin/devices/{id}/deactivate (MGMT-04, operator-only).
// SOFT-deactivate (status='inactive'), never DELETE. 0 rows → 404.
func (h *HandlerConfig) DeactivateDevice(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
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
		_, e := sqlc.New(tx).DeactivateDevice(r.Context(), sqlc.DeactivateDeviceParams{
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
	writeJSON(w, http.StatusOK, map[string]string{"id": id.String(), "status": "inactive"})
}
