// Command customer-bff is the heitsi CUSTOMER read-API HTTP binary: a dedicated
// read-ONLY Chi server over the read_model tables — their fleet's tracking,
// alerts, device-health, and entitlement views. It is a separate process from the
// consumers (the sole writers) so the write-path and read-path are cleanly split
// (BFF-01); it never consumes NATS events and never touches the gateway
// write-path. It shares the api package with the admin/mobile BFFs and selects
// its surface via api.RouteSetCustomer — it does NOT expose the command-write
// route. RequireRole gates every route; WithTenant + FORCE RLS scopes every read.
//
// Composition root (D-11/D-12): config → logger → pgxpool → api.HandlerConfig →
// hardened *http.Server, with graceful shutdown via signal.NotifyContext +
// srv.Shutdown (cloning cmd/bff/main.go). The pool connects as the non-owner
// heitsi_app role in deployment so FORCE ROW LEVEL SECURITY polices every read.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	sharedlogger "github.com/heitsi/heitsi/packages/shared-logger"
	"github.com/heitsi/heitsi/services/device-gateway/api"
	"github.com/heitsi/heitsi/services/device-gateway/db"
)

func main() {
	ctx := context.Background()

	// 1. Config — typed, env-sourced; panics on a missing DATABASE_URL. No NATS.
	cfg := MustLoadConfig()

	// 2. Logger — slog JSON handler made the slog default (never logs the DSN).
	logger := sharedlogger.New(cfg.LogLevel)
	slog.SetDefault(logger)

	// 3. pgxpool — the read pool (heitsi_app role in deployment), Ping-verified.
	pool := db.MustPool(ctx, cfg.DatabaseURL)
	defer pool.Close()

	// 4. HandlerConfig — the single wiring seam (D-12); RouteSetCustomer mounts the
	//    read-only customer subset (fleet tracking/alerts/health + entitlements).
	router := api.Handler(&api.HandlerConfig{
		Logger:   logger,
		Pool:     pool,
		RouteSet: api.RouteSetCustomer,
	})

	// 5. Serve — explicit *http.Server with hardening timeouts (WR-02): a bare
	//    ListenAndServe sets none, leaving a slow-loris vector.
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
		logger.Info("customer-bff read-api listening", "addr", addr, "log_level", cfg.LogLevel)
		serveErr <- srv.ListenAndServe()
	}()

	select {
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) && shutdownCtx.Err() == nil {
			logger.Error("customer-bff server exited", "error", err)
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
		logger.Info("customer-bff stopped cleanly")
	}
}
