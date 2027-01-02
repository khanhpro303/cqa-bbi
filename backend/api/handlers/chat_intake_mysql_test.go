package handlers

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/intake"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// The switch starts off, keeps what it is given, and names the OAs that would
// answer anyone once it is on for everyone.
func TestChatIntakeSwitchMySQL(t *testing.T) {
	tenant := connectAgentsConsoleMySQL(t)
	now := time.Now()
	for name, metadata := range map[string]string{"A trống": `{}`, "B chỉ có dấu": `{"session_keyword":" ; "}`, "C có từ khóa": `{"session_keyword":"hello"}`} {
		for _, kind := range []string{"zalo_oa", "personal_zalo_import"} { // a personal Zalo already needs none
			if err := db.DB.Create(&models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: kind, Name: name, ExternalID: pkg.NewUUID()[:12],
				Metadata: metadata, CredentialsEncrypted: []byte("x"), CreatedAt: now, UpdatedAt: now}).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.Channel{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.ActivityLog{})
	})
	defaults := func() any {
		t.Helper()
		w, out := agentsTestRequest(t, GetChannelSessionDefaults(&config.Config{ChatbotSessionKeyword: "chào bull"}), http.MethodGet, "", tenant, "owner", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("defaults: %d %v", w.Code, out)
		}
		return out["session_keyword"]
	}
	w, out := agentsTestRequest(t, GetChatIntake, http.MethodGet, "", tenant, "owner", nil)
	var names []string
	for _, channel := range out["channels_without_keyword"].([]any) {
		names = append(names, channel.(map[string]any)["name"].(string))
	}
	if w.Code != http.StatusOK || out["session"] != "off" || strings.Join(names, ",") != "A trống,B chỉ có dấu" {
		t.Fatalf("a workspace that never set it: %d %v", w.Code, out)
	}
	for _, bad := range []gin.H{{}, {"session": "on"}, {"session": ""}, {"session": "ALL"}, {"history": "yes"}, {"other": "all"}, {"session": "off", "history": "off"}} {
		if w, _ := agentsTestRequest(t, SaveChatIntake, http.MethodPut, "", tenant, "owner", bad); w.Code != http.StatusBadRequest {
			t.Errorf("%v = %d", bad, w.Code)
		}
	}
	for _, mode := range []string{"staff", "all", "off", "all"} {
		if w, out := agentsTestRequest(t, SaveChatIntake, http.MethodPut, "", tenant, "owner", gin.H{"session": mode}); w.Code != http.StatusOK || out["session"] != mode {
			t.Fatalf("save %s: %d %v", mode, w.Code, out)
		}
		want := "chào bull"
		if mode == "all" {
			want = ""
		}
		if got := defaults(); got != want {
			t.Errorf("with %s the dialog shows %q as the default keyword, want %q", mode, got, want)
		}
	}
	// Each part is its own switch.
	if w, out := agentsTestRequest(t, SaveChatIntake, http.MethodPut, "", tenant, "owner", gin.H{"history": "staff"}); w.Code != http.StatusOK ||
		out["history"] != "staff" || out["session"] != "all" {
		t.Fatalf("save history: %d %v", w.Code, out)
	}
	if got, err := readChatIntake(t.Context(), tenant); err != nil || got["session"] != intake.All || got["history"] != intake.Staff {
		t.Errorf("stored %v, %v", got, err)
	}
	var logged int64
	for until := time.Now().Add(2 * time.Second); logged < 5 && time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
		db.DB.Model(&models.ActivityLog{}).Where("tenant_id = ? AND action = ?", tenant, "ai.chat_intake_changed").Count(&logged)
	}
	if logged != 5 {
		t.Errorf("%d changes in the activity log, want 5", logged)
	}
}

// An OA connected from now on starts with the default keyword as its own.
func TestNewZaloOAStartsWithTheDefaultKeywordMySQL(t *testing.T) {
	tenant := connectAgentsConsoleMySQL(t)
	t.Setenv("JWT_SECRET", strings.Repeat("j", 32))
	t.Setenv("ENCRYPTION_KEY", strings.Repeat("k", 32))
	t.Setenv("DB_PASSWORD", "test-only")
	t.Setenv("CHATBOT_SESSION_KEYWORD", "alo bull")
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.Channel{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.ActivityLog{})
	})
	for kind, want := range map[string]string{"zalo_oa": "alo bull", "personal_zalo_import": ""} {
		w, out := agentsTestRequest(t, CreateChannel, http.MethodPost, "", tenant, "owner", gin.H{"name": "Mới " + kind, "channel_type": kind,
			"metadata": `{"sync_files":true}`, "credentials": gin.H{"app_id": "app", "app_secret": "secret", "oa_id": "1", "access_token": "x", "refresh_token": "y"}})
		if w.Code != http.StatusCreated {
			t.Fatalf("create %s: %d %v", kind, w.Code, out)
		}
		var saved models.Channel
		if err := db.DB.Where("tenant_id = ? AND channel_type = ?", tenant, kind).Take(&saved).Error; err != nil {
			t.Fatal(err)
		}
		var metadata struct {
			Keyword string `json:"session_keyword"`
			Files   bool   `json:"sync_files"`
		}
		if err := json.Unmarshal([]byte(saved.Metadata), &metadata); err != nil || metadata.Keyword != want || !metadata.Files {
			t.Errorf("%s: metadata %s, %v", kind, saved.Metadata, err)
		}
	}
}
