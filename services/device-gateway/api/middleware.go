package api

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/google/uuid"
	sharedlogger "github.com/heitsi/heitsi/packages/shared-logger"
)

// tenantHeader is the inbound header carrying the tenant identifier in Phase 0.
// It is a wiring SEAM only: in Phase 0 the tenant_id is taken from this request
// header (or a stubbed claim), NOT from a validated OIDC token. Real claim→tenant
// validation arrives in Phase 5 (threat T-00-09, accepted for Phase 0). The seam
// must NOT be treated as authenticated until then — documented in the README.
const tenantHeader = "X-Tenant-ID"

// roleHeader is the inbound header carrying the caller's role in Phase 0. Same
// caveat as tenantHeader: a seam, not an authenticated claim. RequireRole gates
// on it (TEN-03) so the access-control wiring is proven, but trust is deferred
// to Phase 5.
const roleHeader = "X-Role"

// Unexported context-key types avoid collisions with other packages' context
// values (RESEARCH Pattern 7 / PATTERNS "Context-key typing").
type (
	tenantKey struct{}
	roleKey   struct{}
)

// TenantFromContext returns the tenant_id resolved by the tenant-context
// middleware, and false when no tenant context is present (so a downstream
// handler can detect absence rather than silently acting tenant-less).
func TenantFromContext(ctx context.Context) (uuid.UUID, bool) {
	if ctx == nil {
		return uuid.Nil, false
	}
	id, ok := ctx.Value(tenantKey{}).(uuid.UUID)
	return id, ok
}

// RoleFromContext returns the caller's role resolved into the context, and false
// when no role is present.
func RoleFromContext(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	role, ok := ctx.Value(roleKey{}).(string)
	return role, ok
}

// correlationMiddleware adapts the shared correlation-ID middleware (OBS-02). It
// is wrapped here so routes.go depends only on the api package's mount helpers;
// the implementation lives once in packages/shared-logger so every service
// reuses it (reads/generates X-Correlation-ID, stashes a request-scoped logger).
func correlationMiddleware(base *slog.Logger) func(http.Handler) http.Handler {
	return sharedlogger.CorrelationID(base)
}

// TenantContext resolves the tenant_id + role into the request context by
// delegating to the configured Authenticator (BFF-02). The header-reading body
// that lived here in Phase 0 now lives in HeaderAuthenticator.Authenticate
// (api/auth.go); TenantContext is otherwise unchanged — a malformed/absent
// identity simply yields no tenant context (TenantFromContext → false), letting
// downstream handlers decide, and it performs NO authentication of its own (the
// seam's trust is the Authenticator's concern; today's HeaderAuthenticator is an
// unauthenticated dev seam — threat T-00-09, accepted until an OIDCAuthenticator
// is wired). Returning a func(http.Handler) http.Handler keeps it a drop-in Chi
// middleware that closes over the chosen Authenticator.
func TenantContext(auth Authenticator) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()
			if id, role, ok := auth.Authenticate(r); ok {
				ctx = context.WithValue(ctx, tenantKey{}, id)
				// The role seam is resolved alongside the tenant so RequireRole
				// has a role to gate on; an empty role is not stashed so
				// RoleFromContext reports absence (RequireRole then denies),
				// preserving the pre-refactor behavior exactly.
				if role != "" {
					ctx = context.WithValue(ctx, roleKey{}, role)
				}
			}
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// RequireRole returns Chi-compatible middleware that admits a request only when
// the role resolved into its context is one of the allowed roles (TEN-03). It
// denies with 403 when the role is absent or not in the set — the access-control
// gate within a tenant (threat T-00-08, V4). Role is tenant-scoped: it is only
// meaningful alongside a tenant context resolved by TenantContext.
func RequireRole(roles ...string) func(http.Handler) http.Handler {
	allowed := make(map[string]struct{}, len(roles))
	for _, role := range roles {
		allowed[role] = struct{}{}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			role, ok := RoleFromContext(r.Context())
			if !ok {
				forbidden(w)
				return
			}
			if _, allow := allowed[role]; !allow {
				forbidden(w)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// forbidden writes a generic 403 JSON body. It deliberately leaks nothing about
// why access was denied (role name, tenant) beyond the status.
func forbidden(w http.ResponseWriter) {
	writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
}
