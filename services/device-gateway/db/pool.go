package db

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Pool lifecycle bounds (WR-03 / CLAUDE.md "Configure MaxConns, health-check, and
// lifecycle per service"). Conservative, sane defaults for the gateway hot path;
// later phases may surface these via config if a deployment needs to tune them.
const (
	poolMaxConns          = 10
	poolMaxConnLifetime   = time.Hour
	poolMaxConnIdleTime   = 30 * time.Minute
	poolHealthCheckPeriod = time.Minute
)

// MustPool constructs a *pgxpool.Pool from a single DATABASE_URL DSN (e.g.
// postgres://user:pass@host:5432/db) and verifies connectivity with a Ping,
// panicking on any failure. It is the heitsi translation of pakacha's
// setupDatabase (PATTERNS db/pool): a single DSN consumed directly by
// pgxpool (not a host=... key/value bag), returning a *pgxpool.Pool rather
// than a *gorm.DB.
//
// The DSN is parsed via pgxpool.ParseConfig so explicit lifecycle bounds can be
// set (MaxConns, MaxConnLifetime, MaxConnIdleTime, HealthCheckPeriod) — defaults
// otherwise risk connection pile-ups and stale connections after a DB failover.
//
// NOTE: deliberately NO AfterConnect hook setting app.tenant_id — tenant context
// MUST remain transaction-scoped via WithTenant (set_config(...,true)). A
// pool-level default GUC would leak across borrowers and defeat RLS isolation.
//
// The Ping performed here is the same dependency check the /ready handler
// reuses against the live pool (OBS-01).
func MustPool(ctx context.Context, dsn string) *pgxpool.Pool {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		panic(fmt.Errorf("device-gateway: parse pgxpool config: %w", err))
	}
	cfg.MaxConns = poolMaxConns
	cfg.MaxConnLifetime = poolMaxConnLifetime
	cfg.MaxConnIdleTime = poolMaxConnIdleTime
	cfg.HealthCheckPeriod = poolHealthCheckPeriod

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		panic(fmt.Errorf("device-gateway: create pgxpool: %w", err))
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		panic(fmt.Errorf("device-gateway: ping pgxpool: %w", err))
	}
	return pool
}
