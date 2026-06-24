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

// CreateUser serves POST /admin/users (MGMT-06, operator or tenant-admin). gateway.users
// is under FORCE RLS WITH CHECK (00021). The role is validated against the
// operator/tenant-admin/viewer allow-list (00019 DB CHECK is the backstop) before the
// write. A duplicate UNIQUE(tenant_id,email) → 23505/409. PK is a server-minted
// UUIDv7. One WithTenant tx, tenant_id explicit (MGMT-07).
func (h *HandlerConfig) CreateUser(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxAdminBodyBytes)
	var req createUserRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	fields := map[string]string{}
	if req.Email == "" {
		fields["email"] = "required"
	}
	if !allowedUserRoles[req.Role] {
		fields["role"] = "must be one of operator, tenant-admin, viewer"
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
		_, e := sqlc.New(tx).InsertUser(r.Context(), sqlc.InsertUserParams{
			ID:       pgUUID(id),
			TenantID: pgUUID(tenantID),
			Email:    req.Email,
			Role:     req.Role,
		})
		return e
	})
	if status := mapWriteError(werr); status != 0 {
		writeJSON(w, status, map[string]string{"error": writeErrorMessage(status)})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id.String()})
}

// UpdateUserRole serves PATCH /admin/users/{id} (MGMT-06). Role-only PATCH; the new
// role is allow-list-validated. 0 rows (unknown id) → 404.
func (h *HandlerConfig) UpdateUserRole(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAdminBodyBytes)
	var req updateUserRoleRequest
	if derr := json.NewDecoder(r.Body).Decode(&req); derr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if !allowedUserRoles[req.Role] {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "validation failed", "fields": map[string]string{"role": "must be one of operator, tenant-admin, viewer"}})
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
		_, e := sqlc.New(tx).UpdateUserRole(r.Context(), sqlc.UpdateUserRoleParams{
			TenantID: pgUUID(tenantID),
			ID:       pgUUID(id),
			Role:     req.Role,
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
	writeJSON(w, http.StatusOK, map[string]string{"id": id.String(), "role": req.Role})
}

// DeleteUser serves DELETE /admin/users/{id} (MGMT-06). Hard-delete (:execrows → 0
// rows = 404). Reserved for the admin portal; not mounted in Plan 03's route set
// (kept for handler-surface completeness + a caller for the DeleteUser sqlc func).
func (h *HandlerConfig) DeleteUser(w http.ResponseWriter, r *http.Request) {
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
		n, e := sqlc.New(tx).DeleteUser(r.Context(), sqlc.DeleteUserParams{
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
