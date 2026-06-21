package main

import "github.com/caarlos0/env/v11"

// Config holds the BFF read-API binary's runtime configuration (cloning the
// gateway config.go pattern). The BFF is a READ-ONLY HTTP server over the
// read_model tables: it needs a DATABASE_URL and an HTTP port, but NO NATS_URL —
// the BFF never consumes events (consumers are the sole writers; BFF-01).
//
// In deployment the DATABASE_URL MUST connect as the non-owner heitsi_app role so
// FORCE ROW LEVEL SECURITY genuinely polices every read.
type Config struct {
	DatabaseURL string `env:"DATABASE_URL,required"` // pgx DSN (heitsi_app role in deployment)
	Port        string `env:"PORT" envDefault:"8081"`
	LogLevel    string `env:"LOG_LEVEL" envDefault:"info"`
}

// MustLoadConfig parses the environment into a Config or panics. env:",required"
// panics on a missing DATABASE_URL; envDefault supplies the rest.
func MustLoadConfig() Config {
	var c Config
	if err := env.Parse(&c); err != nil {
		panic(err)
	}
	return c
}
