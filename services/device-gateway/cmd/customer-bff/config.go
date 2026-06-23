package main

import "github.com/caarlos0/env/v11"

// Config holds the customer BFF read-API binary's runtime configuration (cloning
// cmd/bff/config.go). The customer BFF is a READ-ONLY HTTP server over the
// read_model tables (their fleet's tracking/alerts/health + entitlements): it
// needs a DATABASE_URL and an HTTP port, but NO NATS_URL — BFFs never consume
// events (BFF-01).
//
// In deployment the DATABASE_URL MUST connect as the non-owner heitsi_app role so
// FORCE ROW LEVEL SECURITY genuinely polices every read (Pitfall 4).
type Config struct {
	DatabaseURL string `env:"DATABASE_URL,required"` // pgx DSN (heitsi_app role in deployment)
	Port        string `env:"PORT" envDefault:"8083"`
	LogLevel    string `env:"LOG_LEVEL" envDefault:"info"`

	// Auth wiring (06-03). AUTH_MODE selects the Authenticator the composition
	// root builds: the default "header" keeps the unauthenticated X-Tenant-ID/
	// X-Role dev seam (T-00-09) so existing tests/dev are unchanged; deployed
	// BFFs flip AUTH_MODE=oidc (a deploy change, not a code change) to verify a
	// real IdP Bearer token. OIDCIssuer is the discovery URL and OIDCAudience is
	// the Zitadel app/project client id the verifier enforces as `aud`; neither
	// is required because header mode needs none of them.
	AuthMode     string `env:"AUTH_MODE" envDefault:"header"`
	OIDCIssuer   string `env:"OIDC_ISSUER"`
	OIDCAudience string `env:"OIDC_AUDIENCE"`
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
