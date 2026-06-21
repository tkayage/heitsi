package consumer

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	events "github.com/heitsi/heitsi/packages/shared-events"
	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/broker"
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

// TestDedupApplyOnFirstDelivery is the pure-logic unit test (no containers, runs
// under -short): InsertProcessedEvent returning 1 then 0 (first delivery, then a
// redelivery) must call apply exactly once. This isolates the CDC-05 dedup
// DECISION from the database; the full transactional proof is the integration
// test below.
func TestDedupApplyOnFirstDelivery(t *testing.T) {
	cases := []struct {
		name      string
		n         int64
		wantApply bool
	}{
		{"first delivery applies", 1, true},
		{"duplicate skips", 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := 0
			apply := func(ctx context.Context, qtx *sqlc.Queries, env events.Envelope) error {
				called++
				return nil
			}
			err := applyOnFirstDelivery(context.Background(), nil, events.Envelope{}, tc.n, apply)
			require.NoError(t, err)
			if tc.wantApply {
				require.Equal(t, 1, called, "apply must run on first delivery")
			} else {
				require.Equal(t, 0, called, "apply must NOT run on a duplicate")
			}
		})
	}

	// Sequencing assertion: 1 then 0 (deliver twice) → apply called exactly once.
	called := 0
	apply := func(ctx context.Context, qtx *sqlc.Queries, env events.Envelope) error { called++; return nil }
	require.NoError(t, applyOnFirstDelivery(context.Background(), nil, events.Envelope{}, 1, apply))
	require.NoError(t, applyOnFirstDelivery(context.Background(), nil, events.Envelope{}, 0, apply))
	require.Equal(t, 1, called, "two deliveries (1 then 0) must apply exactly once (CDC-05)")
}

// TestDedupTwiceOneEffect is the CDC-05 gate proof (ROADMAP success criterion #1):
// publish the SAME envelope twice onto telemetry.position.created through a real
// JetStream stream and assert the tracking consumer produces exactly one
// read_model.route_point row and exactly one read_model.processed_event row for
// that event_id. Real broker redelivery (not a mock) is what makes this genuine
// (RESEARCH §Don't Hand-Roll).
func TestDedupTwiceOneEffect(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed CDC-05 test in -short mode")
	}
	ctx := context.Background()

	adminDSN, appDSN := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)
	natsURL := testsupport.StartNATS(t)

	// Owner pool seeds gateway reference data (no RLS on gateway, D-09).
	adminPool, err := pgxpool.New(ctx, adminDSN)
	require.NoError(t, err)
	defer adminPool.Close()

	// Non-owner app pool is the consumer's effect pool, so FORCE RLS is genuinely
	// exercised on every read_model write (RESEARCH Pitfall 4).
	appPool, err := pgxpool.New(ctx, appDSN)
	require.NoError(t, err)
	defer appPool.Close()

	tenantID := uuid.Must(uuid.NewV7())
	deviceID := uuid.Must(uuid.NewV7())
	vehicleID := uuid.Must(uuid.NewV7())
	seedReference(t, ctx, adminPool, tenantID, vehicleID, deviceID, "MC105-CDC05-A")

	// Provision the business stream the consumer binds and the publisher targets.
	require.NoError(t, broker.Provision(ctx, natsURL, nil))

	// One fixed event_id reused for both deliveries — the dedup key under test.
	eventID := uuid.Must(uuid.NewV7())
	envBytes := buildPositionEnvelope(t, eventID, tenantID, deviceID, &vehicleID)

	// Apply: the tracking effect (route_point append + latest-location upsert),
	// inlined here so the spine test does not depend on the tracking package.
	apply := func(ctx context.Context, qtx *sqlc.Queries, env events.Envelope) error {
		var body struct {
			Latitude  *float64 `json:"latitude"`
			Longitude *float64 `json:"longitude"`
		}
		if err := json.Unmarshal(env.Payload, &body); err != nil {
			return err
		}
		rpID := uuid.Must(uuid.NewV7())
		if err := qtx.AppendRoutePoint(ctx, sqlc.AppendRoutePointParams{
			TenantID:   pgUUID(env.TenantID),
			ReceivedAt: pgtype.Timestamptz{Time: env.OccurredAt, Valid: true},
			ID:         pgUUID(rpID),
			VehicleID:  pgUUID(*env.VehicleID),
			DeviceID:   pgUUID(env.DeviceID),
			Latitude:   body.Latitude,
			Longitude:  body.Longitude,
		}); err != nil {
			return err
		}
		return qtx.UpsertVehicleLatestLocation(ctx, sqlc.UpsertVehicleLatestLocationParams{
			TenantID:       pgUUID(env.TenantID),
			VehicleID:      pgUUID(*env.VehicleID),
			DeviceID:       pgUUID(env.DeviceID),
			Latitude:       body.Latitude,
			Longitude:      body.Longitude,
			LastPositionAt: pgtype.Timestamptz{Time: env.OccurredAt, Valid: true},
		})
	}

	// Run the tracking consumer against the app pool under a cancellable ctx.
	runCtx, cancel := context.WithCancel(ctx)
	runErr := make(chan error, 1)
	go func() {
		runErr <- New(Config{
			NATSURL:       natsURL,
			Durable:       "tracking",
			FilterSubject: "telemetry.position.created",
			Apply:         apply,
		}, appPool).Run(runCtx)
	}()

	// Publish the SAME envelope twice through real JetStream.
	publishTwice(t, ctx, natsURL, "telemetry.position.created", envBytes)

	// Wait until exactly one route_point + one processed_event exist (and stay so).
	requireEventually(t, 20*time.Second, func() bool {
		return countRoutePoints(t, ctx, appPool, tenantID, vehicleID) == 1 &&
			countProcessedEvents(t, ctx, appPool, tenantID, eventID, "tracking") == 1
	})

	// Stop the consumer cleanly.
	cancel()
	select {
	case err := <-runErr:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("consumer did not stop within deadline")
	}

	// Final assertion: exactly one of each (CDC-05).
	require.Equal(t, 1, countRoutePoints(t, ctx, appPool, tenantID, vehicleID),
		"two deliveries of one event_id must produce exactly one route_point")
	require.Equal(t, 1, countProcessedEvents(t, ctx, appPool, tenantID, eventID, "tracking"),
		"two deliveries of one event_id must produce exactly one processed_event")
}

