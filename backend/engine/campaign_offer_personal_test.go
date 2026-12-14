package engine

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/recommend/offerdata"
)

func TestCampaignOfferPersonalTexts(t *testing.T) {
	product := campaignOfferProductLabel(offerdata.SalesOfferProduct{SKU: "FF800", Line: "Mũ fullface"}, "FF800")
	if product != "FF800 · Mũ fullface" {
		t.Fatalf("label = %q", product)
	}
	customer := campaignOfferCustomer{Code: "S062", Name: "Minh Phát"}
	group := models.CRMGroup{Name: "BBI - Minh Phát"}
	draft := campaignOfferDraftText("", product, customer, group, "Chào Minh Phát,\nMẫu mới {phan_hoi}", 2)
	for _, want := range []string{"BẢN NHÁP CHÀO HÀNG · FF800 · Mũ fullface · KH S062", `nhóm "BBI - Minh Phát"`, "Kèm 2 ảnh", "Chào Minh Phát,\nMẫu mới {phan_hoi}"} {
		if !strings.Contains(draft, want) {
			t.Fatalf("draft lacks %q:\n%s", want, draft)
		}
	}
	if noImages := campaignOfferDraftText("", product, customer, group, "Nội dung", 0); strings.Contains(noImages, "ảnh sản phẩm") {
		t.Fatalf("image line shown without images:\n%s", noImages)
	}
	captions := campaignOfferImageCaptions("", product, 2)
	if len(captions) != 2 || captions[1] != "Ảnh sản phẩm FF800 · Mũ fullface (2/2)" {
		t.Fatalf("captions = %q", captions)
	}
	a := campaignOfferDeliveryID("t", "c", "FF800", "s062", 0)
	if len(a) != 64 || a != campaignOfferDeliveryID("t", "c", "FF800", "S062", 0) || a == campaignOfferDeliveryID("t", "c", "FF800", "S062", 1) {
		t.Fatal("delivery ids must be stable per customer and differ per step")
	}
}

func TestCampaignOfferPromptIsEditable(t *testing.T) {
	p, ok := LookupTaskPrompt(PromptCRMCampaignOffer)
	if !ok || p.Group != "crm" || p.Kind != "" || campaignOfferAITask != PromptCRMCampaignOffer {
		t.Fatalf("offer prompt = %+v, %t", p, ok)
	}
	system := BuildTaskPrompt("", PromptCRMCampaignOffer, nil)
	if !strings.Contains(system, "tối đa 900 ký tự") || !strings.Contains(system, "la_tin_nhac_lai") {
		t.Fatalf("system prompt lacks the fixed contract:\n%s", system)
	}
}

func TestCampaignOfferPersonalDeliveryMySQL(t *testing.T) {
	connectCampaignOfferTestDatabase(t)
	ctx := t.Context()
	tenant := models.Tenant{ID: uuid.NewString(), Slug: uuid.NewString(), Name: "Chào hàng Zalo cá nhân", Settings: `{}`}
	channel := models.Channel{ID: uuid.NewString(), TenantID: tenant.ID, ChannelType: personalZaloChannelType, Name: "Zalo cá nhân",
		ExternalID: "1122334455", Metadata: `{}`, CredentialsEncrypted: []byte{}}
	group := models.CRMGroup{ID: uuid.NewString(), TenantID: tenant.ID, ChannelID: channel.ID, Name: "Shop A", ZaloGroupID: "4455667788", CustomerCode: "S084"}
	campaign := models.Campaign{ID: uuid.NewString(), TenantID: tenant.ID, Name: "Chào hàng", Status: "active", ChannelID: channel.ID,
		UpdatedAt: time.Now().Truncate(time.Millisecond)}
	seg := models.CampaignSegment{ID: uuid.NewString(), CampaignID: campaign.ID, GroupID: group.ID, ScheduleKind: "once"}
	for _, row := range []any{&tenant, &channel, &group, &campaign, &seg} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		db.DB.Where("campaign_id = ?", campaign.ID).Delete(&models.CampaignOfferDelivery{})
		db.DB.Delete(&seg)
		db.DB.Delete(&campaign)
		db.DB.Unscoped().Delete(&group)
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
	b := campaignBroadcast{campaign: &campaign, channel: &channel, tenantID: tenant.ID}
	send := func(step int) (bool, int, error) {
		notice := CampaignOfferNotice{TenantID: tenant.ID, ChannelID: channel.ID, GroupID: group.ID, ZaloGroupID: group.ZaloGroupID,
			CustomerCode: "S084", Text: "Chào Shop A", DraftText: "[Internbot] Chào Shop A", Images: []string{"x"},
			DeliveryID: campaignOfferDeliveryID(tenant.ID, campaign.ID, "NEW-SKU", "S084", step)}
		return b.sendOfferPersonal(ctx, group, seg, notice, "NEW-SKU", step)
	}
	// The Chatbot group is not ready: nothing is reserved, so a later run retries.
	result.Status = CampaignDebtSkipped
	if ok, _, err := send(0); ok || err == nil || err.Error() != "offer_personal_target_unavailable" {
		t.Fatalf("skipped = %t, %v", ok, err)
	}
	result.Status = CampaignDebtSent
	if ok, images, err := send(0); !ok || images != 1 || err != nil {
		t.Fatalf("first = %t, %d, %v", ok, images, err)
	}
	if ok, _, err := send(0); ok || err != nil || len(sent) != 2 {
		t.Fatalf("duplicate = %t, %v, sends %d", ok, err, len(sent))
	}
	// An uncertain send keeps its reservation and is never sent twice.
	result.Status = CampaignDebtUnknown
	if ok, _, err := send(1); ok || err == nil || err.Error() != "offer_zalo_outcome_unknown" {
		t.Fatalf("uncertain = %t, %v", ok, err)
	}
	result.Status = CampaignDebtSent
	if ok, _, err := send(1); ok || err != nil || len(sent) != 3 {
		t.Fatalf("retry after unknown = %t, %v, sends %d", ok, err, len(sent))
	}
	// A failed send is released and can be sent again.
	result.Status = CampaignDebtFailed
	if ok, _, err := send(2); ok || err == nil {
		t.Fatalf("failed = %t, %v", ok, err)
	}
	result.Status = CampaignDebtSent
	if ok, _, err := send(2); !ok || err != nil {
		t.Fatalf("retry after failure = %t, %v", ok, err)
	}
	// A paused campaign stops the run before any send.
	calls := len(sent)
	if err := db.DB.Model(&campaign).Update("status", "paused").Error; err != nil {
		t.Fatal(err)
	}
	campaign.Status = "active" // Keep the sender's stale snapshot.
	if ok, _, err := send(3); ok || err != errOfferDestinationChanged || len(sent) != calls {
		t.Fatalf("paused campaign = %t, %v", ok, err)
	}
	run := models.CampaignRun{StartedAt: time.Now()}
	campaign.Offer = &models.CampaignOfferConfig{SKU: "NEW-SKU"}
	b.fireOffer(ctx, models.CRMGroup{ID: group.ID, TenantID: tenant.ID, ZaloGroupID: group.ZaloGroupID}, seg, &run)
	if run.ErrorMessage != "offer_group_unavailable" {
		t.Fatalf("personal offer to a group of no channel = %+v", run)
	}
}
