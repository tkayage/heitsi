package notification

import (
	"fmt"

	events "github.com/heitsi/heitsi/packages/shared-events"
)

// Volume limiting (NTF-04) is delegated to the 05-02 subscription lib's
// OverNotificationLimit (consulted in Handler.Apply on the same WithTenant qtx so the
// count and the gate share one tenant tx — RESEARCH Pitfall 5, no cross-tenant cache).
// That lib counts the tenant's notification_request rows in the plan's window and
// compares to the plan's notification_volume_limit; this package adds no parallel
// counter. The handler-side artifact this file owns is the recipient resolver — the
// one piece of per-delivery data not carried on the alarm envelope.

// defaultRecipientResolver maps a (tenant, channel) to a destination address. v1 has no
// per-tenant contact directory yet (out of this phase's scope), so it returns a
// deterministic, non-PII placeholder per channel + tenant — enough for the LogSender
// default to run the pipeline end-to-end. A real directory (per-tenant email/phone
// lookup) plugs in here later WITHOUT touching the effect or the Sender interface.
func defaultRecipientResolver(env events.Envelope, channel string) string {
	switch channel {
	case ChannelEmail:
		return fmt.Sprintf("alerts+%s@notifications.heitsi.local", env.TenantID)
	case ChannelSMS:
		return fmt.Sprintf("sms:%s", env.TenantID)
	default:
		return fmt.Sprintf("%s:%s", channel, env.TenantID)
	}
}
