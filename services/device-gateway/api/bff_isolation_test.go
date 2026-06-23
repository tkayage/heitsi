package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// TestBFFTenantIsolation is the BFF gating proof (BFF-02 / threat T-05-15): a BFF
// read driven through the FULL route stack — TenantContext(HeaderAuthenticator) →
// RequireRole → a read-model handler under WithTenant — never returns another
// tenant's rows. Two tenants each own one read_model.vehicle_latest_location row;
// a request carrying tenant A's X-Tenant-ID/X-Role headers reads ONLY A's row,
// and the SAME vehicle id requested under tenant B's headers 404s (FORCE RLS
// hides it). The read pool connects as the non-owner heitsi_app role, so the test
// FAILS if RLS is not policing (Pitfall 4) — a pass without WithTenant is exactly
// the false-green this guards against.
func TestBFFTenantIsolation(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed BFF isolation test in -short mode")
	}
	ctx := context.Background()

	adminDSN, appDSN := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)

	// Owner pool seeds gateway reference rows (gateway has no RLS, D-09).
	adminPool, err := pgxpool.New(ctx, adminDSN)
	require.NoError(t, err)
	defer adminPool.Close()

	// Non-owner app pool drives the BFF Handler — FORCE RLS is genuinely exercised.
	appPool, err := pgxpool.New(ctx, appDSN)
	require.NoError(t, err)
	defer appPool.Close()

	tA := uuid.Must(uuid.NewV7())
	tB := uuid.Must(uuid.NewV7())
	vehA := seedBFFLocation(t, ctx, adminPool, appPool, tA, "MC105-BFF-ISO-A")
	vehB := seedBFFLocation(t, ctx, adminPool, appPool, tB, "MC105-BFF-ISO-B")
	_ = vehB

	// Build the mobile BFF Handler (it mounts GET /vehicles/{id}/location); the
	// full middleware chain (TenantContext → RequireRole) runs on every request.
	h := Handler(&HandlerConfig{
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Pool:     appPool,
		RouteSet: RouteSetMobile,
	})

	// get issues GET /vehicles/{id}/location as tenant `who` (admin role) and
	// returns the status + decoded body tenant_id (when 200).
	get := func(who, vehicle uuid.UUID) (int, uuid.UUID) {
		req := httptest.NewRequest(http.MethodGet, "/vehicles/"+vehicle.String()+"/location", nil)
		req.Header.Set(tenantHeader, who.String())
		req.Header.Set(roleHeader, "tenant-admin")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var body sqlc.ReadModelVehicleLatestLocation
		if rec.Code == http.StatusOK {
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			return rec.Code, uuid.UUID(body.TenantID.Bytes)
		}
		return rec.Code, uuid.Nil
	}

	// Positive: tenant A reads its own vehicle's location.
	codeA, ownerA := get(tA, vehA)
	require.Equal(t, http.StatusOK, codeA, "tenant A must read its own location row")
	require.Equal(t, tA, ownerA, "the returned row must belong to tenant A")

	// Negative (the core assertion): tenant B requests tenant A's vehicle id and
	// gets 404 — FORCE RLS hides the cross-tenant row through the BFF stack. A 200
	// here would mean RLS is NOT policing the BFF read.
	codeB, _ := get(tB, vehA)
	require.Equal(t, http.StatusNotFound, codeB, "tenant B must NOT read tenant A's row (RLS-hidden ⇒ 404)")
}

