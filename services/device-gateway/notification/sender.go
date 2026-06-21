// Package notification is the Notification delivery vertical (NTF-01..04): a 5th
// clone of the consumer spine (Durable="notification") that drains
// read_model.notification_request, dedups + volume-checks + records-before-send +
// sends + tracks per-message status in read_model.notification_delivery.
//
// The Sender seam is the one genuinely new piece in Phase 5 (no in-repo analog): a
// one-method interface with a credential-free LogSender DEFAULT so `docker compose up`
// + an alert yields a visible delivery with NO external accounts. The SMTP (go-mail)
// and Twilio (twilio-go) providers implement the same interface and are constructed
// ONLY when env selects them (NOTIFY_EMAIL_PROVIDER=smtp / NOTIFY_SMS_PROVIDER=twilio),
// so the log path imports neither vendor lib at runtime.
package notification

import (
	"context"
	"strings"
)

// Channel identifies the delivery medium of a Notification.
const (
	ChannelEmail = "email"
	ChannelSMS   = "sms"
)

// Notification is the message a Sender delivers. Recipient holds PII (an email/phone);
// callers MUST mask it before logging — never log the full value at info (V7/V8). Use
// MaskRecipient for a log-safe rendering.
type Notification struct {
	Channel   string // email|sms|...
	Recipient string // PII destination (email/phone) — mask before logging
	Subject   string
	Body       string
}

// Sender delivers a Notification over its channel. It is the single seam every
// provider implements; the consumer holds one Sender per channel selected by config.
// A nil error means the send was accepted by the provider (or logged, for LogSender).
type Sender interface {
	Send(ctx context.Context, n Notification) error
}

// MaskRecipient renders a PII recipient (email/phone) in a log-safe form that never
// exposes the full value (V7/V8 / T-05-12). An email keeps the first char of the local
// part + the domain (a***@example.com); any other string (e.g. a phone) keeps the last
// two characters (******89). An empty recipient renders as "(none)".
func MaskRecipient(recipient string) string {
	if recipient == "" {
		return "(none)"
	}
	if at := strings.IndexByte(recipient, '@'); at > 0 {
		local := recipient[:at]
		domain := recipient[at:]
		if len(local) <= 1 {
			return "*" + domain
		}
		return local[:1] + strings.Repeat("*", len(local)-1) + domain
	}
	// Non-email (phone, push token, ...): keep only the last two chars.
	if len(recipient) <= 2 {
		return strings.Repeat("*", len(recipient))
	}
	return strings.Repeat("*", len(recipient)-2) + recipient[len(recipient)-2:]
}
