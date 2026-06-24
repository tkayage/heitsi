// Package live is the in-process JetStream → SSE fan-out hub powering the customer
// portal's live-update stream (SSE-01). It tails the business event stream and
// fans each envelope out, tenant-isolated, to the per-connection channels the SSE
// handler subscribes.
//
// It clones the consumer.go JetStream bootstrap (nats.Connect → jetstream.New →
// js.Stream → CreateOrUpdateConsumer → cons.Consume → consumeCtx.Stop) but INVERTS
// the durable-write consumers it copies: the hub is a READ-ONLY tail, so it uses an
// EPHEMERAL consumer (no Durable), acks every message immediately, and writes NO
// database row and runs NO dedup — there is no effect to gate an ack on. The only
// invariant it enforces is tenant isolation: an envelope reaches ONLY the
// subscribers registered under env.TenantID (threat T-09-04).
package live

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	events "github.com/heitsi/heitsi/packages/shared-events"
	"github.com/google/uuid"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// streamName is the single business stream the hub tails; it is provisioned by
// broker.EnsureStream (telemetry.> + device.>). Same constant the durable consumers
// bind against — the hub just reads a filtered, ephemeral slice of it.
const streamName = "HEITSI_EVENTS"

const (
	// connectTimeout bounds the startup NATS dial so a hung endpoint cannot stall
	// the hub's Run (mirrors consumer.go's connect bound).
	connectTimeout = 5 * time.Second
	// subscriberBuffer is the per-connection channel depth. A browser that falls
	// behind by more than this many frames drops frames (non-blocking send) rather
	// than stalling the whole fan-out (threat T-09-06, the slow-subscriber pitfall).
	subscriberBuffer = 64
)

// hubFilterSubjects are the subjects the ephemeral consumer tails: live position
// deltas drive the map, alarm events drive the "alert changed" nudge that makes the
// client refetch /alerts (the hub never reads the DB — it emits a lightweight
// changed-event only).
var hubFilterSubjects = []string{
	"telemetry.position.created",
	"telemetry.alarm.created",
}

