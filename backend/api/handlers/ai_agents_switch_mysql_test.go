package handlers

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// One switch stops every bot. Channel switches keep their value while it is
// off, but no channel's bot can be turned on then.
func TestAIAgentsSwitchStopsEveryChannelMySQL(t *testing.T) {
	tenant := connectAgentsConsoleMySQL(t)
	now := time.Now()
	channel := func(name, kind, metadata string, oaBot, personalBot, active bool) string {
		t.Helper()
		ch := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: kind, Name: name, ExternalID: pkg.NewUUID()[:12], Metadata: metadata,
			CredentialsEncrypted: []byte("x"), IsActive: true, AutoReplyEnabled: true, PersonalZaloAutoReplyEnabled: personalBot, CreatedAt: now, UpdatedAt: now}
		if err := db.DB.Create(&ch).Error; err != nil {
			t.Fatal(err)
		}
		// GORM writes the column default for a false bool.
		if err := db.DB.Model(&ch).Updates(map[string]any{"auto_reply_enabled": oaBot, "is_active": active}).Error; err != nil {
			t.Fatal(err)
		}
		return ch.ID
	}
	channel("A OA đang bật", "zalo_oa", "{}", true, false, true)
	off := channel("B OA đang tắt", "zalo_oa", "{}", false, false, true)
	channel("C Zalo cá nhân", "personal_zalo_import", `{"chatbot_mode":"chatbot"}`, false, true, true)
	channel("D Internbot", "personal_zalo_import", `{"chatbot_mode":"internbot","internbot_enabled":true,"supervisor_group_id":"222"}`, false, false, true)
	channel("E OA ngưng dùng", "zalo_oa", "{}", true, false, false)
	paused := channel("F Zalo cá nhân đang tắt", "personal_zalo_import", `{"chatbot_mode":"chatbot"}`, false, false, true)
	draft := channel("G Internbot đang tắt", "personal_zalo_import", `{"chatbot_mode":"internbot","internbot_enabled":false,"supervisor_group_id":"222"}`, false, false, true)
	t.Cleanup(func() { db.DB.Unscoped().Where("tenant_id = ?", tenant).Delete(&models.Channel{}) })

	status := func(want bool) {
		t.Helper()
		w, out := agentsTestRequest(t, GetChatbotStatus, http.MethodGet, "", tenant, "owner", nil)
		var bots []string
		for _, ch := range out["channels"].([]any) {
			row := ch.(map[string]any)
			bots = append(bots, row["name"].(string)+"="+row["bot"].(string))
		}
		if w.Code != http.StatusOK || out["active"] != want || len(bots) != 3 ||
			bots[0] != "A OA đang bật=chatbot" || bots[1] != "C Zalo cá nhân=chatbot" || bots[2] != "D Internbot=internbot" {
			t.Fatalf("status = %d %v, want active=%t", w.Code, out, want)
		}
	}
	turnOn := func(id string, body gin.H) (int, any) {
		t.Helper()
		w, out := agentsTestRequest(t, func(c *gin.Context) {
			c.Params = append(c.Params, gin.Param{Key: "channelId", Value: id})
			UpdateChannel(c)
		}, http.MethodPut, "", tenant, "owner", body)
		return w.Code, out["error"]
	}

	status(false) // never set
	for id, body := range map[string]gin.H{off: {"auto_reply_enabled": true}, paused: {"auto_reply_enabled": true},
		draft: {"metadata": `{"internbot_enabled":true}`}} {
		if code, reason := turnOn(id, body); code != http.StatusConflict || reason != "ai_agents_off" {
			t.Fatalf("turning %s on while AI Agents is off: %d %v", id, code, reason)
		}
	}
	if code, _ := turnOn(off, gin.H{"auto_reply_enabled": false, "name": "B OA đổi tên"}); code != http.StatusOK {
		t.Fatalf("other changes are allowed while off, got %d", code)
	}

	// The first agents need a model that can answer.
	t.Setenv("JWT_SECRET", strings.Repeat("j", 32))
	t.Setenv("ENCRYPTION_KEY", strings.Repeat("k", 32))
	t.Setenv("DB_PASSWORD", "test-only")
	for key, value := range map[string]string{"ai_provider": "openai", "ai_api_key_openai": "test-only-key"} {
		if err := db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: key, ValuePlain: value}).Error; err != nil {
			t.Fatal(err)
		}
	}

	// The general settings page and the Agents page flip the same switch.
	if w, out := agentsTestRequest(t, SaveSetting, http.MethodPut, "", tenant, "owner", gin.H{"key": "chatbot_active", "value": "true"}); w.Code != http.StatusOK {
		t.Fatalf("turn on from settings: %d %v", w.Code, out)
	}
	if _, out := agentsTestRequest(t, GetAIAgentSettings, http.MethodGet, "", tenant, "owner", nil); out["enabled"] != true || out["has_agents"] != true {
		t.Fatalf("turning on makes the first agents: %v", out)
	}
	status(true)
	if code, reason := turnOn(off, gin.H{"auto_reply_enabled": true}); code != http.StatusOK {
		t.Fatalf("turning the OA bot on: %d %v", code, reason)
	}
	if code, _ := turnOn(off, gin.H{"auto_reply_enabled": false}); code != http.StatusOK {
		t.Fatal("turning the OA bot off")
	}
	if w, out := agentsTestRequest(t, SaveAIAgentSettings, http.MethodPut, "", tenant, "owner", gin.H{"enabled": false}); w.Code != http.StatusOK || out["enabled"] != false {
		t.Fatalf("turn off from the Agents page: %d %v", w.Code, out)
	}
	status(false)
}

// A new workspace starts with AI Agents off, stored: an older release would
// read a missing switch as on.
func TestNewTenantStartsWithAgentsOffMySQL(t *testing.T) {
	connectAgentsConsoleMySQL(t)
	slug := "new-" + pkg.NewUUID()[:8]
	w, out := agentsTestRequest(t, CreateTenant, http.MethodPost, "", "", "owner", gin.H{"name": "Mới tạo", "slug": slug})
	if w.Code != http.StatusCreated {
		t.Fatalf("create = %d %v", w.Code, out)
	}
	id := out["id"].(string)
	t.Cleanup(func() {
		for _, row := range []any{&models.AppSetting{}, &models.UserTenant{}} {
			db.DB.Where("tenant_id = ?", id).Delete(row)
		}
		db.DB.Where("id = ?", id).Delete(&models.Tenant{})
	})
	var row models.AppSetting
	if err := db.DB.Where("tenant_id = ? AND setting_key = ?", id, agentswitch.SettingKey).Take(&row).Error; err != nil || row.ValuePlain != "false" {
		t.Fatalf("switch of a new workspace = %q, %v", row.ValuePlain, err)
	}
}
