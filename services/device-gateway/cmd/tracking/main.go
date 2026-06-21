// Command tracking is the Tracking consumer binary: a durable JetStream pull
// consumer bound to telemetry.position.created on HEITSI_EVENTS that, per event,
// upserts read_model.vehicle_latest_location and appends a read_model.route_point
// row — deduped against read_model.processed_event in ONE WithTenant transaction
// so a redelivered event produces exactly one effect (CDC-05). It is the first
// vertical slice that closes the heitsi spine device→DB→CDC→NATS→read model.
//
// Composition root (D-11/D-12): config → logger → pgxpool → tracking.Handler →
// consumer.Consumer, wired top-to-bottom with no DI framework, run under a
// signal.NotifyContext shutdown ctx and gated so the deferred pool.Close never
// aborts an in-flight dedup/effect tx (mirrors the gateway main.go drain).
//
// The effect pool MUST connect as the non-owner heitsi_app role in deployment so
// FORCE ROW LEVEL SECURITY genuinely polices every read-model write.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	sharedlogger "github.com/heitsi/heitsi/packages/shared-logger"
	"github.com/heitsi/heitsi/services/device-gateway/consumer"
	"github.com/heitsi/heitsi/services/device-gateway/db"
	"github.com/heitsi/heitsi/services/device-gateway/tracking"
)

func main() {
	ctx := context.Background()

	// 1. Config — typed, env-sourced; panics on a missing DATABASE_URL / NATS_URL.
	cfg := MustLoadConfig()

	// 2. Logger — slog JSON handler made the slog default (never logs the DSN).
	logger := sharedlogger.New(cfg.LogLevel)
	slog.SetDefault(logger)

	// 3. pgxpool — the effect pool (heitsi_app role in deployment), Ping-verified.
	pool := db.MustPool(ctx, cfg.DatabaseURL)
	defer pool.Close()

	// 4. Handler — the position effect, implementing consumer.ApplyFunc. The
	//    GPS-jump ceiling / stop debounce come from env config so the tracking
	//    state machine's thresholds are operator-tunable (plan 04-02).
	handler := tracking.NewHandler(logger).WithThresholds(tracking.Thresholds{
		GPSJumpMaxKmh: cfg.GPSJumpMaxKMH,
		StopDebounce:  cfg.StopDebounce,
	})

	// 5. Consumer — durable pull on telemetry.position.created.
	cons := consumer.New(consumer.Config{
		NATSURL:       cfg.NATSURL,
		Durable:       "tracking",
		FilterSubject: "telemetry.position.created",
		Apply:         handler.Apply,
		Logger:        logger,
	}, pool)

	// 6. Run under the shared shutdown ctx; gate pool.Close on the run loop's exit
	//    so an in-flight dedup/effect tx is not aborted by the deferred Close.
	shutdownCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	runErr := make(chan error, 1)
	go func() {
		runErr <- cons.Run(shutdownCtx)
	}()

	select {
	case err := <-runErr:
		// The run loop exited on its own (a bootstrap/connect error before shutdown):
		// fatal.
		if err != nil && shutdownCtx.Err() == nil {
			logger.Error("tracking consumer exited", "error", err)
			os.Exit(1)
		}
	case <-shutdownCtx.Done():
		logger.Info("shutdown signal received, draining")
		stop() // restore default signal handling so a second signal force-quits
		// Wait for the run loop to return (it stops cons.Consume and releases the
		// NATS connection) before the deferred pool.Close runs, so no in-flight
		// dedup/effect tx is aborted under it.
		select {
		case <-runErr:
			logger.Info("tracking consumer stopped")
		case <-time.After(15 * time.Second):
			logger.Warn("tracking consumer stop deadline exceeded; proceeding to shutdown")
		}
		logger.Info("tracking consumer stopped cleanly")
	}
}
