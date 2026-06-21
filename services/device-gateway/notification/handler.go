package notification

import (
	"context"
	"log/slog"

	events "github.com/heitsi/heitsi/packages/shared-events"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/heitsi/heitsi/services/device-gateway/subscription"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

// limitChecker is the subscription volume gate the handler consults (NTF-04). It is
// satisfied by *subscription.Service (the 05-02 lib); a narrow interface keeps the
// handler unit-testable with a stub.
type limitChecker interface {
	OverNotificationLimit(ctx context.Context, qtx *sqlc.Queries, tenantID uuid.UUID) (bool, error)
}

// recipientResolver maps a (channel) to the destination address for a tenant. In v1
// there is no per-tenant contact directory yet, so the default resolver returns a
// deterministic placeholder address per channel — enough for the LogSender default to
// run end-to-end. A real directory plugs in here later WITHOUT touching the effect.
type recipientResolver func(env events.Envelope, channel string) string

// Handler is the Notification consumer's effect (consumer.ApplyFunc).
//
// TRIGGER SOURCE (OQ1 option a, LOCKED for this phase): the handler binds
// telemetry.alarm.created as its TRIGGER and DRAINS read_model.notification_request
// (the rows the alert consumer wrote on the same alarm, 00013). It deliberately does
// NOT add a notification.requested outbox subject and does NOT touch the alert service
// or ingest/outbox.go's allow-list (option b is rejected for this phase — out of
// 05-03's files_modified). The alarm envelope carries no alert_id (that id is minted in
// the alert consumer), so the handler drains the tenant's PENDING requests — FORCE RLS
// scopes the read to the trigger event's tenant; the per-(alert_id, channel) delivery
// dedup makes draining idempotent.
//
// Per pending request the handler runs the dedup → volume → record → send → status
// sequence in the consumer's WithTenant(env.TenantID) dedup tx (the same tx that writes
// the processed_event ledger row, so the record commits atomically with it):
//
//  1. InsertNotificationDelivery ON CONFLICT DO NOTHING (:execrows). n==0 → already
//     delivered/delivering for this (alert, channel) → SKIP (deliver-twice = one send;
//     mirrors consumer/dedup.go applyOnFirstDelivery). n==1 → this is the first.
//  2. OverNotificationLimit on the SAME qtx (05-02 lib, NTF-04). Over → MarkDelivery
//     'suppressed' and continue (no send).
//  3. The pending row is now recorded (record-before-send, Pitfall 2 / T-05-10): the
//     Sender runs, then MarkDelivery sent|failed.
//
// Ordering note (record-before-send): the INSERT (pending) precedes the Sender.Send
// within the dedup tx, and the processed_event ledger row guarantees a redelivered
// event_id re-runs nothing (n==0 at the ledger). The (tenant_id, alert_id, channel)
// UNIQUE on notification_delivery is the second dedup so even cross-event redelivery of
// the same alert yields one send. JetStream is at-least-once, so a crash strictly
// between the wire send and the tx commit can re-send once on redelivery — unavoidable
// for a non-transactional email/SMS side effect (RESEARCH Pitfall 2).
type Handler struct {
	subs    limitChecker
	sender  map[string]Sender // channel → Sender (log default; smtp/twilio config-gated)
	resolve recipientResolver
	logger  *slog.Logger
}

// NewHandler builds a notification Handler. senders maps a channel ("email"/"sms") to
// its configured Sender (the LogSender default unless env selected smtp/twilio). subs
// is the 05-02 subscription volume gate. A nil logger falls back to slog.Default(); a
// nil resolver falls back to the placeholder resolver.
func NewHandler(subs limitChecker, senders map[string]Sender, resolve recipientResolver, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	if resolve == nil {
		resolve = defaultRecipientResolver
	}
	return &Handler{subs: subs, sender: senders, resolve: resolve, logger: logger}
}

// Apply implements consumer.ApplyFunc. It routes only telemetry.alarm.created (any
// other event type is acked with no effect) and drains the tenant's pending
// notification_request rows through the dedup → volume → record → send → status
// sequence documented on Handler. All DB access is on the supplied tenant-scoped qtx.
func (h *Handler) Apply(ctx context.Context, qtx *sqlc.Queries, env events.Envelope) error {
	if env.EventType != "telemetry.alarm.created" {
		h.logger.Info("notification: unhandled event type, no effect",
			"durable", "notification", "event_type", env.EventType, "event_id", env.EventID)
		return nil
	}

	reqs, err := qtx.ListPendingNotificationRequests(ctx)
	if err != nil {
		return err
	}

	for _, req := range reqs {
		alertID := uuid.UUID(req.AlertID.Bytes)
		recipient := h.resolve(env, req.Channel)

		// 1. Record-before-send dedup: INSERT the delivery FIRST (ON CONFLICT DO NOTHING).
		deliveryID, derr := uuid.NewV7()
		if derr != nil {
			return derr
		}
		var recipientPtr *string
		if recipient != "" {
			recipientPtr = &recipient
		}
		n, ierr := qtx.InsertNotificationDelivery(ctx, sqlc.InsertNotificationDeliveryParams{
			TenantID:  req.TenantID,
			ID:        pgtype.UUID{Bytes: deliveryID, Valid: true},
			AlertID:   req.AlertID,
			Channel:   req.Channel,
			Recipient: recipientPtr,
		})
		if ierr != nil {
			return ierr
		}
		if n == 0 {
			// Already delivered/delivering for this (alert, channel) — skip (dedup).
			continue
		}

		// 2. Volume limit (NTF-04) on the SAME qtx. Over → suppress, no send.
		over, oerr := h.subs.OverNotificationLimit(ctx, qtx, uuid.UUID(req.TenantID.Bytes))
		if oerr != nil {
			return oerr
		}
		if over {
			if merr := qtx.MarkDelivery(ctx, sqlc.MarkDeliveryParams{
				ID:     pgtype.UUID{Bytes: deliveryID, Valid: true},
				Status: "suppressed",
			}); merr != nil {
				return merr
			}
			h.logger.Info("notification suppressed (over volume limit)",
				"durable", "notification", "tenant_id", env.TenantID, "alert_id", alertID,
				"channel", req.Channel)
			continue
		}

		// 3. Record committed-before-send: send, then mark sent|failed.
		sender, ok := h.sender[req.Channel]
		status := "failed"
		if !ok {
			h.logger.Error("notification: no sender for channel, marking failed",
				"durable", "notification", "channel", req.Channel, "alert_id", alertID)
		} else {
			serr := sender.Send(ctx, Notification{
				Channel:   req.Channel,
				Recipient: recipient,
				Subject:   "Vehicle alert",
				Body:      "An alert was raised for your vehicle.",
			})
			if serr != nil {
				h.logger.Error("notification send failed",
					"durable", "notification", "channel", req.Channel, "alert_id", alertID,
					"recipient", MaskRecipient(recipient), "error", serr)
			} else {
				status = "sent"
			}
		}
		if merr := qtx.MarkDelivery(ctx, sqlc.MarkDeliveryParams{
			ID:     pgtype.UUID{Bytes: deliveryID, Valid: true},
			Status: status,
		}); merr != nil {
			return merr
		}
		h.logger.Info("notification processed",
			"durable", "notification", "tenant_id", env.TenantID, "alert_id", alertID,
			"channel", req.Channel, "status", status)
	}
	return nil
}

// Compile-time assurance the 05-02 subscription Service satisfies limitChecker.
var _ limitChecker = (*subscription.Service)(nil)
