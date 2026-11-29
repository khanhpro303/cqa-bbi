package engine

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// Needs MySQL 8, e.g.
//
//	CQA_TEST_MYSQL_DSN='root:root@tcp(127.0.0.1:3307)/cqa?parseTime=true&loc=UTC&charset=utf8mb4' go test ./engine -run AIUsage
func connectAIUsageMySQL(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	saved := db.DB
	if err := db.Connect(dsn, false); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	tenant := pkg.NewUUID()
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.AIUsageLog{})
		db.DB = saved
	})
	return tenant
}

func usageRows(t *testing.T, tenant string) []models.AIUsageLog {
	t.Helper()
	var rows []models.AIUsageLog
	if err := db.DB.Where("tenant_id = ?", tenant).Order("task").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	return rows
}

// A task call is billed under its task key to the turn in the context; a
// call without usage or a failed call writes nothing.
func TestMySQLRecordAITaskBillsTaskAndTurn(t *testing.T) {
	tenant := connectAIUsageMySQL(t)
	ctx := WithAIUsageScope(context.Background(), AIUsageScope{
		ChannelID: "ch-1", SenderExternalID: "u-1", SenderName: "Lan", AgentType: "public", AgentKey: "kho",
	})
	resolved := TenantAIProvider{Provider: "openai", Model: "gpt-5-mini"}
	RecordAITask(ctx, tenant, PromptIntentClassifier, resolved, ai.AIResponse{InputTokens: 120, OutputTokens: 3}, nil)
	RecordAITask(ctx, tenant, PromptAgentRouter, resolved, ai.AIResponse{}, nil)
	RecordAITask(ctx, tenant, PromptAgentRouter, resolved, ai.AIResponse{InputTokens: 50}, errors.New("timeout"))
	RecordAITask(WithAIUsageChannel(ctx, "ch-2"), tenant, PromptImageReader, resolved,
		ai.AIResponse{InputTokens: 900, OutputTokens: 40, Provider: "claude", Model: "claude-haiku-4-5"}, nil)
	RecordAITask(WithAIUsageScope(context.Background(), AIUsageScope{Source: "job"}), tenant, AITaskKnowledgeSummary, resolved,
		ai.AIResponse{InputTokens: 4000, OutputTokens: 500}, nil)

	rows := usageRows(t, tenant)
	if len(rows) != 3 {
		t.Fatalf("rows = %+v", rows)
	}
	image, classifier, summary := rows[0], rows[1], rows[2] // by task key
	if classifier.Task != PromptIntentClassifier || classifier.Source != "chatbot" || classifier.ChannelID != "ch-1" ||
		classifier.SenderExternalID != "u-1" || classifier.SenderName != "Lan" || classifier.AgentType != "public" ||
		classifier.AgentKey != "kho" || classifier.Provider != "openai" || classifier.Model != "gpt-5-mini" ||
		classifier.InputTokens != 120 || classifier.OutputTokens != 3 {
		t.Errorf("classifier row = %+v", classifier)
	}
	// Another channel is another chat: the sender of ch-1 is not kept.
	if image.Task != PromptImageReader || image.ChannelID != "ch-2" || image.SenderExternalID != "" ||
		image.Provider != "claude" || image.Model != "claude-haiku-4-5" || image.CostUSD <= 0 {
		t.Errorf("image row = %+v", image)
	}
	if summary.Task != AITaskKnowledgeSummary || summary.Source != "job" || summary.ChannelID != "" {
		t.Errorf("summary row = %+v", summary)
	}
}

// Under WithLangflowUsageLog a flow run is billed as a bot reply turn,
// with tokens estimated when the response carries no usage. Without it,
// nothing is logged here (the Zalo OA worker logs its own turns).
func TestMySQLLangflowUsageLogBillsFlowTurns(t *testing.T) {
	tenant := connectAIUsageMySQL(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"outputs":[{"outputs":[{"results":{"message":{"text":"Dạ còn hàng ạ","data":{"properties":{"source":{"source":"gpt-5-mini"}}}}}}]}]}`))
	}))
	defer server.Close()
	client := NewLangflowClient(&config.Config{})
	scope := AIUsageScope{ChannelID: "pz-1", SenderExternalID: "u-9", AgentType: "public"}

	if _, err := client.RunFlowWithCustomerUsage(context.Background(), "s", "u-9", "Còn FF399 không?", server.URL, "", "flow-1", "", "", "", "Bạn là bot."); err != nil {
		t.Fatal(err)
	}
	ctx := WithLangflowUsageLog(context.Background(), tenant, scope)
	if _, err := client.RunFlowWithCustomerUsage(ctx, "s", "u-9", "Còn FF399 không?", server.URL, "", "flow-1", "", "", "", "Bạn là bot."); err != nil {
		t.Fatal(err)
	}
	if _, err := client.RunFlowWithOverrides(ctx, "s", "u-9", "Giá bao nhiêu?", server.URL, "", "flow-1", ""); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(5 * time.Second)
	var rows []models.AIUsageLog
	for time.Now().Before(deadline) {
		if rows = usageRows(t, tenant); len(rows) >= 2 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	rows = usageRows(t, tenant)
	if len(rows) != 2 {
		t.Fatalf("rows = %+v", rows)
	}
	for _, row := range rows {
		if row.Task != "" || row.Source != "chatbot" || row.ChannelID != "pz-1" || row.SenderExternalID != "u-9" ||
			row.InputTokens == 0 || row.OutputTokens == 0 {
			t.Errorf("flow row = %+v", row)
		}
	}
}
