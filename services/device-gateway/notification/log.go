package notification

import (
	"context"
	"log/slog"
)

// LogSender is the DEFAULT, credential-free Sender. It logs a delivery and returns
// nil, so `docker compose up` + an alert produces a visible "notification delivered
// (log)" line with NO external accounts (CONTEXT "Specific Ideas"). It imports neither
// go-mail nor twilio-go — the log path is the zero-dependency end-to-end path.
//
// It NEVER logs the full recipient at info (V7/V8 / T-05-12): only the channel + a
// masked recipient (MaskRecipient).
type LogSender struct {
	logger *slog.Logger
}

// NewLogSender builds a LogSender. A nil logger falls back to slog.Default().
func NewLogSender(logger *slog.Logger) *LogSender {
	if logger == nil {
		logger = slog.Default()
	}
	return &LogSender{logger: logger}
}

// Send logs the delivery (channel + MASKED recipient) and returns nil. The full
// recipient is never emitted at info level.
func (s *LogSender) Send(ctx context.Context, n Notification) error {
	s.logger.Info("notification delivered (log)",
		"channel", n.Channel,
		"recipient", MaskRecipient(n.Recipient),
		"subject", n.Subject,
	)
	return nil
}
