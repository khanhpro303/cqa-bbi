package notifications

import (
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestNormalizeNotificationRoute(t *testing.T) {
	for _, tc := range []struct {
		name    string
		route   NotificationRoute
		wantErr bool
	}{
		{name: "resend", route: NotificationRoute{Name: " Resend chính ", Provider: "RESEND", From: "CQA <notify@example.com>", To: "one@example.com, two@example.com"}},
		{name: "smtp submission", route: NotificationRoute{Name: "SMTP", Provider: "smtp", SMTPPort: 587, From: "notify@example.com"}},
		{name: "smtp implicit tls", route: NotificationRoute{Name: "SMTP", Provider: "smtp", SMTPPort: 465, From: "notify@example.com"}},
		{name: "smtp alternate submission", route: NotificationRoute{Name: "SMTP", Provider: "smtp", SMTPPort: 2525, From: "notify@example.com"}},
		{name: "smtp draft", route: NotificationRoute{Name: "SMTP", Provider: "smtp"}},
		{name: "unsupported smtp port", route: NotificationRoute{Name: "SMTP", Provider: "smtp", SMTPPort: 25}, wantErr: true},
		{name: "bad recipient", route: NotificationRoute{Name: "Resend", Provider: "resend", To: "not-an-email"}, wantErr: true},
		{name: "bad sender", route: NotificationRoute{Name: "Resend", Provider: "resend", From: "not-an-email"}, wantErr: true},
		{name: "unknown provider", route: NotificationRoute{Name: "Other", Provider: "other"}, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := normalizeRoute(tc.route)
			if (err != nil) != tc.wantErr {
				t.Fatalf("normalizeRoute() error = %v, wantErr %v", err, tc.wantErr)
			}
			if err == nil && (got.Name == "" || got.Provider == "") {
				t.Fatalf("normalized route missing identity: %+v", got)
			}
		})
	}
}

func TestNotificationRouteConfiguredStatus(t *testing.T) {
	for _, tc := range []struct {
		name  string
		route NotificationRoute
		want  bool
	}{
		{name: "resend", route: NotificationRoute{Provider: "resend", From: "notify@example.com", To: "owner@example.com", HasSecret: true}, want: true},
		{name: "resend missing key", route: NotificationRoute{Provider: "resend", From: "notify@example.com", To: "owner@example.com"}},
		{name: "resend missing destination", route: NotificationRoute{Provider: "resend", From: "notify@example.com", HasSecret: true}},
		{name: "smtp", route: NotificationRoute{Provider: "smtp", SMTPHost: "smtp.example.com", SMTPPort: 587, From: "notify@example.com", To: "owner@example.com", HasSecret: true}, want: true},
		{name: "smtp anonymous relay", route: NotificationRoute{Provider: "smtp", SMTPHost: "smtp.example.com", SMTPPort: 2525, From: "notify@example.com", To: "owner@example.com"}, want: true},
		{name: "smtp missing password", route: NotificationRoute{Provider: "smtp", SMTPHost: "smtp.example.com", SMTPPort: 587, SMTPUser: "notify@example.com", From: "notify@example.com", To: "owner@example.com"}},
		{name: "smtp unsafe port", route: NotificationRoute{Provider: "smtp", SMTPHost: "smtp.example.com", SMTPPort: 25, From: "notify@example.com", HasSecret: true}},
		{name: "telegram", route: NotificationRoute{Provider: "telegram", ChatID: "-100123", HasSecret: true}, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := routeConfigured(tc.route); got != tc.want {
				t.Fatalf("routeConfigured() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCreateNotificationRouteRejectsSMTPPasswordWithoutUsername(t *testing.T) {
	_, err := saveRoute(t.Context(), "tenant", NotificationRoute{
		ID: pkg.NewUUID(), Name: "SMTP", Provider: "smtp", SMTPHost: "smtp.example.com", SMTPPort: 587,
	}, "password", false)
	if err == nil || !strings.Contains(err.Error(), "smtp username") {
		t.Fatalf("saveRoute() error = %v, want username validation", err)
	}
}

func TestSMTPPasswordIsBoundToConnectionSettings(t *testing.T) {
	current := NotificationRoute{Provider: "smtp", HasSecret: true, SMTPHost: "smtp.example.com", SMTPPort: 587, SMTPUser: "ops"}
	for name, change := range map[string]func(*NotificationRoute){
		"host": func(route *NotificationRoute) { route.SMTPHost = "new.example.com" },
		"port": func(route *NotificationRoute) { route.SMTPPort = 465 },
		"user": func(route *NotificationRoute) { route.SMTPUser = "another" },
	} {
		t.Run(name, func(t *testing.T) {
			updated := current
			change(&updated)
			if !requiresSMTPPassword(current, updated) {
				t.Fatal("a new SMTP connection must not reuse the stored password")
			}
		})
	}
	updated := current
	updated.To = "new@example.com"
	if requiresSMTPPassword(current, updated) {
		t.Fatal("changing recipients should preserve the stored password")
	}
}
