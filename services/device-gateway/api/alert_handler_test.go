package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// TestAlertReadAPIs proves GET /alerts is tenant-isolated under FORCE RLS (ALR-07,
// ROADMAP criterion #1 on the alert read side). Two tenants each seed their own
// alerts under their OWN WithTenant context; driving the handler via httptest with
// X-Tenant-ID/X-Role, tenant A sees ONLY its own alerts (RLS hides tenant B's). The
// handler carries no explicit tenant filter — FORCE RLS is the sole gate. All access
// is via the NON-OWNER heitsi_app pool so RLS is genuinely exercised.
func TestAlertReadAPIs(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed alert read-API test in -short mode")
	}
	ctx := context.Background()

	adminDSN, appDSN := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)

	appPool, err := pgxpool.New(ctx, appDSN)
	require.NoError(t, err)
	t.Cleanup(appPool.Close)

	tA := uuid.Must(uuid.NewV7())
	tB := uuid.Must(uuid.NewV7())
	seedAlert(t, ctx, appPool, tA, "overspeed")
	seedAlert(t, ctx, appPool, tA, "ignition")
	seedAlert(t, ctx, appPool, tB, "sos")

	router := Handler(&HandlerConfig{Pool: appPool})

	// Tenant A sees exactly its two alerts; none of tenant B's.
	respA := doJSON(t, router, tA, "/alerts")
	require.Equal(t, http.StatusOK, respA.code)
	var alertsA []sqlc.ReadModelAlert
	require.NoError(t, json.Unmarshal(respA.body, &alertsA))
	require.Len(t, alertsA, 2, "tenant A sees only its own two alerts (RLS)")
	for _, a := range alertsA {
		require.Equal(t, tA, uuid.UUID(a.TenantID.Bytes), "no cross-tenant alert leaks to A")
	}

	// Tenant B sees exactly its one alert.
	respB := doJSON(t, router, tB, "/alerts")
	require.Equal(t, http.StatusOK, respB.code)
	var alertsB []sqlc.ReadModelAlert
	require.NoError(t, json.Unmarshal(respB.body, &alertsB))
	require.Len(t, alertsB, 1, "tenant B sees only its own one alert (RLS)")
	require.Equal(t, "sos", alertsB[0].AlertType)

	// ?status= filter: only the 'new' alerts (all seeded as 'new').
	respFiltered := doJSON(t, router, tA, "/alerts?status=new")
	require.Equal(t, http.StatusOK, respFiltered.code)
	var filtered []sqlc.ReadModelAlert
	require.NoError(t, json.Unmarshal(respFiltered.body, &filtered))
	require.Len(t, filtered, 2)

	// No tenant context → forbidden.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/alerts", nil)
	req.Header.Set("X-Role", "tenant-admin")
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusForbidden, rec.Code, "no tenant context → forbidden")
}

// TestAlertAck proves POST /alerts/:id/ack (ALR-07 API, threat T-04-13): the caller
// acknowledges its OWN 'new' alert (200, status flips to 'acknowledged'); a second ack
// is a 409 no-op (already acknowledged); and acking TENANT B's alert id under tenant A
// returns 404 (RLS WITH CHECK hides the cross-tenant row) and leaves B's alert
// unchanged — the cross-tenant isolation assertion on the WRITE path.
func TestAlertAck(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed alert ack test in -short mode")
	}
	ctx := context.Background()

	adminDSN, appDSN := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)

	appPool, err := pgxpool.New(ctx, appDSN)
	require.NoError(t, err)
	t.Cleanup(appPool.Close)

	tA := uuid.Must(uuid.NewV7())
	tB := uuid.Must(uuid.NewV7())
	alertA := seedAlert(t, ctx, appPool, tA, "overspeed")
	alertB := seedAlert(t, ctx, appPool, tB, "sos")

	router := Handler(&HandlerConfig{Pool: appPool})

	// Tenant A acks its OWN 'new' alert → 200 + status 'acknowledged'.
	ack := doPost(t, router, tA, "/alerts/"+alertA.String()+"/ack")
	require.Equal(t, http.StatusOK, ack.code, "ack own 'new' alert → 200")
	var acked sqlc.ReadModelAlert
	require.NoError(t, json.Unmarshal(ack.body, &acked))
	require.Equal(t, "acknowledged", acked.Status, "status flipped to acknowledged")
	require.Equal(t, alertA, uuid.UUID(acked.ID.Bytes))

	// Re-ack the same alert → 409 (already acknowledged, idempotent no-op).
	reAck := doPost(t, router, tA, "/alerts/"+alertA.String()+"/ack")
	require.Equal(t, http.StatusConflict, reAck.code, "re-ack of a non-'new' alert → 409")

	// The CORE cross-tenant assertion: tenant A acks tenant B's alert id → 404 (RLS
	// hides it) and B's alert stays 'new'.
	cross := doPost(t, router, tA, "/alerts/"+alertB.String()+"/ack")
	require.Equal(t, http.StatusNotFound, cross.code, "cross-tenant ack id hidden by RLS → 404")
	require.Equal(t, "new", alertStatusOf(t, ctx, appPool, tB, alertB), "tenant B's alert unchanged by cross-tenant ack")

	// A malformed alert id is a 400.
	bad := doPost(t, router, tA, "/alerts/not-a-uuid/ack")
	require.Equal(t, http.StatusBadRequest, bad.code)
}

// seedAlert inserts one 'new' alert for tenantID under its OWN WithTenant context (so
// the FORCE-RLS WITH CHECK admits it). Returns the alert id. read_model.alert carries
// no cross-schema FK, so no gateway reference rows are needed.
func seedAlert(t *testing.T, ctx context.Context, appPool *pgxpool.Pool, tenantID uuid.UUID, alertType string) uuid.UUID {
	t.Helper()
	alertID := uuid.Must(uuid.NewV7())
	vehicleID := uuid.Must(uuid.NewV7())
	deviceID := uuid.Must(uuid.NewV7())
	err := sharedconfig.WithTenant(ctx, appPool, tenantID, func(tx pgx.Tx) error {
		return sqlc.New(tx).InsertAlert(ctx, sqlc.InsertAlertParams{
			TenantID:    pgUUID(tenantID),
			ID:          pgUUID(alertID),
			VehicleID:   pgUUID(vehicleID),
			DeviceID:    pgUUID(deviceID),
			AlertSource: "telemetry",
			AlertType:   alertType,
			Severity:    "warning",
			OpenedAt:    pgtype.Timestamptz{Time: time.Now().UTC(), Valid: true},
			Detail:      []byte(`{}`),
		})
	})
	require.NoError(t, err)
	return alertID
}

func alertStatusOf(t *testing.T, ctx context.Context, appPool *pgxpool.Pool, tenantID, alertID uuid.UUID) string {
	t.Helper()
	var status string
	err := sharedconfig.WithTenant(ctx, appPool, tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "SELECT status FROM read_model.alert WHERE id = $1", pgUUID(alertID)).Scan(&status)
	})
	require.NoError(t, err)
	return status
}

// doPost drives a POST (no body) through the router with the tenant + role seam
// headers and returns the status + raw body (the alert read-API write path).
func doPost(t *testing.T, router http.Handler, tenantID uuid.UUID, path string) jsonResp {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, nil)
	req.Header.Set("X-Tenant-ID", tenantID.String())
	req.Header.Set("X-Role", "tenant-admin")
	router.ServeHTTP(rec, req)
	return jsonResp{code: rec.Code, body: rec.Body.Bytes()}
}
