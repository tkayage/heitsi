package notification

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	events "github.com/heitsi/heitsi/packages/shared-events"
	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/heitsi/heitsi/services/device-gateway/subscription"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// countingSender records how many Sends it received and can be made to fail.
type countingSender struct {
	sends   atomic.Int64
	failAll bool
}

func (c *countingSender) Send(ctx context.Context, n Notification) error {
	c.sends.Add(1)
	if c.failAll {
		return errors.New("countingSender: forced failure")
	}
	return nil
}

// TestConsumeNotification proves NTF-01: an alarm event drives the consumer to record a
// notification_delivery row and (LogSender) send for each pending notification_request.
func TestConsumeNotification(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed notification test in -short mode")
	}
	ctx := context.Background()
	appPool := migratedAppPool(t, ctx)

	tenant := uuid.Must(uuid.NewV7())
	assignPlan(t, ctx, appPool, tenant, "basic") // basic grants notifications, vol cap 100/day
	alertID := uuid.Must(uuid.NewV7())
	seedNotificationRequest(t, ctx, appPool, tenant, alertID, "email")

	sender := &countingSender{}
	h := newTestHandler(sender)

	require.NoError(t, drive(ctx, appPool, h, tenant, alarmEnv(tenant)))

	require.EqualValues(t, 1, sender.sends.Load(), "exactly one send for the one pending request")
	require.Equal(t, "sent", deliveryStatus(t, ctx, appPool, tenant, alertID, "email"))
}

// TestDeliverTwiceOneSend proves NTF-03 dedup: the same alert/channel delivered twice
// (two alarm events) → InsertNotificationDelivery n==1 then n==0 → exactly one send.
func TestDeliverTwiceOneSend(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed notification test in -short mode")
	}
	ctx := context.Background()
	appPool := migratedAppPool(t, ctx)

	tenant := uuid.Must(uuid.NewV7())
	assignPlan(t, ctx, appPool, tenant, "basic")
	alertID := uuid.Must(uuid.NewV7())
	seedNotificationRequest(t, ctx, appPool, tenant, alertID, "email")

	sender := &countingSender{}
	h := newTestHandler(sender)

	// Two distinct alarm events (distinct event_ids) drain the same pending request.
	require.NoError(t, drive(ctx, appPool, h, tenant, alarmEnv(tenant)))
	require.NoError(t, drive(ctx, appPool, h, tenant, alarmEnv(tenant)))

	require.EqualValues(t, 1, sender.sends.Load(),
		"deliver-twice = one send (the (tenant, alert, channel) delivery dedup)")
}

// TestDeliveryStatus proves NTF-03 status tracking: a delivery transitions pending→sent
// with the LogSender / a passing stub, and pending→failed with a failing stub sender.
func TestDeliveryStatus(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed notification test in -short mode")
	}
	ctx := context.Background()
	appPool := migratedAppPool(t, ctx)

	// sent path.
	tenantOK := uuid.Must(uuid.NewV7())
	assignPlan(t, ctx, appPool, tenantOK, "basic")
	alertOK := uuid.Must(uuid.NewV7())
	seedNotificationRequest(t, ctx, appPool, tenantOK, alertOK, "email")
	require.NoError(t, drive(ctx, appPool, newTestHandler(&countingSender{}), tenantOK, alarmEnv(tenantOK)))
	require.Equal(t, "sent", deliveryStatus(t, ctx, appPool, tenantOK, alertOK, "email"))

	// failed path: a Sender that errors marks the delivery 'failed'.
	tenantFail := uuid.Must(uuid.NewV7())
	assignPlan(t, ctx, appPool, tenantFail, "basic")
	alertFail := uuid.Must(uuid.NewV7())
	seedNotificationRequest(t, ctx, appPool, tenantFail, alertFail, "email")
	require.NoError(t, drive(ctx, appPool, newTestHandler(&countingSender{failAll: true}), tenantFail, alarmEnv(tenantFail)))
	require.Equal(t, "failed", deliveryStatus(t, ctx, appPool, tenantFail, alertFail, "email"))
}

// TestVolumeLimit proves NTF-04: a tenant over its plan notification volume → the
// delivery is marked 'suppressed' and NOT sent.
func TestVolumeLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed notification test in -short mode")
	}
	ctx := context.Background()
	appPool := migratedAppPool(t, ctx)

	tenant := uuid.Must(uuid.NewV7())
	assignPlan(t, ctx, appPool, tenant, "basic") // notification volume cap = 100/day
	// Push the tenant AT the cap: 100 notification_request rows in-window count toward
	// OverNotificationLimit (which counts notification_request, the 05-02 lib semantics).
	seedManyNotificationRequests(t, ctx, appPool, tenant, 100)

	alertID := uuid.Must(uuid.NewV7())
	seedNotificationRequest(t, ctx, appPool, tenant, alertID, "email")

	sender := &countingSender{}
	h := newTestHandler(sender)
	require.NoError(t, drive(ctx, appPool, h, tenant, alarmEnv(tenant)))

	require.EqualValues(t, 0, sender.sends.Load(), "over-volume → no send")
	require.Equal(t, "suppressed", deliveryStatus(t, ctx, appPool, tenant, alertID, "email"))
}

