package handlers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/workers"
)

// The gateway's callback sends a notice only for the chat and the exact
// text CQA signed, while the token is fresh; anything else is skipped before
// the check reads the database.
func TestPersonalZaloNoticeRecheckTokenIsBound(t *testing.T) {
	cfg := &config.Config{EncryptionKey: strings.Repeat("k", 32)}
	payload := workers.PersonalZaloScopeWaitPayload{TenantID: "tenant-1", ChannelID: "channel-1", AccountExternalID: "100",
		ThreadType: personalZaloThreadUser, ThreadID: "456", SenderID: "456", MessageID: "m1", SentAt: time.Now()}
	check := personalZaloScopeWaitNotice(payload)
	text := "Nhân viên sẽ trả lời"
	token, _, err := signPersonalZaloNoticeRecheck(cfg.EncryptionKey, check, text, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	expired, _, err := signPersonalZaloNoticeRecheck(cfg.EncryptionKey, check, text, time.Now().Add(-personalZaloNoticeRecheckTTL-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	foreign, _, err := signPersonalZaloNoticeRecheck(strings.Repeat("x", 32), check, text, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	digest := func(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
	valid := map[string]string{"request_id": "req-1", "tenant_id": "tenant-1", "channel_id": "channel-1",
		"account_external_id": "100", "thread_type": "user", "thread_id": "456", "text_digest": digest(text), "notice_token": token}
	call := func(change func(map[string]string)) int {
		body := map[string]string{}
		for k, v := range valid {
			body[k] = v
		}
		change(body)
		raw, _ := json.Marshal(body)
		gin.SetMode(gin.TestMode)
		router := gin.New()
		router.POST("/check", func(c *gin.Context) { c.Set("internal_request_id", "req-1") }, NewPersonalZaloSessionNoticeCheckHandler(cfg))
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/check", bytes.NewReader(raw)))
		return recorder.Code
	}
	for name, change := range map[string]func(map[string]string){
		"other text":    func(b map[string]string) { b["text_digest"] = digest("Tin khác") },
		"other thread":  func(b map[string]string) { b["thread_id"] = "789" },
		"other kind":    func(b map[string]string) { b["thread_type"] = "group" },
		"other channel": func(b map[string]string) { b["channel_id"] = "channel-2" },
		"expired":       func(b map[string]string) { b["notice_token"] = expired },
		"foreign key":   func(b map[string]string) { b["notice_token"] = foreign },
		"garbage token": func(b map[string]string) { b["notice_token"] = "not-a-token" },
	} {
		if code := call(change); code != http.StatusNoContent {
			t.Errorf("%s: status %d, want 204", name, code)
		}
	}
	if code := call(func(b map[string]string) { b["request_id"] = "req-2" }); code != http.StatusUnauthorized {
		t.Errorf("request id mismatch: status %d", code)
	}
}

func TestPersonalZaloNoticeNotSentOnlyForDefiniteAnswers(t *testing.T) {
	for _, tc := range []struct {
		status string
		err    error
		want   bool
	}{
		{"sent", nil, false},
		{"skipped_busy", nil, true},
		{"skipped_manual", nil, true},
		{"", &personalZaloGatewayStatusError{code: http.StatusServiceUnavailable}, true},
		{"", &personalZaloGatewayStatusError{code: http.StatusConflict}, true},
		{"", &personalZaloGatewayStatusError{code: http.StatusBadGateway}, false},
		{"", context.DeadlineExceeded, false},
	} {
		if got := personalZaloNoticeNotSent(tc.status, tc.err); got != tc.want {
			t.Errorf("%q %v: got %t", tc.status, tc.err, got)
		}
	}
}
