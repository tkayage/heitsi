package schema_test

import (
	"context"
	"testing"

	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

// pkColumns returns the primary-key column names of gateway.<table> in key order.
func pkColumns(t *testing.T, ctx context.Context, conn *pgx.Conn, table string) []string {
	t.Helper()
	rows, err := conn.Query(ctx, `
		SELECT a.attname
		FROM pg_index i
		JOIN pg_class c     ON c.oid = i.indrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_attribute a ON a.attrelid = c.oid
		                   AND a.attnum = ANY (i.indkey)
		WHERE n.nspname = 'gateway' AND c.relname = $1 AND i.indisprimary
		ORDER BY array_position(i.indkey, a.attnum)`, table)
	require.NoError(t, err)
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var name string
		require.NoError(t, rows.Scan(&name))
		cols = append(cols, name)
	}
	require.NoError(t, rows.Err())
	return cols
}

// leadingIndexColumns returns, for every index on gateway.<table>, the name of
// that index's first column. Used to prove a tenant_id-leading index exists even
// when the PK itself is a single uuid (command/session tables, D-04).
func leadingIndexColumns(t *testing.T, ctx context.Context, conn *pgx.Conn, table string) []string {
	t.Helper()
	rows, err := conn.Query(ctx, `
		SELECT a.attname
		FROM pg_index i
		JOIN pg_class c     ON c.oid = i.indrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum = i.indkey[0]
		WHERE n.nspname = 'gateway' AND c.relname = $1`, table)
	require.NoError(t, err)
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var name string
		require.NoError(t, rows.Scan(&name))
		cols = append(cols, name)
	}
	require.NoError(t, rows.Err())
	return cols
}

// TestSchemaInvariants proves TEN-02: for every gateway telemetry/event/command/
// session table, tenant_id leads the PK or a leading index; and the two
// partitioned tables' PKs are exactly (tenant_id, received_at, id).
func TestSchemaInvariants(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed schema test in -short mode")
	}
	ctx := context.Background()
	adminDSN, _ := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)
	conn := testsupport.Connect(t, ctx, adminDSN)

	// Tables whose PK must lead with tenant_id (bigint-id event tables +
	// device_latest_state natural key).
	pkLeadsTenant := []string{
		"device_raw_message",
		"device_position_event",
		"device_alarm_event",
		"device_status_event",
		"device_ai_event",
		"device_video_event",
		"device_latest_state",
	}
	for _, tbl := range pkLeadsTenant {
		pk := pkColumns(t, ctx, conn, tbl)
		require.NotEmpty(t, pk, "%s must have a primary key", tbl)
		require.Equal(t, "tenant_id", pk[0], "%s PK must lead with tenant_id (TEN-02)", tbl)
	}

	// The two partitioned tables must have PK exactly (tenant_id, received_at, id).
	for _, tbl := range []string{"device_raw_message", "device_position_event"} {
		require.Equal(t, []string{"tenant_id", "received_at", "id"}, pkColumns(t, ctx, conn, tbl),
			"%s PK must be (tenant_id, received_at, id) (D-02, partition key in PK)", tbl)
	}

	// Command/session tables have a single uuid PK (D-04); they must still expose
	// a tenant_id-LEADING index (TEN-02 at the query layer).
	for _, tbl := range []string{"device_command", "device_command_response", "device_connection_session"} {
		require.Contains(t, leadingIndexColumns(t, ctx, conn, tbl), "tenant_id",
			"%s must have a tenant_id-leading index (TEN-02)", tbl)
	}
}
