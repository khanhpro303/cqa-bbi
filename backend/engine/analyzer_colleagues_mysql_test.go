package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// readingProvider passes every chat and keeps what it was given to judge.
type readingProvider struct{ transcripts []string }

func (p *readingProvider) AnalyzeChat(_ context.Context, _ string, transcript string) (ai.AIResponse, error) {
	p.transcripts = append(p.transcripts, transcript)
	return ai.AIResponse{Content: `{"verdict":"PASS","score":90,"review":"ổn","violations":[],"summary":"ổn"}`, Model: "mock", Provider: "mock"}, nil
}

func (p *readingProvider) AnalyzeChatBatch(_ context.Context, _ string, items []ai.BatchItem) (ai.AIResponse, error) {
	var results []map[string]any
	for _, item := range items {
		p.transcripts = append(p.transcripts, item.Transcript)
		results = append(results, map[string]any{"conversation_id": item.ConversationID, "verdict": "PASS", "score": 90, "review": "ổn", "violations": []any{}, "summary": "ổn"})
	}
	content, err := json.Marshal(results)
	return ai.AIResponse{Content: string(content), Model: "mock", Provider: "mock"}, err
}

// A scoring job judges how customers are served. Chats among colleagues are not
// judged, whichever way the job picks its conversations, and what a colleague
// wrote in a customer's group is read as staff's.
func TestScoringLeavesColleaguesOutMySQL(t *testing.T) {
	tenant := connectAIUsageMySQL(t)
	now := time.Now()
	create := func(rows ...any) {
		t.Helper()
		for _, row := range rows {
			if err := db.DB.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Cleanup(func() {
		for _, model := range []any{&models.JobResult{}, &models.JobRun{}, &models.Job{}, &models.Message{}, &models.Conversation{}, &models.PersonalZaloIdentityLink{},
			&models.CRMGroup{}, &models.ZaloWhitelist{}, &models.Channel{}, &models.AppSetting{}} {
			db.DB.Unscoped().Where("tenant_id = ?", tenant).Delete(model)
		}
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})
	create(&models.Tenant{ID: tenant, Name: "Test", Slug: tenant, Settings: "{}"})
	bot := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: "account", IsActive: true, Name: "Bot",
		Metadata: `{"chatbot_mode":"chatbot"}`, CredentialsEncrypted: []byte("test")}
	create(&bot)
	record, staff := pkg.NewUUID(), "staff"
	create(&models.ZaloWhitelist{ID: record, TenantID: tenant, ChannelID: bot.ID, ZaloUserID: "elsewhere", Name: "Hòa", Status: "active"},
		&models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: bot.ID, AccountExternalID: "account", Kind: "staff", TargetID: record, SenderID: &staff, VerifiedAt: &now, ExpiresAt: now},
		&models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: bot.ID, Name: "Kho", ZaloGroupID: "room", BotInternal: true})
	chat := func(thread string, last time.Time, lines ...[2]string) {
		t.Helper()
		id := pkg.NewUUID()
		create(&models.Conversation{ID: id, TenantID: tenant, ChannelID: bot.ID, ExternalConversationID: thread, CustomerName: thread, LastMessageAt: &last, Metadata: "{}"})
		for i, line := range lines {
			create(&models.Message{ID: pkg.NewUUID(), TenantID: tenant, ConversationID: id, ExternalMessageID: pkg.NewUUID(), SenderType: "customer", SenderName: line[0], Content: line[1],
				ContentType: "text", Attachments: "[]", RawData: fmt.Sprintf(`{"sender_uid":%q}`, line[0]), SentAt: last.Add(time.Duration(i-len(lines)) * time.Second)})
		}
	}
	// The newest are those among colleagues: a run with a limit must not spend it on them.
	chat("user:staff", now, [2]string{"staff", "Chuyện nội bộ một"})
	chat("group:room", now.Add(-time.Minute), [2]string{"staff", "Chuyện nội bộ hai"})
	chat("group:shop", now.Add(-2*time.Minute), [2]string{"khach", "Mũ còn không?"}, [2]string{"staff", "Dạ còn chị ạ"})
	chat("user:khach", now.Add(-3*time.Minute), [2]string{"khach", "Cho hỏi giá"})

	analyzer := NewAnalyzer(&config.Config{})
	byChannel := func(job models.Job, p ai.AIProvider) (*models.JobRun, error) {
		return analyzer.RunJobWithProvider(t.Context(), job, 10, p)
	}
	notJudgedYet := func(job models.Job, p ai.AIProvider) (*models.JobRun, error) {
		return analyzer.runPendingQCEvaluations(t.Context(), job, 1, p)
	}
	for _, tc := range []struct {
		name  string
		start func(models.Job, ai.AIProvider) (*models.JobRun, error)
		chats int
	}{
		{"the chats of a channel", byChannel, 2},
		{"those not judged yet, with a limit", notJudgedYet, 1},
	} {
		for _, batch := range []string{"true", "false"} {
			t.Run(tc.name+", batch "+batch, func(t *testing.T) {
				db.DB.Where("tenant_id = ? AND setting_key = ?", tenant, "ai_batch_mode").Delete(&models.AppSetting{})
				create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: "ai_batch_mode", ValuePlain: batch})
				job := models.Job{ID: pkg.NewUUID(), TenantID: tenant, Name: "QC", JobType: "qc_analysis", InputChannelIDs: fmt.Sprintf(`[%q]`, bot.ID), RulesContent: "Trả lời lịch sự.",
					RulesConfig: "[]", ScheduleType: "manual", IsActive: true, Outputs: "[]"}
				create(&job)
				provider := &readingProvider{}
				run, err := tc.start(job, provider)
				if err != nil || run.Status != "success" {
					t.Fatalf("run %+v, error %v", run, err)
				}
				read := strings.Join(provider.transcripts, "\n")
				if len(provider.transcripts) != tc.chats || strings.Contains(read, "nội bộ") {
					t.Errorf("%d chats were judged, want %d:\n%s", len(provider.transcripts), tc.chats, read)
				}
				if !strings.Contains(read, "khach (customer): Mũ còn không?") || !strings.Contains(read, "staff (agent): Dạ còn chị ạ") {
					t.Errorf("who wrote what:\n%s", read)
				}
			})
		}
	}
}
