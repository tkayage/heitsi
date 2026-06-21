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

// streamName is the Limits-retention stream capturing all business bus subjects.
const streamName = "HEITSI_EVENTS"

// controlStreamName captures Debezium's CDC control-plane traffic — specifically
// the connector's INTERNAL periodic heartbeat message, published on
// `__debezium-heartbeat.<topic.prefix>` (e.g. __debezium-heartbeat.heitsi).
//
// WHY THIS STREAM EXISTS (debug debezium-heartbeat-503): Debezium's
// heartbeat.interval.ms emits a heartbeat MESSAGE into the change-event stream in
// addition to running heartbeat.action.query. The nats-jetstream sink (3.5.x) has
// no skip-heartbeat option, so it forwards that message to NATS. With no stream
// bound to `__debezium-heartbeat.>`, JetStream answers 503 No Responders and the
// connector stops the engine (it died ~10s after start on an idle stack). Binding
// this control stream gives the heartbeat publish a responder, keeping Debezium up
// indefinitely on a quiet stack — while the business HEITSI_EVENTS stream stays
// exactly telemetry.>+device.> (no control traffic pollutes the data stream).
const controlStreamName = "HEITSI_CDC_CONTROL"

// Stream sizing (CONTEXT: tolerate a deploy/downtime window).
const (
	// streamMaxAge keeps events ~7 days so a durable consumer down for a deploy
	// window loses nothing (Limits retention — events persist independent of ack).
	streamMaxAge = 7 * 24 * time.Hour
	// streamMaxBytes disk-bounds the stream (1 GiB dev cap). Sized against real
	// throughput × retention before prod.
	streamMaxBytes = 1 << 30
	// controlStreamMaxAge keeps heartbeat control messages only briefly — they have
	// no downstream consumer (they exist solely to give the heartbeat publish a
	// responder), so they are aggressively aged out.
	controlStreamMaxAge = time.Hour
	// controlStreamMaxBytes tightly disk-bounds the control stream; with discard=old
	// the oldest heartbeats roll off and the stream never grows unbounded.
	controlStreamMaxBytes = 16 << 20 // 16 MiB
	// connectTimeout bounds the startup NATS dial so a hung/slow endpoint cannot
	// stall boot indefinitely (WR-03).
	connectTimeout = 5 * time.Second
)

// streamSubjects are the wildcard subjects the business stream captures. The outbox
// subjects (telemetry.position.created, …, device.command.created, …) all fall
// under these two prefixes.
var streamSubjects = []string{"telemetry.>", "device.>"}

// controlStreamSubjects captures Debezium's internal heartbeat subject family. The
// concrete subject is `__debezium-heartbeat.<topic.prefix>`; the wildcard tolerates
// any topic.prefix without re-provisioning.
var controlStreamSubjects = []string{"__debezium-heartbeat.>"}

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

// EnsureStream idempotently creates or converges BOTH JetStream streams the CDC
// pipeline needs: the business HEITSI_EVENTS stream (telemetry.>+device.>) and the
// HEITSI_CDC_CONTROL stream (__debezium-heartbeat.>) that absorbs Debezium's
// internal heartbeat publishes (debug debezium-heartbeat-503 — without it the sink
// 503s on the first heartbeat tick and the connector stops). CreateOrUpdateStream is
// idempotent by design: a second call with the same config returns no error and
// leaves the stream converged (CDC-01 infra).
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

	// Control stream for Debezium's internal heartbeat. discard=old + tight bounds
	// keep it from growing unbounded; it has no downstream consumer.
	_, err = p.js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:      controlStreamName,
		Subjects:  controlStreamSubjects,
		Retention: jetstream.LimitsPolicy,
		Storage:   jetstream.FileStorage,
		MaxAge:    controlStreamMaxAge,
		MaxBytes:  controlStreamMaxBytes,
		Discard:   jetstream.DiscardOld,
	})
	if err != nil {
		return fmt.Errorf("broker: ensure stream %s: %w", controlStreamName, err)
	}
	if p.logger != nil {
		p.logger.Info("jetstream stream provisioned",
			"stream", controlStreamName, "subjects", controlStreamSubjects)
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
