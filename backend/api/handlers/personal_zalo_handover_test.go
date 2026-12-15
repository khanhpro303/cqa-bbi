package handlers

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

func TestPersonalZaloHandoverRequest(t *testing.T) {
	for _, text := range []string{"Nhân viên!", "Bot ơi, cho mình gặp nhân viên", "chuyển tiếp cho nhân viên", "Cho tôi nói chuyện với nhân viên"} {
		if !personalZaloHandoverRequested(text) {
			t.Errorf("expected handover for %q", text)
		}
	}
	for _, text := range []string{"Mũ cho nhân viên", "gọi bot kiểm tra đơn của nhân viên", "nhân viên kho làm đến mấy giờ"} {
		if personalZaloHandoverRequested(text) {
			t.Errorf("unexpected handover for %q", text)
		}
	}
}

func TestPreparePersonalZaloExistingHandoverUsesConversationScope(t *testing.T) {
	original := preparePersonalZaloHandoverWork
	t.Cleanup(func() { preparePersonalZaloHandoverWork = original })

	now := time.Now()
	var gotScope engine.ZaloHandoverScope
	var gotText, gotHistory string
	var gotOpen bool
	preparePersonalZaloHandoverWork = func(_ context.Context, scope engine.ZaloHandoverScope, text, history, _ string, open bool) engine.ZaloHandoverWork {
		gotScope, gotText, gotHistory, gotOpen = scope, text, history, open
		return engine.ZaloHandoverWork{Matched: true, NeedsAlert: true, Ref: "work-1"}
	}

	channel := models.Channel{ID: "channel-1", TenantID: "tenant-1"}
	req := personalZaloChatbotRequest{
		TenantID: "tenant-1", ChannelID: channel.ID, ThreadType: personalZaloThreadUser, ThreadID: "123",
		SenderID: "123", MessageID: "turn-2", SentAt: now, Text: "Kích thước 64,55,51 ạ",
		RecentMessages: []personalZaloRecentMessage{{MessageID: "turn-1", SenderID: "123", SenderName: "Khách",
			Text: "Em đóng thành một kiện to rồi", SentAt: now.Add(-time.Minute)}},
	}
	work := preparePersonalZaloExistingHandover(t.Context(), channel, req)

	if !work.Matched || work.Ref != "work-1" || gotOpen {
		t.Fatalf("work = %+v, open = %v; want matched existing work without opening another", work, gotOpen)
	}
	if gotScope.TenantID != req.TenantID || gotScope.ChannelID != channel.ID || gotScope.ThreadType != req.ThreadType ||
		gotScope.ThreadID != req.ThreadID || gotScope.SenderID != req.SenderID || gotScope.TurnID != req.MessageID || gotScope.Route != "normal" {
		t.Fatalf("scope = %+v", gotScope)
	}
	if gotText != req.Text || !strings.Contains(gotHistory, "Em đóng thành một kiện to rồi") {
		t.Fatalf("text = %q, history = %q", gotText, gotHistory)
	}
}

func TestSendPersonalZaloPreparedHandoverKeepsDuplicateQuiet(t *testing.T) {
	reply := sendPersonalZaloHandoverWork(t.Context(), nil, models.Channel{}, personalZaloChatbotRequest{}, "", "",
		&engine.ZaloHandoverWork{Matched: true, NeedsAlert: false, Confirmed: true}, models.CustomerCase{}, false)
	if reply != "" {
		t.Fatalf("duplicate work reply = %q; want quiet", reply)
	}
}

func TestPersonalZaloPreparedHandoverCanReplyWithoutAnotherAlert(t *testing.T) {
	req := personalZaloChatbotRequest{Text: "Bên mình kiểm tra tới đâu rồi ạ?"}
	work := engine.ZaloHandoverWork{Matched: true, Confirmed: true, CustomerReply: "Dạ, em ghi nhận chị đang chờ kho xác nhận ạ."}
	if reply := sendPersonalZaloPreparedHandover(t.Context(), nil, models.Channel{}, req, work, models.CustomerCase{}); reply != work.CustomerReply {
		t.Fatalf("reply without another staff alert = %q", reply)
	}
	work.NeedsAlert, work.CustomerReply = true, ""
	if reply := sendPersonalZaloPreparedHandover(t.Context(), nil, models.Channel{Metadata: "{}"}, req, work, models.CustomerCase{}); reply != "" {
		t.Fatalf("staff-only update produced a customer reply: %q", reply)
	}
}

