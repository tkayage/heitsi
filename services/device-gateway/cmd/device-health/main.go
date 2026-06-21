// Command device-health is the Device-Health consumer binary: a durable JetStream pull
// consumer bound to telemetry.status.created on HEITSI_EVENTS that, per event, upserts a
// single read_model.device_health snapshot (online/gps/network/recording/storage/firmware)
// — deduped against read_model.processed_event in ONE WithTenant transaction so a
// redelivered status event produces exactly one snapshot effect (CDC-05). It is the third
// consumer cloned from the shared backbone (plan 04-01) with NO new infrastructure,
// closing ROADMAP success criterion #5.
//
// Composition root (D-11/D-12): config → logger → pgxpool → devicehealth.Handler →
// consumer.Consumer, wired top-to-bottom with no DI framework, run under a
// signal.NotifyContext shutdown ctx and gated so the deferred pool.Close never aborts an
// in-flight dedup/effect tx (mirrors cmd/tracking's drain).
//
// The effect pool MUST connect as the non-owner heitsi_app role in deployment so FORCE
// ROW LEVEL SECURITY genuinely polices every read_model.device_health write.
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
	"github.com/heitsi/heitsi/services/device-gateway/devicehealth"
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

	// 4. Handler — the device-health snapshot effect, implementing consumer.ApplyFunc.
	handler := devicehealth.NewHandler(logger)

	// 5. Consumer — durable pull on telemetry.status.created. The default (Term on a
	//    poison message) is safe here: device-health carries no SOS.
	cons := consumer.New(consumer.Config{
		NATSURL:       cfg.NATSURL,
		Durable:       "device-health",
		FilterSubject: "telemetry.status.created",
		Apply:         handler.Apply,
		Logger:        logger,
	}, pool)

	// 6. Run under the shared shutdown ctx; gate pool.Close on the run loop's exit so an
	//    in-flight dedup/effect tx is not aborted by the deferred Close.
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
			logger.Error("device-health consumer exited", "error", err)
			os.Exit(1)
		}
	case <-shutdownCtx.Done():
		logger.Info("shutdown signal received, draining")
		stop() // restore default signal handling so a second signal force-quits
		// Wait for the run loop to return (it stops cons.Consume and releases the NATS
		// connection) before the deferred pool.Close runs, so no in-flight dedup/effect
		// tx is aborted under it.
		select {
		case <-runErr:
			logger.Info("device-health consumer stopped")
		case <-time.After(15 * time.Second):
			logger.Warn("device-health consumer stop deadline exceeded; proceeding to shutdown")
		}
		logger.Info("device-health consumer stopped cleanly")
	}
}
