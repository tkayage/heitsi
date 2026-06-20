// Package db holds the device-gateway database setup helpers: the embedded
// goose migration runner (Migrate) and, in later plans, the pgxpool factory.
//
// Migrations are authored as goose plain-SQL up/down files under ../migrations
// and embedded so a single binary carries its own schema. Migrate is invoked
// explicitly (CLI/deploy step or test harness), never silently at app boot in a
// multi-instance deploy (RESEARCH anti-pattern + Pattern "Embedded goose").
package db

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/heitsi/heitsi/services/device-gateway/migrations"
	"github.com/pressly/goose/v3"
)

// migrationsDir is the directory within the embedded migrations.FS that holds
// the goose *.sql files. The FS is rooted at the migrations package directory,
// so the files sit at its top level (".").
const migrationsDir = "."

// Migrate applies all up-migrations embedded under the migrations package
// against the given *sql.DB (a stdlib handle, e.g. opened via pgx's stdlib
// driver). It sets the goose base FS to the embedded migrations and the postgres
// dialect, then runs goose.Up. The goose version table lives in the default
// `public` schema so it survives a `DROP SCHEMA gateway CASCADE` on a Down.
func Migrate(ctx context.Context, sqlDB *sql.DB) error {
	goose.SetBaseFS(migrations.FS)
	if err := goose.SetDialect("postgres"); err != nil {
		return fmt.Errorf("set goose dialect: %w", err)
	}
	if err := goose.UpContext(ctx, sqlDB, migrationsDir); err != nil {
		return fmt.Errorf("goose up: %w", err)
	}
	return nil
}

// MigrateDown rolls every migration back to the empty state. It is used by the
// schema tests to prove the migrations are reversible (goose Down reverses
// cleanly), and is otherwise not part of the normal deploy path.
func MigrateDown(ctx context.Context, sqlDB *sql.DB) error {
	goose.SetBaseFS(migrations.FS)
	if err := goose.SetDialect("postgres"); err != nil {
		return fmt.Errorf("set goose dialect: %w", err)
	}
	if err := goose.DownToContext(ctx, sqlDB, migrationsDir, 0); err != nil {
		return fmt.Errorf("goose down: %w", err)
	}
	return nil
}
