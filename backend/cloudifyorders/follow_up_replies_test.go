package cloudifyorders

import (
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestFollowUpReplyStatus(t *testing.T) {
	for _, tc := range []struct {
		text, want string
	}{
		{"Dạ em đã nhận đủ hàng rồi ạ", FollowUpReplyReceived},
		{"Nhận rồi nhưng đang thiếu 2 món", FollowUpReplyShortage},
		{"Bên anh chưa nhận được hàng", FollowUpReplyNotReceived},
		{"Để anh kiểm tra lại nhé", ""},
	} {
		if got := FollowUpReplyStatus(tc.text); got != tc.want {
			t.Errorf("FollowUpReplyStatus(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}

func TestFollowUpOrderCodeMatchDoesNotUsePrefixes(t *testing.T) {
	if !followUpMentionsOrderCode("Đã nhận đủ DHWS606343 rồi ạ", "DHWS606343") {
		t.Fatal("exact order code was not matched")
	}
	if followUpMentionsOrderCode("Đã nhận đủ DHWS6063430 rồi ạ", "DHWS606343") {
		t.Fatal("short order code matched a different order")
	}
}

func TestCampaignFollowUpReplyRequiresExactAnchorAndKeepsFirstAnswer(t *testing.T) {
	database := testDatabase(t)
	if err := database.AutoMigrate(&models.CampaignFollowUpDelivery{}); err != nil {
		t.Fatal(err)
	}
	delivered := time.Now().Add(-time.Hour).UTC()
	rows := []models.CampaignFollowUpDelivery{
		{ID: "quoted", TenantID: "tenant", CampaignID: "campaign", EventID: "event-1", Trigger: KindDeliveryCompleted,
			OrderCode: "DHWS606343", CustomerMA: "S084", GroupID: "group", ChannelID: "channel", ZaloGroupID: "zalo-group",
			DueAt: delivered, Status: "sent", DeliveredAt: &delivered, OutboundMessageID: "outbound", MessageText: "Anh/chị đã nhận đủ hàng DHWS606343 chưa ạ?"},
		{ID: "other", TenantID: "tenant", CampaignID: "campaign", EventID: "event-2", Trigger: KindDeliveryCompleted,
			OrderCode: "DHWS6063430", CustomerMA: "S084", GroupID: "group", ChannelID: "channel", ZaloGroupID: "zalo-group",
			DueAt: delivered, Status: "sent", DeliveredAt: &delivered, OutboundMessageID: "other-outbound", MessageText: "Anh/chị đã nhận đủ hàng DHWS6063430 chưa ạ?"},
	}
	if err := database.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	base := FollowUpReply{TenantID: "tenant", ChannelID: "channel", GroupID: "group", ZaloGroupID: "zalo-group",
		SenderID: "customer", MessageID: "reply", Text: "Đã nhận đủ DHWS606343 rồi", SentAt: delivered.Add(time.Hour)}
	var persisted []models.CampaignFollowUpDelivery
	if err := database.Find(&persisted).Error; err != nil || len(persisted) != len(rows) {
		t.Fatalf("persisted fixtures = %+v, %v", persisted, err)
	}
	match, status, err := FindCampaignFollowUpReply(t.Context(), database, base)
	if err != nil || match == nil || match.ID != "quoted" || status != FollowUpReplyReceived {
		t.Fatalf("explicit match = %+v, %q, %v", match, status, err)
	}
	base.Text, base.QuoteMessageID = "Dạ nhận đủ rồi", "outbound"
	match, status, err = FindCampaignFollowUpReply(t.Context(), database, base)
	if err != nil || match == nil || match.ID != "quoted" || status != FollowUpReplyReceived {
		t.Fatalf("quote match = %+v, %q, %v", match, status, err)
	}
	base.QuoteMessageID, base.QuoteText = "personal-outbound", rows[0].MessageText
	match, status, err = FindCampaignFollowUpReply(t.Context(), database, base)
	if err != nil || match == nil || match.ID != "quoted" || status != FollowUpReplyReceived {
		t.Fatalf("personal quote match = %+v, %q, %v", match, status, err)
	}
	base.QuoteMessageID, base.QuoteText = "unrelated-outbound", "Một tin nhắn khác"
	base.Text = "Đã nhận đủ DHWS606343 rồi"
	match, status, err = FindCampaignFollowUpReply(t.Context(), database, base)
	if err != nil || match != nil {
		t.Fatalf("unmatched quote redirected to an order code: %+v, %q, %v", match, status, err)
	}
	base.QuoteMessageID, base.QuoteText = "outbound", ""
	match, status, err = FindCampaignFollowUpReply(t.Context(), database, base)
	if err != nil || match == nil {
		t.Fatalf("explicit quote: %+v, %q, %v", match, status, err)
	}
	stored, err := SaveCampaignFollowUpReply(t.Context(), database, *match, status, base)
	if err != nil || !stored {
		t.Fatalf("save reply = %v, %v", stored, err)
	}
	second := base
	second.MessageID, second.Text = "second-reply", "Chưa nhận được hàng DHWS6063430"
	if got, _, err := FindCampaignFollowUpReply(t.Context(), database, second); err != nil || got != nil {
		t.Fatalf("closed quote redirected to the other order: %+v, %v", got, err)
	}
	second.QuoteMessageID, second.QuoteText = "personal-outbound", rows[0].MessageText
	if got, _, err := FindCampaignFollowUpReply(t.Context(), database, second); err != nil || got != nil {
		t.Fatalf("closed body quote redirected to the other order: %+v, %v", got, err)
	}
	stored, err = SaveCampaignFollowUpReply(t.Context(), database, *match, FollowUpReplyNotReceived, second)
	if err != nil || stored {
		t.Fatalf("second reply replaced first = %v, %v", stored, err)
	}
	var saved models.CampaignFollowUpDelivery
	if err := database.First(&saved, "id = ?", match.ID).Error; err != nil {
		t.Fatal(err)
	}
	if saved.ReplyStatus != FollowUpReplyReceived || saved.ReplyMessageID != base.MessageID {
		t.Fatalf("saved reply = %+v", saved)
	}
}
