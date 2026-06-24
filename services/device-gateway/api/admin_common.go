package api

import (
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

// maxAdminBodyBytes caps every admin write body before decoding (V5 DoS guard /
// threat T-07-13). Admin DTOs are tiny (a few short string fields + UUIDs), so a
// generous-but-bounded 16 KiB is far above any legitimate request yet rejects an
// unbounded body. http.MaxBytesReader enforces it in each handler.
const maxAdminBodyBytes = 16 * 1024

// Postgres SQLSTATE codes the write path maps to HTTP statuses (RESEARCH Pitfall 6).
const (
	pgUniqueViolation     = "23505" // duplicate create → 409
	pgForeignKeyViolation = "23503" // unknown target tenant / parent → 400
)

// --- Per-resource request DTOs ---------------------------------------------
//
// Field names are hand-chosen to match the sqlc params; bodies are decoded with the
// stdlib json.Decoder (NO validation framework, per CLAUDE.md) under MaxBytesReader.
// TargetTenantID is the operator cross-tenant override (Pitfall 2): present ONLY on
// the create DTOs an operator may target; resolveTargetTenant ignores it for a
// tenant-admin caller, so a tenant-admin can never escape its own tenant.

// createCustomerRequest is the operator-only customer (tenancy-root) create body.
type createCustomerRequest struct {
	TargetTenantID string `json:"target_tenant_id"`
	Name           string `json:"name"`
}

// updateCustomerRequest is the PATCH-partial customer update body (only Name today).
type updateCustomerRequest struct {
	Name *string `json:"name"`
}

// createFleetRequest is the fleet create body. CustomerID is the in-tenant parent
// (composite FK, customer_id+tenant_id). TargetTenantID is the operator override.
type createFleetRequest struct {
	TargetTenantID string `json:"target_tenant_id"`
	CustomerID     string `json:"customer_id"`
	Name           string `json:"name"`
}

// updateFleetRequest is the PATCH-partial fleet update body.
type updateFleetRequest struct {
	Name *string `json:"name"`
}

// createVehicleRequest is the vehicle create body. FleetID is the optional in-tenant
// parent (composite FK, fleet_id+tenant_id). Plate is optional.
type createVehicleRequest struct {
	TargetTenantID string  `json:"target_tenant_id"`
	FleetID        *string `json:"fleet_id"`
	Plate          *string `json:"plate"`
}

// updateVehicleRequest is the PATCH-partial vehicle update body.
type updateVehicleRequest struct {
	FleetID *string `json:"fleet_id"`
	Plate   *string `json:"plate"`
}

// registerDeviceRequest is the operator-only register-by-serial body. Registration
// is idempotent on the globally-unique serial (00007); the bind is a separate route.
type registerDeviceRequest struct {
	TargetTenantID string `json:"target_tenant_id"`
	Serial         string `json:"serial"`
}

// bindDeviceRequest is the bind body — set vehicle_id on a device. UnbindDevice takes
// no body (it clears vehicle_id), so there is no separate unbind DTO.
type bindDeviceRequest struct {
	VehicleID string `json:"vehicle_id"`
}

// createUserRequest is the user create body. Role is validated against the
// operator/tenant-admin/viewer vocabulary (00019) before the write.
type createUserRequest struct {
	TargetTenantID string `json:"target_tenant_id"`
	Email          string `json:"email"`
	Role           string `json:"role"`
}

// updateUserRoleRequest is the PATCH role-change body (role only).
type updateUserRoleRequest struct {
	Role string `json:"role"`
}

// allowedUserRoles is the server-side allow-list for the user role vocabulary
// (00019 DB CHECK is the backstop; this rejects a bad role with 400 before the write).
var allowedUserRoles = map[string]bool{
	"operator":     true,
	"tenant-admin": true,
	"viewer":       true,
}

// resolveTargetTenant decides the tenant_id a write executes under (Pitfall 2 /
// threat T-07-10). It is the single place the operator cross-tenant override is
// gated:
//
//   - tenant-admin (or any non-operator) is ALWAYS pinned to its own
//     TenantFromContext — the requestedTarget is ignored, so a tenant-admin can never
//     write for a foreign tenant even if it supplies one.
//   - operator may override: when requestedTarget is a non-nil UUID it becomes the
//     target tenant; otherwise the operator's own tenant is used.
//
// requestedTarget is the tenant the caller asked for (parsed by the handler from the
// body/path), or uuid.Nil when none was supplied. A missing tenant context yields
// (uuid.Nil, false) so the handler returns forbidden rather than acting tenant-less.
//
// The returned tenant is passed BOTH to WithTenant (so the RLS WITH CHECK admits the
// row) and as the explicit sqlc tenant_id param — the app-layer + DB-layer agree.
func resolveTargetTenant(r *http.Request, requestedTarget uuid.UUID) (uuid.UUID, bool) {
	own, ok := TenantFromContext(r.Context())
	if !ok {
		return uuid.Nil, false
	}
	role, _ := RoleFromContext(r.Context())
	if role == "operator" && requestedTarget != uuid.Nil {
		return requestedTarget, true
	}
	return own, true
}

// mapWriteError maps a write-path error to an HTTP status. A *pgconn.PgError with
// SQLSTATE 23505 (unique_violation) → 409 (duplicate create), 23503
// (foreign_key_violation, e.g. an unknown target tenant) → 400; nil → 0 (no error);
// anything else (including an RLS WITH CHECK rejection, which surfaces as a generic
// error, never a silent success) → 500. The handler never returns 201 on a mapped
// non-zero status.
func mapWriteError(err error) int {
	if err == nil {
		return 0
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case pgUniqueViolation:
			return http.StatusConflict
		case pgForeignKeyViolation:
			return http.StatusBadRequest
		}
	}
	return http.StatusInternalServerError
}

// parseOptionalTenant parses an operator-supplied target_tenant_id string into a UUID.
// An empty string returns uuid.Nil (no override requested); a malformed value returns
// an error so the handler can reject it with 400.
func parseOptionalTenant(s string) (uuid.UUID, error) {
	if s == "" {
		return uuid.Nil, nil
	}
	return uuid.Parse(s)
}

// targetTenantFromQuery parses the operator cross-tenant override from the
// ?target_tenant_id= query parameter on the path-addressed update/deactivate/bind
// routes (WR-01). The create routes carry the override in the body DTO; these
// non-create routes have no (or a field-only) body, so the override rides the query
// string instead. As with the body override, resolveTargetTenant IGNORES the returned
// value for a non-operator caller, so a tenant-admin can never escape its own tenant by
// supplying one. An empty parameter yields uuid.Nil (no override); a malformed value
// errors so the handler returns 400.
func targetTenantFromQuery(r *http.Request) (uuid.UUID, error) {
	return parseOptionalTenant(r.URL.Query().Get("target_tenant_id"))
}
