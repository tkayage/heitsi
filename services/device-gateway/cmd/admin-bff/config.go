package main

import "github.com/caarlos0/env/v11"

// Config holds the admin BFF read-API binary's runtime configuration (cloning
// cmd/bff/config.go). The admin BFF is an HTTP server over the read_model tables
// plus the admin-only command WRITE; it needs a DATABASE_URL and an HTTP port,
// but NO NATS_URL — BFFs never consume events (BFF-01).
//
// In deployment the DATABASE_URL MUST connect as the non-owner heitsi_app role so
// FORCE ROW LEVEL SECURITY genuinely polices every read (Pitfall 4).
type Config struct {
	DatabaseURL string `env:"DATABASE_URL,required"` // pgx DSN (heitsi_app role in deployment)
	Port        string `env:"PORT" envDefault:"8082"`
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