func TestPersonalZaloMayMatchExistingWorkForQuietAssistantGroupTurn(t *testing.T) {
	originalRedis := db.RedisClient
	db.RedisClient = nil
	t.Cleanup(func() { db.RedisClient = originalRedis })

	req := personalZaloChatbotRequest{ThreadType: personalZaloThreadGroup, ThreadID: "100", SenderID: "200", Text: "Và 1 đôi Snow Man 2XL lỗi trả hãng ạ"}
	session := personalZaloSessionConfig{GroupAssistantMode: true}
	if !personalZaloMayMatchExistingWork(t.Context(), session, req, false, false, false) {
		t.Fatal("an approved assistant group must try linking a substantive quiet follow-up")
	}
	session.GroupAssistantMode = false
	if personalZaloMayMatchExistingWork(t.Context(), session, req, false, false, false) {
		t.Fatal("an unaddressed group without assistant mode must stay quiet without matching work")
	}
}

func TestPersonalZaloPreparedHandoverFailureIsContextualButComplaintKeepsSentinel(t *testing.T) {
	channel := models.Channel{Metadata: `{}`}
	req := personalZaloChatbotRequest{Text: "Kích thước 64,55,51 ạ"}
	work := engine.ZaloHandoverWork{
		Context: engine.ZaloHandoverContext{Topic: "kích thước kiện hàng"}, Matched: true, NeedsAlert: true,
		CustomerReply: "Dạ em ghi nhận kích thước kiện hàng ạ.",
	}
	reply := sendPersonalZaloPreparedHandover(t.Context(), nil, channel, req, work, models.CustomerCase{})
	if !strings.Contains(reply, "chưa xác nhận chuyển được yêu cầu về kích thước kiện hàng") {
		t.Fatalf("prepared failure reply = %q", reply)
	}
	complaintReply := sendPersonalZaloComplaintHandover(t.Context(), nil, channel, req, "", "")
	if complaintReply != personalZaloHandoverUnavailable {
		t.Fatalf("complaint failure reply = %q; want exact delivery sentinel", complaintReply)
	}
}

