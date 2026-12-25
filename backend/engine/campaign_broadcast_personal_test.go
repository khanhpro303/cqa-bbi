package engine

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestCampaignBroadcastPersonalTexts(t *testing.T) {
	campaign := &models.Campaign{Name: "Khuyến mãi tháng 12"}
	group := models.CRMGroup{Name: "BBI - Minh Phát"}
	draft := campaignBroadcastDraftText("", campaign, group, "S062", "Nội dung {x}", 2)
	for _, want := range []string{"BẢN NHÁP CHIẾN DỊCH · Khuyến mãi tháng 12 · KH S062", `nhóm "BBI - Minh Phát"`, "Kèm 2 ảnh", "Nội dung {x}"} {
		if !strings.Contains(draft, want) {
			t.Fatalf("draft lacks %q:\n%s", want, draft)
		}
	}
	if noImages := campaignBroadcastDraftText("", campaign, group, "S062", "Nội dung", 0); strings.Contains(noImages, "Kèm") {
		t.Fatalf("image line shown without images:\n%s", noImages)
	}
	if captions := campaignBroadcastImageCaptions("", campaign.Name, 2); len(captions) != 2 || captions[1] != "Khuyến mãi tháng 12 (2/2)" {
		t.Fatalf("captions = %q", captions)
	}
	if debt := CampaignDebtDraftText("", "S062", "Công nợ"); debt != "[Internbot] BẢN NHÁP NHẮC CÔNG NỢ · KH S062\nCông nợ" {
		t.Fatalf("debt draft = %q", debt)
	}
	if draft := AssistantMessageDraftText("", "S062 - Minh Phát", "Lan Anh", "Dạ mai em giao ạ."); draft != "[Internbot] BẢN NHÁP TIN GỬI KHÁCH · S062 - Minh Phát\nLan Anh đã duyệt nội dung dưới đây. Nhân viên chuyển vào nhóm Zalo của khách giúp nhé.\n\nDạ mai em giao ạ." {
		t.Fatalf("assistant draft = %q", draft)
	}
	for _, key := range []string{PromptCRMCampaignBroadcastDraft, PromptCRMCampaignBroadcastImageCaption, PromptCRMCampaignDebtDraft} {
		if p, ok := LookupTaskPrompt(key); !ok || p.Group != "crm" || p.Kind != TaskKindMessage {
			t.Fatalf("%s is not an editable CRM message template: %+v", key, p)
		}
	}
}