// --- helpers ---

// seedReference creates a tenant + vehicle + device on the owner pool (gateway
// schema, no RLS). The device is assigned to the vehicle (composite FK in tenant).
func seedReference(t *testing.T, ctx context.Context, adminPool *pgxpool.Pool, tenantID, vehicleID, deviceID uuid.UUID, serial string) {
	t.Helper()
	_, err := adminPool.Exec(ctx, "INSERT INTO gateway.tenants (id, name) VALUES ($1, $2)", tenantID, "tenant-"+tenantID.String())
	require.NoError(t, err)
	_, err = adminPool.Exec(ctx, "INSERT INTO gateway.vehicles (id, tenant_id) VALUES ($1, $2)", vehicleID, tenantID)
	require.NoError(t, err)
	_, err = adminPool.Exec(ctx, "INSERT INTO gateway.devices (id, tenant_id, vehicle_id, serial) VALUES ($1, $2, $3, $4)", deviceID, tenantID, vehicleID, serial)
	require.NoError(t, err)
}

// buildPositionEnvelope marshals a telemetry.position.created envelope carrying a
// minimal positionBody payload.
func buildPositionEnvelope(t *testing.T, eventID, tenantID, deviceID uuid.UUID, vehicleID *uuid.UUID) []byte {
	t.Helper()
	lat, lon := 1.23, 4.56
	payload, err := json.Marshal(map[string]any{"latitude": lat, "longitude": lon})
	require.NoError(t, err)
	env := events.Envelope{
		EventID:        eventID,
		EventType:      "telemetry.position.created",
		TenantID:       tenantID,
		DeviceID:       deviceID,
		VehicleID:      vehicleID,
		SourceTable:    "device_position_event",
		SourceRecordID: "1",
		OccurredAt:     time.Now().UTC(),
		PublishedAt:    time.Now().UTC(),
		SchemaVersion:  1,
		Payload:        payload,
	}
	b, err := json.Marshal(env)
	require.NoError(t, err)
	return b
}

// publishTwice connects to NATS and publishes the same bytes twice to subject via
// JetStream (so the stream persists both for the durable consumer to drain).
func publishTwice(t *testing.T, ctx context.Context, natsURL, subject string, data []byte) {
	t.Helper()
	nc, err := nats.Connect(natsURL)
	require.NoError(t, err)
	defer nc.Close()
	js, err := jetstream.New(nc)
	require.NoError(t, err)
	for i := 0; i < 2; i++ {
		_, err := js.Publish(ctx, subject, data)
		require.NoError(t, err)
	}
}

func countRoutePoints(t *testing.T, ctx context.Context, appPool *pgxpool.Pool, tenantID, vehicleID uuid.UUID) int {
	t.Helper()
	var n int
	err := sharedconfig.WithTenant(ctx, appPool, tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx,
			"SELECT count(*) FROM read_model.route_point WHERE vehicle_id = $1", pgUUID(vehicleID),
		).Scan(&n)
	})
	require.NoError(t, err)
	return n
}

func countProcessedEvents(t *testing.T, ctx context.Context, appPool *pgxpool.Pool, tenantID, eventID uuid.UUID, consumer string) int {
	t.Helper()
	var n int
	err := sharedconfig.WithTenant(ctx, appPool, tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx,
			"SELECT count(*) FROM read_model.processed_event WHERE event_id = $1 AND consumer = $2",
			pgUUID(eventID), consumer,
		).Scan(&n)
	})
	require.NoError(t, err)
	return n
}

// requireEventually polls cond until it is true or the deadline elapses.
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
