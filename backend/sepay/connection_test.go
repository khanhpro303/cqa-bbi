package sepay

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestSePayAuthorizationURLUsesReadOnlyPKCE(t *testing.T) {
	redirect := "https://cqa.example.com/workspace/ai-agents"
	verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	got, err := url.Parse(AuthorizationURL(redirect, "state", verifier))
	if err != nil {
		t.Fatal(err)
	}
	if got.Scheme != "https" || got.Host != "my.sepay.vn" || got.Path != "/oauth/authorize" {
		t.Fatalf("unexpected authorization endpoint %s", got)
	}
	want := map[string]string{
		"client_id": "sepay-mcp", "response_type": "code", "redirect_uri": redirect, "state": "state",
		"resource": sepayMCPEndpoint, "code_challenge_method": "S256",
		"code_challenge": "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM",
		"scope":          "mcp mcp:transaction:read mcp:bank-account:read mcp:va:read mcp:webhook-log:read mcp:webhook:read",
	}
	for key, value := range want {
		if actual := got.Query().Get(key); actual != value {
			t.Errorf("%s = %q, want %q", key, actual, value)
		}
	}
	if got.Query().Has("code_verifier") || got.Query().Has("client_secret") {
		t.Fatal("authorization URL contains private OAuth parameters")
	}
}

type sepayTokenRoundTrip func(*http.Request) (*http.Response, error)

func (transport sepayTokenRoundTrip) RoundTrip(req *http.Request) (*http.Response, error) {
	return transport(req)
}

func TestSePayExchangeAndRefreshErrors(t *testing.T) {
	store := NewConnectionStore("test-crypto-key-32-bytes-in-total")
	var responseStatus int
	var responseBody string
	store.httpClient.Transport = sepayTokenRoundTrip(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != OAuthIssuer+"/token" || req.Method != http.MethodPost ||
			req.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
			t.Fatalf("unexpected token request: %s %s", req.Method, req.URL)
		}
		if err := req.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if req.Form.Get("client_id") != "sepay-mcp" || req.Form.Get("resource") != sepayMCPEndpoint ||
			req.Form.Get("grant_type") != "refresh_token" || req.Form.Get("refresh_token") != "fixture-refresh" ||
			req.Form.Has("client_secret") {
			t.Fatal("token request is missing public-client parameters or sent a secret")
		}
		return &http.Response{StatusCode: responseStatus, Body: io.NopCloser(strings.NewReader(responseBody))}, nil
	})

	for _, test := range []struct {
		name, body string
		status     int
		gotErr     error
	}{
		{"valid", `{"access_token":"fixture-access","refresh_token":"next-refresh","token_type":"Bearer","expires_in":3600}`, 200, nil},
		{"revoked", `{"error":"invalid_grant"}`, 400, ErrReconnect},
		{"transient", `{"error":"temporarily_unavailable","error_description":"provider-private-value"}`, 503, nil},
		{"invalid", `{"access_token":"","token_type":"Bearer","expires_in":3600}`, 200, nil},
		{"write scope", `{"access_token":"fixture-access","token_type":"Bearer","expires_in":3600,"scope":"mcp mcp:webhook-log:write"}`, 200, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			responseStatus, responseBody = test.status, test.body
			tokens, expires, err := store.exchange(context.Background(), url.Values{
				"grant_type": {"refresh_token"}, "refresh_token": {"fixture-refresh"},
			})
			if test.name == "valid" {
				if err != nil || tokens.AccessToken != "fixture-access" || tokens.RefreshToken != "next-refresh" ||
					time.Until(expires) < 59*time.Minute {
					t.Fatalf("valid token exchange failed: %v", err)
				}
				return
			}
			if err == nil || (test.gotErr != nil && !errors.Is(err, test.gotErr)) ||
				(test.gotErr == nil && errors.Is(err, ErrReconnect)) || strings.Contains(err.Error(), "provider-private-value") {
				t.Fatalf("unexpected exchange error: %v", err)
			}
		})
	}
}

func TestSePayEncryptedCredentialsAreTenantBound(t *testing.T) {
	store := NewConnectionStore("0123456789abcdef0123456789abcdef")
	want := oauthTokens{AccessToken: "access-fixture", RefreshToken: "refresh-fixture"}
	encrypted, err := store.encrypt("tenant-one", want)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encrypted, []byte(want.AccessToken)) || bytes.Contains(encrypted, []byte(want.RefreshToken)) {
		t.Fatal("credentials were persisted without encryption")
	}
	tokens, err := store.decrypt(models.SePayMCPConnection{TenantID: "tenant-one", Credentials: encrypted})
	if err != nil || tokens != want {
		t.Fatalf("stored token pair cannot be read: %v", err)
	}
	if _, err := store.decrypt(models.SePayMCPConnection{TenantID: "tenant-two", Credentials: encrypted}); err == nil {
		t.Fatal("another tenant accepted the stored credentials")
	}
}
