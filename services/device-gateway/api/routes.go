// Package api is the device-gateway HTTP transport layer. It follows the pakacha
// structural analog (D-11/D-12/D-13) on heitsi's locked stack: a HandlerConfig
// dependency struct is the single wiring seam, Handler(config) builds a Chi v5
// router and mounts handlers (methods on *HandlerConfig), and global middleware
// (correlation-ID first, then tenant-context) is mounted via r.Use.
//
// This is THE template every later service is cloned from: health/ready
// (OBS-01), correlation-ID logging (OBS-02), and thin role gating (TEN-03).
package api

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/heitsi/heitsi/services/device-gateway/live"
	"github.com/jackc/pgx/v5/pgxpool"
)

// HandlerConfig carries every dependency the API handlers need. It is the single
// assembly seam (D-12): main.go constructs one and passes it to Handler. Phase 0
// needs only the base logger + the pgxpool; later phases extend it with domain
// services (e.g. DeviceService *device.Service) without changing the wiring shape.
type HandlerConfig struct {
	// Logger is the base structured logger; the correlation-ID middleware derives
	// a request-scoped child logger from slog.Default(), so this field carries the
	// service-wide base used both for middleware setup and ad-hoc logging.
	Logger *slog.Logger
	// Pool is the pgxpool the /ready probe pings (OBS-01) and domain repositories
	// will share. It may be nil for handlers that never touch the DB (e.g. /health).
	Pool *pgxpool.Pool
	// RouteSet selects which route subset Handler mounts (BFF-01). Each BFF binary
	// passes its own value so the three cmd/{admin,customer,mobile}-bff processes
	// share THIS api read-model package yet expose only their slice — admin alone
	// mounts the command-write route; customer/mobile 404 it. The empty value is
	// RouteSetGateway, so the existing gateway HTTP server keeps today's full set
	// with no change.
	RouteSet RouteSet
	// Authenticator is the pluggable identity seam TenantContext delegates to
	// (BFF-02). A nil value defaults to HeaderAuthenticator{} so existing tests and
	// the dev header seam are unaffected; a cmd/*-bff main wires the real
	// OIDCAuthenticator here (06-02/06-03) WITHOUT any other change to the chain.
	Authenticator Authenticator
	// Hub is the in-process JetStream→SSE fan-out backing GET /events (SSE-01). It is
	// the FIRST NATS consumer in a BFF process — the customer-bff dials NATS and
	// wires it here, deliberately inverting the prior "BFFs never consume events"
	// invariant (BFF-01). A nil Hub means SSE is disabled for this binary (no NATS
	// configured): the Events handler reports 503 rather than nil-panicking, so every
	// non-SSE route is unaffected.
	Hub *live.Hub
}

// RouteSet names a per-binary route subset Handler mounts (BFF-01). It is the
// declarative selector that lets the three BFFs share the api package while each
// exposing only its surface, and keeps the gateway's full set unchanged (the
// zero value RouteSetGateway).
type RouteSet string

const (
	// RouteSetGateway is the device-gateway's full route set (the zero value, so an
	// unset RouteSet preserves the gateway HTTP server exactly).
	RouteSetGateway RouteSet = ""
	// RouteSetAdmin is the admin BFF: manage + the admin-only command-write route +
	// entitlement/subscription views (the ONLY set exposing POST /devices/{id}/commands).
	RouteSetAdmin RouteSet = "admin"
	// RouteSetCustomer is the customer BFF: their fleet's tracking/alerts/health +
	// entitlement views, read-only (no command-write).
	RouteSetCustomer RouteSet = "customer"
	// RouteSetMobile is the mobile BFF: a minimal read-only subset (live location +
	// alert feed). No command-write.
	RouteSetMobile RouteSet = "mobile"
)

