package notifications

import (
	"context"
	"errors"
	"net/mail"
)

// Destination is the resolved sender and the recipient shown in notification logs.
type Destination struct {
	Notifier  Notifier
	Recipient string
}

func ResolveDestination(ctx context.Context, tenantID string, output OutputConfig) (Destination, error) {
	if output.RouteID != "" {
		return loadRouteDestination(ctx, tenantID, output.RouteID, output.Type, false)
	}
	notifier, err := (&Dispatcher{}).createNotifier(ctx, tenantID, output)
	return Destination{Notifier: notifier, Recipient: recipientFor(output)}, err
}

// NotifierFor builds the notifier of one output (a saved route or inline
// Telegram/email/Zalo settings) for senders outside the job dispatcher.
func NotifierFor(tenantID string, output OutputConfig) (Notifier, error) {
	destination, err := ResolveDestination(context.Background(), tenantID, output)
	if err != nil {
		return nil, err
	}
	return destination.Notifier, nil
}

// TestRoute sends a test from Settings to the stored destination, including routes
// that are configured and paused for automatic sending.
func TestRoute(ctx context.Context, tenantID, routeID string) error {
	destination, err := loadRouteDestination(ctx, tenantID, routeID, "", true)
	if err != nil {
		return err
	}
	return destination.SendTest(ctx)
}

func (d Destination) SendTest(ctx context.Context) error {
	return d.Notifier.Send(ctx, "CQA - Test", "Đây là thông báo thử nghiệm từ Chat Quality Agent.")
}

func loadRouteDestination(ctx context.Context, tenantID, routeID, outputType string, allowPaused bool) (Destination, error) {
	failed := Destination{Recipient: routeID}
	if len(routeID) > 36 {
		return Destination{Recipient: "invalid route"}, ErrRouteNotFound
	}
	route, secret, err := LoadRoute(ctx, tenantID, routeID)
	if errors.Is(err, ErrRouteNotFound) {
		return failed, ErrRouteNotFound
	}
	if err != nil {
		return failed, errors.New("notification route settings could not be loaded")
	}
	if !allowPaused && !route.Enabled {
		return failed, errors.New("notification route is disabled")
	}
	if !route.Configured {
		return failed, errors.New("notification route is incomplete")
	}
	routeType := "email"
	if route.Provider == "telegram" {
		routeType = "telegram"
	}
	if outputType != "" && routeType != outputType {
		return failed, errors.New("notification route does not match the output type")
	}
	return configuredDestination(route, secret)
}

func configuredDestination(route NotificationRoute, secret string) (Destination, error) {
	var destination Destination
	switch route.Provider {
	case "smtp":
		destination = Destination{Notifier: &smtpRouteNotifier{route: route, password: secret}, Recipient: route.To}
	case "resend":
		addresses, err := mail.ParseAddressList(route.To)
		if err != nil {
			return Destination{Recipient: route.ID}, errors.New("invalid Resend recipient address")
		}
		to := make([]string, 0, len(addresses))
		for _, address := range addresses {
			to = append(to, address.Address)
		}
		notifier := &resendNotifier{config: resendConfig{apiKey: secret, from: route.From}, to: to, client: resendHTTPClient}
		destination = Destination{Notifier: notifier, Recipient: route.To}
	case "telegram":
		destination = Destination{Notifier: NewTelegramNotifier(secret, route.ChatID), Recipient: route.ChatID}
	default:
		return Destination{Recipient: route.ID}, errors.New("unsupported notification provider")
	}
	// NotificationLog.Recipient has a 500-character limit.
	if len(destination.Recipient) > 500 {
		recipient := []rune(destination.Recipient)
		if len(recipient) > 500 {
			destination.Recipient = string(recipient[:499]) + "…"
		}
	}
	return destination, nil
}
