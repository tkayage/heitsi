package notification

import (
	"context"
	"fmt"

	mail "github.com/wneessen/go-mail"
)

// SMTPConfig is the SMTPSender's connection config, populated from env ONLY when
// NOTIFY_EMAIL_PROVIDER=smtp. Credentials are never logged (T-05-13).
type SMTPConfig struct {
	Host     string
	Port     int
	Username string
	Password string
	From     string
}

// SMTPSender delivers email notifications via go-mail over STARTTLS (T-05-13). It is
// constructed ONLY when config selects it (NOTIFY_EMAIL_PROVIDER=smtp), so the LOG
// default path never imports a live SMTP client. go-mail handles MIME/encoding and
// connection timeouts — we never hand-roll net/smtp.
type SMTPSender struct {
	client *mail.Client
	from   string
}

// NewSMTPSender builds an SMTPSender with STARTTLS (TLSOpportunistic) and PLAIN auth.
// It returns an error if the go-mail client cannot be constructed (e.g. a missing
// host) — the caller surfaces that at boot so a misconfigured SMTP provider fails
// fast rather than silently dropping notifications.
func NewSMTPSender(cfg SMTPConfig) (*SMTPSender, error) {
	opts := []mail.Option{
		mail.WithPort(cfg.Port),
		mail.WithTLSPortPolicy(mail.TLSOpportunistic),
	}
	if cfg.Username != "" {
		opts = append(opts,
			mail.WithSMTPAuth(mail.SMTPAuthPlain),
			mail.WithUsername(cfg.Username),
			mail.WithPassword(cfg.Password),
		)
	}
	client, err := mail.NewClient(cfg.Host, opts...)
	if err != nil {
		return nil, fmt.Errorf("notification: new smtp client: %w", err)
	}
	return &SMTPSender{client: client, from: cfg.From}, nil
}

// Send delivers the Notification as an email. It builds a plain-text message and dials
// the server within ctx (timeout-bounded by go-mail). An error means the provider
// rejected the send; the consumer marks the delivery 'failed' and the message Naks for
// redelivery (the per-(alert,channel) dedup keeps the eventual send single).
func (s *SMTPSender) Send(ctx context.Context, n Notification) error {
	msg := mail.NewMsg()
	if err := msg.From(s.from); err != nil {
		return fmt.Errorf("notification: smtp from: %w", err)
	}
	if err := msg.To(n.Recipient); err != nil {
		return fmt.Errorf("notification: smtp to: %w", err)
	}
	msg.Subject(n.Subject)
	msg.SetBodyString(mail.TypeTextPlain, n.Body)
	if err := s.client.DialAndSendWithContext(ctx, msg); err != nil {
		return fmt.Errorf("notification: smtp send: %w", err)
	}
	return nil
}
