package alert

import (
	"context"

	events "github.com/heitsi/heitsi/packages/shared-events"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/google/uuid"
)

// severityChannels is the FIXED severity→channel routing map (ALR-08). A per-tenant
// notification-rule DSL is explicitly OUT of scope (REQUIREMENTS); only the channel
// set per severity is the rule, and only thresholds elsewhere are configurable. The
// alert service merely REQUESTS a notification per channel here — actual email/SMS
// DELIVERY is Phase 5 (NTF-*), which drains read_model.notification_request.
var severityChannels = map[string][]string{
	SeverityCritical: {"email", "sms"}, // SOS / critical → both channels
	SeverityHigh:     {"email", "sms"},
	SeverityWarning:  {"email"},
	SeverityInfo:     {"email"},
}

// MatchNotificationRules returns the channels to request for a severity. An unknown
// severity falls back to email so an alert is never silently un-notified.
func MatchNotificationRules(severity string) []string {
	if ch, ok := severityChannels[severity]; ok {
		return ch
	}
	return []string{"email"}
}

// RequestNotifications writes one notification_request per matched channel for an
// alert (ALR-08). It runs on the supplied tenant-scoped qtx (the alert effect's
// WithTenant tx). InsertNotificationRequest ON CONFLICT (tenant_id, alert_id, channel)
// DO NOTHING dedupes a re-request for the same alert+channel, so re-running the effect
// (or matching the same severity twice) does not pile up duplicate requests. Returns
// the number of NEW requests written.
func (l *Lifecycle) RequestNotifications(ctx context.Context, qtx *sqlc.Queries, env events.Envelope, alertID uuid.UUID, severity string) (int, error) {
	written := 0
	for _, channel := range MatchNotificationRules(severity) {
		reqID, err := uuid.NewV7()
		if err != nil {
			return written, err
		}
		n, err := qtx.InsertNotificationRequest(ctx, sqlc.InsertNotificationRequestParams{
			TenantID: toPgUUID(env.TenantID),
			ID:       toPgUUID(reqID),
			AlertID:  toPgUUID(alertID),
			Channel:  channel,
			Severity: severity,
		})
		if err != nil {
			return written, err
		}
		if n == 1 {
			written++
		}
	}
	return written, nil
}