// TestBFFTenantIsolation_OIDC is the real-token isolation proof (AUTH-03 / threats
// T-06-04/05/06): the SAME two-tenant testcontainers scaffold, but driven through
// the OIDCAuthenticator with REAL minted tokens (Authorization: Bearer …, never the
// X-Tenant-ID/X-Role dev headers). Tenant A's token (carrying orgA, mapped via
// gateway.idp_org_map → tenant A) reads A's row (200); the SAME vehicle id under
// tenant B's orgB token is RLS-hidden (404); a validly-signed token whose org has
// NO idp_org_map row is tenant-less and fails closed (403/404). The read pool is the
// non-owner heitsi_app role, so FORCE RLS is genuinely exercised.
func TestBFFTenantIsolation_OIDC(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed BFF isolation test in -short mode")
	}
	ctx := context.Background()

	adminDSN, appDSN := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)

	adminPool, err := pgxpool.New(ctx, adminDSN)
	require.NoError(t, err)
	defer adminPool.Close()
	appPool, err := pgxpool.New(ctx, appDSN)
	require.NoError(t, err)
	defer appPool.Close()

	tA := uuid.Must(uuid.NewV7())
	tB := uuid.Must(uuid.NewV7())
	vehA := seedBFFLocation(t, ctx, adminPool, appPool, tA, "MC105-OIDC-ISO-A")
	_ = seedBFFLocation(t, ctx, adminPool, appPool, tB, "MC105-OIDC-ISO-B")

	// Seed the authoritative org->tenant bindings (owner pool, gateway schema, no RLS).
	const orgA, orgB = "org-A-oidc", "org-B-oidc"
	_, err = adminPool.Exec(ctx,
		"INSERT INTO gateway.idp_org_map (idp_org_id, tenant_id) VALUES ($1, $2), ($3, $4)",
		orgA, tA, orgB, tB)
	require.NoError(t, err)

	// Build the mobile BFF Handler behind the REAL OIDCAuthenticator + mock IdP.
	idp := newMockIDP(t)
	h := Handler(&HandlerConfig{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		Pool:          appPool,
		RouteSet:      RouteSetMobile,
		Authenticator: NewOIDCAuthenticator(idp.verifier(t), appPool, slog.New(slog.NewTextHandler(io.Discard, nil))),
	})

	// get issues GET /vehicles/{id}/location with a Bearer token for the given org.
	// The mobile route admits tenant-admin|operator, so the token carries operator.
	get := func(org string, vehicle uuid.UUID) (int, uuid.UUID) {
		token := idp.mintToken(t, mintOptions{
			sub:             "user-" + org,
			resourceOwnerID: org,
			projectRoles:    map[string]any{"operator": map[string]any{org: "Org"}},
		})
		req := httptest.NewRequest(http.MethodGet, "/vehicles/"+vehicle.String()+"/location", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var body sqlc.ReadModelVehicleLatestLocation
		if rec.Code == http.StatusOK {
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			return rec.Code, uuid.UUID(body.TenantID.Bytes)
		}
		return rec.Code, uuid.Nil
	}

	// Positive: tenant A's token reads its own vehicle's location.
	codeA, ownerA := get(orgA, vehA)
	require.Equal(t, http.StatusOK, codeA, "tenant A's token must read its own location row")
	require.Equal(t, tA, ownerA, "the returned row must belong to tenant A")

	// Negative (core): tenant B's token requests tenant A's vehicle id → 404 (RLS).
	codeB, _ := get(orgB, vehA)
	require.Equal(t, http.StatusNotFound, codeB, "tenant B's token must NOT read tenant A's row (RLS-hidden ⇒ 404)")

	// Fail-closed: a validly-signed token whose org has no idp_org_map row is
	// tenant-less → RequireRole/handler denies (403/404), never a cross-tenant read.
	codeUnmapped, _ := get("org-UNMAPPED", vehA)
	require.Contains(t, []int{http.StatusForbidden, http.StatusNotFound}, codeUnmapped,
		"an unmapped org must fail closed (tenant-less ⇒ 403/404), never read another tenant's row")
}

