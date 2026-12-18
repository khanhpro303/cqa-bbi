package handlers

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestChatbotScheduleRole(t *testing.T) {
	for _, tc := range []struct {
		role, raw    string
		saving, want bool
	}{
		{"member", `["global"]`, true, true},
		{"member", `["global_zalo"]`, true, false},
		{"member", `["personal:one"]`, false, false},
		{"owner", `["personal:one"]`, true, true},
		{"admin", `["global_zalo"]`, true, true},
		{"admin", "[]", true, false},
		{"admin", "[]", false, true},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Set("tenant_role", tc.role)
		if allowChatbotSchedule(c, tc.raw, tc.saving) != tc.want {
			t.Errorf("wrong access for %+v", tc)
		}
	}
	ch := models.Channel{IsActive: true, Metadata: `{"chatbot_mode":"internbot"}`}
	if changed, err := togglePersonalChatbot(t.Context(), ch, true); err != nil || changed {
		t.Fatalf("touched internbot: %v %v", changed, err)
	}
}
