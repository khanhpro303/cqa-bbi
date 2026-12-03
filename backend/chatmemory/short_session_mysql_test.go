package chatmemory

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/zaloimage"
)

func TestInternbotSingleCustomerMessageSummaryMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenantID, channelID := pkg.NewUUID(), pkg.NewUUID()
	for _, row := range []any{
		&models.Tenant{ID: tenantID, Name: "Test", Slug: "t-" + tenantID[:8], Settings: "{}"},
		&models.Channel{ID: channelID, TenantID: tenantID, Name: "Internbot", ChannelType: "personal_zalo_import",
			CredentialsEncrypted: []byte("x"), Metadata: "{}"},
	} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}

	const photoURL = "https://photo.zdn.vn/short-order.jpg"
	const orderDescription = "Ảnh trang đặt hàng, 4 mũ LS2 OF610, tổng 7.160.000đ, có nút PLACE ORDER."
	const promotionQuestion = "1 áo vs 1 quần này có chương trình gì ko bé"
	original := describePersonalSummaryImages
	t.Cleanup(func() { describePersonalSummaryImages = original })
	imageReads := 0
	describePersonalSummaryImages = func(_ context.Context, _ *config.Config, gotTenant, gotChannel string, photos []zaloimage.PersonalPhoto) []string {
		if gotTenant != tenantID || gotChannel != channelID || len(photos) != 1 || photos[0].URL != photoURL {
			t.Fatalf("image read = %q/%q, %v", gotTenant, gotChannel, photos)
		}
		imageReads++
		return []string{orderDescription}
	}

	start := time.Now().Add(-4 * time.Hour).Truncate(time.Second)
	for _, tc := range []struct {
		name       string
		message    channels.SyncedMessage
		evidence   string
		result     SummaryResult
		wantStatus string
	}{
		{
			name:     "promotion question",
			message:  channels.SyncedMessage{Content: promotionQuestion, ContentType: "text"},
			evidence: promotionQuestion,
			result: SummaryResult{Summary: "Khách hỏi khuyến mãi cho một áo và một quần. Chưa có phản hồi trong phiên.",
				Intents: []string{"hỏi khuyến mãi"}, Outcome: "unanswered"},
			wantStatus: "summarized",
		},
		{
			name: "order image without a caption",
			message: channels.SyncedMessage{ContentType: "image",
				Attachments: []channels.Attachment{{Type: "image", URL: photoURL}}},
			evidence: orderDescription,
			result: SummaryResult{Summary: "Khách gửi ảnh trang đặt 4 mũ LS2 OF610, tổng 7.160.000đ.",
				Intents: []string{"đặt hàng"}, Products: []string{"LS2 OF610"}, Outcome: "order_intent"},
			wantStatus: "summarized",
		},
		{
			name:     "order confirmation",
			message:  channels.SyncedMessage{Content: "Chốt đơn DH-42 nhé em", ContentType: "text"},
			evidence: "Chốt đơn DH-42 nhé em",
			result: SummaryResult{Summary: "Khách xác nhận muốn chốt đơn DH-42.",
				Intents: []string{"xác nhận đơn"}, Outcome: "order_intent"},
			wantStatus: "summarized",
		},
		{
			name:       "social greeting",
			message:    channels.SyncedMessage{Content: "Chào em", ContentType: "text"},
			evidence:   "Chào em",
			result:     SummaryResult{Summary: "Khách chào.", NoInsight: true},
			wantStatus: "skipped",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			userID := "user-" + pkg.NewUUID()[:8]
			tc.message.ExternalID = pkg.NewUUID()
			tc.message.SenderType = "customer"
			tc.message.SentAt = start
			ingest := engine.NewIngestService()
			if _, err := ingest.IngestConversationBatch(tenantID, channelID, channels.SyncedConversation{
				ExternalID: PersonalConversationExternalID("user", userID), ExternalUserID: userID, LastMessageAt: start,
			}, []channels.SyncedMessage{tc.message}); err != nil {
				t.Fatal(err)
			}
			if err := touchPersonalSession(ctx, PersonalTurn{TenantID: tenantID, ChannelID: channelID,
				Source: models.ChatSessionSourceInternbot, ThreadType: "user", ThreadID: userID, AgentType: "public", At: start}); err != nil {
				t.Fatal(err)
			}
			var sess models.ChatSession
			if err := db.DB.Where("tenant_id = ? AND subject_id = ?", tenantID, userID).First(&sess).Error; err != nil {
				t.Fatal(err)
			}
			calls := 0
			svc := &Service{cfg: &config.Config{},
				summarize: func(_ context.Context, _, prompt, input string) (ai.AIResponse, string, string, error) {
					calls++
					if !strings.Contains(input, tc.evidence) || !strings.Contains(prompt, "no_insight") {
						t.Fatalf("summary model did not receive short-session evidence or instructions: %q", input)
					}
					if strings.Contains(input, photoURL) {
						t.Fatal("summary model received the raw image URL")
					}
					output, err := json.Marshal(tc.result)
					return ai.AIResponse{Content: string(output)}, "openai", "test-model", err
				},
			}
			if err := svc.SummarizeSession(ctx, sess.ID); err != nil {
				t.Fatal(err)
			}
			if err := db.DB.First(&sess, "id = ?", sess.ID).Error; err != nil {
				t.Fatal(err)
			}
			if calls != 1 || sess.Status != tc.wantStatus {
				t.Fatalf("summary calls = %d, status = %q, want 1/%s", calls, sess.Status, tc.wantStatus)
			}
			if tc.wantStatus == "summarized" {
				if sess.Summary != tc.result.Summary || sess.Outcome != tc.result.Outcome {
					t.Fatalf("published summary = %q, outcome = %q", sess.Summary, sess.Outcome)
				}
			} else if sess.Summary != "" || sess.SummarizedAt != nil {
				t.Fatalf("skipped session published a summary: %+v", sess)
			}
		})
	}
	if imageReads != 1 {
		t.Fatalf("image reads = %d, want 1", imageReads)
	}
}
