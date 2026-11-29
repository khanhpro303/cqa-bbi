package notifications

import (
	"context"
	"errors"
	"net/netip"
	"net/textproto"
	"strings"
	"testing"
)

func TestManagedSMTPAcceptsOnlyPublicSubmission(t *testing.T) {
	for _, address := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "100.64.0.1", "::1", "::ffff:192.168.0.1", "fd00::1", "2001:db8::1"} {
		if publicSMTPAddress(netip.MustParseAddr(address)) {
			t.Errorf("accepted a non-public SMTP address: %s", address)
		}
	}
	for _, address := range []string{"8.8.8.8", "2606:4700:4700::1111"} {
		if !publicSMTPAddress(netip.MustParseAddr(address)) {
			t.Errorf("rejected a public SMTP address: %s", address)
		}
	}
	notifier := smtpRouteNotifier{route: NotificationRoute{SMTPPort: 80}}
	if err := notifier.HealthCheck(context.Background()); err == nil || !strings.Contains(err.Error(), "requires port") {
		t.Fatalf("expected SMTP submission port validation before dialing, got %v", err)
	}
}

func TestManagedSMTPErrorRedactsServerText(t *testing.T) {
	err := smtpRouteError(context.Background(), "authentication failed", &textproto.Error{Code: 535, Msg: "echoed-credential"})
	if err.Error() != "SMTP authentication failed (code 535)" {
		t.Fatalf("unexpected SMTP error: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := smtpRouteError(ctx, "connection failed", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation error, got %v", err)
	}
}
