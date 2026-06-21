package main

import (
	"github.com/caarlos0/env/v11"
)

// Config holds the notification consumer's runtime configuration, parsed from the
// environment via caarlos0/env (cloning cmd/alert's config.go pattern). The effect pool
// connects via DATABASE_URL as the non-owner heitsi_app role so FORCE RLS is genuinely
// policed on every read_model.notification_delivery / notification_request access.
//
// The Sender providers are config-gated: the LogSender is the DEFAULT (credential-free)
// so docker compose up + an alert produces a visible delivery with NO external accounts.
// SMTP (go-mail) and Twilio (twilio-go) are constructed ONLY when their *_PROVIDER is
// set to smtp/twilio — the log path needs none of the SMTP/Twilio keys.
type Config struct {
	DatabaseURL string `env:"DATABASE_URL,required"` // pgx DSN (heitsi_app role in deployment)
	NATSURL     string `env:"NATS_URL,required"`     // JetStream endpoint
	LogLevel    string `env:"LOG_LEVEL" envDefault:"info"`

	// Provider selection. Default "log" → the credential-free LogSender.
	EmailProvider string `env:"NOTIFY_EMAIL_PROVIDER" envDefault:"log"` // log|smtp
	SMSProvider   string `env:"NOTIFY_SMS_PROVIDER"   envDefault:"log"` // log|twilio

	// SMTP keys — read ONLY when EmailProvider=smtp (go-mail; STARTTLS).
	SMTPHost     string `env:"SMTP_HOST"`
	SMTPPort     int    `env:"SMTP_PORT" envDefault:"587"`
	SMTPUsername string `env:"SMTP_USERNAME"`
	SMTPPassword string `env:"SMTP_PASSWORD"`
	SMTPFrom     string `env:"SMTP_FROM"`

	// Twilio keys — read ONLY when SMSProvider=twilio (twilio-go; HTTPS).
	TwilioAccountSID string `env:"TWILIO_ACCOUNT_SID"`
	TwilioAuthToken  string `env:"TWILIO_AUTH_TOKEN"`
	TwilioFrom       string `env:"TWILIO_FROM"`
}

// MustLoadConfig parses the environment into a Config or panics. env:",required"
// panics on a missing DATABASE_URL / NATS_URL; envDefault supplies the rest (provider
// defaults to "log" so no SMTP/Twilio credentials are required to run).
func MustLoadConfig() Config {
	var c Config
	if err := env.Parse(&c); err != nil {
		panic(err)
	}
	return c
}
