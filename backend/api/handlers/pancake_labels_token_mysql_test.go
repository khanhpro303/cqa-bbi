package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

// A Messenger Page's token is stored only once Pancake took it: a refused one
// is told at once and leaves the one before in place.
func TestPancakePageTokenIsTriedBeforeItIsSavedMySQL(t *testing.T) {
	t.Setenv("DB_PASSWORD", "fixture")
	t.Setenv("JWT_SECRET", "0123456789abcdef0123456789abcdef")
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.PancakeLabelState{}, &models.ActivityLog{}); err != nil {
		t.Fatal(err)
	}
	createFacebookOAuthTenant(t, database, "tenant")
	page := models.Channel{ID: "fb", TenantID: "tenant", ChannelType: "facebook", Name: "BBI Sport", ExternalID: "100", Metadata: "{}", CredentialsEncrypted: []byte("x")}
	if err := database.Create(&page).Error; err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}

	real := tryPancakePage
	t.Cleanup(func() { tryPancakePage = real })
	var says error
	var tried []channels.PancakeCredentials
	tryPancakePage = func(_ context.Context, creds channels.PancakeCredentials) error {
		tried = append(tried, creds)
		return says
	}
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("tenant_id", "tenant") })
	router.PUT("/pancake-labels/:channelId/token", SavePancakePageToken)

	for _, step := range []struct {
		name, token string
		says        error
		status      int
		holds       string // in the answer
		stored      string // afterwards
		asked       int    // of Pancake
	}{
		{"wrong at first", "secret-1", &pancake.APIError{Kind: "auth"}, http.StatusBadRequest, "BBI Sport", "", 1},
		{"good", " secret-2 ", nil, http.StatusOK, `"has_page_token":true`, "secret-2", 1},
		{"refused later", "secret-3", &pancake.APIError{Kind: "permission", Status: 403}, http.StatusBadRequest, "Page access token", "secret-2", 1},
		{"a Page Pancake does not have", "secret-3", &pancake.APIError{Kind: "not_found", Status: 404}, http.StatusBadRequest, "Chưa lưu", "secret-2", 1},
		{"Pancake is down", "secret-3", &pancake.APIError{Kind: "transport"}, http.StatusBadGateway, "thử lại", "secret-2", 1},
		{"Pancake is busy", "secret-3", &pancake.APIError{Kind: "rate_limit", Status: 429}, http.StatusBadGateway, "thử lại", "secret-2", 1},
		{"no answer in time", "secret-3", context.DeadlineExceeded, http.StatusBadGateway, "thử lại", "secret-2", 1},
		{"far too long", "secret-" + strings.Repeat("x", 2048), nil, http.StatusBadRequest, pancakelabels.ErrTokenTooLong.Error(), "secret-2", 0},
		{"cleared", "  ", errors.New("not asked"), http.StatusOK, `"has_page_token":false`, "", 0},
	} {
		says, tried = step.says, nil
		body, _ := json.Marshal(map[string]string{"token": step.token})
		req := httptest.NewRequest(http.MethodPut, "/pancake-labels/fb/token", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		if answer := response.Body.String(); response.Code != step.status || !strings.Contains(answer, step.holds) || strings.Contains(answer, "secret") {
			t.Errorf("%s: got %d %s, want %d %s", step.name, response.Code, answer, step.status, step.holds)
		}
		if len(tried) != step.asked {
			t.Errorf("%s: Pancake was asked %d times, want %d", step.name, len(tried), step.asked)
		} else if want := (channels.PancakeCredentials{PageID: "100", PageToken: strings.TrimSpace(step.token)}); step.asked == 1 && tried[0] != want {
			t.Errorf("%s: Pancake was asked about %+v, want %+v", step.name, tried[0], want)
		}
		state, err := pancakelabels.LoadState(database, page)
		if err != nil {
			t.Fatal(err)
		}
		if got := pancakelabels.PageToken(state, cfg.EncryptionKey); got != step.stored {
			t.Errorf("%s: stored %q, want %q", step.name, got, step.stored)
		}
	}
	var logged int64
	if err := database.Model(&models.ActivityLog{}).Where("action = ?", "pancake_labels.page_token_saved").Count(&logged).Error; err != nil || logged != 2 {
		t.Errorf("%d saves in the activity log (%v), want the one that was stored and the one that was cleared", logged, err)
	}
}