// Handler builds the device-gateway HTTP handler: a Chi router with the health
// and ready routes mounted (OBS-01). The global middleware chain (correlation-ID
// first, then tenant-context) and the role-gated route group are layered on in
// the middleware wiring (api/middleware.go), keeping this the single mount seam.
func Handler(config *HandlerConfig) http.Handler {
	r := chi.NewRouter()
	mountGlobalMiddleware(r, config)

	// health/ready are mounted for EVERY set (OBS-01) — gateway and all BFFs.
	r.Get("/health", config.Health)
	r.Get("/ready", config.Ready)

	// Handler switches on config.RouteSet so each binary mounts ONLY its subset
	// (BFF-01). The gateway (zero value RouteSetGateway) keeps today's full set
	// unchanged; each BFF mounts a read-model-only slice — admin alone gets the
	// command-write route.
	switch config.RouteSet {
	case RouteSetAdmin:
		mountAdminRoutes(r, config)
	case RouteSetCustomer:
		mountCustomerRoutes(r, config)
	case RouteSetMobile:
		mountMobileRoutes(r, config)
	default: // RouteSetGateway — the device-gateway's existing full set.
		mountProtectedRoutes(r)
		mountTrackingRoutes(r, config)
		mountAlertRoutes(r, config)
		mountDeviceHealthRoutes(r, config)
		mountCommandRoutes(r, config)
		mountSubscriptionRoutes(r, config)
	}
	return r
}

// mountAdminRoutes wires the admin BFF surface (BFF-01): the manage probe, the
// ADMIN-only command-write route (POST /devices/{id}/commands — 05-01), the
// entitlement view (GET /entitlements — 05-02), plus the fleet read models
// (tracking/alerts/device-health). admin is the ONLY route set that exposes the
// command-write route; customer and mobile MUST 404 it (proven by TestRouteSetMounts).
// Every group is RequireRole-gated and every read goes through WithTenant + FORCE
// RLS via the reused read-model handlers — no gateway.* reads beyond the existing
// admin-only command WRITE (gateway.device_command, tenant-scoped, D-09).
func mountAdminRoutes(r chi.Router, config *HandlerConfig) {
	mountProtectedRoutes(r)
	mountTrackingRoutes(r, config)
	mountAlertRoutes(r, config)
	mountDeviceHealthRoutes(r, config)
	mountSubscriptionRoutes(r, config)
	mountCommandRoutes(r, config)    // admin-only command WRITE — admin set ONLY.
	mountAdminWriteRoutes(r, config) // entity CRUD write API — admin set ONLY (Phase 7).
	mountAdminReadRoutes(r, config)  // entity list+detail READ API — admin set ONLY (Phase 8).
}

// mountAdminReadRoutes wires the role-gated entity list+detail READ API (ADMIN-02/03/05)
// onto the admin BFF ONLY — it is called from mountAdminRoutes alone, so the
// customer/mobile binaries never mount it and 404 every /admin read (threat T-08-03,
// proven by TestAdminReadRoutesNotOnCustomerSet). A single RequireRole("operator",
// "tenant-admin") group gates all ten GETs; viewer is in neither role so it is forbidden.
// Unlike the BFF read-model routes, these reads hit gateway.* SOURCE tables which have NO
// RLS on the tenancy roots — so the SOLE isolation is the explicit tenant_id-leading SELECT
// predicate inside each handler (threat T-08-01), with resolveTargetTenant gating the
// operator cross-tenant override (threat T-08-02). The handlers, not the route gate,
// enforce tenant scoping.
func mountAdminReadRoutes(r chi.Router, config *HandlerConfig) {
	r.Group(func(r chi.Router) {
		r.Use(RequireRole("operator", "tenant-admin"))
		r.Get("/admin/customers", config.ListCustomers)
		r.Get("/admin/customers/{id}", config.GetCustomer)
		r.Get("/admin/fleets", config.ListFleets)
		r.Get("/admin/fleets/{id}", config.GetFleet)
		r.Get("/admin/vehicles", config.ListVehicles)
		r.Get("/admin/vehicles/{id}", config.GetVehicle)
		r.Get("/admin/devices", config.ListDevices)
		r.Get("/admin/devices/{id}", config.GetDevice)
		r.Get("/admin/users", config.ListUsers)
		r.Get("/admin/users/{id}", config.GetUser)
	})
}

