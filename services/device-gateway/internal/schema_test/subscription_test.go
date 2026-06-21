package schema_test

import (
	"context"
	"testing"

	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

// TestSubscriptionReadModel proves migration 00016 (SUB-01): the
// read_model.subscription_plan GLOBAL catalog is seeded with the three default
// plans (Basic/Pro/Enterprise) each carrying the five feature entitlements and
// limit columns, and read_model.tenant_subscription is a tenant-scoped FORCE-RLS
// read model with a tenant-leading PK and a tenant_isolation policy.
func TestSubscriptionReadModel(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed subscription schema test in -short mode")
	}
	ctx := context.Background()
	adminDSN, _ := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)
	conn := testsupport.Connect(t, ctx, adminDSN)

	// 1) The catalog holds exactly the three seeded plans.
	var planCount int
	require.NoError(t, conn.QueryRow(ctx,
		`SELECT count(*) FROM read_model.subscription_plan`).Scan(&planCount))
	require.Equal(t, 3, planCount, "subscription_plan must be seeded with Basic/Pro/Enterprise")

	// The Basic plan denies video; Enterprise grants it. This proves the per-plan
	// feature entitlement columns are populated, not just the row count.
	var basicVideo, entVideo bool
	require.NoError(t, conn.QueryRow(ctx,
		`SELECT video FROM read_model.subscription_plan WHERE code = 'basic'`).Scan(&basicVideo))
	require.False(t, basicVideo, "Basic plan must NOT grant video")
	require.NoError(t, conn.QueryRow(ctx,
		`SELECT video FROM read_model.subscription_plan WHERE code = 'enterprise'`).Scan(&entVideo))
	require.True(t, entVideo, "Enterprise plan must grant video")

	// Enterprise notification_volume_limit is NULL (unlimited); Basic is a finite cap.
	var basicVol *int
	var entVol *int
	require.NoError(t, conn.QueryRow(ctx,
		`SELECT notification_volume_limit FROM read_model.subscription_plan WHERE code = 'basic'`).Scan(&basicVol))
	require.NotNil(t, basicVol, "Basic must have a finite notification volume cap")
	require.NoError(t, conn.QueryRow(ctx,
		`SELECT notification_volume_limit FROM read_model.subscription_plan WHERE code = 'enterprise'`).Scan(&entVol))
	require.Nil(t, entVol, "Enterprise notification volume must be NULL (unlimited)")

	// 2) tenant_subscription has ENABLE + FORCE RLS (Pitfall 4).
	var rowsecurity, force bool
	require.NoError(t, conn.QueryRow(ctx, `
		SELECT c.relrowsecurity, c.relforcerowsecurity
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'read_model' AND c.relname = 'tenant_subscription'`).
		Scan(&rowsecurity, &force))
	require.True(t, rowsecurity, "tenant_subscription must have ENABLE ROW LEVEL SECURITY")
	require.True(t, force, "tenant_subscription must have FORCE ROW LEVEL SECURITY (Pitfall 4)")

	// 3) The tenant_isolation policy keyed on app.tenant_id exists.
	var policyName, qual string
	require.NoError(t, conn.QueryRow(ctx, `
		SELECT polname, pg_get_expr(polqual, polrelid)
		FROM pg_policy p
		JOIN pg_class c     ON c.oid = p.polrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'read_model' AND c.relname = 'tenant_subscription'`).
		Scan(&policyName, &qual))
	require.Equal(t, "tenant_isolation", policyName)
	require.Contains(t, qual, "app.tenant_id", "policy must key on current_setting('app.tenant_id')")

	// 4) tenant_subscription PK leads with tenant_id (TEN-02).
	pk := readModelPKColumns(t, ctx, conn, "tenant_subscription")
	require.NotEmpty(t, pk, "tenant_subscription must have a primary key")
	require.Equal(t, "tenant_id", pk[0], "tenant_subscription PK must lead with tenant_id (TEN-02)")

	// 5) The global catalog must NOT be under RLS (the seed runs context-less).
	var catalogForce bool
	require.NoError(t, conn.QueryRow(ctx, `
		SELECT c.relforcerowsecurity
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'read_model' AND c.relname = 'subscription_plan'`).
		Scan(&catalogForce))
	require.False(t, catalogForce, "subscription_plan is a global catalog — must NOT be under FORCE RLS")
}

// readModelPKColumns returns the primary-key column names of read_model.<table>
// in key order (the read_model-schema sibling of schema_test.pkColumns, which is
// gateway-scoped).
func readModelPKColumns(t *testing.T, ctx context.Context, conn *pgx.Conn, table string) []string {
	t.Helper()
	rows, err := conn.Query(ctx, `
		SELECT a.attname
		FROM pg_index i
		JOIN pg_class c     ON c.oid = i.indrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_attribute a ON a.attrelid = c.oid
		                   AND a.attnum = ANY (i.indkey)
		WHERE n.nspname = 'read_model' AND c.relname = $1 AND i.indisprimary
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
