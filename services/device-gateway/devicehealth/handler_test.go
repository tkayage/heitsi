package devicehealth

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	events "github.com/heitsi/heitsi/packages/shared-events"
	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/broker"
	"github.com/heitsi/heitsi/services/device-gateway/consumer"
	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
)

// healthHarness boots Postgres + NATS, migrates, seeds a tenant/vehicle/device,
// provisions HEITSI_EVENTS, and runs the device-health consumer against the non-owner
// heitsi_app pool (FORCE RLS exercised end-to-end), cloning alert/handler_test.go.
type healthHarness struct {
	ctx       context.Context
	appPool   *pgxpool.Pool
	natsURL   string
	tenantID  uuid.UUID
	vehicleID uuid.UUID
	deviceID  uuid.UUID
	cancel    context.CancelFunc
	runErr    chan error
}

func newHealthHarness(t *testing.T) *healthHarness {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping container-backed device-health test in -short mode")
	}
	ctx := context.Background()

	adminDSN, appDSN := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)
	natsURL := testsupport.StartNATS(t)

	adminPool, err := pgxpool.New(ctx, adminDSN)
	require.NoError(t, err)
	t.Cleanup(adminPool.Close)

	appPool, err := pgxpool.New(ctx, appDSN)
	require.NoError(t, err)
	t.Cleanup(appPool.Close)

	tenantID := uuid.Must(uuid.NewV7())
	vehicleID := uuid.Must(uuid.NewV7())
	deviceID := uuid.Must(uuid.NewV7())
	_, err = adminPool.Exec(ctx, "INSERT INTO gateway.tenants (id, name) VALUES ($1, $2)", tenantID, "t")
	require.NoError(t, err)
	_, err = adminPool.Exec(ctx, "INSERT INTO gateway.vehicles (id, tenant_id) VALUES ($1, $2)", vehicleID, tenantID)
	require.NoError(t, err)
	_, err = adminPool.Exec(ctx, "INSERT INTO gateway.devices (id, tenant_id, vehicle_id, serial) VALUES ($1, $2, $3, $4)",
		deviceID, tenantID, vehicleID, "MC105-HEALTH-"+deviceID.String()[:8])
	require.NoError(t, err)

	require.NoError(t, broker.Provision(ctx, natsURL, nil))

	return &healthHarness{
		ctx: ctx, appPool: appPool, natsURL: natsURL,
		tenantID: tenantID, vehicleID: vehicleID, deviceID: deviceID,
	}
}

// run starts the device-health consumer against the app pool under a cancellable ctx.
func (h *healthHarness) run(t *testing.T) {
	t.Helper()
	runCtx, cancel := context.WithCancel(h.ctx)
	h.cancel = cancel
	h.runErr = make(chan error, 1)
	handler := NewHandler(nil)
	go func() {
		h.runErr <- consumer.New(consumer.Config{
			NATSURL:       h.natsURL,
			Durable:       "device-health",
			FilterSubject: "telemetry.status.created",
			Apply:         handler.Apply,
		}, h.appPool).Run(runCtx)
	}()
}

func (h *healthHarness) stop(t *testing.T) {
	t.Helper()
	if h.cancel == nil {
		return
	}
	h.cancel()
	select {
	case err := <-h.runErr:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("device-health consumer did not stop within deadline")
	}
}

// publishStatus publishes a status envelope with the given event_id onto
// telemetry.status.created through real JetStream.
func (h *healthHarness) publishStatus(t *testing.T, eventID uuid.UUID) {
	t.Helper()
	payload, err := json.Marshal(map[string]any{
		"gps_status":        "fixed",
		"network_status":    "connected",
		"network_type":      "4g",
		"recording_status":  "recording",
		"storage_status":    "ok",
		"storage_capacity":  64000,
		"storage_available": 32000,
		"firmware_version":  "MC105-v1.2.3",
		"received_at":       time.Now().UTC().Format(time.RFC3339Nano),
	})
	require.NoError(t, err)
	env := events.Envelope{
		EventID:        eventID,
		EventType:      "telemetry.status.created",
		TenantID:       h.tenantID,
		DeviceID:       h.deviceID,
		VehicleID:      &h.vehicleID,
		SourceTable:    "device_status_event",
		SourceRecordID: "1",
		OccurredAt:     time.Now().UTC(),
		PublishedAt:    time.Now().UTC(),
		SchemaVersion:  1,
		Payload:        payload,
	}
	b, err := json.Marshal(env)
	require.NoError(t, err)
	publishOnce(t, h.ctx, h.natsURL, "telemetry.status.created", b)
}

// countSnapshots returns the number of device_health rows for the harness device (under
// the tenant context so FORCE RLS admits the read).
func (h *healthHarness) countSnapshots(t *testing.T) int {
	t.Helper()
	var n int
	err := sharedconfig.WithTenant(h.ctx, h.appPool, h.tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(h.ctx,
			"SELECT count(*) FROM read_model.device_health WHERE device_id = $1",
			pgUUID(h.deviceID)).Scan(&n)
	})
	require.NoError(t, err)
	return n
}

// snapshot reads the single device_health row's key fields under the tenant context.
func (h *healthHarness) snapshot(t *testing.T) (online bool, gps, network, firmware string) {
	t.Helper()
	err := sharedconfig.WithTenant(h.ctx, h.appPool, h.tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(h.ctx,
			"SELECT online, gps_status, network_status, firmware_version FROM read_model.device_health WHERE device_id = $1",
			pgUUID(h.deviceID)).Scan(&online, &gps, &network, &firmware)
	})
	require.NoError(t, err)
	return online, gps, network, firmware
}

// TestHealthSnapshot is the DH-01 end-to-end proof: a status event upserts exactly one
// device_health snapshot with the expected gps/network/firmware fields; a REDELIVERY of
// the same event_id is deduped (processed_event, consumer 'device-health') so it adds NO
// second row and re-applies nothing — exactly one snapshot effect (CDC-05).
func TestHealthSnapshot(t *testing.T) {
	h := newHealthHarness(t)
	h.run(t)
	defer h.stop(t)

	// First status event → exactly one snapshot with the reported fields.
	ev := uuid.Must(uuid.NewV7())
	h.publishStatus(t, ev)
	requireEventually(t, 20*time.Second, func() bool {
		return h.countSnapshots(t) == 1
	})
	require.Equal(t, 1, h.countSnapshots(t), "one status event ⇒ one device_health snapshot")

	online, gps, network, firmware := h.snapshot(t)
	require.True(t, online, "a fresh status event ⇒ device online")
	require.Equal(t, "fixed", gps)
	require.Equal(t, "connected", network)
	require.Equal(t, "MC105-v1.2.3", firmware)

	// Redelivery of the SAME event_id: processed_event dedup ⇒ still exactly one row.
	h.publishStatus(t, ev)
	time.Sleep(2 * time.Second)
	require.Equal(t, 1, h.countSnapshots(t), "redelivery of the same event_id must not add a second snapshot (dedup)")
}

// --- shared helpers ---

func publishOnce(t *testing.T, ctx context.Context, natsURL, subject string, data []byte) {
	t.Helper()
	nc, err := nats.Connect(natsURL)
	require.NoError(t, err)
	defer nc.Close()
	js, err := jetstream.New(nc)
	require.NoError(t, err)
	_, err = js.Publish(ctx, subject, data)
	require.NoError(t, err)
}

func requireEventually(t *testing.T, within time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("condition not met within deadline")
}

func pgUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}