// mountAdminWriteRoutes wires the role-gated entity-CRUD write API (MGMT-01..04/06)
// onto the admin BFF ONLY — customer/mobile sets never call it, so those binaries
// 404 every /admin write (threat T-07-15). Two RequireRole groups encode the access
// policy: an OPERATOR-ONLY group for tenancy-root + cross-tenant operations (create
// customers, register/deactivate devices) and an OPERATOR-OR-TENANT-ADMIN group for
// the in-tenant estate (fleets, vehicles, device bind/unbind, users). viewer is in
// neither group, so it is forbidden on every write (T-07-11). The operator
// cross-tenant override itself is enforced inside each handler by resolveTargetTenant
// (T-07-10); the route gate is the coarse role boundary. Subscription assignment
// (POST /admin/subscriptions, MGMT-05) is operator-only and writes the gateway source
// table + a CDC outbox row in one tx (Plan 04).
func mountAdminWriteRoutes(r chi.Router, config *HandlerConfig) {
	// Operator-only: tenancy roots (customers) + globally-scoped device lifecycle.
	r.Group(func(r chi.Router) {
		r.Use(RequireRole("operator"))
		r.Post("/admin/customers", config.CreateCustomer)
		r.Patch("/admin/customers/{id}", config.UpdateCustomer)
		r.Post("/admin/customers/{id}/deactivate", config.DeactivateCustomer)
		r.Post("/admin/devices", config.RegisterDevice)
		r.Post("/admin/devices/{id}/deactivate", config.DeactivateDevice)
		// Subscription assignment (MGMT-05): operator-only. Writes the gateway source
		// table + a telemetry.subscription.assigned outbox row in one tx; a tenant-admin
		// is forbidden here (T-07-18). CDC projects the change to the read model.
		r.Post("/admin/subscriptions", config.AssignSubscription)
	})
	// Operator OR tenant-admin: the in-tenant estate. A tenant-admin is pinned to its
	// own tenant by resolveTargetTenant; an operator may target a foreign tenant.
	r.Group(func(r chi.Router) {
		r.Use(RequireRole("operator", "tenant-admin"))
		r.Post("/admin/fleets", config.CreateFleet)
		r.Patch("/admin/fleets/{id}", config.UpdateFleet)
		r.Post("/admin/vehicles", config.CreateVehicle)
		r.Patch("/admin/vehicles/{id}", config.UpdateVehicle)
		r.Post("/admin/devices/{id}/bind", config.BindDevice)
		r.Post("/admin/devices/{id}/unbind", config.UnbindDevice)
		r.Post("/admin/users", config.CreateUser)
		r.Patch("/admin/users/{id}", config.UpdateUserRole)
	})
}

// mountCustomerRoutes wires the customer BFF surface (BFF-01): their fleet's
// tracking, alerts, device-health, and entitlement views — read models ONLY,
// read-only (no command-write). Each group is RequireRole("tenant-admin","operator")
// and reads under WithTenant + FORCE RLS via the reused read-model handlers.
func mountCustomerRoutes(r chi.Router, config *HandlerConfig) {
	// The batch latest-locations read (PORTAL-02) is mounted HERE — in a
	// customer-ONLY group reached only from RouteSetCustomer — and NOT in the shared
	// mountTrackingRoutes, which mountAdminRoutes and the RouteSetGateway default also
	// call; registering it there would over-mount it on admin + gateway (threat
	// T-09-02). It is registered BEFORE the mountTrackingRoutes call below so chi sees
	// the static `/vehicles/locations` pattern ahead of the `/vehicles/{id}/...` param
	// patterns and resolves the static segment first (static-vs-param precedence,
	// threat T-09-03) — a leaked `{id}=locations` parse would mis-handle the request.
	r.Group(func(r chi.Router) {
		r.Use(RequireRole("tenant-admin", "operator"))
		r.Get("/vehicles/locations", config.VehicleLocations)
		// GET /events is the live-update SSE stream (SSE-01), mounted HERE — customer
		// set ONLY — so admin/gateway/mobile 404 it (threat T-09-08). It is the FIRST
		// NATS-backed route in a BFF: the hub fans out only the verified-token tenant's
		// position/alarm deltas to the connection (tenant isolation, T-09-04/05).
		r.Get("/events", config.Events)
	})
	mountTrackingRoutes(r, config)
	mountAlertRoutes(r, config)
	mountDeviceHealthRoutes(r, config)
	mountSubscriptionRoutes(r, config)
}

