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

// CreateCustomer serves POST /admin/customers (MGMT-01, operator-only via the route
// gate). A customer is a tenancy-root child of gateway.tenants; there is NO RLS on
// gateway.customers (RESEARCH Pitfall 3 — the WITH-CHECK paradox on tenancy roots),
// so the operator-role gate + the explicit tenant_id param + the FK to
// gateway.tenants are the enforcement. The new-row PK is a server-minted UUIDv7
// (never client-supplied, T-07-12). The write runs in ONE WithTenant tx with
// tenant_id as an explicit sqlc param (MGMT-07).
func (h *HandlerConfig) CreateCustomer(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxAdminBodyBytes)
	var req createCustomerRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if req.Name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "validation failed", "fields": map[string]string{"name": "required"}})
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
		_, e := sqlc.New(tx).InsertCustomer(r.Context(), sqlc.InsertCustomerParams{
			ID:       pgUUID(id),
			TenantID: pgUUID(tenantID),
			Name:     req.Name,
		})
		return e
	})
	if status := mapWriteError(werr); status != 0 {
		writeJSON(w, status, map[string]string{"error": writeErrorMessage(status)})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id.String()})
}

// UpdateCustomer serves PATCH /admin/customers/{id} (MGMT-01, operator-only). It is a
// PATCH-style partial update — only provided fields change. A 0-row update (unknown
// id in the target tenant) is a 404.
func (h *HandlerConfig) UpdateCustomer(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAdminBodyBytes)
	var req updateCustomerRequest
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
		_, e := sqlc.New(tx).UpdateCustomer(r.Context(), sqlc.UpdateCustomerParams{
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

// DeactivateCustomer serves POST /admin/customers/{id}/deactivate (MGMT-01,
// operator-only). It SOFT-deactivates (status='inactive'), never DELETEs (CONTEXT
// lifecycle rule). A 0-row result (unknown id) is a 404.
func (h *HandlerConfig) DeactivateCustomer(w http.ResponseWriter, r *http.Request) {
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
		_, e := sqlc.New(tx).DeactivateCustomer(r.Context(), sqlc.DeactivateCustomerParams{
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

// writeErrorMessage returns a short, non-leaky message for a mapped write status.
func writeErrorMessage(status int) string {
	switch status {
	case http.StatusConflict:
		return "already exists"
	case http.StatusBadRequest:
		return "invalid reference"
	default:
		return "internal error"
	}
}
