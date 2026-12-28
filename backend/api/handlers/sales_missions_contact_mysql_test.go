package handlers

import (
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/salesmissions"
)

// The person in charge of a sales mission may be known to a personal Zalo
// account only through a link to their OA whitelist record.
func TestLinkedManagerAnswersSalesQuestionMySQL(t *testing.T) {
	tenant, _, _ := setupSePayMySQL(t)
	ctx := t.Context()
	insert := func(row any) {
		t.Helper()
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, model := range []any{&models.SalesMissionQuestion{}, &models.PersonalZaloIdentityLink{}, &models.ZaloWhitelist{}, &models.Channel{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(model)
		}
	})
	personal := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, Name: "Bot", ChannelType: "personal_zalo_import", ExternalID: "710001",
		IsActive: true, CredentialsEncrypted: []byte("fixture"), Metadata: "{}"}
	oa := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, Name: "OA", ChannelType: "zalo_oa", ExternalID: "810001",
		IsActive: true, CredentialsEncrypted: []byte("fixture"), Metadata: "{}"}
	insert(&personal)
	insert(&oa)
	manager, peer, now := pkg.NewUUID(), "710002", time.Now()
	record := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: oa.ID, UserID: manager, ZaloUserID: "810002", Status: "active"}
	insert(&record)
	insert(&models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: personal.ID, AccountExternalID: personal.ExternalID,
		Kind: personalZaloStaffIdentity, TargetID: record.ID, SenderID: &peer, VerifiedAt: &now, ExpiresAt: now.Add(time.Hour)})
	for _, code := range []string{"NVAAAA", "NVBBBB"} {
		insert(&models.SalesMissionQuestion{ID: pkg.NewUUID(), TenantID: tenant, MissionID: pkg.NewUUID(), Code: code, OwnerUserID: manager,
			Status: salesmissions.QuestionPending, AskedAt: now, ExpiresAt: now.Add(time.Hour)})
	}
	req := personalZaloChatbotRequest{TenantID: tenant, ChannelID: personal.ID, AccountExternalID: personal.ExternalID,
		ThreadType: personalZaloThreadUser, ThreadID: peer, SenderID: peer, Text: "đồng ý"}
	identity, err := resolvePersonalZaloERPIdentity(ctx, personal, req)
	if err != nil {
		t.Fatal(err)
	}
	reply := personalZaloSalesManagerReply(ctx, req, identity)
	if !reply.Handled || !strings.Contains(reply.Ack, "NVAAAA") || !strings.Contains(reply.Ack, "NVBBBB") {
		t.Fatalf("linked manager was not recognised: %+v (identity %+v)", reply, identity)
	}
	// "Ok" in front of the code of a note draft that waits is about the draft.
	if err := db.DB.AutoMigrate(&models.DriveNoteDraft{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Where("tenant_id = ?", tenant).Delete(&models.DriveNoteDraft{}) })
	none := models.KnowledgeTagList{}
	draft := models.DriveNoteDraft{ID: pkg.NewUUID(), TenantID: tenant, UserID: manager, Status: models.NoteDraft, Code: "4821",
		TagsBefore: none, Tags: none, Done: none, Skipped: none, ExpiresAt: now.Add(time.Hour), CreatedAt: now, UpdatedAt: now}
	insert(&draft)
	identity.SecondBrain = &engine.SecondBrainGrant{UserID: manager}
	for text, answers := range map[string]bool{"Ok lưu 4821": false, "ok lưu 4821\nkhoan đã": false, "Ok lưu 9999": true, "đồng ý": true} {
		if req.Text = text; personalZaloSalesManagerReply(ctx, req, identity).Handled != answers {
			t.Errorf("%q answers the sales question: %v", text, !answers)
		}
	}
	identity.StaffUserID = ""
	if personalZaloSalesManagerReply(ctx, req, identity).Handled {
		t.Fatal("staff without a CQA user answered a question")
	}
}
