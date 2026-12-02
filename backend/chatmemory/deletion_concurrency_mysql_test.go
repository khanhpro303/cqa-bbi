package chatmemory

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

func TestProfileDeletionFencesInFlightSummaryMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	now := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	tenantID, channelID, profileID, sessionID := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	insert := func(row any) {
		t.Helper()
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	insert(&models.Tenant{ID: tenantID, Name: "Test deletion fence", Slug: tenantID, Settings: "{}"})
	insert(&models.Channel{ID: channelID, TenantID: tenantID, Name: "OA", ChannelType: "zalo_oa",
		Metadata: "{}", CredentialsEncrypted: []byte("fixture")})
	insert(&models.ChatCustomerProfile{ID: profileID, TenantID: tenantID, ChannelID: channelID, SubjectType: "user",
		SubjectID: "customer", Profile: `{"service_notes":"deleted detail"}`, Card: "deleted card"})
	turn := Turn{TenantID: tenantID, ChannelID: channelID, SessionID: sessionID, ZaloUserID: "customer", AgentType: "public"}
	for i, content := range []string{"question one", "question two"} {
		if err := record(ctx, turn, recordedMessage{
			ExternalID: pkg.NewUUID(), SenderType: "customer", Content: content, ContentType: "text",
			SentAt: now.Add(time.Duration(i) * time.Minute),
		}, true); err != nil {
			t.Fatal(err)
		}
	}

	calls := 0
	svc := &Service{summarize: func(ctx context.Context, _, _, input string) (ai.AIResponse, string, string, error) {
		calls++
		if calls == 1 {
			if !strings.Contains(input, "deleted detail") {
				t.Fatalf("first summary did not read the original profile: %s", input)
			}
			if err := DeleteProfile(ctx, tenantID, profileID); err != nil {
				return ai.AIResponse{}, "", "", err
			}
			return ai.AIResponse{Content: `{"summary":"stale result","profile":{"service_notes":"deleted detail"},"card":"deleted card"}`}, "openai", "fixture", nil
		}
		if strings.Contains(input, "deleted detail") {
			t.Fatalf("retry received the deleted profile: %s", input)
		}
		return ai.AIResponse{Content: `{"summary":"fresh result","profile":{"service_notes":"fresh detail"},"card":"fresh card"}`}, "openai", "fixture", nil
	}}
	if err := svc.SummarizeSession(ctx, sessionID); err != nil {
		t.Fatal(err)
	}
	var profile models.ChatCustomerProfile
	if err := db.DB.First(&profile, "tenant_id = ?", tenantID).Error; !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("profile resurrected during in-flight summary: %+v, err=%v", profile, err)
	}
	var session models.ChatSession
	if err := db.DB.First(&session, "id = ?", sessionID).Error; err != nil {
		t.Fatal(err)
	}
	if session.Summary != "" || session.Status != "open" {
		t.Fatalf("stale summary published: %+v", session)
	}
	if err := svc.SummarizeSession(ctx, sessionID); err != nil {
		t.Fatal(err)
	}
	if err := db.DB.First(&profile, "tenant_id = ?", tenantID).Error; err != nil {
		t.Fatal(err)
	}
	if calls != 2 || profile.ID == profileID || profile.Card != "fresh card" {
		t.Fatalf("expected a fresh profile after retry, calls=%d, profile=%+v", calls, profile)
	}
}
