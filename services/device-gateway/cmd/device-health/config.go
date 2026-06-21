package main

import (
	"github.com/caarlos0/env/v11"
)

// Config holds the device-health consumer's runtime configuration, parsed from the
// environment via caarlos0/env (cloning cmd/tracking's config.go pattern). The effect
// pool connects via DATABASE_URL as the non-owner heitsi_app role so FORCE RLS is
// genuinely policed on every read_model.device_health write. The device-health consumer
// has no tunable thresholds (it is a pure latest-snapshot upsert), so only the base
// DATABASE_URL / NATS_URL / LOG_LEVEL trio is needed.
type Config struct {
	DatabaseURL string `env:"DATABASE_URL,required"` // pgx DSN (heitsi_app role in deployment)
	NATSURL     string `env:"NATS_URL,required"`     // JetStream endpoint
	LogLevel    string `env:"LOG_LEVEL" envDefault:"info"`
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
