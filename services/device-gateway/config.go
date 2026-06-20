package main

import "github.com/caarlos0/env/v11"

// Config holds the device-gateway runtime configuration, parsed from the
// environment via caarlos0/env (replacing pakacha's viper string-bag per the
// PATTERNS config.go translation). A single DATABASE_URL DSN is consumed
// directly by pgxpool.New rather than assembled from host/port/user fragments.
type Config struct {
	Port        string `env:"PORT" envDefault:"8080"`
	TCPPort     string `env:"TCP_PORT" envDefault:"6808"` // JT/T 808 device listener
	LogLevel    string `env:"LOG_LEVEL" envDefault:"info"`
	DatabaseURL string `env:"DATABASE_URL,required"` // pgx DSN, e.g. postgres://...
	// NATSURL is a forward-compat seam for Phase 3; unused in Phase 0.
	NATSURL string `env:"NATS_URL"`
}

// MustLoadConfig parses the environment into a Config or panics. env:",required"
// replaces pakacha's MustGetEnv panic-on-missing; envDefault replaces
// GetEnvWithDefault.
func MustLoadConfig() Config {
	var c Config
	if err := env.Parse(&c); err != nil {
		panic(err)
	}
	return c
}
