// Command device-gateway is the heitsi vehicle-telemetry gateway service and the
// canonical service template every later service is cloned from. This file is the
// composition root (D-11/D-12): it wires config → logger → pgxpool → HandlerConfig
// → HTTP server explicitly, top-to-bottom, with no DI framework and no global
// config side-effects. Phase 0 stands up only the observable service shell
// (health/ready, correlation-ID logging, role gating); the JT808 ingest path,
// NATS publishing, and domain routes are added by later phases at the seams left
// here.
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	sharedlogger "github.com/heitsi/heitsi/packages/shared-logger"
	"github.com/heitsi/heitsi/services/device-gateway/api"
	"github.com/heitsi/heitsi/services/device-gateway/db"
	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" database/sql driver
)

func main() {
	// -migrate runs the embedded goose up-migrations and exits. Migrations are
	// applied explicitly via this flag (a deploy/CLI step), never silently at
	// boot in a multi-instance deploy (RESEARCH anti-pattern).
	migrate := flag.Bool("migrate", false, "apply embedded goose migrations then exit")
	flag.Parse()

	ctx := context.Background()

	// 1. Config — typed, env-sourced, panics on a missing DATABASE_URL.
	cfg := MustLoadConfig()

	// 2. Logger — slog JSON handler; the base logger the correlation-ID
	//    middleware derives request-scoped children from. The DSN is never logged
	//    (threat T-00-10).
	logger := sharedlogger.New(cfg.LogLevel)
	// Make the base logger the slog default so LoggerFromContext falls back to it
	// (and any stray slog.Info call is structured JSON at the configured level).
	slog.SetDefault(logger)

	// 3. pgxpool — single DATABASE_URL DSN, Ping-verified; the /ready probe and
	//    domain repositories share it.
	pool := db.MustPool(ctx, cfg.DatabaseURL)
	defer pool.Close()

	// Optional explicit migration step (behind -migrate; acceptable for a
	// single-instance dev/deploy run). Uses a stdlib *sql.DB derived from the
	// pool's config so goose can drive it.
	if *migrate {
		if err := runMigrations(ctx, logger, cfg.DatabaseURL); err != nil {
			logger.Error("migrations failed", "error", err)
			os.Exit(1)
		}
		logger.Info("migrations applied")
		return
	}

	// 4. HandlerConfig — the single wiring seam (D-12) carrying the base logger
	//    and the pool. Later phases extend it with domain services.
	router := api.Handler(&api.HandlerConfig{
		Logger: logger,
		Pool:   pool,
	})

	// 5. Serve — explicit *http.Server with hardening timeouts (WR-02). A bare
	//    http.ListenAndServe sets no timeouts, leaving a slow-loris / resource
	//    exhaustion vector. ReadHeaderTimeout in particular bounds how long a
	//    client may dribble request headers.
	addr := ":" + cfg.Port
	srv := &http.Server{
		Addr:              addr,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	// Graceful shutdown: cancel on SIGINT/SIGTERM, drain in-flight requests via
	// srv.Shutdown so a deploy/restart does not drop connections mid-request.
	shutdownCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	serveErr := make(chan error, 1)
	go func() {
		logger.Info("device-gateway listening", "addr", addr, "log_level", cfg.LogLevel)
		serveErr <- srv.ListenAndServe()
	}()

	select {
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server exited", "error", err)
			os.Exit(1)
		}
	case <-shutdownCtx.Done():
		logger.Info("shutdown signal received, draining")
		stop() // restore default signal handling so a second signal force-quits
		drainCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := srv.Shutdown(drainCtx); err != nil {
			logger.Error("graceful shutdown failed", "error", err)
			os.Exit(1)
		}
		logger.Info("device-gateway stopped cleanly")
	}
}

// runMigrations opens a stdlib *sql.DB from the DSN and applies the embedded
// goose up-migrations. goose needs a database/sql handle (not a pgxpool), so we
// open one via pgx's stdlib driver for the duration of the migration run.
func runMigrations(ctx context.Context, logger *slog.Logger, dsn string) error {
	logger.Info("applying migrations")
	sqlDB, err := openSQLDB(dsn)
	if err != nil {
		return err
	}
	defer sqlDB.Close()
	return db.Migrate(ctx, sqlDB)
}

// openSQLDB opens a database/sql handle backed by the pgx stdlib driver
// (registered as "pgx" via the blank import above) for the given DSN. Kept
// separate so runMigrations stays readable.
func openSQLDB(dsn string) (*sql.DB, error) {
	return sql.Open("pgx", dsn)
}
