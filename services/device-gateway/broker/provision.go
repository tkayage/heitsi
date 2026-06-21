// Package broker owns the gateway's NATS JetStream bootstrap: it idempotently
// provisions the single HEITSI_EVENTS stream that captures every telemetry/device
// subject the CDC pipeline publishes. The stream is the source of truth for the
// bus topology and is created in Go (not by Debezium's sink — create-stream=false,
// Pitfall 2) so its subjects and retention are version-controlled and exact.
//
// JetStream drops any message published to a subject bound to no stream, so the
// provisioner must run at startup BEFORE Debezium begins publishing (RESEARCH Open
// Q#3). Per-service durable pull consumers are Phase 4 — only the stream is created
// here.
package broker

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// streamName is the single Limits-retention stream capturing all bus subjects.
const streamName = "HEITSI_EVENTS"

// Stream sizing (CONTEXT: tolerate a deploy/downtime window).
const (
	// streamMaxAge keeps events ~7 days so a durable consumer down for a deploy
	// window loses nothing (Limits retention — events persist independent of ack).
	streamMaxAge = 7 * 24 * time.Hour
	// streamMaxBytes disk-bounds the stream (1 GiB dev cap). Sized against real
	// throughput × retention before prod.
	streamMaxBytes = 1 << 30
	// connectTimeout bounds the startup NATS dial so a hung/slow endpoint cannot
	// stall boot indefinitely (WR-03).
	connectTimeout = 5 * time.Second
)

// streamSubjects are the wildcard subjects the one stream captures. The outbox
// subjects (telemetry.position.created, …, device.command.created, …) all fall
// under these two prefixes.
var streamSubjects = []string{"telemetry.>", "device.>"}

// Provisioner holds the JetStream context and logger needed to create/converge the
// stream. It mirrors the house constructor shape (session.NewService): a small
// struct built by New, deps injected, no global state.
type Provisioner struct {
	js     jetstream.JetStream
	logger *slog.Logger
}

// New builds a Provisioner over an existing JetStream context. The caller owns the
// NATS connection lifecycle; use Provision for the connect-and-provision one-shot
// at startup.
func New(js jetstream.JetStream, logger *slog.Logger) *Provisioner {
	return &Provisioner{js: js, logger: logger}
}

// EnsureStream idempotently creates or converges the HEITSI_EVENTS stream.
// CreateOrUpdateStream is idempotent by design: a second call with the same config
// returns no error and leaves the stream converged (CDC-01 infra).
func (p *Provisioner) EnsureStream(ctx context.Context) error {
	_, err := p.js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:      streamName,
		Subjects:  streamSubjects,
		Retention: jetstream.LimitsPolicy, // events persist independent of consumer ack
		Storage:   jetstream.FileStorage,
		MaxAge:    streamMaxAge,
		MaxBytes:  streamMaxBytes,
	})
	if err != nil {
		return fmt.Errorf("broker: ensure stream %s: %w", streamName, err)
	}
	if p.logger != nil {
		p.logger.Info("jetstream stream provisioned",
			"stream", streamName, "subjects", streamSubjects)
	}
	return nil
}

// Provision is the startup one-shot: connect to NATS, build a JetStream context,
// and ensure the stream exists. It is idempotent — re-running at every startup
// converges the stream rather than erroring. The NATS connection is closed before
// return (the gateway does not publish from Go; Debezium is the only publisher, so
// no long-lived connection is needed in this phase).
func Provision(ctx context.Context, natsURL string, logger *slog.Logger) error {
	// nats.Connect's default behavior can block on DNS/dial and ignores ctx; since
	// main.go calls this synchronously before the server starts, a hung/slow NATS
	// endpoint would stall boot with no way to abort (WR-03). Bound the connect with
	// an explicit timeout, disable connect-time retry so a dead endpoint fails fast,
	// and honor an already-cancelled ctx (e.g. shutdown during startup).
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("broker: connect nats %q: %w", natsURL, err)
	}
	nc, err := nats.Connect(natsURL,
		nats.Timeout(connectTimeout),
		nats.RetryOnFailedConnect(false),
	)
	if err != nil {
		return fmt.Errorf("broker: connect nats %q: %w", natsURL, err)
	}
	defer nc.Close()

	js, err := jetstream.New(nc)
	if err != nil {
		return fmt.Errorf("broker: new jetstream: %w", err)
	}
	return New(js, logger).EnsureStream(ctx)
}
