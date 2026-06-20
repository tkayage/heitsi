package db

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// MustPool constructs a *pgxpool.Pool from a single DATABASE_URL DSN (e.g.
// postgres://user:pass@host:5432/db) and verifies connectivity with a Ping,
// panicking on any failure. It is the heitsi translation of pakacha's
// setupDatabase (PATTERNS db/pool): a single DSN consumed directly by
// pgxpool.New (not a host=... key/value bag), returning a *pgxpool.Pool rather
// than a *gorm.DB.
//
// The Ping performed here is the same dependency check the /ready handler
// reuses against the live pool (OBS-01).
func MustPool(ctx context.Context, dsn string) *pgxpool.Pool {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		panic(fmt.Errorf("device-gateway: create pgxpool: %w", err))
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		panic(fmt.Errorf("device-gateway: ping pgxpool: %w", err))
	}
	return pool
}
