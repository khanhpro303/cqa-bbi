package dropship

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestCleanCredential(t *testing.T) {
	// An empty secret column means only access tokens are cleaned that way.
	for _, tc := range []struct{ in, token, secret string }{
		{"  eyJa.b.c \n", "eyJa.b.c", "eyJa.b.c"},
		{"Bearer eyJa.b.c", "eyJa.b.c", ""},
		{"bearer   eyJa.b.c", "eyJa.b.c", ""},
		{`"eyJa.b.c"`, "eyJa.b.c", "eyJa.b.c"},
		{"eyJa.\nb.c", "eyJa.b.c", "eyJa.b.c"},
		{"Bearer", "Bearer", "Bearer"},
	} {
		if got := cleanCredential(tc.in, true); got != tc.token {
			t.Errorf("token %q: got %q, want %q", tc.in, got, tc.token)
		}
		if got := cleanCredential(tc.in, false); tc.secret != "" && got != tc.secret {
			t.Errorf("secret %q: got %q, want %q", tc.in, got, tc.secret)
		}
	}
	if got := cleanCredential("Bearer client-secret-value", false); got != "Bearerclient-secret-value" {
		t.Errorf("a secret keeps its own words, got %q", got)
	}
}

func TestWebhookBaseRequiresConfiguredHTTPSOrigin(t *testing.T) {
	t.Setenv("APP_URL", "")
	for configured, want := range map[string]string{
		" https://cqa.example.vn:8443/ ": "https://cqa.example.vn:8443",
		"https://cqa.example.vn":         "https://cqa.example.vn",
		"https://cqa.example.vn/path":    "",
		"https://user@cqa.example.vn":    "",
		"https://cqa.example.vn/?x=1":    "",
		"http://cqa.example.vn":          "",
		"":                               "",
	} {
		t.Setenv("CQA_DROPSHIP_PUBLIC_URL", configured)
		if got := webhookBase(); got != want {
			t.Errorf("origin %q: got %q, want %q", configured, got, want)
		}
	}
	t.Setenv("APP_URL", "https://app.example.vn")
	t.Setenv("CQA_DROPSHIP_PUBLIC_URL", "")
	if got := webhookURL("c1"); got != "https://app.example.vn/api/v1/dropship/webhook/c1" {
		t.Errorf("APP_URL fallback = %q", got)
	}
	t.Setenv("CQA_DROPSHIP_PUBLIC_URL", "https://dropship.example.vn")
	if got := webhookURL("c1"); got != "https://dropship.example.vn/api/v1/dropship/webhook/c1" {
		t.Errorf("explicit dropship URL = %q", got)
	}
	t.Setenv("CQA_DROPSHIP_PUBLIC_URL", "http://dropship.example.vn")
	if got := webhookURL("c1"); got != "" {
		t.Errorf("invalid explicit dropship URL must fail closed, got %q", got)
	}
}

func TestSourceFaultNamesWhatToFix(t *testing.T) {
	const jwt = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.sig"
	profile, ok := sourceProfile("goship")
	if !ok {
		t.Fatal("goship profile missing")
	}
	rejected := &carrierHTTPError{Status: http.StatusUnauthorized}
	// accepts lists which API base takes the token.
	run := func(accepts string, sandbox bool, token string, err error) error {
		probes := 0
		service := &Service{Client: &http.Client{Transport: inboxTransport(func(req *http.Request) (*http.Response, error) {
			probes++
			if req.Method != http.MethodGet || !strings.HasSuffix(req.URL.Path, "/webhooks") {
				t.Errorf("probe must be a read-only webhook list, got %s %s", req.Method, req.URL)
			}
			if accepts != "" && strings.HasPrefix(req.URL.String(), accepts) {
				return inboxJSON(map[string]any{"code": 200, "data": []any{}})
			}
			return &http.Response{StatusCode: 401, Body: io.NopCloser(strings.NewReader(`{"code":401,"status":"error"}`))}, nil
		})}}
		connection := models.DropshipConnection{Provider: "goship", Sandbox: sandbox}
		fault := service.sourceFault(context.Background(), profile, connection, token, err)
		if probes > 1 {
			t.Errorf("one probe at most, got %d", probes)
		}
		if !profile.tokenShaped(token) && probes != 0 {
			t.Error("a credential with the wrong format was sent to the other environment")
		}
		return fault
	}
	for name, tc := range map[string]struct {
		accepts string
		sandbox bool
		token   string
		err     error
		want    error
	}{
		"sandbox token saved as live":   {goshipSandboxBaseURL, false, jwt, rejected, errSourceTokenSandbox},
		"live token saved as sandbox":   {goshipProductionBaseURL, true, jwt, rejected, errSourceTokenLive},
		"client secret pasted":          {"", false, "a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6", rejected, errSourceTokenFormat},
		"revoked token":                 {"", false, jwt, rejected, errSourceAuth},
		"forbidden counts as rejection": {goshipSandboxBaseURL, false, jwt, &carrierHTTPError{Status: 403}, errSourceTokenSandbox},
		"source down is not a token":    {goshipSandboxBaseURL, false, jwt, &carrierHTTPError{Status: 502}, errSourceUnreachable},
		"network error":                 {goshipSandboxBaseURL, false, jwt, errors.New("dial"), errSourceUnreachable},
	} {
		if got := run(tc.accepts, tc.sandbox, tc.token, tc.err); got != tc.want {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}