// --- helpers ---

func newTestHandler(sender Sender) *Handler {
	logger := slog.New(slog.NewTextHandler(testWriter{}, &slog.HandlerOptions{Level: slog.LevelError}))
	senders := map[string]Sender{ChannelEmail: sender, ChannelSMS: sender}
	return NewHandler(subscription.NewService(), senders, nil, logger)
}

// testWriter swallows handler log output in tests.
type testWriter struct{}

func (testWriter) Write(p []byte) (int, error) { return len(p), nil }

// drive runs the handler's Apply inside one WithTenant tx (the shape the consumer spine
// supplies). Each call models one delivered alarm event.
func drive(ctx context.Context, appPool *pgxpool.Pool, h *Handler, tenant uuid.UUID, env events.Envelope) error {
	return sharedconfig.WithTenant(ctx, appPool, tenant, func(tx pgx.Tx) error {
		return h.Apply(ctx, sqlc.New(tx), env)
	})
}

func alarmEnv(tenant uuid.UUID) events.Envelope {
	return events.Envelope{
		EventID:    uuid.Must(uuid.NewV7()),
		EventType:  "telemetry.alarm.created",
		TenantID:   tenant,
		DeviceID:   uuid.Must(uuid.NewV7()),
		OccurredAt: time.Now().UTC(),
	}
}

func migratedAppPool(t *testing.T, ctx context.Context) *pgxpool.Pool {
	t.Helper()
	adminDSN, appDSN := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)
	appPool, err := pgxpool.New(ctx, appDSN)
	require.NoError(t, err)
	t.Cleanup(appPool.Close)
	return appPool
}

func assignPlan(t *testing.T, ctx context.Context, appPool *pgxpool.Pool, tenantID uuid.UUID, planCode string) {
	t.Helper()
	err := sharedconfig.WithTenant(ctx, appPool, tenantID, func(tx pgx.Tx) error {
		return sqlc.New(tx).UpsertTenantSubscription(ctx, sqlc.UpsertTenantSubscriptionParams{
			TenantID: pgUUID(tenantID),
			ID:       pgUUID(uuid.Must(uuid.NewV7())),
			PlanCode: planCode,
			Status:   "active",
		})
	})
	require.NoError(t, err)
}

func seedNotificationRequest(t *testing.T, ctx context.Context, appPool *pgxpool.Pool, tenantID, alertID uuid.UUID, channel string) {
	t.Helper()
	err := sharedconfig.WithTenant(ctx, appPool, tenantID, func(tx pgx.Tx) error {
		rows, ierr := sqlc.New(tx).InsertNotificationRequest(ctx, sqlc.InsertNotificationRequestParams{
			TenantID: pgUUID(tenantID),
			ID:       pgUUID(uuid.Must(uuid.NewV7())),
			AlertID:  pgUUID(alertID),
			Channel:  channel,
			Severity: "warning",
		})
		if ierr != nil {
			return ierr
		}
		require.EqualValues(t, 1, rows)
		return nil
	})
	require.NoError(t, err)
}

func seedManyNotificationRequests(t *testing.T, ctx context.Context, appPool *pgxpool.Pool, tenantID uuid.UUID, n int) {
	t.Helper()
	err := sharedconfig.WithTenant(ctx, appPool, tenantID, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		for i := 0; i < n; i++ {
			if _, ierr := q.InsertNotificationRequest(ctx, sqlc.InsertNotificationRequestParams{
				TenantID: pgUUID(tenantID),
				ID:       pgUUID(uuid.Must(uuid.NewV7())),
				AlertID:  pgUUID(uuid.Must(uuid.NewV7())),
				Channel:  "email",
				Severity: "warning",
			}); ierr != nil {
				return ierr
			}
		}
		return nil
	})
	require.NoError(t, err)
}

// deliveryStatus reads the notification_delivery status for a (tenant, alert, channel)
// under the tenant's own WithTenant context (FORCE RLS scopes the read).
func deliveryStatus(t *testing.T, ctx context.Context, appPool *pgxpool.Pool, tenantID, alertID uuid.UUID, channel string) string {
	t.Helper()
	var status string
	err := sharedconfig.WithTenant(ctx, appPool, tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx,
			`SELECT status FROM read_model.notification_delivery WHERE alert_id = $1 AND channel = $2`,
			pgUUID(alertID), channel).Scan(&status)
	})
	require.NoError(t, err)
	return status
}

func pgUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}
