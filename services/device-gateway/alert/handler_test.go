package alert

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	events "github.com/heitsi/heitsi/packages/shared-events"
	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/broker"
	"github.com/heitsi/heitsi/services/device-gateway/consumer"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
)

// alertHarness boots Postgres + NATS, migrates, seeds a tenant/vehicle/device,
// provisions HEITSI_EVENTS, and runs the alert consumer against the non-owner
// heitsi_app pool (FORCE RLS exercised end-to-end).
type alertHarness struct {
	ctx       context.Context
	appPool   *pgxpool.Pool
	natsURL   string
	tenantID  uuid.UUID
	vehicleID uuid.UUID
	deviceID  uuid.UUID
	cancel    context.CancelFunc
	runErr    chan error
}

func newAlertHarness(t *testing.T) *alertHarness {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping container-backed alert test in -short mode")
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
		deviceID, tenantID, vehicleID, "MC105-ALERT-"+deviceID.String()[:8])
	require.NoError(t, err)

	require.NoError(t, broker.Provision(ctx, natsURL, nil))

	return &alertHarness{
		ctx: ctx, appPool: appPool, natsURL: natsURL,
		tenantID: tenantID, vehicleID: vehicleID, deviceID: deviceID,
	}
}

// run starts the alert consumer against the app pool under a cancellable ctx.
func (h *alertHarness) run(t *testing.T) {
	t.Helper()
	runCtx, cancel := context.WithCancel(h.ctx)
	h.cancel = cancel
	h.runErr = make(chan error, 1)
	handler := NewHandler(100, 10*time.Second, nil)
	go func() {
		h.runErr <- consumer.New(consumer.Config{
			NATSURL: h.natsURL,
			Durable: "alert",
			FilterSubjects: []string{
				"telemetry.alarm.created",
				"telemetry.position.created",
				"telemetry.status.created",
			},
			Apply:              handler.Apply,
			NoTermOnParseError: true,
		}, h.appPool).Run(runCtx)
	}()
}

func (h *alertHarness) stop(t *testing.T) {
	t.Helper()
	if h.cancel == nil {
		return
	}
	h.cancel()
	select {
	case err := <-h.runErr:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("alert consumer did not stop within deadline")
	}
}

// publishSOS publishes an SOS alarm envelope with the given event_id onto
// telemetry.alarm.created through real JetStream.
func (h *alertHarness) publishSOS(t *testing.T, eventID uuid.UUID) {
	t.Helper()
	payload, err := json.Marshal(map[string]any{"alarm_type": "emergency", "severity": "critical", "alarm_code": "0x00000001"})
	require.NoError(t, err)
	env := events.Envelope{
		EventID:        eventID,
		EventType:      "telemetry.alarm.created",
		TenantID:       h.tenantID,
		DeviceID:       h.deviceID,
		VehicleID:      &h.vehicleID,
		SourceTable:    "device_alarm_event",
		SourceRecordID: "1",
		OccurredAt:     time.Now().UTC(),
		PublishedAt:    time.Now().UTC(),
		SchemaVersion:  1,
		Payload:        payload,
	}
	b, err := json.Marshal(env)
	require.NoError(t, err)
	publishOnce(t, h.ctx, h.natsURL, "telemetry.alarm.created", b)
}

func (h *alertHarness) countAlerts(t *testing.T, alertType string) int {
	t.Helper()
	var n int
	err := sharedconfig.WithTenant(h.ctx, h.appPool, h.tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(h.ctx,
			"SELECT count(*) FROM read_model.alert WHERE vehicle_id = $1 AND alert_type = $2",
			pgUUID(h.vehicleID), alertType).Scan(&n)
	})
	require.NoError(t, err)
	return n
}

func (h *alertHarness) countNotificationRequests(t *testing.T) int {
	t.Helper()
	var n int
	err := sharedconfig.WithTenant(h.ctx, h.appPool, h.tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(h.ctx,
			`SELECT count(*) FROM read_model.notification_request nr
			 JOIN read_model.alert a ON a.id = nr.alert_id
			 WHERE a.vehicle_id = $1 AND a.alert_type = 'sos'`,
			pgUUID(h.vehicleID)).Scan(&n)
	})
	require.NoError(t, err)
	return n
}

