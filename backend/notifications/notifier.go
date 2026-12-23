package notifications

import "context"

// SentMessage identifies a text a chat delivered, so a later reply that
// quotes it can be recognized. MessageID is "" when the chat did not say.
type SentMessage struct {
	ThreadID  string
	MessageID string
}

// TrackedNotifier is a Notifier that reports which message it sent.
type TrackedNotifier interface {
	SendTracked(ctx context.Context, subject string, body string) (SentMessage, error)
}

// Notifier defines the interface for sending notifications.
type Notifier interface {
	Send(ctx context.Context, subject string, body string) error
	HealthCheck(ctx context.Context) error
}