// mountMobileRoutes wires the mobile BFF surface (BFF-01): the minimal read-only
// subset — live location (GET /vehicles/{id}/location) + the alert feed
// (GET /alerts). It mounts a tight RequireRole group rather than the full
// tracking/alert groups so the mobile binary exposes only these two read-model
// endpoints (no route/trips, no command-write). Both reads go through WithTenant
// + FORCE RLS via the reused read-model handlers.
func mountMobileRoutes(r chi.Router, config *HandlerConfig) {
	r.Group(func(r chi.Router) {
		// tenant-admin and operator may read on mobile; the gate proves access-control
		// wiring (TEN-03), trust deferred to the Authenticator seam (05-04).
		r.Use(RequireRole("tenant-admin", "operator"))
		r.Get("/vehicles/{id}/location", config.VehicleLocation)
		r.Get("/alerts", config.ListAlerts)
	})
}

// healthRouter builds a minimal Chi router exposing only /health and /ready.
// It exists so the health/ready contract (OBS-01) can be exercised in isolation
// without the correlation-ID / tenant-context / role middleware chain that the
// full Handler wires. Used by health_test.go.
func healthRouter(config *HandlerConfig) http.Handler {
	r := chi.NewRouter()
	r.Get("/health", config.Health)
	r.Get("/ready", config.Ready)
	return r
}

// mountGlobalMiddleware mounts the service-wide middleware chain in order. Phase
// 0 wires correlation-ID (OBS-02) first, then tenant-context; see api/middleware.go.
func mountGlobalMiddleware(r chi.Router, config *HandlerConfig) {
	r.Use(correlationMiddleware(config.Logger))
	// TenantContext now delegates identity resolution to an Authenticator
	// (BFF-02). It resolves config.Authenticator, defaulting to the unauthenticated
	// HeaderAuthenticator dev seam (the X-Tenant-ID/X-Role headers) when nil so
	// existing tests/dev are unaffected; a cmd/*-bff wires the real OIDCAuthenticator
	// (06-02/06-03), which drops in here with no other change to the chain.
	auth := config.Authenticator
	if auth == nil {
		auth = HeaderAuthenticator{}
	}
	r.Use(TenantContext(auth))
}

// mountProtectedRoutes wires the role-gated route group. It establishes the
// RequireRole wiring (TEN-03) plus a probe route so the gate is exercised by
// tests; real business routes arrive in later phases following this shape.
func mountProtectedRoutes(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(RequireRole("tenant-admin"))
		r.Get("/admin/ping", func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, map[string]string{"status": "admin-ok"})
		})
	})
}

// mountTrackingRoutes wires the read-only Tracking read APIs (TRK-06) behind a
// role gate, mirroring mountProtectedRoutes. The three endpoints serve read-model
// tables ONLY (vehicle_latest_location / route_point / trip) under WithTenant —
// FORCE RLS scopes every read to the asserted tenant (BFF-01 / T-04-05). Mounted
// for both the gateway HTTP server and the dedicated cmd/bff read binary.
func mountTrackingRoutes(r chi.Router, config *HandlerConfig) {
	r.Group(func(r chi.Router) {
		// tenant-admin and operator may read tracking; the gate proves access-control
		// wiring (TEN-03). Trust in the role/tenant seam is deferred to Phase 5.
		r.Use(RequireRole("tenant-admin", "operator"))
		r.Get("/vehicles/{id}/location", config.VehicleLocation)
		r.Get("/vehicles/{id}/route", config.RouteHistory)
		r.Get("/vehicles/{id}/trips", config.VehicleTrips)
	})
}

