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

func TestWebhookBaseUsesTheAdminAddress(t *testing.T) {
	t.Setenv("APP_URL", "")
	tenant := "tenant-without-app-url"
	for origin, want := range map[string]string{
		"https://cqa.bbi.vn":         "https://cqa.bbi.vn",
		" https://cqa.bbi.vn:8443/ ": "https://cqa.bbi.vn:8443",
		"https://cqa.bbi.vn/path":    "http://localhost:8080",
		"https://user@cqa.bbi.vn":    "http://localhost:8080",
		"javascript:alert(1)":        "http://localhost:8080",
		"":                           "http://localhost:8080",
	} {
		if got := webhookBase(tenant, origin); got != want {
			t.Errorf("origin %q: got %q, want %q", origin, got, want)
		}
	}
	if got := webhookURL(tenant, "https://cqa.bbi.vn", "c1"); got != "https://cqa.bbi.vn/api/v1/dropship/webhook/c1" {
		t.Errorf("webhookURL = %q", got)
	}
	t.Setenv("APP_URL", "https://app.example.vn")
	if got := webhookBase(tenant, "https://cqa.bbi.vn"); got != "https://app.example.vn" {
		t.Errorf("configured https app URL must win, got %q", got)
	}
	t.Setenv("APP_URL", "http://localhost:8080")
	if got := webhookBase(tenant, "https://cqa.bbi.vn"); got != "https://cqa.bbi.vn" {
		t.Errorf("an http app URL must not beat the https page, got %q", got)
	}
	if got := webhookBase(tenant, "http://10.0.0.5:8080"); got != "http://localhost:8080" {
		t.Errorf("a configured app URL beats a plain http page, got %q", got)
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
