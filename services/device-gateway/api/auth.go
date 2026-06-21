package api

import (
	"net/http"

	"github.com/google/uuid"
)

// Authenticator resolves the calling tenant + role from a request. It is the
// pluggable seam that the tenant-context middleware delegates to (BFF-02): today
// HeaderAuthenticator wraps the X-Tenant-ID/X-Role header seam, and a future
// OIDCAuthenticator (coreos/go-oidc + golang-jwt, per CLAUDE.md) implements the
// SAME interface so it drops in WITHOUT touching TenantContext, RequireRole, or
// any handler. Wiring a concrete IdP is DEFERRED (threat T-00-09 stays accepted
// until then — this interface is the conscious resolution of the standing
// Phase-5 OIDC concern as a seam, not a wired verifier).
//
// Authenticate returns ok=false when no usable identity is present (absent or
// malformed credentials); the middleware then leaves the request tenant-less, so
// a downstream handler / RequireRole can detect absence rather than silently act.
type Authenticator interface {
	Authenticate(r *http.Request) (tenantID uuid.UUID, role string, ok bool)
}

// HeaderAuthenticator is the Phase-0 header seam expressed as an Authenticator:
// it reads the X-Tenant-ID/X-Role request headers (the tenantHeader/roleHeader
// consts). It performs NO authentication — the headers are an unauthenticated
// dev seam (threat T-00-09, accepted) — it merely resolves the values so the
// middleware can populate the request context exactly as before the refactor.
type HeaderAuthenticator struct{}

// Authenticate extracts (tenantID, role) from the X-Tenant-ID/X-Role headers.
//
// ok is true only when a well-formed tenant UUID is present: that matches the
// pre-refactor behavior where a malformed/absent X-Tenant-ID yielded no tenant
// context. The role is read alongside (best-effort) so RequireRole has something
// to gate on; an absent role simply produces the empty string (RequireRole then
// denies, since "" is in no allow-list).
func (HeaderAuthenticator) Authenticate(r *http.Request) (uuid.UUID, string, bool) {
	raw := r.Header.Get(tenantHeader)
	if raw == "" {
		return uuid.Nil, "", false
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, "", false
	}
	role := r.Header.Get(roleHeader)
	return id, role, true
}
