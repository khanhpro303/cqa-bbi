package notifications

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/textproto"
	"reflect"
	"strings"
	"testing"
)

type resendTestTransport func(*http.Request) (*http.Response, error)

const resendFixtureCredential = "test-resend-key"

func (f resendTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestTenantResendRouteUsesItsOwnCredential(t *testing.T) {
	destination, err := configuredDestination(NotificationRoute{
		Provider: "resend", From: "CQA <notifications@example.com>",
		To: "manager@example.com, admin@example.com",
	}, "test-resend-key")
	if err != nil {
		t.Fatal(err)
	}
	resend, ok := destination.Notifier.(*resendNotifier)
	if !ok {
		t.Fatalf("expected Resend notifier, got %T", destination.Notifier)
	}
	resend.client = &http.Client{Transport: resendTestTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodPost || req.URL.String() != "https://api.resend.com/emails" {
			t.Errorf("unexpected Resend request: %s %s", req.Method, req.URL)
		}
		if req.Header.Get("Authorization") != "Bearer test-resend-key" || req.Header.Get("Content-Type") != "application/json" {
			t.Error("missing Resend authorization or JSON content type")
		}
		var payload map[string]any
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		want := map[string]any{
			"from": "CQA <notifications@example.com>", "to": []any{"manager@example.com", "admin@example.com"},
			"subject": "Cảnh báo CQA", "html": "<p>Kết quả phân tích</p>",
		}
		if !reflect.DeepEqual(payload, want) {
			t.Errorf("Resend payload = %#v, want %#v", payload, want)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"id":"email-id"}`))}, nil
	})}
	if err := destination.Notifier.Send(context.Background(), "Cảnh báo CQA", "<p>Kết quả phân tích</p>"); err != nil {
		t.Fatal(err)
	}
}

func TestEmailOutputKeepsSMTPWithoutResend(t *testing.T) {
	destination, err := ResolveDestination(context.Background(), "tenant", OutputConfig{Type: "email", SMTPHost: "smtp.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := destination.Notifier.(*EmailNotifier); !ok {
		t.Fatalf("expected SMTP notifier, got %T", destination.Notifier)
	}
}

func TestEmailOutputAcceptsStoredSMTPPortStrings(t *testing.T) {
	outputs, err := parseOutputs(`[{"type":"email","smtp_port":"587"},{"type":"email","smtp_port":465},{"type":"email","smtp_port":""}]`)
	if err != nil {
		t.Fatal(err)
	}
	if len(outputs) != 3 || outputs[0].SMTPPort != 587 || outputs[1].SMTPPort != 465 || outputs[2].SMTPPort != 0 {
		t.Fatalf("unexpected SMTP ports in parsed outputs: %+v", outputs)
	}
}

func TestResendEmailSendFailures(t *testing.T) {
	valid := resendConfig{apiKey: resendFixtureCredential, from: "alerts@example.com"}
	for _, tc := range []struct {
		name   string
		config resendConfig
		to     []string
		status int
		body   string
		want   string
	}{
		{name: "partial settings", config: resendConfig{apiKey: valid.apiKey}, want: "sender address"},
		{name: "missing recipients", config: valid, want: "at least one"},
		{name: "invalid recipient", config: valid, to: []string{"invalid"}, want: "position 1"},
		{name: "provider rejection", config: valid, to: []string{"admin@example.com"}, status: 403, body: "test-resend-key", want: "HTTP 403"},
		{name: "missing acceptance ID", config: valid, to: []string{"admin@example.com"}, status: 200, body: `{}`, want: "email ID"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := &resendNotifier{config: tc.config, to: tc.to, client: &http.Client{Transport: resendTestTransport(func(req *http.Request) (*http.Response, error) {
				if tc.status == 0 {
					t.Fatal("invalid email settings reached the transport")
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}}
			if err := n.Send(context.Background(), "subject", "body"); err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), valid.apiKey) {
				t.Fatalf("expected safe error mentioning %q, got %v", tc.want, err)
			}
		})
	}

	t.Run("canceled request", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		n := &resendNotifier{config: valid, to: []string{"admin@example.com"}, client: &http.Client{Transport: resendTestTransport(func(req *http.Request) (*http.Response, error) {
			return nil, req.Context().Err()
		})}}
		if err := n.Send(ctx, "subject", "body"); !errors.Is(err, context.Canceled) {
			t.Fatalf("expected canceled request, got %v", err)
		}
	})
}

func TestResendSplitsRecipientsAndRetriesRateLimit(t *testing.T) {
	var to []string
	for i := 0; i < 51; i++ {
		to = append(to, fmt.Sprintf("recipient-%d@example.com", i))
	}
	var requests [][]string
	n := &resendNotifier{
		config: resendConfig{apiKey: resendFixtureCredential, from: "alerts@example.com"},
		to:     to,
		client: &http.Client{Transport: resendTestTransport(func(req *http.Request) (*http.Response, error) {
			var payload struct {
				To []string `json:"to"`
			}
			if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
				t.Fatal(err)
			}
			requests = append(requests, payload.To)
			if len(requests) == 1 {
				return &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {"0"}}, Body: http.NoBody}, nil
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"id":"email-id"}`))}, nil
		})},
	}
	if err := n.Send(context.Background(), "subject", "body"); err != nil {
		t.Fatal(err)
	}
	if want := [][]string{to[:50], to[:50], to[50:]}; !reflect.DeepEqual(requests, want) {
		t.Fatalf("unexpected recipient batches: %v", requests)
	}
}

// Callers that must not send twice tell a refusal from a line that was cut.
func TestSendFailuresTellWhetherTheEmailMayBeOut(t *testing.T) {
	answer := func(status int, body string) resendTestTransport {
		return func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
		}
	}
	for name, test := range map[string]struct {
		transport resendTestTransport
		unknown   bool
	}{
		"refused":       {answer(http.StatusUnauthorized, "{}"), false},
		"server failed": {answer(http.StatusBadGateway, ""), true},
		"no email id":   {answer(http.StatusOK, "{}"), true},
		"line cut":      {func(*http.Request) (*http.Response, error) { return nil, io.ErrUnexpectedEOF }, true},
	} {
		n := &resendNotifier{config: resendConfig{apiKey: resendFixtureCredential, from: "cqa@example.com"}, to: []string{"a@example.com"}, client: &http.Client{Transport: test.transport}}
		err := n.sendWithAttachments(context.Background(), "x", "y", nil)
		if err == nil || errors.Is(err, ErrEmailUnconfirmed) != test.unknown {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := smtpDataError(context.Background(), "message was rejected", &textproto.Error{Code: 554, Msg: "spam"}); errors.Is(err, ErrEmailUnconfirmed) || err.Error() != "SMTP message was rejected (code 554)" {
		t.Errorf("refused by the server: %v", err)
	}
	if err := smtpDataError(context.Background(), "message was rejected", io.EOF); !errors.Is(err, ErrEmailUnconfirmed) || err.Error() != "SMTP message was rejected" {
		t.Errorf("cut: %v", err)
	}
}
