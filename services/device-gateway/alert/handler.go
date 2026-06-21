package alert

import (
	"context"
	"log/slog"
	"time"

	events "github.com/heitsi/heitsi/packages/shared-events"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
)

// Handler is the Alert consumer's effect (consumer.ApplyFunc). Per event it routes by
// env.EventType to the pure detectors, and for each Detected it opens/keeps an alert
// (lifecycle 'new') and writes a notification_request per matched severity→channel
// rule. All DB access goes through the tenant-scoped qtx the consumer passes into
// Apply — the handler NEVER opens its own tx (the alert + notification_request writes
// must commit atomically with the processed_event ledger row in the consumer's
// WithTenant tx).
//
// CRITICAL (ALR-03, threat T-04-09): the alarm branch runs the SOS detector FIRST and
// the handler NEVER short-circuits / skips an SOS for any reason. The ONLY dedup that
// applies is the consumer's processed_event wrapper (a REDELIVERY of the same
// event_id) — that is redelivery, not a distinct alarm. Two distinct SOS event_ids
// therefore produce two alert rows.
type Handler struct {
	det      *Detector
	lc       *Lifecycle
	limitKmh float64
	sustain  time.Duration
	logger   *slog.Logger
}

// NewHandler builds an alert Handler with the overspeed limit / sustain window and a
// fresh detector + lifecycle. A nil logger falls back to slog.Default(); a zero
// limit/sustain falls back to the detector defaults.
func NewHandler(limitKmh float64, sustain time.Duration, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Handler{
		det:      NewDetector(),
		lc:       NewLifecycle(),
		limitKmh: limitKmh,
		sustain:  sustain,
		logger:   logger,
	}
}

// Apply implements consumer.ApplyFunc. It routes the envelope by EventType to the
// detectors and persists each Detected:
//
//   - telemetry.alarm.created  → EvaluateAlarm (SOS checked FIRST, never dropped)
//   - telemetry.position.created → EvaluatePosition (overspeed sustain + ignition)
//   - telemetry.status.created → EvaluateStatus (ignition transition)
//
// For each Detected: lc.OpenOrKeep then lc.RequestNotifications, both on the supplied
// tenant-scoped qtx. An unknown event type is acked with no effect.
func (h *Handler) Apply(ctx context.Context, qtx *sqlc.Queries, env events.Envelope) error {
	var detections []Detected
	switch env.EventType {
	case "telemetry.alarm.created":
		// SOS FIRST — EvaluateAlarm checks IsSOS before any other branch.
		detections = h.det.EvaluateAlarm(env)
	case "telemetry.position.created":
		detections = h.det.EvaluatePosition(env, h.limitKmh, h.sustain)
	case "telemetry.status.created":
		detections = h.det.EvaluateStatus(env)
	default:
		h.logger.Info("alert: unhandled event type, no effect",
			"durable", "alert", "event_type", env.EventType, "event_id", env.EventID)
		return nil
	}

	for _, det := range detections {
		alertID, created, err := h.lc.OpenOrKeep(ctx, qtx, env, det)
		if err != nil {
			return err
		}
		// Request notifications for a NEWLY-opened alert (a kept open alert was
		// already notified on open; ON CONFLICT dedupes a re-request regardless, so
		// requesting on every detection is also safe — but we skip the no-op for the
		// common kept-open case). SOS always returns created=true, so SOS always
		// requests.
		if created {
			if _, err := h.lc.RequestNotifications(ctx, qtx, env, alertID, det.Severity); err != nil {
				return err
			}
		}
		h.logger.Info("alert detected",
			"durable", "alert", "event_id", env.EventID, "tenant_id", env.TenantID,
			"alert_type", det.AlertType, "severity", det.Severity, "created", created)
	}
	return nil
}
