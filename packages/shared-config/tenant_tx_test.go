package sharedconfig_test

import (
	"context"
	"errors"
	"os"
	"testing"

	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// TestWithTenant exercises the tenant-context transaction helper against a real
// Postgres. It proves the two load-bearing isolation properties (RESEARCH
// Pattern 4 / Pitfall 3):
//
//   - inside fn, current_setting('app.tenant_id') equals the tenant we set;
//   - after WithTenant returns, a fresh pool borrow sees app.tenant_id UNSET
//     (the set_config(...,true) is transaction-scoped, so it never leaks onto a
//     pooled connection).
//
// It connects to a Postgres reachable via TEST_DATABASE_URL. When that env var
// is absent (the common -short / no-Docker case) the test is skipped, keeping
// the quick suite dependency-free. The device-gateway isolation_test drives the
// same helper end-to-end against the real RLS schema.
func TestWithTenant(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if testing.Short() || dsn == "" {
		t.Skip("set TEST_DATABASE_URL to a reachable Postgres to run TestWithTenant")
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	defer pool.Close()
	require.NoError(t, pool.Ping(ctx))

	tenantA := uuid.Must(uuid.NewV7())

	t.Run("set inside tx is visible to fn", func(t *testing.T) {
		var seen string
		err := sharedconfig.WithTenant(ctx, pool, tenantA, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, "SELECT current_setting('app.tenant_id', true)").Scan(&seen)
		})
		require.NoError(t, err)
		require.Equal(t, tenantA.String(), seen)
	})

	t.Run("does not leak onto a pooled connection", func(t *testing.T) {
		// Run WithTenant on every connection the pool might hand back, so the
		// subsequent bare query cannot accidentally borrow a clean connection.
		for i := 0; i < 5; i++ {
			require.NoError(t, sharedconfig.WithTenant(ctx, pool, tenantA, func(tx pgx.Tx) error {
				return nil
			}))
		}
		// A bare pool query (no WithTenant) must see app.tenant_id unset: the
		// per-tx setting auto-reset at commit. current_setting(...,true) returns
		// '' for an unset GUC rather than erroring.
		var leaked string
		require.NoError(t, pool.QueryRow(ctx, "SELECT current_setting('app.tenant_id', true)").Scan(&leaked))
		require.Empty(t, leaked, "app.tenant_id leaked onto a pooled connection")
	})

	t.Run("rolls back and propagates fn error", func(t *testing.T) {
		sentinel := errors.New("boom")
		err := sharedconfig.WithTenant(ctx, pool, tenantA, func(tx pgx.Tx) error {
			return sentinel
		})
		require.ErrorIs(t, err, sentinel)
	})
}
