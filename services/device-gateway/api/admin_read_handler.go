package api

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/jackc/pgx/v5"
)

// listDefaultLimit / listMaxLimit bound every admin list read so a single request
// can never scan an unbounded result set (DoS guard, threat T-08-04). parseLimit
// clamps the ?limit query param to [1, listMaxLimit], defaulting to listDefaultLimit.
const (
	listDefaultLimit = 100
	listMaxLimit     = 1000
)

// Admin READ (list + detail) handlers for the Phase-8 portal table/detail screens
// (ADMIN-02/03/05). These hit gateway.* SOURCE tables (customers/fleets/vehicles/
// devices/users) which have NO RLS on the tenancy roots and FORCE RLS on the rest —
// so the SOLE app-layer isolation is the explicit tenant_id-leading SELECT predicate
// (threat T-08-01), passed BOTH via WithTenant AND as an explicit sqlc tenant_id
// param. resolveTargetTenant gates the operator cross-tenant override (?target_tenant_id):
// a tenant-admin is pinned to its own tenant, only an operator may target another
// (threat T-08-02). Every handler reuses pgUUID/parseLimit/writeJSON/forbidden and the
// admin tenant-resolution helpers — none are recreated. mountAdminReadRoutes mounts
// these on the admin BFF ONLY (threat T-08-03), so customer/mobile binaries 404 them.

// readTenant resolves the tenant a read executes under: it parses the operator
// cross-tenant override from ?target_tenant_id (400 on malformed) and runs it through
// resolveTargetTenant (forbidden if the caller has no tenant context). It is the single
// gate shared by every list/detail handler so the operator-override / tenant-admin-pin
// policy lives in exactly one place. Returns (tenantID, true) when the read may proceed;
// on the false return it has already written the 400/403 response.
func (h *HandlerConfig) readTenant(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	target, perr := targetTenantFromQuery(r)
	if perr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid target_tenant_id"})
		return uuid.Nil, false
	}
	tenantID, ok := resolveTargetTenant(r, target)
	if !ok {
		forbidden(w)
		return uuid.Nil, false
	}
	return tenantID, true
}

// readID parses the {id} path param as a UUID, writing a 400 and returning false on a
// malformed value. Shared by every detail handler.
func readID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
		return uuid.Nil, false
	}
	return id, true
}

// ListCustomers serves GET /admin/customers: the caller tenant's customers, most-recent
// first, bounded by ?limit. An operator may target another tenant via ?target_tenant_id;
// a tenant-admin is pinned to its own. Returns a JSON array `[]` (not null) when empty.
func (h *HandlerConfig) ListCustomers(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := h.readTenant(w, r)
	if !ok {
		return
	}
	limit := parseLimit(r, listDefaultLimit, listMaxLimit)

	var rows []sqlc.GatewayCustomer
	rerr := sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
		out, qerr := sqlc.New(tx).ListCustomers(r.Context(), sqlc.ListCustomersParams{
			TenantID: pgUUID(tenantID),
			RowLimit: limit,
		})
		if qerr != nil {
			return qerr
		}
		rows = out
		return nil
	})
	if rerr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	if rows == nil {
		rows = []sqlc.GatewayCustomer{}
	}
	writeJSON(w, http.StatusOK, rows)
}

// GetCustomer serves GET /admin/customers/{id}: the tenant-scoped customer. A cross-tenant
// id is excluded by the tenant_id predicate ⇒ pgx.ErrNoRows ⇒ 404 (threat T-08-01).
func (h *HandlerConfig) GetCustomer(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := h.readTenant(w, r)
	if !ok {
		return
	}
	id, ok := readID(w, r)
	if !ok {
		return
	}

	var row sqlc.GatewayCustomer
	var notFound bool
	rerr := sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
		out, qerr := sqlc.New(tx).GetCustomer(r.Context(), sqlc.GetCustomerParams{
			TenantID: pgUUID(tenantID),
			ID:       pgUUID(id),
		})
		if errors.Is(qerr, pgx.ErrNoRows) {
			notFound = true
			return nil
		}
		if qerr != nil {
			return qerr
		}
		row = out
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
	writeJSON(w, http.StatusOK, row)
}

// ListFleets serves GET /admin/fleets: the caller tenant's fleets (ADMIN-02/03).
func (h *HandlerConfig) ListFleets(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := h.readTenant(w, r)
	if !ok {
		return
	}
	limit := parseLimit(r, listDefaultLimit, listMaxLimit)

	var rows []sqlc.GatewayFleet
	rerr := sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
		out, qerr := sqlc.New(tx).ListFleets(r.Context(), sqlc.ListFleetsParams{
			TenantID: pgUUID(tenantID),
			RowLimit: limit,
		})
		if qerr != nil {
			return qerr
		}
		rows = out
		return nil
	})
	if rerr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	if rows == nil {
		rows = []sqlc.GatewayFleet{}
	}
	writeJSON(w, http.StatusOK, rows)
}

