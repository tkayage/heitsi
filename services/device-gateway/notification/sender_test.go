package notification

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestSenderDispatch proves NTF-02: the LogSender (the credential-free DEFAULT) sends
// successfully, and all three providers (LogSender, SMTPSender, TwilioSender) satisfy
// the one-method Sender interface — the conformance guarantee the consumer relies on
// to swap providers by config.
func TestSenderDispatch(t *testing.T) {
	ctx := context.Background()

	// LogSender.Send logs a delivery and returns nil (no creds, no network).
	log := NewLogSender(slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)))
	err := log.Send(ctx, Notification{
		Channel:   ChannelEmail,
		Recipient: "alice@example.com",
		Subject:   "Overspeed alert",
		Body:      "Vehicle exceeded the limit.",
	})
	require.NoError(t, err, "LogSender.Send returns nil")

	// Conformance: every provider implements Sender. SMTP/Twilio are constructed but
	// never dialed here — this only proves the interface is satisfied (compile + assign).
	smtp, serr := NewSMTPSender(SMTPConfig{Host: "smtp.example.com", Port: 587, From: "noreply@example.com"})
	require.NoError(t, serr)
	twilio := NewTwilioSender(TwilioConfig{AccountSID: "ACxxx", AuthToken: "tok", From: "+15550000000"})

	var senders []Sender = []Sender{log, smtp, twilio}
	require.Len(t, senders, 3, "LogSender, SMTPSender, TwilioSender all satisfy Sender")
}

// TestRecipientMasking proves the PII rule (V7/V8 / T-05-12): the LogSender path never
// emits a full email or phone at info level — only a masked recipient. It captures the
// LogSender's JSON output and asserts the raw recipient is absent while a masked form
// is present.
func TestRecipientMasking(t *testing.T) {
	ctx := context.Background()
	var buf bytes.Buffer
	log := NewLogSender(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))

	const fullEmail = "alice@example.com"
	const fullPhone = "+15551234567"

	require.NoError(t, log.Send(ctx, Notification{Channel: ChannelEmail, Recipient: fullEmail, Subject: "s"}))
	require.NoError(t, log.Send(ctx, Notification{Channel: ChannelSMS, Recipient: fullPhone, Subject: "s"}))

	out := buf.String()
	require.NotContains(t, out, fullEmail, "the full email must NEVER appear in info logs (V7/V8)")
	require.NotContains(t, out, fullPhone, "the full phone must NEVER appear in info logs (V7/V8)")

	// The masked forms ARE present (so a delivery is still observable/auditable).
	require.Contains(t, out, MaskRecipient(fullEmail))
	require.Contains(t, out, MaskRecipient(fullPhone))

	// Direct masking guarantees.
	require.Equal(t, "a****@example.com", MaskRecipient(fullEmail))
	require.True(t, strings.HasSuffix(MaskRecipient(fullPhone), "67"))
	require.NotContains(t, MaskRecipient(fullPhone), "1234")
	require.Equal(t, "(none)", MaskRecipient(""))

	// Sanity: the log line is the expected event.
	require.Contains(t, out, "notification delivered (log)")
	var rec map[string]any
	require.NoError(t, json.Unmarshal([]byte(strings.SplitN(out, "\n", 2)[0]), &rec))
	require.Equal(t, ChannelEmail, rec["channel"])
}
