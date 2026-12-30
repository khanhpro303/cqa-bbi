package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pancake"
	"github.com/vietbui/chat-quality-agent/pancakelabels"
)

func TestPancakeChannelMySQL(t *testing.T) {
	t.Setenv("DB_PASSWORD", "fixture")
	t.Setenv("JWT_SECRET", "0123456789abcdef0123456789abcdef")
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.PancakeLabelState{}); err != nil {
		t.Fatal(err)
	}
	createFacebookOAuthTenant(t, database, "tenant")
	real := tryPancakePage
	t.Cleanup(func() { tryPancakePage = real })
	var says error
	tried := channels.PancakeCredentials{}
	tryPancakePage = func(_ context.Context, creds channels.PancakeCredentials) error { tried = creds; return says }

	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("tenant_id", "tenant") })
	router.POST("/channels", CreateChannel)
	router.PUT("/channels/:channelId", UpdateChannel)
	submit := func(method, path string, payload any, status int, holds string) string {
		t.Helper()
		body, _ := json.Marshal(payload)
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		if response.Code != status || !strings.Contains(response.Body.String(), holds) || strings.Contains(response.Body.String(), "secret") {
			t.Fatalf("%s %v: got %d %s, want %d %s", method, payload, response.Code, response.Body, status, holds)
		}
		return response.Body.String()
	}
	page := func(kind, id, token string) map[string]any {
		return map[string]any{"channel_type": kind, "name": "Shop", "credentials": map[string]string{"page_id": id, "page_access_token": token}}
	}
	submit(http.MethodPost, "/channels", page("shopee", "igo_1", "secret-1"), http.StatusBadRequest, "spo_")
	submit(http.MethodPost, "/channels", page("shopee", "spo_1", ""), http.StatusBadRequest, "invalid_credentials")
	says = &pancake.APIError{Kind: "auth"}
	submit(http.MethodPost, "/channels", page("shopee", "spo_1", "secret-1"), http.StatusBadRequest, "pancake_token_refused")
	says = &pancake.APIError{Kind: "transport"}
	submit(http.MethodPost, "/channels", page("shopee", "spo_1", "secret-1"), http.StatusBadGateway, "pancake_unavailable")
	says = nil
	var made ChannelResponse
	if err := json.Unmarshal([]byte(submit(http.MethodPost, "/channels", page("shopee", " spo_1 ", "secret-1"), http.StatusCreated, `"external_id":"spo_1"`)), &made); err != nil {
		t.Fatal(err)
	}
	submit(http.MethodPost, "/channels", page("shopee", "spo_1", "secret-2"), http.StatusConflict, "pancake_page_connected")
	submit(http.MethodPost, "/channels", page("instagram", "igo_1", "secret-1"), http.StatusCreated, "")
	if made.SupportsAutoReply || made.AutoReplyEnabled {
		t.Error("a chatbot can be turned on")
	}

	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	access := func() string {
		t.Helper()
		var channel models.Channel
		if err := database.First(&channel, "id = ?", made.ID).Error; err != nil {
			t.Fatal(err)
		}
		id, token := pancakelabels.PageAccess(channel, models.PancakeLabelState{}, cfg.EncryptionKey)
		return id + " " + token
	}
	var states int64
	database.Model(&models.PancakeLabelState{}).Where("channel_id = ? AND inbox_checked_at IS NULL", made.ID).Count(&states)
	if got := access(); got != "spo_1 secret-1" || states != 1 {
		t.Errorf("stored %q, %d states", got, states)
	}
	path := "/channels/" + made.ID
	submit(http.MethodPut, path, map[string]string{"name": "Shop 2"}, http.StatusOK, "updated")
	if got := access(); got != "spo_1 secret-1" {
		t.Errorf("a new name changed the token: %q", got)
	}
	says = &pancake.APIError{Kind: "auth"}
	submit(http.MethodPut, path, map[string]string{"page_access_token": "secret-3"}, http.StatusBadRequest, "pancake_token_refused")
	says = nil
	submit(http.MethodPut, path, map[string]string{"page_access_token": "secret-3"}, http.StatusOK, "updated")
	if got := access(); got != "spo_1 secret-3" || tried.PageID != "spo_1" {
		t.Errorf("after a new token: %q, tried %+v", got, tried.PageID)
	}
	facebook := models.Channel{ID: "fb", TenantID: "tenant", ChannelType: "facebook", Name: "Page", Metadata: "{}", CredentialsEncrypted: []byte("x")}
	if err := database.Create(&facebook).Error; err != nil {
		t.Fatal(err)
	}
	submit(http.MethodPut, "/channels/fb", map[string]string{"page_access_token": "secret-3"}, http.StatusBadRequest, "invalid_request")
}
