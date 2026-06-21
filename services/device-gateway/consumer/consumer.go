package consumer

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	events "github.com/heitsi/heitsi/packages/shared-events"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/jackc/pgx/v5/pgxpool"
)

// streamName is the single business stream every consumer binds against; it is
// provisioned by broker.EnsureStream (telemetry.> + device.>).
const streamName = "HEITSI_EVENTS"

const (
	// connectTimeout bounds the startup NATS dial so a hung endpoint cannot stall
	// boot (mirrors broker/provision.go's WR-03 connect bound).
	connectTimeout = 5 * time.Second
	// ackWait is the redelivery window: if the dedup+effect tx (and ack) does not
	// complete within it, JetStream redelivers — which the processed_event dedup
	// renders into a single effect (CDC-05).
	ackWait = 30 * time.Second
	// maxAckPending bounds in-flight unacked messages (backpressure, threat
	// T-04-03 DoS mitigation).
	maxAckPending = 256
)

// Config carries everything a consumer needs to bootstrap and run. FilterSubject
// is the single subject (tracking/device-health); FilterSubjects (plural) binds
// several to one durable (alert). Exactly one of them is set.
type Config struct {
	NATSURL        string
	Durable        string   // JetStream durable consumer name, e.g. "tracking"
	FilterSubject  string   // singular subject bind (mutually exclusive with FilterSubjects)
	FilterSubjects []string // plural subject bind (alert)
	Apply          ApplyFunc
	Logger         *slog.Logger
	// NoTermOnParseError, when true, makes an UNPARSEABLE envelope Nak (redeliver)
	// instead of Term (drop). The alert consumer sets this so a poison SOS-bearing
	// message is NEVER dropped from redelivery (ALR-03 / RESEARCH Pitfall 3, threat
	// T-04-09). The default (false) Term's poison messages to bound redelivery —
	// safe for consumers that carry no SOS (tracking/device-health). MaxDeliver is
	// already -1, so a Nak'd message redelivers indefinitely under back-pressure
	// rather than being silently lost.
	NoTermOnParseError bool
}

// Consumer is the durable pull consumer + run loop. It holds the effect pool
// (the consumer connects as the non-owner heitsi_app role so FORCE RLS is
// genuinely policed) and the sqlc querier rebound per-tx inside Dedup.
type Consumer struct {
	cfg    Config
	pool   *pgxpool.Pool
	q      *sqlc.Queries
	logger *slog.Logger
}

// New builds a Consumer over an effect pool. The pool MUST be a heitsi_app
// (non-owner) connection in deployment so RLS polices every write.
func New(cfg Config, pool *pgxpool.Pool) *Consumer {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Consumer{cfg: cfg, pool: pool, q: sqlc.New(pool), logger: logger}
}

