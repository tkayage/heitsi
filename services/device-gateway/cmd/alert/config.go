package main

import (
	"time"

	"github.com/caarlos0/env/v11"
)

// Config holds the alert consumer's runtime configuration, parsed from the
// environment via caarlos0/env (cloning cmd/tracking's config.go pattern). The effect
// pool connects via DATABASE_URL as the non-owner heitsi_app role so FORCE RLS is
// genuinely policed on every read_model.alert / notification_request write.
type Config struct {
	DatabaseURL string `env:"DATABASE_URL,required"` // pgx DSN (heitsi_app role in deployment)
	NATSURL     string `env:"NATS_URL,required"`     // JetStream endpoint
	LogLevel    string `env:"LOG_LEVEL" envDefault:"info"`

	// OverspeedLimitKMH is the speed (km/h) a vehicle must exceed for an overspeed
	// alert; OverspeedSustainSeconds is how long it must stay over that limit before
	// exactly one overspeed alert fires (ALR-01). A brief spike under the window
	// fires nothing.
	OverspeedLimitKMH       float64       `env:"OVERSPEED_LIMIT_KMH" envDefault:"100"`
	OverspeedSustainSeconds time.Duration `env:"OVERSPEED_SUSTAIN_SECONDS" envDefault:"10s"`
}

// MustLoadConfig parses the environment into a Config or panics. env:",required"
// panics on a missing DATABASE_URL / NATS_URL; envDefault supplies the rest.
func MustLoadConfig() Config {
	var c Config
	if err := env.Parse(&c); err != nil {
		panic(err)
	}
	return c
}
