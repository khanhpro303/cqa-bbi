package handlers

import (
	"net/http"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// Spend splits per AI task under the Model tác vụ labels; bot reply turns
// and rows logged before tasks share one bar.
func TestAICostByTaskMySQL(t *testing.T) {
	tenant := connectAgentsConsoleMySQL(t)
	now := time.Now()
	for _, row := range []struct {
		source, task string
		cost         float64
	}{
		{"chatbot", engine.PromptIntentClassifier, 0.25}, {"chatbot", engine.PromptIntentClassifier, 0.25},
		{"job", engine.AITaskKnowledgeSummary, 0.75}, {"chatbot", "", 2}, {"job", "", 1},
		{"chatbot", "made_up_task", 0.1},
	} {
		if err := db.DB.Create(&models.AIUsageLog{ID: pkg.NewUUID(), TenantID: tenant, Source: row.source, Task: row.task,
			CostUSD: row.cost, InputTokens: 10, OutputTokens: 1, CreatedAt: now}).Error; err != nil {
			t.Fatal(err)
		}
	}
	w, out := agentsTestRequest(t, GetAICostAnalytics, http.MethodGet, "?group_by=task", tenant, "owner", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	rows, _ := out["rows"].([]any)
	got := map[string]float64{}
	for _, r := range rows {
		m := r.(map[string]any)
		got[m["label"].(string)] = m["total_cost"].(float64)
	}
	want := map[string]float64{
		botTurnCostLabel: 3, "Tóm tắt tài liệu kho tri thức": 0.75, "Phân loại tin nhắn 1:1": 0.5, "made_up_task": 0.1,
	}
	if len(got) != len(want) {
		t.Fatalf("rows = %v", got)
	}
	for label, cost := range want {
		if d := got[label] - cost; d > 1e-9 || d < -1e-9 {
			t.Errorf("%s = %v, want %v (rows %v)", label, got[label], cost, got)
		}
	}
	if first := rows[0].(map[string]any)["label"]; first != botTurnCostLabel {
		t.Errorf("rows not ordered by cost: %v", rows)
	}
}
