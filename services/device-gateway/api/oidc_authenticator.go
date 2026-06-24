package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// OIDCAuthenticator is the real IdP-backed Authenticator (the resolution of threat
// T-00-09): it verifies a Bearer access token against the IdP JWKS (signature + iss
// + aud + exp via go-oidc) BEFORE reading any claim, then derives the calling tenant
// SOLELY from the IdP-minted resource-owner org claim via the authoritative
// gateway.idp_org_map binding (a miss fails closed → ok=false → downstream 403). It
// drops in behind the FROZEN Authenticator interface (api/auth.go) with zero
// signature change, so the tenant-context, role-gate, and per-tenant-tx middleware
// are all untouched.
//
// All cryptography is the go-oidc library's job; the only authored policy is the
// org→tenant lookup and the role flattening (mapRole). The Authorization header /
// bearer token is NEVER logged (Security Domain V8 — mirrors the DSN-redaction
// discipline the BFF mains already follow).
type OIDCAuthenticator struct {
	verifier *oidc.IDTokenVerifier
	pool     *pgxpool.Pool
	log      *slog.Logger
}

// NewOIDCAuthenticator builds an OIDCAuthenticator from a constructed verifier (the
// caller — Plan 03's buildAuthenticator — does the oidc.NewProvider discovery and
// provider.Verifier(&oidc.Config{ClientID: OIDC_AUDIENCE}) so aud is enforced), the
// shared pool (gateway-schema lookups, no RLS — D-09), and a base logger.
func NewOIDCAuthenticator(verifier *oidc.IDTokenVerifier, pool *pgxpool.Pool, log *slog.Logger) *OIDCAuthenticator {
	return &OIDCAuthenticator{verifier: verifier, pool: pool, log: log}
}

// Authenticate verifies the Bearer token then maps it to (tenant_id, role). The
// ordering is load-bearing (RESEARCH Pattern 2): the signature/iss/aud/exp are
// verified by go-oidc BEFORE any claim is read — a forged or expired token never
// reaches the claim decode or the DB. It returns (uuid.Nil, "", false) on: a
// missing/empty Bearer, a verify failure, a claim-decode failure, AND an unmapped
// org (fail closed). The single ok bool collapses 401/403 into "tenant-less → 403"
// downstream, which is sufficient for AUTH-03/04 and keeps the frozen interface.
func (a *OIDCAuthenticator) Authenticate(r *http.Request) (uuid.UUID, string, bool) {
	raw := bearerToken(r.Header.Get("Authorization"))
	if raw == "" {
		return uuid.Nil, "", false
	}

	// (1) Verify enforces RS256 sig via the JWKS key set + iss + aud + exp. This
	// MUST happen before any claim is read — the request path NEVER parses an
	// unverified credential (no unverified parse, no manual decode-before-verify).
	idToken, err := a.verifier.Verify(r.Context(), raw)
	if err != nil {
		// Log the error CLASS only at debug — never the credential value (V8).
		a.logf().Debug("oidc verify rejected credential", "err_class", "verify")
		return uuid.Nil, "", false
	}

	// (2) ONLY NOW decode the verified claims. The resource-owner org claim is the
	// authoritative tenant input; the project-roles claim is Zitadel's nested
	// map[role]map[orgID]orgName shape (Pitfall 6 — keys are role names).
	var claims struct {
		Sub             string                       `json:"sub"`
		ResourceOwnerID string                       `json:"urn:zitadel:iam:user:resourceowner:id"`
		ProjectRoles    map[string]map[string]string `json:"urn:zitadel:iam:org:project:roles"`
	}
	if err := idToken.Claims(&claims); err != nil {
		a.logf().Debug("oidc claim decode failed", "err_class", "claims")
		return uuid.Nil, "", false
	}

	// (3) tenant comes ONLY from the signed resource-owner org claim → idp_org_map.
	// An unmapped (but validly-signed) org fails closed (threat T-06-05).
	tenantID, ok := a.lookupTenant(r.Context(), claims.ResourceOwnerID)
	if !ok {
		a.logf().Info("oidc org has no idp_org_map row — failing closed")
		return uuid.Nil, "", false
	}

	// (4) flatten the project-roles claim to one canonical heitsi role.
	role := mapRole(claims.ProjectRoles)

	// (5) best-effort JIT provisioning keyed on sub. A provisioning error must NOT
	// fail the request (it would 500 a read) — log and continue. The persistence
	// runs on a detached, time-bounded context (WR-05): a client disconnect between
	// verify and the upsert must not cancel the write mid-flight (the "best-effort"
	// intent), and a slow gateway DB must not stall the request indefinitely.
	jitCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	a.jitProvision(jitCtx, claims.Sub, tenantID, role)

	return tenantID, role, true
}

