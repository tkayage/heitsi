package main

import (
	"log/slog"
	"os"
	"time"

	"github.com/caarlos0/env/v11"
)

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

	// HeartbeatTimeout is the window after a device's last_seen_at before the sweep
	// (plan 02) flips it offline. It MUST be >= the tcp read deadline (~180s) so a
	// quiet connection is reaped by the read deadline before the sweep offlines it
	// (Pitfall 2). caarlos0/env parses a Go duration string like "180s" natively.
	HeartbeatTimeout time.Duration `env:"HEARTBEAT_TIMEOUT" envDefault:"180s"`
	// SweepInterval is how often the offline sweep runs (plan 02).
	SweepInterval time.Duration `env:"SWEEP_INTERVAL" envDefault:"30s"`
	// GatewayInstanceID identifies this gateway replica; stamped onto every session
	// row as gateway_instance_id (gateway-controlled, never device-supplied).
	// Defaults to os.Hostname() when empty — K8s sets HOSTNAME to the pod name
	// (Assumption A1).
	GatewayInstanceID string `env:"GATEWAY_INSTANCE_ID"`

	// SlotName is the Postgres replication slot the CDC-04 slot monitor (plan 03-02)
	// probes via pg_replication_slots. It MUST match Debezium's
	// debezium.source.slot.name (infrastructure/docker/debezium/application.properties).
	SlotName string `env:"SLOT_NAME" envDefault:"heitsi_outbox_slot"`
	// MonitorInterval is how often the slot monitor probes the slot's health and
	// emits an alert if it is inactive or its WAL is unreserved/lost.
	MonitorInterval time.Duration `env:"MONITOR_INTERVAL" envDefault:"30s"`
}

// tcpReadDeadline mirrors tcp.readDeadline (180s); HeartbeatTimeout must be at
// least this so a quiet connection is reaped by the read deadline before the
// sweep would offline it (Pitfall 2). Kept here to avoid importing the tcp
// package into the config layer.
const tcpReadDeadline = 180 * time.Second

// MustLoadConfig parses the environment into a Config or panics. env:",required"
// replaces pakacha's MustGetEnv panic-on-missing; envDefault replaces
// GetEnvWithDefault. After parsing it defaults GatewayInstanceID to the hostname
// and warns (does not fail) on a HeartbeatTimeout < the tcp read deadline.
func MustLoadConfig() Config {
	var c Config
	if err := env.Parse(&c); err != nil {
		panic(err)
	}
	if c.GatewayInstanceID == "" {
		if h, err := os.Hostname(); err == nil {
			c.GatewayInstanceID = h
		}
	}
	if c.HeartbeatTimeout < tcpReadDeadline {
		slog.Warn("HEARTBEAT_TIMEOUT is below the tcp read deadline; quiet connections may be offlined by the sweep before the read deadline reaps them",
			"heartbeat_timeout", c.HeartbeatTimeout, "tcp_read_deadline", tcpReadDeadline)
	}
	return c
}
