// Command notification is the Notification consumer binary: the 5th clone of the
// durable-pull idempotent consumer spine (Durable="notification") bound to
// telemetry.alarm.created on HEITSI_EVENTS. Per alarm it DRAINS the tenant's pending
// read_model.notification_request rows (OQ1 option a, LOCKED — it binds the alarm
// subject and reads the request read model; it does NOT add a notification.requested
// outbox subject and does NOT touch the alert service or ingest/outbox.go's allow-list)
// and runs each through dedup → volume → record-before-send → send → status, all
// deduped against read_model.processed_event (consumer="notification") in ONE WithTenant
// transaction (CDC-05). It clones the cmd/alert composition root.
//
// The Sender is pluggable and config-gated: the LogSender is the DEFAULT
// (credential-free) so `docker compose up` + an alert yields a visible "notification
// delivered (log)" line with NO external accounts. NOTIFY_EMAIL_PROVIDER=smtp selects
// go-mail (STARTTLS); NOTIFY_SMS_PROVIDER=twilio selects twilio-go (HTTPS) — those
// vendor clients are constructed ONLY when selected, so the log path imports neither.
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
	"github.com/heitsi/heitsi/services/device-gateway/consumer"
	"github.com/heitsi/heitsi/services/device-gateway/db"
	"github.com/heitsi/heitsi/services/device-gateway/notification"
	"github.com/heitsi/heitsi/services/device-gateway/subscription"
)

func main() {
	ctx := context.Background()

	// 1. Config — typed, env-sourced; panics on a missing DATABASE_URL / NATS_URL.
	cfg := MustLoadConfig()

	// 2. Logger — slog JSON handler made the slog default (never logs the DSN/creds).
	logger := sharedlogger.New(cfg.LogLevel)
	slog.SetDefault(logger)

	// 3. pgxpool — the effect pool (heitsi_app role in deployment), Ping-verified.
	pool := db.MustPool(ctx, cfg.DatabaseURL)
	defer pool.Close()

	// 4. Senders — the LogSender DEFAULT per channel, overridden only when a provider
	//    is config-selected. A misconfigured SMTP provider fails fast at boot.
	senders := buildSenders(cfg, logger)

	// 5. Handler — the notification effect (dedup → volume → record-before-send → send
	//    → status), implementing consumer.ApplyFunc. The 05-02 subscription Service is
	//    the volume gate (NTF-04), consulted on the same WithTenant qtx.
	handler := notification.NewHandler(subscription.NewService(), senders, nil, logger)

	// 6. Consumer — durable pull on telemetry.alarm.created. NoTermOnParseError so a
	//    poison message (an alarm may carry critical context) Naks rather than Term's.
	cons := consumer.New(consumer.Config{
		NATSURL:            cfg.NATSURL,
		Durable:            "notification",
		FilterSubjects:     []string{"telemetry.alarm.created"},
		Apply:              handler.Apply,
		Logger:             logger,
		NoTermOnParseError: true,
	}, pool)

	// 7. Run under the shared shutdown ctx; gate pool.Close on the run loop's exit.
	shutdownCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	runErr := make(chan error, 1)
	go func() {
		runErr <- cons.Run(shutdownCtx)
	}()

	select {
	case err := <-runErr:
		if err != nil && shutdownCtx.Err() == nil {
			logger.Error("notification consumer exited", "error", err)
			os.Exit(1)
		}
	case <-shutdownCtx.Done():
		logger.Info("shutdown signal received, draining")
		stop() // restore default signal handling so a second signal force-quits
		select {
		case <-runErr:
			logger.Info("notification consumer stopped")
		case <-time.After(15 * time.Second):
			logger.Warn("notification consumer stop deadline exceeded; proceeding to shutdown")
		}
		logger.Info("notification consumer stopped cleanly")
	}
}

// buildSenders constructs the per-channel Sender map. The LogSender is the DEFAULT for
// both channels (credential-free). NOTIFY_EMAIL_PROVIDER=smtp swaps the email channel to
// go-mail; NOTIFY_SMS_PROVIDER=twilio swaps the sms channel to twilio-go. A misconfigured
// SMTP provider panics at boot (fail-fast) rather than silently dropping notifications.
func buildSenders(cfg Config, logger *slog.Logger) map[string]notification.Sender {
	log := notification.NewLogSender(logger)
	senders := map[string]notification.Sender{
		notification.ChannelEmail: log,
		notification.ChannelSMS:   log,
	}

	if cfg.EmailProvider == "smtp" {
		smtp, err := notification.NewSMTPSender(notification.SMTPConfig{
			Host:     cfg.SMTPHost,
			Port:     cfg.SMTPPort,
			Username: cfg.SMTPUsername,
			Password: cfg.SMTPPassword,
			From:     cfg.SMTPFrom,
		})
		if err != nil {
			panic(err)
		}
		senders[notification.ChannelEmail] = smtp
		logger.Info("notification: email provider = smtp (go-mail)")
	}

	if cfg.SMSProvider == "twilio" {
		senders[notification.ChannelSMS] = notification.NewTwilioSender(notification.TwilioConfig{
			AccountSID: cfg.TwilioAccountSID,
			AuthToken:  cfg.TwilioAuthToken,
			From:       cfg.TwilioFrom,
		})
		logger.Info("notification: sms provider = twilio (twilio-go)")
	}

	return senders
}