// A plain campaign on a personal Zalo channel goes out through the personal
// Zalo route by the group's mã KH, with the campaign's own text and images,
// once per run.
func TestCampaignBroadcastPersonalDeliveryMySQL(t *testing.T) {
	connectCampaignOfferTestDatabase(t)
	ctx := t.Context()
	tenant := models.Tenant{ID: uuid.NewString(), Slug: uuid.NewString(), Name: "Chiến dịch Zalo cá nhân", Settings: `{}`}
	channel := models.Channel{ID: uuid.NewString(), TenantID: tenant.ID, ChannelType: personalZaloChannelType, Name: "Zalo cá nhân",
		ExternalID: "1122334455", Metadata: `{}`, CredentialsEncrypted: []byte{}}
	group := models.CRMGroup{ID: uuid.NewString(), TenantID: tenant.ID, ChannelID: channel.ID, Name: "Shop A", ZaloGroupID: "4455667788"}
	bare := models.CRMGroup{ID: uuid.NewString(), TenantID: tenant.ID, ChannelID: channel.ID, Name: "Shop B", ZaloGroupID: "5566778899"}
	codes := []models.CRMGroupCustomerCode{
		{ID: uuid.NewString(), TenantID: tenant.ID, GroupID: group.ID, CustomerCode: "S090", CreatedAt: time.Now(), UpdatedAt: time.Now()},
		{ID: uuid.NewString(), TenantID: tenant.ID, GroupID: group.ID, CustomerCode: "S084", IsPrimary: true, CreatedAt: time.Now(), UpdatedAt: time.Now()},
	}
	campaign := models.Campaign{ID: uuid.NewString(), TenantID: tenant.ID, Name: "Tháng 12", Status: "active", ChannelID: channel.ID,
		MessageText: "Chào {tag} shop", MessageLink: "https://bbi.vn", MessageImages: []string{tenant.ID + "/campaigns/a.png"},
		MessageReminderText: "Nhắc lại", UpdatedAt: time.Now().Truncate(time.Millisecond)}
	seg := models.CampaignSegment{ID: uuid.NewString(), CampaignID: campaign.ID, GroupID: group.ID, ScheduleKind: "once"}
	for _, row := range []any{&tenant, &channel, &group, &bare, &codes, &campaign, &seg} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		db.DB.Where("campaign_id = ?", campaign.ID).Delete(&models.CampaignRun{})
		db.DB.Where("group_id IN ?", []string{group.ID, bare.ID}).Delete(&models.CRMGroupCustomerCode{})
		db.DB.Delete(&seg)
		db.DB.Delete(&campaign)
		db.DB.Unscoped().Delete(&group)
		db.DB.Unscoped().Delete(&bare)
		db.DB.Delete(&channel)
		db.DB.Delete(&tenant)
	})
	previous := sendCampaignOfferPersonal
	t.Cleanup(func() { sendCampaignOfferPersonal = previous })
	var sent []CampaignOfferNotice
	result := CampaignOfferPersonalResult{Status: CampaignDebtSent, ImagesSent: 1}
	sendCampaignOfferPersonal = func(_ context.Context, notice CampaignOfferNotice) (CampaignOfferPersonalResult, error) {
		sent = append(sent, notice)
		return result, nil
	}
	b := campaignBroadcast{campaign: &campaign, channel: &channel, tenantID: tenant.ID,
		content: buildBroadcastContent(&campaign), reminderContent: campaign.MessageReminderText}

	run := models.CampaignRun{ID: uuid.NewString(), TenantID: tenant.ID, CampaignID: campaign.ID, SegmentID: seg.ID, StartedAt: time.Now()}
	b.fireBroadcastPersonal(ctx, group, seg, &run)
	if run.Status != "success" || len(sent) != 1 {
		t.Fatalf("first run = %+v, sends %d", run, len(sent))
	}
	first := sent[0]
	if first.CustomerCode != "S084" || first.ZaloGroupID != group.ZaloGroupID || first.Text != "Chào  shop\nhttps://bbi.vn" ||
		len(first.Images) != 1 || len(first.Captions) != 1 || !strings.Contains(first.DraftText, first.Text) || len(first.DeliveryID) != 64 {
		t.Fatalf("notice = %+v", first)
	}
	run.SentCount = 1
	if err := db.DB.Create(&run).Error; err != nil {
		t.Fatal(err)
	}
	// Later runs send the text-only reminder, under a new delivery id.
	next := models.CampaignRun{ID: uuid.NewString(), TenantID: tenant.ID, CampaignID: campaign.ID, SegmentID: seg.ID}
	b.fireBroadcastPersonal(ctx, group, seg, &next)
	if next.Status != "success" || sent[1].Text != "Nhắc lại" || len(sent[1].Images) != 0 || sent[1].DeliveryID == first.DeliveryID {
		t.Fatalf("reminder run = %+v, notice %+v", next, sent[1])
	}
	// A group without mã KH has no personal Zalo destination.
	none := models.CampaignRun{ID: uuid.NewString()}
	b.fireBroadcastPersonal(ctx, bare, seg, &none)
	if none.ErrorMessage != "group_has_no_customer_code" || len(sent) != 2 {
		t.Fatalf("group without code = %+v", none)
	}
	result = CampaignOfferPersonalResult{Status: CampaignDebtSkipped}
	skipped := models.CampaignRun{ID: uuid.NewString()}
	b.fireBroadcastPersonal(ctx, group, seg, &skipped)
	if skipped.Status != "error" || skipped.ErrorMessage != "broadcast_personal_target_unavailable" {
		t.Fatalf("skipped = %+v", skipped)
	}
}
