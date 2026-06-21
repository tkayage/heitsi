package main

import (
	"time"

	"github.com/caarlos0/env/v11"
)

// Config holds the tracking consumer's runtime configuration, parsed from the
// environment via caarlos0/env (cloning the gateway's config.go pattern). The
// effect pool connects via DATABASE_URL as the non-owner heitsi_app role so FORCE
// RLS is genuinely policed on every read-model write.
type Config struct {
	DatabaseURL string `env:"DATABASE_URL,required"` // pgx DSN (heitsi_app role in deployment)
	NATSURL     string `env:"NATS_URL,required"`     // JetStream endpoint
	LogLevel    string `env:"LOG_LEVEL" envDefault:"info"`

	// GPSJumpMaxKMH is the implausible-speed ceiling for the GPS-jump filter (plan
	// 04-02 consumes it). A point implying a speed above this between two accepted
	// points is discarded before it affects route/distance. Default ~200 km/h.
	GPSJumpMaxKMH float64 `env:"GPS_JUMP_MAX_KMH" envDefault:"200"`
	// StopDebounce is how long speed must stay ~0 before a stop is confirmed (plan
	// 04-02 state machine). Default 180s.
	StopDebounce time.Duration `env:"STOP_DEBOUNCE_SECONDS" envDefault:"180s"`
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