// TestSOSNeverDropped is the ALR-03 end-to-end proof (threat T-04-09): an SOS alarm
// ALWAYS yields an alert + notification_request; a REDELIVERY of the same event_id is
// deduped (processed_event) so it adds NO second alert; but a DISTINCT SOS event_id
// produces a SECOND alert row — two presses are never collapsed.
func TestSOSNeverDropped(t *testing.T) {
	h := newAlertHarness(t)
	h.run(t)
	defer h.stop(t)

	// First SOS press → exactly one sos alert + >= 1 notification_request.
	sos1 := uuid.Must(uuid.NewV7())
	h.publishSOS(t, sos1)
	requireEventually(t, 20*time.Second, func() bool {
		return h.countAlerts(t, "sos") == 1 && h.countNotificationRequests(t) >= 1
	})
	require.Equal(t, 1, h.countAlerts(t, "sos"), "one SOS press ⇒ one alert")
	require.GreaterOrEqual(t, h.countNotificationRequests(t), 1, "SOS requests >= 1 notification")
	// critical severity routes to BOTH email and sms (fixed rule) ⇒ exactly 2.
	require.Equal(t, 2, h.countNotificationRequests(t), "critical SOS requests email + sms")

	// Redelivery of the SAME event_id: processed_event dedup ⇒ still exactly one alert.
	h.publishSOS(t, sos1)
	// Give the consumer time to (de-)process the redelivery, then assert no growth.
	time.Sleep(2 * time.Second)
	require.Equal(t, 1, h.countAlerts(t, "sos"), "redelivery of same event_id must not add a second alert")

	// A DISTINCT SOS event_id ⇒ a SECOND alert row (distinct presses never collapsed).
	sos2 := uuid.Must(uuid.NewV7())
	h.publishSOS(t, sos2)
	requireEventually(t, 20*time.Second, func() bool {
		return h.countAlerts(t, "sos") == 2
	})
	require.Equal(t, 2, h.countAlerts(t, "sos"), "a distinct SOS press ⇒ a distinct alert row (ALR-03)")
}

// TestAlertLifecycle proves the new→acknowledged→resolved transitions work through the
// Lifecycle methods (ALR-07 backend; the HTTP ack endpoint is plan 04-04). It opens an
// alert directly via the lifecycle on a tenant-scoped tx, then acknowledges and
// resolves it, asserting the status and the idempotency of a repeated transition.
func TestAlertLifecycle(t *testing.T) {
	h := newAlertHarness(t)

	lc := NewLifecycle()
	det := Detected{AlertSource: alertSourceTelemetry, AlertType: AlertTypeOverspeed, Severity: SeverityWarning, Detail: json.RawMessage(`{}`)}
	env := events.Envelope{
		EventID: uuid.Must(uuid.NewV7()), EventType: "telemetry.position.created",
		TenantID: h.tenantID, DeviceID: h.deviceID, VehicleID: &h.vehicleID,
		OccurredAt: time.Now().UTC(),
	}

	var alertID uuid.UUID
	err := sharedconfig.WithTenant(h.ctx, h.appPool, h.tenantID, func(tx pgx.Tx) error {
		id, created, oerr := lc.OpenOrKeep(h.ctx, sqlc.New(tx), env, det)
		if oerr != nil {
			return oerr
		}
		require.True(t, created, "first open creates the alert")
		alertID = id
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, "new", h.alertStatus(t, alertID))

	// new→acknowledged fires; a repeat is a no-op (idempotent).
	err = sharedconfig.WithTenant(h.ctx, h.appPool, h.tenantID, func(tx pgx.Tx) error {
		ok, aerr := lc.Acknowledge(h.ctx, sqlc.New(tx), alertID)
		require.NoError(t, aerr)
		require.True(t, ok, "new→acknowledged transition fires")
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, "acknowledged", h.alertStatus(t, alertID))

	err = sharedconfig.WithTenant(h.ctx, h.appPool, h.tenantID, func(tx pgx.Tx) error {
		ok, aerr := lc.Acknowledge(h.ctx, sqlc.New(tx), alertID)
		require.NoError(t, aerr)
		require.False(t, ok, "re-acknowledge is a no-op (not 'new')")
		return nil
	})
	require.NoError(t, err)

	// acknowledged→resolved fires; a repeat is a no-op.
	err = sharedconfig.WithTenant(h.ctx, h.appPool, h.tenantID, func(tx pgx.Tx) error {
		ok, rerr := lc.Resolve(h.ctx, sqlc.New(tx), alertID)
		require.NoError(t, rerr)
		require.True(t, ok, "acknowledged→resolved transition fires")
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, "resolved", h.alertStatus(t, alertID))

	err = sharedconfig.WithTenant(h.ctx, h.appPool, h.tenantID, func(tx pgx.Tx) error {
		ok, rerr := lc.Resolve(h.ctx, sqlc.New(tx), alertID)
		require.NoError(t, rerr)
		require.False(t, ok, "re-resolve is a no-op (already resolved)")
		return nil
	})
	require.NoError(t, err)
}

func (h *alertHarness) alertStatus(t *testing.T, alertID uuid.UUID) string {
	t.Helper()
	var status string
	err := sharedconfig.WithTenant(h.ctx, h.appPool, h.tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(h.ctx, "SELECT status FROM read_model.alert WHERE id = $1", pgUUID(alertID)).Scan(&status)
	})
	require.NoError(t, err)
	return status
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
