package kitesurf_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/browseragent/kitesurf"
	"github.com/vietbui/chat-quality-agent/browseragent/kitesurf/kitesurftest"
)

func TestCheckOpensOneBrowserOrNamesTheRefusal(t *testing.T) {
	server := kitesurftest.New(t)
	client, ctx := server.Client, t.Context()
	if err := client.Check(ctx, kitesurftest.Key); err != nil || server.Opened() != 1 {
		t.Fatal(err, server.Opened())
	}
	wrong := kitesurf.Key{AccountID: kitesurftest.Key.AccountID, APIToken: "SECRET-wrong"}
	if err := client.Check(ctx, wrong); !errors.Is(err, kitesurf.ErrKey) || strings.Contains(err.Error(), "SECRET") {
		t.Fatal(err)
	}
	for _, refused := range []struct {
		status int
		reason string
		want   error
	}{
		{http.StatusForbidden, "", kitesurf.ErrKey},
		{http.StatusNotFound, "", kitesurf.ErrKey},
		{http.StatusTooManyRequests, "Too many browsers already running", kitesurf.ErrBusy},
		{http.StatusTooManyRequests, "Browser time limit exceeded for today", kitesurf.ErrLimit},
	} {
		server.Refuse(refused.status, refused.reason)
		if err := client.Check(ctx, kitesurftest.Key); !errors.Is(err, refused.want) {
			t.Fatalf("HTTP %d %q: %v", refused.status, refused.reason, err)
		}
	}
	server.Refuse(http.StatusBadGateway, "")
	if err := client.Check(ctx, kitesurftest.Key); err == nil || errors.Is(err, kitesurf.ErrKey) {
		t.Fatal("an outage says nothing about the key", err)
	}
	if server.Opened() != 1 {
		t.Fatal("a refused check must not open a browser")
	}
}

func TestKeyFormatAndEndpoint(t *testing.T) {
	good := kitesurftest.Key
	want := "wss://api.cloudflare.com/client/v4/accounts/" + good.AccountID + "/browser-run/devtools/browser?browser=kitesurf"
	if got := (kitesurf.Client{}).Endpoint(good); !good.Valid() || got != want {
		t.Fatal(got)
	}
	for _, bad := range []kitesurf.Key{
		{}, {AccountID: good.AccountID}, {APIToken: good.APIToken}, {AccountID: "../../x", APIToken: good.APIToken},
		{AccountID: good.AccountID, APIToken: "a b"}, {AccountID: good.AccountID, APIToken: "a\r\nX: 1"},
	} {
		if bad.Valid() || !errors.Is((kitesurf.Client{}).Check(t.Context(), bad), kitesurf.ErrKey) {
			t.Fatalf("%+v", bad)
		}
	}
}

// The texts are what @playwright/mcp 0.0.87 returns. runner.test.mjs checks
// that it still writes them this way.
func TestRefusalReadsThePlaywrightError(t *testing.T) {
	line := "### Error\nError: WebSocket error: wss://api.cloudflare.com/client/v4/accounts/0/browser-run/devtools/browser "
	for text, want := range map[string]error{
		line + "401 Unauthorized\n{\"success\":false}\nCall log:":                                     kitesurf.ErrKey,
		line + "429 Too Many Requests\nCall log:":                                                     kitesurf.ErrBusy,
		line + "429 Too Many Requests\nBrowser time limit exceeded for today\nCall log:":              kitesurf.ErrLimit,
		line + "502 Bad Gateway\nCall log:":                                                           nil,
		"### Error\nError: page.goto: net::ERR_FAILED at https://example.com/401":                     nil,
		"### Page\n- Page URL: https://example.com/\n### Snapshot\n- text: WebSocket error in a page": nil,
	} {
		if got := kitesurf.Refusal(text); !errors.Is(got, want) || want == nil && got != nil {
			t.Fatalf("%q: %v", text, got)
		}
	}
}
