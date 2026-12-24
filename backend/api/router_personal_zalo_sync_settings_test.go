package api

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/config"
)

func TestPersonalZaloSyncSettingsRequiresAuthentication(t *testing.T) {
	router := SetupRouter(&config.Config{RateLimitPerIP: 500})
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/internal/imports/personal-zalo/settings", nil))
	if response.Code != http.StatusUnauthorized || response.Body.String() != `{"error":"internal_auth_required"}` {
		t.Fatalf("sync settings must require import HMAC, got %d %s", response.Code, response.Body)
	}
}

// The gateway trims a conversation to 32 KiB and then adds turn_calls, at most
// the 6,000 bytes of text a turn may hold, twice as long once escaped.
func TestPersonalZaloChatbotTakesTurnCallsBeyondTheConversation(t *testing.T) {
	router := SetupRouter(&config.Config{RateLimitPerIP: 500})
	for size, want := range map[int]string{
		48 << 10: `{"error":"invalid_internal_target"}`, // read whole, then refused for its content
		65 << 10: `{"error":"read_body_failed"}`,
	} {
		request := httptest.NewRequest(http.MethodPost, "/api/internal/chatbot/personal-zalo", strings.NewReader(strings.Repeat("x", size)))
		request.Header.Set("X-CQA-Request-ID", "request")
		request.Header.Set("X-CQA-Timestamp", strconv.FormatInt(time.Now().Unix(), 10))
		request.Header.Set("X-CQA-Signature", "signature")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Body.String() != want {
			t.Errorf("%d bytes: %d %s, want %s", size, response.Code, response.Body, want)
		}
	}
}