// GetFleet serves GET /admin/fleets/{id}: the tenant-scoped fleet; cross-tenant ⇒ 404.
func (h *HandlerConfig) GetFleet(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := h.readTenant(w, r)
	if !ok {
		return
	}
	id, ok := readID(w, r)
	if !ok {
		return
	}

	var row sqlc.GatewayFleet
	var notFound bool
	rerr := sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
		out, qerr := sqlc.New(tx).GetFleet(r.Context(), sqlc.GetFleetParams{
			TenantID: pgUUID(tenantID),
			ID:       pgUUID(id),
		})
		if errors.Is(qerr, pgx.ErrNoRows) {
			notFound = true
			return nil
		}
		if qerr != nil {
			return qerr
		}
		row = out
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
	writeJSON(w, http.StatusOK, row)
}

// ListVehicles serves GET /admin/vehicles: the caller tenant's vehicles (ADMIN-02/03).
func (h *HandlerConfig) ListVehicles(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := h.readTenant(w, r)
	if !ok {
		return
	}
	limit := parseLimit(r, listDefaultLimit, listMaxLimit)

	var rows []sqlc.GatewayVehicle
	rerr := sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
		out, qerr := sqlc.New(tx).ListVehicles(r.Context(), sqlc.ListVehiclesParams{
			TenantID: pgUUID(tenantID),
			RowLimit: limit,
		})
		if qerr != nil {
			return qerr
		}
		rows = out
		return nil
	})
	if rerr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	if rows == nil {
		rows = []sqlc.GatewayVehicle{}
	}
	writeJSON(w, http.StatusOK, rows)
}

// GetVehicle serves GET /admin/vehicles/{id}: the tenant-scoped vehicle; cross-tenant ⇒ 404.
func (h *HandlerConfig) GetVehicle(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := h.readTenant(w, r)
	if !ok {
		return
	}
	id, ok := readID(w, r)
	if !ok {
		return
	}

	var row sqlc.GatewayVehicle
	var notFound bool
	rerr := sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
		out, qerr := sqlc.New(tx).GetVehicle(r.Context(), sqlc.GetVehicleParams{
			TenantID: pgUUID(tenantID),
			ID:       pgUUID(id),
		})
		if errors.Is(qerr, pgx.ErrNoRows) {
			notFound = true
			return nil
		}
		if qerr != nil {
			return qerr
		}
		row = out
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
	writeJSON(w, http.StatusOK, row)
}

// ListDevices serves GET /admin/devices: the caller tenant's devices (ADMIN-02/05).
func (h *HandlerConfig) ListDevices(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := h.readTenant(w, r)
	if !ok {
		return
	}
	limit := parseLimit(r, listDefaultLimit, listMaxLimit)

	var rows []sqlc.GatewayDevice
	rerr := sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
		out, qerr := sqlc.New(tx).ListDevices(r.Context(), sqlc.ListDevicesParams{
			TenantID: pgUUID(tenantID),
			RowLimit: limit,
		})
		if qerr != nil {
			return qerr
		}
		rows = out
		return nil
	})
	if rerr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	if rows == nil {
		rows = []sqlc.GatewayDevice{}
	}
	writeJSON(w, http.StatusOK, rows)
}

// GetDevice serves GET /admin/devices/{id}: the tenant-scoped device; cross-tenant ⇒ 404.
func (h *HandlerConfig) GetDevice(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := h.readTenant(w, r)
	if !ok {
		return
	}
	id, ok := readID(w, r)
	if !ok {
		return
	}

	var row sqlc.GatewayDevice
	var notFound bool
	rerr := sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
		out, qerr := sqlc.New(tx).GetDevice(r.Context(), sqlc.GetDeviceParams{
			TenantID: pgUUID(tenantID),
			ID:       pgUUID(id),
		})
		if errors.Is(qerr, pgx.ErrNoRows) {
			notFound = true
			return nil
		}
		if qerr != nil {
			return qerr
		}
		row = out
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
	writeJSON(w, http.StatusOK, row)
}

// ListUsers serves GET /admin/users: the caller tenant's users (ADMIN-05).
func (h *HandlerConfig) ListUsers(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := h.readTenant(w, r)
	if !ok {
		return
	}
	limit := parseLimit(r, listDefaultLimit, listMaxLimit)

	var rows []sqlc.GatewayUser
	rerr := sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
		out, qerr := sqlc.New(tx).ListUsers(r.Context(), sqlc.ListUsersParams{
			TenantID: pgUUID(tenantID),
			RowLimit: limit,
		})
		if qerr != nil {
			return qerr
		}
		rows = out
		return nil
	})
	if rerr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	if rows == nil {
		rows = []sqlc.GatewayUser{}
	}
	writeJSON(w, http.StatusOK, rows)
}

// GetUser serves GET /admin/users/{id}: the tenant-scoped user; cross-tenant ⇒ 404.
func (h *HandlerConfig) GetUser(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := h.readTenant(w, r)
	if !ok {
		return
	}
	id, ok := readID(w, r)
	if !ok {
		return
	}

	var row sqlc.GatewayUser
	var notFound bool
	rerr := sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
		out, qerr := sqlc.New(tx).GetUser(r.Context(), sqlc.GetUserParams{
			TenantID: pgUUID(tenantID),
			ID:       pgUUID(id),
		})
		if errors.Is(qerr, pgx.ErrNoRows) {
			notFound = true
			return nil
		}
		if qerr != nil {
			return qerr
		}
		row = out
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
	writeJSON(w, http.StatusOK, row)
}