// mountAlertRoutes wires the Alert lifecycle read APIs (ALR-07) behind a role gate,
// mirroring mountTrackingRoutes. GET /alerts lists the tenant's alerts (read-model
// only); POST /alerts/{id}/ack acknowledges the caller's own 'new' alert — a WRITE
// that STILL goes through WithTenant, so RLS WITH CHECK admits only the caller
// tenant's alert (a cross-tenant id → 404). Both are served by cmd/bff (read-model +
// tenant-scoped lifecycle write; no gateway-table access).
func mountAlertRoutes(r chi.Router, config *HandlerConfig) {
	r.Group(func(r chi.Router) {
		// tenant-admin and operator may list + acknowledge alerts; the gate proves the
		// access-control wiring (TEN-03), trust deferred to Phase 5.
		r.Use(RequireRole("tenant-admin", "operator"))
		r.Get("/alerts", config.ListAlerts)
		r.Post("/alerts/{id}/ack", config.AcknowledgeAlert)
	})
}

// mountDeviceHealthRoutes wires the Device-Health read API (DH-02) behind a role gate,
// mirroring mountTrackingRoutes. GET /devices/{id}/health serves the latest per-device
// snapshot from read_model.device_health ONLY (BFF-01) under WithTenant — FORCE RLS
// scopes every read to the asserted tenant (a cross-tenant device id → 404). The route
// path /devices/{id}/health is distinct from the service liveness /health, and the
// handler method is DeviceHealth (not Health) so there is no collision. Served by cmd/bff
// (read-model only; no gateway-table access).
func mountDeviceHealthRoutes(r chi.Router, config *HandlerConfig) {
	r.Group(func(r chi.Router) {
		// tenant-admin and operator may read device health; the gate proves the access-control
		// wiring (TEN-03), trust deferred to Phase 5.
		r.Use(RequireRole("tenant-admin", "operator"))
		r.Get("/devices/{id}/health", config.DeviceHealth)
	})
}

// mountCommandRoutes wires the outbound command-write API (CMD-01) behind an
// ADMIN-only role gate (V4/T-05-02 — only admins issue device commands). POST
// /devices/{id}/commands persists a device_command + its outbox row in one tx; the
// in-gateway dispatcher (CMD-02) then claims and dispatches it CDC-driven. This is a
// WRITE to gateway.device_command (tenant_id-scoped explicitly, D-09 — no RLS on
// gateway.*), distinct from the read-model BFF routes. Mounted on the gateway HTTP
// server and on the admin BFF (05-04).
func mountCommandRoutes(r chi.Router, config *HandlerConfig) {
	r.Group(func(r chi.Router) {
		r.Use(RequireRole("tenant-admin"))
		r.Post("/devices/{id}/commands", config.CreateCommand)
	})
}

// mountSubscriptionRoutes wires the read-only entitlement-check API (SUB-04) behind a
// role gate, mirroring mountAlertRoutes. GET /entitlements returns the caller tenant's
// resolved feature entitlements + limits from read_model.tenant_subscription JOIN
// subscription_plan ONLY (BFF-01 — never the gateway write-path) under WithTenant —
// FORCE RLS scopes the read to the asserted tenant (T-05-07). This is the thin HTTP
// wrapper of the subscription shared lib (consumed in-module by Notifications 05-03 and
// the BFFs 05-04). Served by cmd/bff (read-model only; no gateway-table access).
func mountSubscriptionRoutes(r chi.Router, config *HandlerConfig) {
	r.Group(func(r chi.Router) {
		// tenant-admin and operator may read entitlements; the gate proves the access-control
		// wiring (TEN-03), trust deferred to the pluggable Authenticator (05-04).
		r.Use(RequireRole("tenant-admin", "operator"))
		r.Get("/entitlements", config.Entitlements)
	})
}

// writeJSON writes status + a JSON-encoded body with the correct content type.
// It is the local response helper for Phase 0; a shared-http envelope helper
// (StandardResponse) arrives when domain handlers do.
func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
