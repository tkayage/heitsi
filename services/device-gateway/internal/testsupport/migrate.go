package testsupport

import (
	"context"
	"database/sql"
	"testing"

	"github.com/heitsi/heitsi/services/device-gateway/db"
	_ "github.com/jackc/pgx/v5/stdlib" // register the "pgx" database/sql driver
)

// Migrate opens a stdlib *sql.DB over the owner/admin DSN (goose needs a
// database/sql handle, not a pgx pool) and applies every embedded goose
// migration. It is the seam StartPostgres's RunMigrations callers fill, reused
// by every schema/reference/partition/RLS integration test.
//
// Migrations run as the OWNER role (adminDSN) so DDL and table ownership are
// correct; RLS tests then connect as the non-owner heitsi_app role to prove
// FORCE ROW LEVEL SECURITY genuinely applies.
func Migrate(t *testing.T, ctx context.Context, adminDSN string) {
	t.Helper()
	sqlDB, err := sql.Open("pgx", adminDSN)
	if err != nil {
		t.Fatalf("open sql.DB for migrations: %v", err)
	}
	defer func() { _ = sqlDB.Close() }()

	if err := sqlDB.PingContext(ctx); err != nil {
		t.Fatalf("ping migration DB: %v", err)
	}
	if err := db.Migrate(ctx, sqlDB); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
}

// MigrateAndRollback applies all migrations then rolls them fully back, proving
// the goose Down path is clean. Used by the schema test's reversibility check.
func MigrateAndRollback(t *testing.T, ctx context.Context, adminDSN string) {
	t.Helper()
	sqlDB, err := sql.Open("pgx", adminDSN)
	if err != nil {
		t.Fatalf("open sql.DB for migrations: %v", err)
	}
	defer func() { _ = sqlDB.Close() }()

	if err := db.Migrate(ctx, sqlDB); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	if err := db.MigrateDown(ctx, sqlDB); err != nil {
		t.Fatalf("roll back migrations: %v", err)
	}
}
