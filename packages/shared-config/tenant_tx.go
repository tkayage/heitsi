// Package sharedconfig holds cross-service primitives that every tenant-scoped
// heitsi service reuses. Its first member is WithTenant: the mandatory shape for
// any database access that must be policed by Postgres row-level security.
package sharedconfig

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// WithTenant runs fn inside a transaction whose tenant context is set to
// tenantID, then commits on success or rolls back on error.
//
// The tenant context is established with
//
//	SELECT set_config('app.tenant_id', <tenantID>, true)
//
// The third argument (true) makes the setting *transaction-local* — the exact
// equivalent of SET LOCAL. It is automatically reset when the transaction
// commits or rolls back, so it can never persist onto the pooled connection and
// leak into the next borrower's request (RESEARCH Pattern 4 / Pitfall 3). A
// session-level SET must never be used on a pooled connection.
//
// read_model tables carry an RLS policy keyed on
// current_setting('app.tenant_id'), so every SELECT/INSERT/UPDATE issued inside
// fn is transparently scoped to tenantID; a row belonging to any other tenant is
// invisible even to the table owner (FORCE ROW LEVEL SECURITY).
//
// The tenantID is bound as a query parameter ($1), never interpolated into SQL
// text, so it cannot be used for injection (threat T-00-07).
func WithTenant(ctx context.Context, pool *pgxpool.Pool, tenantID uuid.UUID, fn func(pgx.Tx) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	// Rollback is a no-op once Commit has succeeded, so this defer is always safe
	// and guarantees the connection is released even on an early fn error.
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, "SELECT set_config('app.tenant_id', $1, true)", tenantID.String()); err != nil {
		return err
	}

	if err := fn(tx); err != nil {
		return err
	}

	return tx.Commit(ctx)
}
