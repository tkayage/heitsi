package notification

import (
	"context"
	"fmt"

	twilio "github.com/twilio/twilio-go"
	twilioapi "github.com/twilio/twilio-go/rest/api/v2010"
)

// TwilioConfig is the TwilioSender's config, populated from env ONLY when
// NOTIFY_SMS_PROVIDER=twilio. AccountSID/AuthToken are credentials and are never
// logged (T-05-13). From is the Twilio sending number.
type TwilioConfig struct {
	AccountSID string
	AuthToken  string
	From       string
}

// TwilioSender delivers SMS notifications via the vendor-official twilio-go SDK over
// HTTPS (T-05-13). It is constructed ONLY when config selects it
// (NOTIFY_SMS_PROVIDER=twilio), so the LOG default path never imports a live Twilio
// client. We never hand-roll the Twilio REST plumbing.
type TwilioSender struct {
	client *twilio.RestClient
	from   string
}

// NewTwilioSender builds a TwilioSender from its account credentials and sending
// number.
func NewTwilioSender(cfg TwilioConfig) *TwilioSender {
	client := twilio.NewRestClientWithParams(twilio.ClientParams{
		Username: cfg.AccountSID,
		Password: cfg.AuthToken,
	})
	return &TwilioSender{client: client, from: cfg.From}
}

// Send delivers the Notification as an SMS via the Twilio Messages API. An error means
// Twilio rejected the send; the consumer marks the delivery 'failed' and the message
// Naks for redelivery (the per-(alert,channel) dedup keeps the eventual send single).
//
// Note: the twilio-go SDK does not thread a context into CreateMessage in this version;
// ctx is accepted to satisfy the Sender interface and for future SDK ctx support.
func (s *TwilioSender) Send(ctx context.Context, n Notification) error {
	params := &twilioapi.CreateMessageParams{}
	params.SetTo(n.Recipient)
	params.SetFrom(s.from)
	params.SetBody(n.Body)
	if _, err := s.client.Api.CreateMessage(params); err != nil {
		return fmt.Errorf("notification: twilio send: %w", err)
	}
	return nil
}