func TestPersonalZaloChatbotMetadataValidation(t *testing.T) {
	for _, settings := range []map[string]any{
		{"session_timeout_minutes": 5.5},
		{"session_timeout_minutes": float64(1441)},
		{"personal_zalo_group_reply_enabled": "true"},
		{"complaint_cases": "true"},
		{"complaint_resolved_days": float64(0)},
		{"session_keyword": "Xin chào; Gọi bot", "session_end_keyword": "GỌI BOT"},
		{"handover_alert_group_id": "group", "personal_zalo_handover_staff_id": "staff"},
		{"handover_alert_group_id": "group", "personal_zalo_handover_group_id": "123"},
		{"personal_zalo_handover_staff_id": "staff", "personal_zalo_handover_group_id": "123"},
		{"personal_zalo_handover_group_id": true},
	} {
		if err := validatePersonalZaloChatbotMetadata(t.Context(), models.Channel{TenantID: "tenant"}, settings); err == nil {
			t.Errorf("accepted invalid settings: %#v", settings)
		}
	}
	if err := validatePersonalZaloChatbotMetadata(t.Context(), models.Channel{TenantID: "tenant"}, map[string]any{
		"sync_scope": "direct", "group_bot_names": "Bull;bot",
		"session_keyword": "Xin chào;Gọi bot", "session_end_keyword": "Tạm biệt",
		"session_timeout_minutes": float64(5), "personal_zalo_group_reply_enabled": false, "complaint_cases": true,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestPersonalZaloHandoverDestinationsMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.ZaloWhitelist{}, &models.ZaloCustomer{}, &models.CRMGroup{}, &models.CRMGroupCustomerCode{}, &models.CRMGroupCustomer{}, &models.CRMGroupOwner{}, &models.Conversation{}); err != nil {
		t.Fatal(err)
	}
	createFacebookOAuthTenant(t, database, "source")
	createFacebookOAuthTenant(t, database, "different")
	oa := models.Channel{ID: "oa", TenantID: "source", Name: "OA", ChannelType: "zalo_oa",
		IsActive: true, CredentialsEncrypted: []byte("fixture"), Metadata: "{}"}
	if err := database.Create(&oa).Error; err != nil {
		t.Fatal(err)
	}
	groups := []models.CRMGroup{
		{ID: "staff-group", TenantID: "source", ChannelID: oa.ID, ZaloGroupID: "123", Name: "Staff"},
		{ID: "customer-group", TenantID: "source", ChannelID: oa.ID, ZaloGroupID: "456", Name: "Customer"},
	}
	if err := database.Create(&groups).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Create(&models.CRMGroupCustomerCode{ID: "link", TenantID: "source", GroupID: "customer-group", CustomerCode: "KH-1"}).Error; err != nil {
		t.Fatal(err)
	}
	staff := models.ZaloWhitelist{ID: "staff", TenantID: "source", ChannelID: oa.ID, ZaloUserID: "789", Name: "Staff", Status: "active"}
	if err := database.Create(&staff).Error; err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	target, err := resolvePersonalZaloHandoverDestination(ctx, "source", "staff-group", "")
	if err != nil || !target.isGroup || target.id != "123" || target.channel.ID != oa.ID {
		t.Fatalf("unexpected group destination: %#v, %v", target, err)
	}
	if err := validatePersonalZaloChatbotMetadata(ctx, models.Channel{TenantID: "source"}, map[string]any{
		"complaint_cases":         true,
		"handover_alert_group_id": "staff-group",
		"complaint_resolved_days": float64(14),
		"complaint_streams": []any{
			map[string]any{"key": "bao_hanh", "name": "Bảo hành", "alert_group_id": "staff-group"},
		},
	}); err != nil {
		t.Fatalf("valid personal complaint settings rejected: %v", err)
	}
	if err := validatePersonalZaloChatbotMetadata(ctx, models.Channel{TenantID: "source"}, map[string]any{
		"complaint_cases": true, "handover_alert_group_id": "staff-group",
		"complaint_streams": []any{map[string]any{"key": "x", "name": "X", "alert_group_id": "customer-group"}},
	}); err == nil {
		t.Fatal("accepted customer group as a personal complaint stream destination")
	}
	target, err = resolvePersonalZaloHandoverDestination(ctx, "source", "", "staff")
	if err != nil || target.isGroup || target.id != "789" || target.channel.ID != oa.ID {
		t.Fatalf("unexpected staff destination: %#v, %v", target, err)
	}
	for _, tc := range []struct{ tenant, group, staff string }{
		{"different", "staff-group", ""}, {"source", "customer-group", ""}, {"different", "", "staff"},
	} {
		if _, err := resolvePersonalZaloHandoverDestination(ctx, tc.tenant, tc.group, tc.staff); err == nil {
			t.Errorf("accepted invalid recipient %#v", tc)
		}
	}
	if err := database.Model(&oa).Update("is_active", false).Error; err != nil {
		t.Fatal(err)
	}
	settings := map[string]any{"complaint_cases": true, customercases.MetaFallbackGroup: groups[0].ID}
	if _, err := normalizeComplaintSettings(ctx, oa, settings); err != nil {
		t.Fatalf("should allow configuring a disabled OA before activation: %v", err)
	}
	if _, err := customercases.ResolveComplaintGroup(ctx, oa, groups[0].ID, "", "", nil); err == nil {
		t.Fatal("inactive OA must not deliver")
	}
	if _, err := normalizeComplaintSettings(ctx, models.Channel{TenantID: oa.TenantID, ChannelType: "personal_zalo_import"}, settings); err == nil {
		t.Fatal("another channel must not select a disabled OA")
	}
	if err := database.Model(&oa).Update("is_active", true).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Delete(&groups[0]).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := resolvePersonalZaloHandoverDestination(ctx, "source", "staff-group", ""); err == nil {
		t.Fatal("accepted archived group")
	}
	if err := database.Model(&oa).Update("is_active", false).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := resolvePersonalZaloHandoverDestination(ctx, "source", "", "staff"); err == nil {
		t.Fatal("accepted staff on disabled OA")
	}
}
