package api

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// doPost drives a JSON POST through the router with the X-Tenant-ID/X-Role headers.
func doPostBody(t *testing.T, router http.Handler, tenantID uuid.UUID, role, path, body string) jsonResp {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Tenant-ID", tenantID.String())
	req.Header.Set("X-Role", role)
	router.ServeHTTP(rec, req)
	return jsonResp{code: rec.Code, body: rec.Body.Bytes()}
}

// TestCreateCommand proves CMD-01: an admin POST /devices/{id}/commands persists a
// gateway.device_command row (status='pending') AND a gateway.outbox_event row
// (subject='device.command.created') in ONE tx. It also proves the admin gate
// (operator → 403), uuid validation (bad device id → 400), and command_type
// allow-listing (unknown type → 400) and payload size cap (V5).
func TestCreateCommand(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed command-write test in -short mode")
	}
	ctx := context.Background()

	adminDSN, appDSN := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)

	adminPool, err := pgxpool.New(ctx, adminDSN)
	require.NoError(t, err)
	t.Cleanup(adminPool.Close)
	appPool, err := pgxpool.New(ctx, appDSN)
	require.NoError(t, err)
	t.Cleanup(appPool.Close)

	tenantID := uuid.Must(uuid.NewV7())
	deviceID := uuid.Must(uuid.NewV7())
	_, err = adminPool.Exec(ctx, "INSERT INTO gateway.tenants (id, name) VALUES ($1, $2)", tenantID, "t")
	require.NoError(t, err)
	_, err = adminPool.Exec(ctx, "INSERT INTO gateway.devices (id, tenant_id, serial) VALUES ($1, $2, $3)",
		deviceID, tenantID, "017026293159")
	require.NoError(t, err)

	router := Handler(&HandlerConfig{Pool: appPool})
	devPath := "/devices/" + deviceID.String() + "/commands"

	// --- Positive: admin writes a control command ---
	res := doPostBody(t, router, tenantID, "tenant-admin", devPath, `{"command_type":"engine_cut","command_payload":{"x":1}}`)
	require.Equal(t, http.StatusCreated, res.code, "admin command write returns 201")

	// One pending command row + one outbox row (device.command.created) for this tenant.
	var cmdCount, pendingCount int
	err = sharedconfig.WithTenant(ctx, appPool, tenantID, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM gateway.device_command WHERE tenant_id=$1 AND device_id=$2", tenantID, deviceID).Scan(&cmdCount); err != nil {
			return err
		}
		return tx.QueryRow(ctx, "SELECT count(*) FROM gateway.device_command WHERE tenant_id=$1 AND status='pending'", tenantID).Scan(&pendingCount)
	})
	require.NoError(t, err)
	require.Equal(t, 1, cmdCount)
	require.Equal(t, 1, pendingCount, "command persisted as pending BEFORE any dispatch (CMD-01)")

	// Read the outbox via the owner pool: heitsi_app has INSERT (producer) but not
	// SELECT on gateway.outbox_event (only Debezium reads it, 00009) — minimal grant
	// surface. The owner can inspect it for the assertion.
	var outboxCount int
	require.NoError(t, adminPool.QueryRow(ctx,
		"SELECT count(*) FROM gateway.outbox_event WHERE tenant_id=$1 AND subject='device.command.created'", tenantID).Scan(&outboxCount))
	require.Equal(t, 1, outboxCount, "command + outbox committed in one tx (CDC spine)")

	// --- Video skeleton command is accepted (CMD-04 — persisted as a skeleton row) ---
	resVideo := doPostBody(t, router, tenantID, "tenant-admin", devPath, `{"command_type":"video_start","command_payload":{}}`)
	require.Equal(t, http.StatusCreated, resVideo.code, "video command is persisted as a skeleton row")

	// --- Negative: operator is not allowed to write commands (admin-gated, V4) ---
	resForbidden := doPostBody(t, router, tenantID, "operator", devPath, `{"command_type":"engine_cut"}`)
	require.Equal(t, http.StatusForbidden, resForbidden.code, "operator cannot write commands (admin-gated)")

	// --- Negative: a bad device uuid is 400 (never interpolated) ---
	resBadUUID := doPostBody(t, router, tenantID, "tenant-admin", "/devices/not-a-uuid/commands", `{"command_type":"engine_cut"}`)
	require.Equal(t, http.StatusBadRequest, resBadUUID.code)

	// --- Negative: an unknown command_type is rejected by the allow-list (V5) ---
	resBadType := doPostBody(t, router, tenantID, "tenant-admin", devPath, `{"command_type":"rm_rf_slash"}`)
	require.Equal(t, http.StatusBadRequest, resBadType.code, "unknown command_type rejected by allow-list")

	// --- Negative: an oversized payload is rejected (V5 size cap) ---
	big := `{"command_type":"engine_cut","command_payload":{"blob":"` + string(bytes.Repeat([]byte("a"), 70000)) + `"}}`
	resBig := doPostBody(t, router, tenantID, "tenant-admin", devPath, big)
	require.Equal(t, http.StatusBadRequest, resBig.code, "oversized command_payload rejected (V5)")
}