// lookupTenant resolves the IdP-minted org id to a heitsi tenant_id via the
// authoritative gateway.idp_org_map binding. It runs on the gateway schema, which
// has NO RLS (D-09), so it uses sqlc.New(a.pool) directly with no per-tenant tx
// wrapper — the org id is the lookup INPUT and tenant_id the OUTPUT (the audited
// non-tenant-scoped
// exception). A zero-row result (pgx.ErrNoRows) is the fail-closed signal.
func (a *OIDCAuthenticator) lookupTenant(ctx context.Context, idpOrgID string) (uuid.UUID, bool) {
	if idpOrgID == "" || a.pool == nil {
		// An empty org claim or a misconfigured (nil) pool fails closed rather than
		// panicking — a valid token must never resolve a tenant without a real lookup.
		return uuid.Nil, false
	}
	row, err := sqlc.New(a.pool).GetTenantByIdpOrg(ctx, idpOrgID)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			a.logf().Error("idp_org_map lookup failed", "err_class", "db")
		}
		return uuid.Nil, false
	}
	if !row.Valid {
		return uuid.Nil, false
	}
	return uuid.UUID(row.Bytes), true
}

// jitProvision idempotently upserts a gateway.users row keyed on the IdP sub
// (threat T-06-03). The id is a Go-minted UUIDv7 (D-06). email is NOT NULL in 00005
// and carries a UNIQUE (tenant_id, email) constraint, so the fallback MUST NOT be
// the raw sub: a real human email or a dev row that happens to equal the incoming
// sub would collide on (tenant_id, email) — a conflict the ON CONFLICT (idp_sub)
// clause does not cover, so the INSERT would error and provisioning would silently
// never succeed (WR-02). Deriving a synthetic, namespaced address (sub@idp.local)
// keeps the value distinct from any claim-sourced email and unique per sub, so the
// only conflict that can fire is the intended idp_sub one. A claim-sourced verified
// email remains a later refinement. Errors are escalated (not swallowed silently)
// with a non-secret correlation hint — a truncated SHA-256 of the sub, never the
// sub or token itself (V8 / IN-02) — so the failure mode is diagnosable in prod.
//
// The upsert runs INSIDE sharedconfig.WithTenant(tenantID): Phase 7 (migration
// 00021) enables FORCE ROW LEVEL SECURITY with a WITH CHECK policy on
// gateway.users, so the INSERT/UPDATE only lands when app.tenant_id matches the
// row's tenant_id. tenantID is already resolved from gateway.idp_org_map (the
// audited tenant-resolution INPUT lookup, which stays unwrapped) before this call,
// so passing it to WithTenant sets app.tenant_id transaction-locally and the
// WITH CHECK admits the JIT row (RESEARCH Pitfall 1 / A1 — the prerequisite that
// makes gateway.users RLS safe without breaking Phase-6 OIDC login). A WithTenant
// error (begin/set_config/commit) folds into the same best-effort Warn-and-continue
// branch as an upsert error. Runs on the detached/bounded context the caller
// supplies (WR-05).
func (a *OIDCAuthenticator) jitProvision(ctx context.Context, sub string, tenantID uuid.UUID, role string) {
	if sub == "" || role == "" || a.pool == nil {
		// No usable identity/role to persist (or no pool configured) — the request
		// still proceeds; the role (possibly "") is gated by RequireRole downstream.
		return
	}
	id, err := uuid.NewV7()
	if err != nil {
		a.logf().Error("jit provision: uuid mint failed", "err_class", "uuid")
		return
	}
	if err := sharedconfig.WithTenant(ctx, a.pool, tenantID, func(tx pgx.Tx) error {
		return sqlc.New(tx).UpsertUserBySub(ctx, sqlc.UpsertUserBySubParams{
			ID:       pgtype.UUID{Bytes: id, Valid: true},
			TenantID: pgtype.UUID{Bytes: tenantID, Valid: true},
			// Synthetic, sub-unique fallback that cannot collide with a real claim email
			// on UNIQUE (tenant_id, email) (WR-02). Claim-sourced email is a later refinement.
			Email:  sub + "@idp.local",
			Role:   role,
			IdpSub: &sub,
		})
	}); err != nil {
		// Escalate to Warn (was a silently-swallowed Error) with a non-secret
		// correlation hint so a persistently-failing JIT path is visible in prod
		// (WR-02 / IN-02). subHash is a truncated SHA-256 — never the sub or token.
		a.logf().Warn("jit provision upsert failed (request continues)",
			"err_class", "db",
			"sub_hash", subHash(sub),
			"tenant_id", tenantID.String(),
		)
	}
}

