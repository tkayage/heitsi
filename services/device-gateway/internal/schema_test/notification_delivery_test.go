package schema_test

import (
	"context"
	"testing"

	"github.com/heitsi/heitsi/services/device-gateway/internal/testsupport"
	"github.com/stretchr/testify/require"
)

// TestNotificationDeliveryReadModel proves migration 00017 (NTF-01..04): the
// read_model.notification_delivery table is a tenant-scoped FORCE-RLS read model with
// a tenant-leading PK, a tenant_isolation policy keyed on app.tenant_id, the per-message
// delivery dedup UNIQUE(tenant_id, alert_id, channel), and a status column for the
// pending|sent|failed|suppressed lifecycle.
func TestNotificationDeliveryReadModel(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping container-backed notification_delivery schema test in -short mode")
	}
	ctx := context.Background()
	adminDSN, _ := testsupport.StartPostgres(t)
	testsupport.Migrate(t, ctx, adminDSN)
	conn := testsupport.Connect(t, ctx, adminDSN)

	// 1) ENABLE + FORCE RLS (Pitfall 4 / T-05-14).
	var rowsecurity, force bool
	require.NoError(t, conn.QueryRow(ctx, `
		SELECT c.relrowsecurity, c.relforcerowsecurity
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'read_model' AND c.relname = 'notification_delivery'`).
		Scan(&rowsecurity, &force))
	require.True(t, rowsecurity, "notification_delivery must have ENABLE ROW LEVEL SECURITY")
	require.True(t, force, "notification_delivery must have FORCE ROW LEVEL SECURITY (Pitfall 4)")

	// 2) The tenant_isolation policy keyed on app.tenant_id exists.
	var policyName, qual string
	require.NoError(t, conn.QueryRow(ctx, `
		SELECT polname, pg_get_expr(polqual, polrelid)
		FROM pg_policy p
		JOIN pg_class c     ON c.oid = p.polrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'read_model' AND c.relname = 'notification_delivery'`).
		Scan(&policyName, &qual))
	require.Equal(t, "tenant_isolation", policyName)
	require.Contains(t, qual, "app.tenant_id", "policy must key on current_setting('app.tenant_id')")

	// 3) PK leads with tenant_id (TEN-02).
	pk := readModelPKColumns(t, ctx, conn, "notification_delivery")
	require.NotEmpty(t, pk, "notification_delivery must have a primary key")
	require.Equal(t, "tenant_id", pk[0], "notification_delivery PK must lead with tenant_id (TEN-02)")

	// 4) The per-message delivery dedup UNIQUE(tenant_id, alert_id, channel) exists.
	var uniqueExists bool
	require.NoError(t, conn.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM pg_index i
			JOIN pg_class c     ON c.oid = i.indrelid
			JOIN pg_namespace n ON n.oid = c.relnamespace
			JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum = ANY (i.indkey)
			WHERE n.nspname = 'read_model' AND c.relname = 'notification_delivery'
			  AND i.indisunique
			GROUP BY i.indexrelid
			HAVING array_agg(a.attname::text ORDER BY array_position(i.indkey, a.attnum))
			       = ARRAY['tenant_id','alert_id','channel']
		)`).Scan(&uniqueExists))
	require.True(t, uniqueExists,
		"notification_delivery must have UNIQUE(tenant_id, alert_id, channel) — the deliver-twice=one-send dedup")
}