// Event is the projection of an Envelope the SSE frame carries. It is deliberately
// minimal: the event type (the SSE `event:` field) plus the vehicle id and the raw
// payload (the SSE `data:` field). For alarm events the client treats it as an
// "alert changed for this vehicle" nudge and refetches /alerts — the hub does no DB
// read of its own (RESEARCH A2).
type Event struct {
	EventType string          `json:"event_type"`
	VehicleID *uuid.UUID      `json:"vehicle_id,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

// Hub is a tenant-keyed pub-sub fan-out. Subscribers register a buffered channel
// under their (verified-token) tenant; Broadcast delivers an envelope to ONLY the
// channels registered under env.TenantID via a non-blocking send. The zero Hub is
// not usable — build one with New.
type Hub struct {
	cfg    Config
	logger *slog.Logger

	mu   sync.RWMutex
	subs map[uuid.UUID]map[chan Event]struct{}
}

// Config carries what the hub needs to dial NATS and tail the stream. NATSURL is
// the broker endpoint; an empty NATSURL means Run is never called (SSE disabled) —
// the fan-out half (Subscribe/Broadcast/Unsubscribe) works without any NATS.
type Config struct {
	NATSURL string
	Logger  *slog.Logger
}

// New builds a Hub. A nil logger is tolerated (defaults to slog.Default) so the
// pure fan-out path is usable in unit tests with New(nil)-style construction; the
// production composition root passes a real Config via NewWithConfig.
func New(logger *slog.Logger) *Hub {
	if logger == nil {
		logger = slog.Default()
	}
	return &Hub{
		cfg:    Config{Logger: logger},
		logger: logger,
		subs:   make(map[uuid.UUID]map[chan Event]struct{}),
	}
}

// NewWithConfig builds a Hub from a full Config (the production path: it carries the
// NATSURL so Run can dial the broker).
func NewWithConfig(cfg Config) *Hub {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Hub{
		cfg:    cfg,
		logger: logger,
		subs:   make(map[uuid.UUID]map[chan Event]struct{}),
	}
}

// Subscribe registers and returns a buffered channel for tenantID. The caller MUST
// pass the SAME channel to Unsubscribe when the connection ends so the hub releases
// it. The tenant MUST come from the verified-token TenantFromContext — never a
// client-supplied header/query (threat T-09-05).
func (h *Hub) Subscribe(tenantID uuid.UUID) chan Event {
	ch := make(chan Event, subscriberBuffer)
	h.mu.Lock()
	defer h.mu.Unlock()
	set, ok := h.subs[tenantID]
	if !ok {
		set = make(map[chan Event]struct{})
		h.subs[tenantID] = set
	}
	set[ch] = struct{}{}
	return ch
}

// Unsubscribe removes ch from tenantID's subscriber set and closes it, so a
// per-connection reader observes the close and exits. Removing the channel BEFORE
// closing it (under the lock) guarantees Broadcast never sends to a closed channel
// (which would panic). Unsubscribing an unknown tenant/channel is a no-op.
func (h *Hub) Unsubscribe(tenantID uuid.UUID, ch chan Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	set, ok := h.subs[tenantID]
	if !ok {
		return
	}
	if _, ok := set[ch]; !ok {
		return
	}
	delete(set, ch)
	if len(set) == 0 {
		delete(h.subs, tenantID)
	}
	close(ch)
}

// Broadcast delivers env, projected to an Event, to every channel registered under
// env.TenantID — and to NO other tenant's channels (the isolation invariant). The
// send is NON-BLOCKING: a subscriber whose buffer is full drops this frame rather
// than stalling the fan-out (threat T-09-06). It holds only the read lock, so
// concurrent Subscribe/Unsubscribe (write lock) are serialized against it and a
// channel can never be closed mid-send.
func (h *Hub) Broadcast(env events.Envelope) {
	ev := Event{
		EventType: env.EventType,
		VehicleID: env.VehicleID,
		Payload:   env.Payload,
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for ch := range h.subs[env.TenantID] {
		select {
		case ch <- ev:
		default:
			// Slow/abandoned subscriber: drop the frame for this connection only.
		}
	}
}

// SubscriberCount returns the total number of registered subscriber channels across
// all tenants. It exists for observability and to let a test wait until every
// expected connection has subscribed before broadcasting (avoiding a broadcast-races-
// subscribe flake).
func (h *Hub) SubscriberCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	n := 0
	for _, set := range h.subs {
		n += len(set)
	}
	return n
}

// Run dials NATS, binds an EPHEMERAL pull consumer on the hub's filter subjects of
// HEITSI_EVENTS, and drains it via cons.Consume until ctx is cancelled. It clones
// consumer.go's bootstrap but inverts it for read-only fan-out: NO Durable
// (ephemeral — a fresh tail per process, GC'd when the connection drops), and the
// callback acks immediately because there is no DB effect to gate the ack on. The
// connection is held for the lifetime of the run (a long-lived reader); it returns
// when ctx is done (clean shutdown) or on a fatal bootstrap error.
func (h *Hub) Run(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("live hub: connect nats %q: %w", h.cfg.NATSURL, err)
	}
	nc, err := nats.Connect(h.cfg.NATSURL,
		nats.Timeout(connectTimeout),
		nats.RetryOnFailedConnect(false),
	)
	if err != nil {
		return fmt.Errorf("live hub: connect nats %q: %w", h.cfg.NATSURL, err)
	}
	defer nc.Close()

	js, err := jetstream.New(nc)
	if err != nil {
		return fmt.Errorf("live hub: new jetstream: %w", err)
	}

	stream, err := js.Stream(ctx, streamName)
	if err != nil {
		return fmt.Errorf("live hub: get stream %s: %w", streamName, err)
	}

	// Ephemeral consumer: NO Durable. Each hub process gets a fresh live tail that
	// JetStream reclaims when the consumer goes idle on disconnect — the inversion
	// of the durable+deduped write consumers this clones (read-only fan-out keeps no
	// position).
	cons, err := stream.CreateOrUpdateConsumer(ctx, jetstream.ConsumerConfig{
		AckPolicy:      jetstream.AckExplicitPolicy,
		FilterSubjects: hubFilterSubjects,
		// DeliverPolicy defaults to DeliverAll; the live UI only cares about new
		// frames, but replaying the recent window on connect is harmless and the SSE
		// client is idempotent (it re-renders the latest position per vehicle).
	})
	if err != nil {
		return fmt.Errorf("live hub: create ephemeral consumer: %w", err)
	}

	consumeCtx, err := cons.Consume(func(msg jetstream.Msg) {
		var env events.Envelope
		if err := json.Unmarshal(msg.Data(), &env); err != nil {
			// A poison frame on the LIVE tail is dropped (Term): there is no DB effect
			// and no SOS guarantee here (the durable alert consumer owns SOS delivery,
			// ALR-03). Dropping it keeps the read-only tail moving.
			h.logger.Error("live hub: unparseable envelope, terminating", "error", err)
			_ = msg.Term()
			return
		}
		h.Broadcast(env)
		// Read-only tail: ack immediately. There is no effect to gate the ack on, so
		// at-least-once redelivery would only re-broadcast an idempotent frame.
		_ = msg.Ack()
	})
	if err != nil {
		return fmt.Errorf("live hub: start consume: %w", err)
	}
	defer consumeCtx.Stop()

	h.logger.Info("live hub running", "filter_subjects", hubFilterSubjects)

	<-ctx.Done()
	h.logger.Info("live hub stopping")
	return nil
}