// subHash returns a short, non-reversible correlation tag for an IdP sub: the first
// 8 bytes of its SHA-256, hex-encoded. It lets operators correlate a repeatedly
// failing JIT provision to ONE subject WITHOUT logging the sub itself (V8 / IN-02).
func subHash(sub string) string {
	sum := sha256.Sum256([]byte(sub))
	return hex.EncodeToString(sum[:8])
}

// mapRole flattens Zitadel's nested project-roles claim (map[roleName]map[orgID]orgName)
// to ONE canonical heitsi role by MOST-privileged-wins precedence
// tenant-admin > operator > viewer. This matches the routes.go privilege hierarchy:
// tenant-admin is the ONLY role admitted to the admin-only gates (/admin/ping,
// POST /devices/{id}/commands), while read routes admit tenant-admin AND operator.
// A user holding BOTH operator and tenant-admin must therefore resolve to
// tenant-admin, not be downgraded to operator and denied the admin routes.
//
// WR-04 — fail-closed exact match ONLY. mapRole matches solely the canonical heitsi
// role vocabulary (operator|tenant-admin|viewer, the AUTH-05 / 00019 set). It NO
// LONGER folds IdP synonyms like "admin"/"owner" into tenant-admin: a silent synonym
// elevation made privilege a function of IdP-side role naming, so a mis-provisioned or
// unrelated "admin"/"owner" project role would have promoted its holder to the
// highest-privilege heitsi role (the only one admitted to the command-write gate). Any
// role name outside the canonical set is ignored; if no canonical role is present the
// function returns "" so RequireRole denies (an empty role is not stashed in the
// request context — see TenantContext). To grant heitsi admin via the IdP, provision
// the exact "tenant-admin" project role — do not rely on a synonym.
func mapRole(projectRoles map[string]map[string]string) string {
	var sawAdmin, sawOperator, sawViewer bool
	for name := range projectRoles {
		switch name {
		case "tenant-admin":
			sawAdmin = true
		case "operator":
			sawOperator = true
		case "viewer":
			sawViewer = true
		}
	}
	// Highest privilege wins (fail-closed below: no match → "" → RequireRole denies).
	switch {
	case sawAdmin:
		return "tenant-admin"
	case sawOperator:
		return "operator"
	case sawViewer:
		return "viewer"
	}
	return ""
}

// bearerToken strips a case-insensitive "Bearer " prefix from an Authorization
// header value, returning the raw token or "" when the header is absent or not a
// Bearer credential. The token value is returned, never logged by callers (V8).
func bearerToken(header string) string {
	const prefix = "bearer "
	if len(header) < len(prefix) {
		return ""
	}
	if !strings.EqualFold(header[:len(prefix)], prefix) {
		return ""
	}
	return strings.TrimSpace(header[len(prefix):])
}

// logf returns a non-nil logger: the configured one, or a discarding default so the
// authenticator never panics on a nil logger. Callers pass only error classes —
// never the credential value — as slog args (V8).
func (a *OIDCAuthenticator) logf() *slog.Logger {
	if a.log != nil {
		return a.log
	}
	return slog.Default()
}
