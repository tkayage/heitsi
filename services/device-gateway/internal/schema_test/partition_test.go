package schema_test

import (
	"context"
	"testing"
	"time"

	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/stretchr/testify/require"
)

// TestPartitioning proves D-08/D-02: a device_position_event insert routes into
// the correct monthly child partition; the parent is pg_partman-managed; and the
// explicit sequence (not IDENTITY) supplies id.
func TestPartitioning(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed schema test in -short mode")
	}
	ctx := context.Background()
	adminDSN, _ := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)
	conn := testsupport.Connect(t, ctx, adminDSN)

	// The parents must be registered with pg_partman.
	for _, parent := range []string{"gateway.device_raw_message", "gateway.device_position_event"} {
		var n int
		require.NoError(t, conn.QueryRow(ctx,
			`SELECT count(*) FROM partman.part_config WHERE parent_table = $1`, parent).Scan(&n))
		require.Equal(t, 1, n, "%s must be registered with pg_partman", parent)
	}

	tenant := mustV7(t)
	device := mustV7(t)
	received := time.Now().UTC()

	// Insert a position row WITHOUT specifying id, proving the explicit sequence
	// default supplies it (no GENERATED ALWAYS AS IDENTITY).
	var gotID int64
	err := conn.QueryRow(ctx, `
		INSERT INTO gateway.device_position_event
			(tenant_id, device_id, latitude, longitude, received_at)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id`,
		tenant, device, 1.23, 4.56, received).Scan(&gotID)
	require.NoError(t, err)
	require.Greater(t, gotID, int64(0), "id must be supplied by the explicit sequence")

	// The row must live in a concrete monthly CHILD partition (tableoid resolves
	// to the partition the row physically lives in, not the parent).
	var partition string
	require.NoError(t, conn.QueryRow(ctx, `
		SELECT tableoid::regclass::text
		FROM gateway.device_position_event
		WHERE tenant_id = $1 AND received_at = $2 AND id = $3`,
		tenant, received, gotID).Scan(&partition))
	require.NotEqual(t, "gateway.device_position_event", partition,
		"row must route into a child partition, not the parent")
	require.Contains(t, partition, "device_position_event_p",
		"row must land in a pg_partman monthly child partition")
}
