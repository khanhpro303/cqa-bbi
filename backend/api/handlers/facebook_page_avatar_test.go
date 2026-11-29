package handlers

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestEnrichFacebookPageAvatarsForExistingChannels(t *testing.T) {
	const avatarURL = "https://scontent.example.fbcdn.net/page.jpg"
	const expectedProof = "d93bec85277c4ca2c68f598afa1e1ac2a23917d17b5783c36263c56a8640d01a"
	cfg := &config.Config{EncryptionKey: facebookOAuthTestKey, FacebookAPIVersion: "v26.0"}
	oauth := encryptAvatarTestCredentials(t, cfg, `{"page_id":"123","access_token":"page-token","app_secret":"page-secret"}`)
	manual := encryptAvatarTestCredentials(t, cfg, `{"page_id":"234","access_token":"manual-page-token"}`)
	var requests atomic.Int32
	lookup := &facebookAvatarLookup{
		client: &http.Client{Transport: facebookOAuthRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			requests.Add(1)
			query := req.URL.Query()
			if req.URL.Host != "graph.facebook.com" || req.Method != http.MethodGet || query.Get("redirect") != "0" || query.Has("access_token") {
				t.Errorf("invalid Page Picture request: method=%s host=%s path=%s", req.Method, req.URL.Host, req.URL.Path)
			}
			switch req.URL.Path {
			case "/v26.0/123/picture":
				if req.Header.Get("Authorization") != "Bearer page-token" || query.Get("appsecret_proof") != expectedProof {
					t.Error("missing Page token or its stored App Secret proof")
				}
				return facebookOAuthJSONResponse(http.StatusOK, `{"data":{"url":"`+avatarURL+`"}}`), nil
			case "/v26.0/234/picture":
				if req.Header.Get("Authorization") != "Bearer manual-page-token" || query.Has("appsecret_proof") {
					t.Error("manual Page token should be sent without an App Secret proof")
				}
				return facebookOAuthJSONResponse(http.StatusForbidden, `{"error":{"code":200}}`), nil
			default:
				t.Errorf("unexpected request path %q", req.URL.Path)
				return facebookOAuthJSONResponse(http.StatusBadRequest, `{}`), nil
			}
		})},
		cache: make(map[facebookAvatarKey]facebookAvatarEntry),
	}
	records := []models.Channel{
		{ID: "connected", TenantID: "tenant-1", ChannelType: "facebook", ExternalID: "123", CredentialsEncrypted: oauth},
		{ID: "manual", TenantID: "tenant-1", ChannelType: "facebook", CredentialsEncrypted: manual},
		{ID: "zalo", TenantID: "tenant-1", ChannelType: "personal_zalo_import", CredentialsEncrypted: oauth},
	}
	for range 2 {
		results := []ChannelResponse{{}, {}, {AvatarURL: "https://example.com/zalo.jpg"}}
		lookup.enrich(context.Background(), cfg, records, results)
		if results[0].AvatarURL != avatarURL || results[1].AvatarURL != "" || results[2].AvatarURL != "https://example.com/zalo.jpg" {
			t.Errorf("unexpected channel avatars: %q, %q, %q", results[0].AvatarURL, results[1].AvatarURL, results[2].AvatarURL)
		}
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("expected one request per Page with cached successes and failures, got %d", got)
	}
	// Reconnecting re-encrypts credentials and must bypass the existing cache entry.
	records[0].CredentialsEncrypted = encryptAvatarTestCredentials(t, cfg, `{"page_id":"123","access_token":"page-token","app_secret":"page-secret"}`)
	lookup.enrich(context.Background(), cfg, records, make([]ChannelResponse, len(records)))
	if got := requests.Load(); got != 3 {
		t.Fatalf("expected a new request after credential refresh, got %d", got)
	}
}

func TestFacebookPageAvatarSkipsUnusableGraphPictures(t *testing.T) {
	cfg := &config.Config{EncryptionKey: facebookOAuthTestKey}
	record := models.Channel{ExternalID: "123", CredentialsEncrypted: encryptAvatarTestCredentials(t, cfg, `{"access_token":"test-token"}`)}
	for _, tc := range []struct{ name, body string }{
		{"default silhouette", `{"data":{"url":"https://scontent.example.fbcdn.net/page.jpg","is_silhouette":true}}`},
		{"untrusted host", `{"data":{"url":"https://fbcdn.net.example.com/page.jpg"}}`},
		{"unsafe scheme", `{"data":{"url":"http://scontent.example.fbcdn.net/page.jpg"}}`},
		{"credentials in image URL", `{"data":{"url":"https://scontent.example.fbcdn.net/page.jpg?access_token=test-token"}}`},
		{"malformed response", `{`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lookup := &facebookAvatarLookup{client: &http.Client{Transport: facebookOAuthRoundTripFunc(func(*http.Request) (*http.Response, error) {
				return facebookOAuthJSONResponse(http.StatusOK, tc.body), nil
			})}}
			if avatar := lookup.fetch(t.Context(), cfg, record); avatar != "" {
				t.Error("unusable picture should be omitted")
			}
		})
	}
}

func TestFacebookPageAvatarRespectsRequestCancellation(t *testing.T) {
	cfg := &config.Config{EncryptionKey: facebookOAuthTestKey}
	record := models.Channel{ID: "connected", TenantID: "tenant-1", ChannelType: "facebook", ExternalID: "123",
		CredentialsEncrypted: encryptAvatarTestCredentials(t, cfg, `{"access_token":"test-token"}`)}
	lookup := &facebookAvatarLookup{
		client: &http.Client{Transport: facebookOAuthRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			<-req.Context().Done()
			return nil, req.Context().Err()
		})},
		cache: make(map[facebookAvatarKey]facebookAvatarEntry),
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	results := make([]ChannelResponse, 1)
	lookup.enrich(ctx, cfg, []models.Channel{record}, results)
	if results[0].AvatarURL != "" || len(lookup.cache) != 0 {
		t.Fatal("cancelled fetch must omit the avatar without caching a failure")
	}
}

func encryptAvatarTestCredentials(t *testing.T, cfg *config.Config, value string) []byte {
	t.Helper()
	encrypted, err := pkg.Encrypt([]byte(strings.TrimSpace(value)), cfg.EncryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	return encrypted
}