// Run connects to NATS, binds a durable pull consumer on the configured
// subject(s) of HEITSI_EVENTS, and drains it via cons.Consume until ctx is
// cancelled. The connection is held for the lifetime of the run (consumers INVERT
// broker/provision.go's close-after-provision — they are long-lived readers). It
// returns when ctx is done (clean shutdown) or on a fatal bootstrap error.
//
// Per message: json.Unmarshal into events.Envelope (an unparseable NON-SOS
// message is poison → Term, bounded redelivery; tracking carries no SOS so Term
// is safe here), then Dedup (effect+ledger in one WithTenant tx). msg.Ack() runs
// ONLY after Dedup returns nil (never before commit — RESEARCH Pitfall 1); on a
// tx error msg.Nak() requeues for redelivery.
func (c *Consumer) Run(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("consumer %s: connect nats %q: %w", c.cfg.Durable, c.cfg.NATSURL, err)
	}
	nc, err := nats.Connect(c.cfg.NATSURL,
		nats.Timeout(connectTimeout),
		nats.RetryOnFailedConnect(false),
	)
	if err != nil {
		return fmt.Errorf("consumer %s: connect nats %q: %w", c.cfg.Durable, c.cfg.NATSURL, err)
	}
	defer nc.Close()

	js, err := jetstream.New(nc)
	if err != nil {
		return fmt.Errorf("consumer %s: new jetstream: %w", c.cfg.Durable, err)
	}

	stream, err := js.Stream(ctx, streamName)
	if err != nil {
		return fmt.Errorf("consumer %s: get stream %s: %w", c.cfg.Durable, streamName, err)
	}

	consCfg := jetstream.ConsumerConfig{
		Durable:       c.cfg.Durable,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       ackWait,
		MaxDeliver:    -1, // never give up (an SOS-bearing path must never be dropped; safe for all)
		MaxAckPending: maxAckPending,
	}
	// FilterSubject (singular) and FilterSubjects (plural) are mutually exclusive
	// in the JetStream API; set whichever the caller configured.
	if len(c.cfg.FilterSubjects) > 0 {
		consCfg.FilterSubjects = c.cfg.FilterSubjects
	} else {
		consCfg.FilterSubject = c.cfg.FilterSubject
	}

	cons, err := stream.CreateOrUpdateConsumer(ctx, consCfg)
	if err != nil {
		return fmt.Errorf("consumer %s: create durable consumer: %w", c.cfg.Durable, err)
	}

	consumeCtx, err := cons.Consume(func(msg jetstream.Msg) {
		c.handle(ctx, msg)
	})
	if err != nil {
		return fmt.Errorf("consumer %s: start consume: %w", c.cfg.Durable, err)
	}
	defer consumeCtx.Stop()

	c.logger.Info("consumer running",
		"durable", c.cfg.Durable,
		"filter_subject", c.cfg.FilterSubject,
		"filter_subjects", c.cfg.FilterSubjects,
	)

	<-ctx.Done()
	c.logger.Info("consumer stopping", "durable", c.cfg.Durable)
	return nil
}

// handle processes one message: decode → Dedup → ack/nak. It logs per message
// with event_id + tenant_id (never the DSN — threat T-00-10).
func (c *Consumer) handle(ctx context.Context, msg jetstream.Msg) {
	var env events.Envelope
	if err := json.Unmarshal(msg.Data(), &env); err != nil {
		// Unparseable poison message. The DEFAULT (Term) drops it from redelivery —
		// safe for consumers that carry no SOS (tracking/device-health), bounds
		// redelivery (threat T-04-03). The alert consumer sets NoTermOnParseError so
		// it Naks instead: an unparseable message MIGHT be an SOS, which must NEVER
		// be dropped (ALR-03 / RESEARCH Pitfall 3, threat T-04-09); it redelivers
		// (MaxDeliver -1) rather than being silently lost.
		if c.cfg.NoTermOnParseError {
			c.logger.Error("consumer: unparseable envelope, naking (never Term — may be SOS)",
				"durable", c.cfg.Durable, "error", err)
			if nerr := msg.Nak(); nerr != nil {
				c.logger.Error("consumer: nak failed", "durable", c.cfg.Durable, "error", nerr)
			}
			return
		}
		c.logger.Error("consumer: unparseable envelope, terminating message",
			"durable", c.cfg.Durable, "error", err)
		if terr := msg.Term(); terr != nil {
			c.logger.Error("consumer: term failed", "durable", c.cfg.Durable, "error", terr)
		}
		return
	}

	if err := Dedup(ctx, c.pool, c.q, env, c.cfg.Durable, c.cfg.Apply); err != nil {
		// Transient: the dedup+effect tx failed/rolled back. Nak for redelivery
		// (at-least-once); the processed_event dedup keeps the eventual effect single.
		c.logger.Error("consumer: dedup/effect failed, naking",
			"durable", c.cfg.Durable, "event_id", env.EventID, "tenant_id", env.TenantID, "error", err)
		if nerr := msg.Nak(); nerr != nil {
			c.logger.Error("consumer: nak failed", "durable", c.cfg.Durable, "error", nerr)
		}
		return
	}

	// Ack ONLY after the dedup+effect tx committed (RESEARCH Pitfall 1).
	if err := msg.Ack(); err != nil {
		c.logger.Error("consumer: ack failed",
			"durable", c.cfg.Durable, "event_id", env.EventID, "tenant_id", env.TenantID, "error", err)
	}
}