// seedBFFLocation creates a tenant + device (owner pool, gateway schema) and one
// read_model.vehicle_latest_location row under the tenant's WithTenant context
// (app pool, so the FORCE-RLS WITH CHECK admits it). Returns the vehicle id.
func seedBFFLocation(
	t *testing.T, ctx context.Context,
	adminPool, appPool *pgxpool.Pool,
	tenantID uuid.UUID, serial string,
) uuid.UUID {
	t.Helper()

	_, err := adminPool.Exec(ctx,
		"INSERT INTO gateway.tenants (id, name) VALUES ($1, $2)",
		tenantID, "tenant-"+tenantID.String())
	require.NoError(t, err)

	deviceID := uuid.Must(uuid.NewV7())
	_, err = adminPool.Exec(ctx,
		"INSERT INTO gateway.devices (id, tenant_id, serial) VALUES ($1, $2, $3)",
		deviceID, tenantID, serial)
	require.NoError(t, err)

	vehicleID := uuid.Must(uuid.NewV7())
	lat, lon := 1.23, 4.56
	err = sharedconfig.WithTenant(ctx, appPool, tenantID, func(tx pgx.Tx) error {
		_, ierr := sqlc.New(tx).InsertVehicleLocation(ctx, sqlc.InsertVehicleLocationParams{
			TenantID:  bffPgUUID(tenantID),
			VehicleID: bffPgUUID(vehicleID),
			DeviceID:  bffPgUUID(deviceID),
			Latitude:  &lat,
			Longitude: &lon,
		})
		return ierr
	})
	require.NoError(t, err)
	return vehicleID
}

func bffPgUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}

// TestReadModelOnly is the BFF-01 static guard (threat T-05-17): the BFF route +
// read-model handler source must reference no schema-qualified gateway.* reads —
// BFFs read read models ONLY. It greps the handler/route sources the BFFs mount
// for the literal "gateway." schema prefix, filtering OUT comment lines so the
// guard cannot self-invalidate on prose that merely names gateway.* (the comments
// above legitimately discuss the prohibition). Note: the gateway-only
// command_handler.go is intentionally excluded — the admin command WRITE targets
// gateway.device_command by design (D-09, the one tenant-scoped gateway write),
// which is not a read and not a BFF read-model concern.
func TestReadModelOnly(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok, "resolve caller for the api source dir")
	apiDir := filepath.Dir(thisFile)

	// The read-model handlers the BFF route subsets mount. command_handler.go is
	// excluded (it is the gateway-side admin WRITE, D-09 — not a BFF read).
	handlerFiles := []string{
		"tracking_handler.go",
		"alert_handler.go",
		"health_read_handler.go",
		"subscription_handler.go",
	}
	for _, f := range handlerFiles {
		path := filepath.Join(apiDir, f)
		data, rerr := os.ReadFile(path)
		require.NoError(t, rerr, "read %s", f)
		for i, line := range strings.Split(string(data), "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "//") || trimmed == "" {
				continue // skip comment/blank lines so prose can't self-invalidate
			}
			require.NotContains(t, line, "gateway.",
				"%s:%d references gateway.* — BFF handlers must read read_model.* only (BFF-01)", f, i+1)
		}
	}
}

// TestReadModelOnlyGrep is a belt-and-suspenders shell-grep mirror of the static
// guard above (the plan calls for a constrained grep over the BFF source). It runs
// `grep -n 'gateway\.' <files> | grep -v '^[^:]*:[0-9]*:\s*//'` and requires no
// non-comment match. Skipped if grep is unavailable.
func TestReadModelOnlyGrep(t *testing.T) {
	if _, err := exec.LookPath("grep"); err != nil {
		t.Skip("grep unavailable")
	}
	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok)
	apiDir := filepath.Dir(thisFile)

	args := []string{"-Hn", "gateway\\."}
	for _, f := range []string{"tracking_handler.go", "alert_handler.go", "health_read_handler.go", "subscription_handler.go"} {
		args = append(args, filepath.Join(apiDir, f))
	}
	out, _ := exec.Command("grep", args...).Output() // exit 1 (no match) ⇒ empty out, fine
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		// line is path:lineno:content — strip to content and skip comment matches.
		parts := strings.SplitN(line, ":", 3)
		if len(parts) == 3 && strings.HasPrefix(strings.TrimSpace(parts[2]), "//") {
			continue
		}
		t.Fatalf("non-comment gateway.* reference in BFF handler source: %s", line)
	}
}
