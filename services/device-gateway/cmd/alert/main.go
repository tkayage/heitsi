// Command alert is the Alert consumer binary: a durable JetStream pull consumer bound
// to telemetry.alarm/position/status.created on HEITSI_EVENTS that detects overspeed
// (sustained), ignition transitions, and SOS, runs each through a new→acknowledged→
// resolved lifecycle, and writes a notification_request per matched severity→channel
// rule — all deduped against read_model.processed_event in ONE WithTenant transaction
// (CDC-05). It clones the cmd/tracking composition root.
//
// SOS is the HIGHEST priority and is NEVER dropped (ALR-03, threat T-04-09): the alarm
// branch checks the SOS predicate FIRST, SOS uses a plain INSERT (distinct presses are
// distinct rows), and the consumer is configured NoTermOnParseError so a poison
// (unparseable) message — which might be an SOS — Naks and redelivers rather than
// being Term'd away.
//
// ALR-06 (AI/ADAS alarm ingestion) is DEFERRED: only the alert_source schema seam
// exists. This binary binds NO AI subject and runs NO AI detector.
//
// The effect pool MUST connect as the non-owner heitsi_app role in deployment so FORCE
// ROW LEVEL SECURITY genuinely polices every read_model write.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	sharedlogger "github.com/heitsi/heitsi/packages/shared-logger"
	"github.com/heitsi/heitsi/services/device-gateway/alert"
	"github.com/heitsi/heitsi/services/device-gateway/consumer"
	"github.com/heitsi/heitsi/services/device-gateway/db"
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

	// 4. Handler — the alert effect (detectors + lifecycle + notification request),
	//    implementing consumer.ApplyFunc. The overspeed limit / sustain window come
	//    from env config so the detection thresholds are operator-tunable.
	handler := alert.NewHandler(cfg.OverspeedLimitKMH, cfg.OverspeedSustainSeconds, logger)

	// 5. Consumer — durable pull on alarm/position/status. NoTermOnParseError so a
	//    poison message (possibly SOS) is Nak'd, never Term'd (ALR-03).
	cons := consumer.New(consumer.Config{
		NATSURL: cfg.NATSURL,
		Durable: "alert",
		FilterSubjects: []string{
			"telemetry.alarm.created",
			"telemetry.position.created",
			"telemetry.status.created",
		},
		Apply:              handler.Apply,
		Logger:             logger,
		NoTermOnParseError: true,
	}, pool)

	// 6. OfflineSweeper — the absence-of-event detections (ALR-04 / ALR-05): a ticker
	//    over device_latest_state.last_seen_at (offline) + the latest device_status_event
	//    per device (gps-lost / net-lost). It runs alongside the consumer on the SAME
	//    effect pool and does NO boot-time work (clone session.Sweeper — no false offline
	//    on restart). Each per-device alert write goes through WithTenant (RLS-policed)
	//    even though the scan is the one sanctioned tenant-unscoped read.
	sweeper := alert.NewOfflineSweeper(pool, logger, cfg.SweepInterval, cfg.OfflineCutoff)

	// 7. Run both under the shared shutdown ctx; gate pool.Close on BOTH loops' exit so
	//    no in-flight dedup/effect or sweep tx is aborted by the deferred Close.
	shutdownCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	runErr := make(chan error, 1)
	go func() {
		runErr <- cons.Run(shutdownCtx)
	}()

	sweepDone := make(chan struct{})
	go func() {
		sweeper.Run(shutdownCtx)
		close(sweepDone)
	}()

	select {
	case err := <-runErr:
		// The run loop exited on its own (a bootstrap/connect error before shutdown):
		// fatal.
		if err != nil && shutdownCtx.Err() == nil {
			logger.Error("alert consumer exited", "error", err)
			os.Exit(1)
		}
	case <-shutdownCtx.Done():
		logger.Info("shutdown signal received, draining")
		stop() // restore default signal handling so a second signal force-quits
		select {
		case <-runErr:
			logger.Info("alert consumer stopped")
		case <-time.After(15 * time.Second):
			logger.Warn("alert consumer stop deadline exceeded; proceeding to shutdown")
		}
		// Drain the sweeper too before the deferred pool.Close runs.
		select {
		case <-sweepDone:
			logger.Info("offline sweeper stopped")
		case <-time.After(15 * time.Second):
			logger.Warn("offline sweeper stop deadline exceeded; proceeding to shutdown")
		}
		logger.Info("alert consumer stopped cleanly")
	}
}
