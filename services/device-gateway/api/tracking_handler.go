package api

import (
	"errors"
	"net/http"
	"time"

	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// routeDefaultLimit / routeMaxLimit bound the route-history page size so a cursor
// scan is always bounded (DoS guard, V5). tripsDefaultLimit bounds the trips list.
const (
	routeDefaultLimit = 500
	routeMaxLimit     = 2000
	tripsDefaultLimit = 100
	tripsMaxLimit     = 500
)

// VehicleLocation serves GET /vehicles/{id}/location: the latest accepted position
// for the tenant's vehicle, read from read_model.vehicle_latest_location ONLY
// (BFF-01 — never the gateway write-path). The read runs under
// WithTenant(TenantFromContext): the query carries no explicit tenant filter, so
// FORCE RLS is the sole gate — a cross-tenant vehicle id returns 404 because the
// policy hides the row (T-04-05). 404 when no location exists for the vehicle.
func (h *HandlerConfig) VehicleLocation(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := TenantFromContext(r.Context())
	if !ok {
		forbidden(w)
		return
	}
	vehicleID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid vehicle id"})
		return
	}

	var loc sqlc.ReadModelVehicleLatestLocation
	var notFound bool
	rerr := sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
		row, qerr := sqlc.New(tx).GetVehicleLatestLocation(r.Context(), pgUUID(vehicleID))
		if errors.Is(qerr, pgx.ErrNoRows) {
			notFound = true
			return nil
		}
		if qerr != nil {
			return qerr
		}
		loc = row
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
	writeJSON(w, http.StatusOK, loc)
}

// VehicleLocations serves GET /vehicles/locations: the latest accepted position
// for EVERY vehicle of the caller's tenant, read from
// read_model.vehicle_latest_location ONLY (BFF-01 — never the gateway write-path),
// in one tenant-scoped call. This batch read backs the customer portal's initial
// live-map render and the polling fallback (PORTAL-02). The read runs under
// WithTenant(TenantFromContext): the query carries NO explicit tenant filter, so
// FORCE RLS is the sole gate — a tenant sees only its own rows, never another's
// (T-09-01). An empty result serializes as `[]`, never `null`.
func (h *HandlerConfig) VehicleLocations(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := TenantFromContext(r.Context())
	if !ok {
		forbidden(w)
		return
	}

	var locations []sqlc.ReadModelVehicleLatestLocation
	rerr := sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
		rows, qerr := sqlc.New(tx).ListVehicleLatestLocations(r.Context())
		if qerr != nil {
			return qerr
		}
		locations = rows
		return nil
	})
	if rerr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	if locations == nil {
		locations = []sqlc.ReadModelVehicleLatestLocation{}
	}
	writeJSON(w, http.StatusOK, locations)
}

// RouteHistory serves GET /vehicles/{id}/route?after=<rfc3339>&limit=<n>: route
// points after the cursor, ordered by received_at, bounded by limit (TRK-06).
// Cursor pagination keys on received_at (the ordering key); an absent cursor reads
// from epoch. Reads read_model.route_point ONLY, under WithTenant (RLS scopes it).
func (h *HandlerConfig) RouteHistory(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := TenantFromContext(r.Context())
	if !ok {
		forbidden(w)
		return
	}
	vehicleID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid vehicle id"})
		return
	}

	after := time.Time{} // epoch default → all points
	if raw := r.URL.Query().Get("after"); raw != "" {
		parsed, perr := time.Parse(time.RFC3339, raw)
		if perr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid after cursor (want RFC3339)"})
			return
		}
		after = parsed
	}
	limit := parseLimit(r, routeDefaultLimit, routeMaxLimit)

	var points []sqlc.ReadModelRoutePoint
	rerr := sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
		rows, qerr := sqlc.New(tx).ListRoutePointsAfter(r.Context(), sqlc.ListRoutePointsAfterParams{
			VehicleID: pgUUID(vehicleID),
			After:     pgtype.Timestamptz{Time: after, Valid: true},
			RowLimit:  limit,
		})
		if qerr != nil {
			return qerr
		}
		points = rows
		return nil
	})
	if rerr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	if points == nil {
		points = []sqlc.ReadModelRoutePoint{}
	}
	writeJSON(w, http.StatusOK, points)
}

// VehicleTrips serves GET /vehicles/{id}/trips?limit=<n>: the vehicle's trips,
// most-recent-first, bounded by limit (TRK-06). Reads read_model.trip ONLY, under
// WithTenant (RLS scopes it — a cross-tenant id yields an empty list).
func (h *HandlerConfig) VehicleTrips(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := TenantFromContext(r.Context())
	if !ok {
		forbidden(w)
		return
	}
	vehicleID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid vehicle id"})
		return
	}
	limit := parseLimit(r, tripsDefaultLimit, tripsMaxLimit)

	var trips []sqlc.ReadModelTrip
	rerr := sharedconfig.WithTenant(r.Context(), h.Pool, tenantID, func(tx pgx.Tx) error {
		rows, qerr := sqlc.New(tx).ListTripsForVehicle(r.Context(), sqlc.ListTripsForVehicleParams{
			VehicleID: pgUUID(vehicleID),
			RowLimit:  limit,
		})
		if qerr != nil {
			return qerr
		}
		trips = rows
		return nil
	})
	if rerr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	if trips == nil {
		trips = []sqlc.ReadModelTrip{}
	}
	writeJSON(w, http.StatusOK, trips)
}

// parseLimit reads the ?limit query param, clamping to [1, max] and defaulting to
// def when absent or unparseable. Keeps every list read bounded (V5 DoS guard).
func parseLimit(r *http.Request, def, max int32) int32 {
	raw := r.URL.Query().Get("limit")
	if raw == "" {
		return def
	}
	var n int
	for _, c := range raw {
		if c < '0' || c > '9' {
			return def
		}
		n = n*10 + int(c-'0')
		if n > int(max) {
			return max
		}
	}
	if n <= 0 {
		return def
	}
	return int32(n)
}

// pgUUID converts a google/uuid.UUID to a pgtype.UUID for sqlc params.
func pgUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}
