package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestPersonalZaloInternalWorkRechecksGroupAccessMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.AppSetting{}, &models.ERPEndpoint{}, &models.CRMGroup{}, &models.CRMGroupCustomerCode{},
		&models.CRMGroupCustomer{}, &models.ZaloCustomer{}, &models.ZaloCustomerCode{},
		&models.ZaloWhitelist{}, &models.CRMGroupEmployee{}, &models.CRMGroupZaloMember{}, &models.PersonalZaloIdentityLink{}, &models.PersonalZaloThreadApproval{}, &models.Conversation{}, &models.ChatSession{}); err != nil {
		t.Fatal(err)
	}
	tenant := pkg.NewUUID()
	createFacebookOAuthTenant(t, database, tenant)
	if err := agentswitch.Set(database, tenant, true); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	channel := models.Channel{
		ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: "123",
		Name: "Personal Zalo", CredentialsEncrypted: []byte("test"), IsActive: true, PersonalZaloAutoReplyEnabled: true,
		Metadata: `{"chatbot_mode":"chatbot","sync_scope":"all","personal_zalo_group_reply_enabled":true,"complaint_cases":true}`,
	}
	group := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel.ID, ZaloGroupID: "789", Name: "Khách", CustomerCode: "S001"}
	customer := models.ZaloCustomer{ID: pkg.NewUUID(), TenantID: tenant, ZaloUserID: "oa-user", Name: "Khách", Status: "approved", CustomerCode: "S001"}
	sender := "456"
	verified := now.Add(-time.Minute)
	link := models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel.ID, AccountExternalID: channel.ExternalID,
		Kind: "customer", TargetID: customer.ID, SenderID: &sender, VerifiedAt: &verified, ExpiresAt: now.Add(time.Hour)}
	approval := models.PersonalZaloThreadApproval{ChannelID: channel.ID, AccountExternalID: channel.ExternalID,
		ThreadType: personalZaloThreadGroup, ThreadID: group.ZaloGroupID, DisplayName: group.Name,
		Status: personalZaloApproved, Present: true, FirstSeenAt: now.Add(-time.Hour), DecidedAt: &verified}
	member := models.CRMGroupCustomer{GroupID: group.ID, ZaloCustomerID: customer.ID}
	for _, row := range []any{&channel, &group, &customer, &link, &approval, &member} {
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}

	originalDB := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = originalDB })
	originalTrack := trackPersonalZaloInternalWork
	t.Cleanup(func() { trackPersonalZaloInternalWork = originalTrack })
	writes := 0
	trackPersonalZaloInternalWork = func(_ context.Context, _ engine.InternalWorkTurn) (casework.Result, error) {
		writes++
		return casework.Result{}, nil
	}
	req := personalZaloChatbotRequest{TenantID: tenant, ChannelID: channel.ID, AccountExternalID: channel.ExternalID,
		ThreadType: personalZaloThreadGroup, ThreadID: group.ZaloGroupID, SenderID: sender,
		MessageID: "work-1", Text: "Nhờ nhân viên kiểm tra", SentAt: now}
	if _, err := recordPersonalZaloInternalWork(t.Context(), channel, req, "personal_zalo", "", "", "", personalZaloInternalWorkOptions{}); err != nil || writes != 1 {
		t.Fatalf("authorized work write = %d, error %v", writes, err)
	}
	for _, row := range []any{
		&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: "erp_integration_active", ValuePlain: "true"},
		&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: "ai_agent_erp_token_public", ValuePlain: "test-token"},
		&models.ERPEndpoint{ID: pkg.NewUUID(), TenantID: tenant, GroupID: group.ID, Resource: resourceOrderCreate, IsEnabled: true, ScopeType: "own"},
	} {
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	access, err := engine.ResolveZaloGroupAccess(t.Context(), channel, req.ThreadID, req.SenderID)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := personalZaloGroupIdentity(channel, req, access)
	if err != nil {
		t.Fatal(err)
	}
	bindPersonalGroupHistory(&req, &access)
	action := &models.OrderAction{Kind: "create", AgentType: "public", CustomerCode: "S001"}
	if ok, err := currentPersonalZaloOrderAllowed(t.Context(), req, identity, action, resourceOrderCreate); err != nil || !ok {
		t.Fatalf("authorized order denied: %v", err)
	}
	permissions, err := resolvePersonalZaloIdentityPermissions(t.Context(), req, identity)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	writePersonalZaloGroupReply(c, t.Context(), "key", req, gin.H{"reply": "Summary"}, identity, personalZaloDirectGrant{grantHash: personalZaloPermissionsHash(permissions), agentToken: "test-token", turnID: "order-confirmation"})
	var signed struct {
		Token string `json:"delivery_token"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &signed); err != nil || signed.Token == "" {
		t.Fatalf("missing signed reply %d %v", w.Code, err)
	}
	check := func(want int) {
		t.Helper()
		r := req
		r.DeliveryToken, r.DeliveryPart, r.DeliveryDigest = signed.Token, "text", personalZaloIdentityDigest("Summary")
		response := httptest.NewRecorder()
		g, _ := gin.CreateTestContext(response)
		checkPersonalZaloDelivery(g, t.Context(), "key", channel, r, map[string]models.AppSetting{"erp_integration_active": {ValuePlain: "true"}, "ai_agent_erp_token_public": {ValuePlain: "test-token"}})
		if g.Writer.Status() != want {
			t.Fatalf("delivery=%d want=%d", g.Writer.Status(), want)
		}
	}
	check(http.StatusOK)
	t.Run("only the group's customer reports a payment", func(t *testing.T) {
		redisAddr := os.Getenv("TEST_REDIS_ADDR")
		if redisAddr == "" {
			t.Skip("TEST_REDIS_ADDR not set")
		}
		client := redis.NewClient(&redis.Options{Addr: redisAddr, DB: 7})
		oldRedis := db.RedisClient
		db.RedisClient = client
		t.Cleanup(func() { db.RedisClient = oldRedis; _ = client.Close() })
		if err := database.AutoMigrate(&models.OrderAction{}); err != nil {
			t.Fatal(err)
		}
		settings := map[string]models.AppSetting{"erp_integration_active": {ValuePlain: "true"}, "ai_agent_erp_token_public": {ValuePlain: "test-token"}}
		const text = "đã thanh toán đơn DH9001"
		reply, _, handled := readPersonalZaloOrderReply(t.Context(), &config.Config{}, req, identity, settings, text)
		if !handled || reply == "" {
			t.Fatalf("a member's payment report was not checked: %q %v", reply, handled)
		}
		staffTurn := req
		staffAccess := access
		staffAccess.Staff = true
		staffTurn.groupAccess = &staffAccess
		if reply, _, handled := readPersonalZaloOrderReply(t.Context(), &config.Config{}, staffTurn, identity, settings, text); handled {
			t.Fatalf("staff reported a payment for the group's customer: %q", reply)
		}
	})
	report := customercases.Report{SubjectType: "group", CustomerCode: "S001"}
	if allowed, err := currentPersonalGroupDefectAllowed(t.Context(), "personal_zalo", "", channel, req, identity, report); err != nil || !allowed {
		t.Fatal("valid complaint denied")
	}
	if err := database.Model(&models.ERPEndpoint{}).Where("group_id = ?", group.ID).Update("is_enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	check(http.StatusNoContent)
	if err := database.Model(&models.ERPEndpoint{}).Where("group_id = ?", group.ID).Update("is_enabled", true).Error; err != nil {
		t.Fatal(err)
	}
	// CRM membership is not the group role: whoever is not staff writes as
	// the group's customer.
	if err := database.Delete(&member).Error; err != nil {
		t.Fatal(err)
	}
	check(http.StatusOK)
	if err := database.Create(&member).Error; err != nil {
		t.Fatal(err)
	}
	// A sender who became staff, unassigned to this group, cannot finish
	// the customer turn started before the change.
	staff := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel.ID, ZaloUserID: sender, Name: "NV", Status: "active"}
	if err := database.Create(&staff).Error; err != nil {
		t.Fatal(err)
	}
	check(http.StatusNoContent)
	if ok, err := currentPersonalZaloOrderAllowed(t.Context(), req, identity, action, resourceOrderCreate); err != nil || ok {
		t.Fatalf("sender who became staff allowed to commit the customer order (err=%v)", err)
	}
	req.MessageID = "work-2"
	if _, err := recordPersonalZaloInternalWork(t.Context(), channel, req, "personal_zalo", "", "", "", personalZaloInternalWorkOptions{}); err != nil || writes != 1 {
		t.Fatalf("sender who became staff wrote customer work: writes=%d error=%v", writes, err)
	}
	if err := database.Delete(&staff).Error; err != nil {
		t.Fatal(err)
	}
	// An authorized customer owns both shops. A turn started in one cannot
	// file a complaint or place an order in the other after the AI returns.
	for _, code := range []string{"S001", "S002"} {
		if err := database.Create(&models.ZaloCustomerCode{ID: pkg.NewUUID(), TenantID: tenant, ZaloCustomerID: customer.ID, CustomerCode: code}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.SetGroupCustomerCodes(database, tenant, group.ID, []string{"S002"}, "S002"); err != nil {
		t.Fatal(err)
	}
	// The order scope stays the group's across code changes, so the group's
	// held orders keep their work key and payment flow.
	if latest, err := personalZaloOrderIdentity(t.Context(), channel, req); err != nil || latest.ID != identity.ID || latest.OrderScope != identity.OrderScope {
		t.Fatalf("a code change moved the group's order scope: %+v %v", latest, err)
	}
	report.CustomerCode = "S002"
	action.CustomerCode = "S002"
	if allowed, err := currentPersonalGroupDefectAllowed(t.Context(), "personal_zalo", "", channel, req, identity, report); err != nil || allowed {
		t.Fatalf("old turn inherited the new shop for a defect (err=%v)", err)
	}
	if ok, err := currentPersonalZaloOrderAllowed(t.Context(), req, identity, action, resourceOrderCreate); err != nil || ok {
		t.Fatalf("old turn inherited the new shop for an order (err=%v)", err)
	}
	if err := database.Model(&approval).Update("present", false).Error; err != nil {
		t.Fatal(err)
	}
	req.MessageID = "work-3"
	if _, err := recordPersonalZaloInternalWork(t.Context(), channel, req, "personal_zalo", "", "", "", personalZaloInternalWorkOptions{}); err != nil || writes != 1 {
		t.Fatalf("unapproved group wrote work: writes=%d error=%v", writes, err)
	}
}

func TestPersonalZaloWorkAttachmentsKeepExactTurnMessages(t *testing.T) {
	fileURL := "https://file-stal-01.dlfl.vn/orders/order.pdf"
	req := personalZaloChatbotRequest{
		MessageID:        "anchor",
		ImageAttachments: []personalZaloPhoto{{URL: testPersonalPhotoURL}},
		InternbotTurnMessages: []personalZaloRecentMessage{
			{MessageID: "photo", ImageAttachments: []personalZaloPhoto{{URL: testPersonalPhotoURL}}, SentAt: time.Now().Add(-time.Second)},
			{MessageID: "anchor", SourceAttachments: []models.WorkAttachmentSource{{MessageID: "anchor", Type: "file", URL: fileURL, Name: "order.pdf"}}, SentAt: time.Now()},
		},
	}

	got := personalZaloWorkAttachments(req)
	if len(got) != 2 || got[0].MessageID != "photo" || got[0].Type != "image" ||
		got[1].MessageID != "anchor" || got[1].Type != "file" || got[1].Name != "order.pdf" {
		t.Fatalf("attachments = %#v", got)
	}
}

func TestNormalizePersonalZaloInternbotTurnAcceptsFileOnlyMessage(t *testing.T) {
	now := time.Now()
	attachment := models.WorkAttachmentSource{
		MessageID: "700", Type: "file", URL: "https://file-stal-01.dlfl.vn/orders/order.pdf", Name: "order.pdf",
	}
	req := personalZaloChatbotRequest{
		SupportsTurnCollection: true, TurnCollectionMode: "internbot",
		SenderID: "123", MessageID: "700", SentAt: now, SourceAttachments: []models.WorkAttachmentSource{attachment},
		InternbotTurnMessages: []personalZaloRecentMessage{{
			MessageID: "700", SenderID: "123", SentAt: now, SourceAttachments: []models.WorkAttachmentSource{attachment},
		}},
	}
	if !normalizePersonalZaloInternbotTurn(&req, true) || len(req.InternbotTurnMessages[0].SourceAttachments) != 1 {
		t.Fatalf("file-only collected turn was rejected: %#v", req)
	}

	bad := attachment
	bad.MessageID = "other"
	if _, ok := normalizePersonalZaloWorkAttachments([]models.WorkAttachmentSource{bad}, req.MessageID); ok {
		t.Fatal("attachment bound to another message was accepted")
	}
}

func TestNormalizePersonalZaloInternbotTurnAcceptsVideoOnlyMessage(t *testing.T) {
	now := time.Now()
	attachment := models.WorkAttachmentSource{
		MessageID: "701", Type: "video", URL: testPersonalVideoURL,
	}
	req := personalZaloChatbotRequest{
		SupportsTurnCollection: true, TurnCollectionMode: "internbot",
		SenderID: "123", MessageID: "701", SentAt: now, SourceAttachments: []models.WorkAttachmentSource{attachment},
		InternbotTurnMessages: []personalZaloRecentMessage{{
			MessageID: "701", SenderID: "123", SentAt: now, SourceAttachments: []models.WorkAttachmentSource{attachment},
		}},
	}
	if !normalizePersonalZaloInternbotTurn(&req, true) || len(req.InternbotTurnMessages[0].SourceAttachments) != 1 ||
		req.InternbotTurnMessages[0].SourceAttachments[0].Type != "video" {
		t.Fatalf("video-only collected turn was rejected: %#v", req)
	}
}

func TestPersonalZaloInternbotDraftReservesOriginalAttachmentLink(t *testing.T) {
	const notice = "Xem ảnh/tệp gốc: https://crm.bbi.vn/internal-work/media/attachment-id"
	draft := formatPersonalZaloInternbotDraft(personalZaloChatbotRequest{
		ThreadType: "group", ThreadID: "789", Text: "chốt mẫu này", SentAt: time.Now(), WorkAttachmentNotice: notice,
	}, strings.Repeat("🛡", 2000), true, "", "Kiểm tra mẫu khách gửi.")
	if personalZaloTextBoundary(draft, personalZaloTextLimit) != len(draft) || !strings.HasSuffix(draft, notice) {
		t.Fatalf("draft exceeded the Zalo limit or lost the attachment link: %q", draft)
	}

	update := formatPersonalZaloInternbotWorkNote(personalZaloChatbotRequest{
		ThreadType: "group", ThreadID: "789", SenderID: "123", SentAt: time.Now(), WorkAttachmentNotice: notice,
	}, strings.Repeat("x", personalZaloTextLimit))
	if personalZaloTextBoundary(update, personalZaloTextLimit) != len(update) || !strings.HasSuffix(update, notice) {
		t.Fatalf("work update exceeded the Zalo limit or lost the attachment link: %q", update)
	}
}

func TestInternbotWorkRepeatedTextStillNotifiesForNewAttachment(t *testing.T) {
	item := internbotWorkItem{Ref: "edd7d161aa48", Brief: "chốt mẫu này", Senders: []string{"123"}, LastAt: time.Now()}
	req := personalZaloChatbotRequest{
		SenderID: "123", MessageID: "701", Text: "chốt mẫu này",
		SourceAttachments: []models.WorkAttachmentSource{{
			MessageID: "701", Type: "image", URL: testPersonalPhotoURL,
		}},
	}
	_, receipt := applyInternbotWorkDecision([]internbotWorkItem{item}, req, "turn", time.Now(), false, "", internbotWorkDecision{
		Ref: item.Ref, Brief: item.Brief,
	})
	if receipt.Skip || !receipt.Notice.Update || !strings.Contains(receipt.Notice.Text, item.Ref) {
		t.Fatalf("new attachment did not produce a work update: %#v", receipt)
	}

	req.SourceAttachments = nil
	_, receipt = applyInternbotWorkDecision([]internbotWorkItem{item}, req, "turn", time.Now(), false, "", internbotWorkDecision{
		Ref: item.Ref, Brief: item.Brief,
	})
	if !receipt.Skip {
		t.Fatalf("plain repeated text should still be skipped: %#v", receipt)
	}
}

func TestPersonalZaloRecordQuotedWorkKeepsCollectedReplyBubblesSeparate(t *testing.T) {
	previous := recordPersonalZaloInternalWorkReply
	t.Cleanup(func() { recordPersonalZaloInternalWorkReply = previous })
	type call struct {
		turn     engine.InternalWorkTurn
		original string
	}
	var calls []call
	recordPersonalZaloInternalWorkReply = func(_ context.Context, turn engine.InternalWorkTurn, original, originalTurnID string) (casework.ReplyResult, error) {
		if originalTurnID != "" {
			t.Fatalf("personal Zalo supplied an unexpected historical turn token %q", originalTurnID)
		}
		calls = append(calls, call{turn: turn, original: original})
		return casework.ReplyResult{Matched: true}, nil
	}
	now := time.Now()
	req := personalZaloChatbotRequest{
		TenantID: "tenant", ChannelID: "channel", ThreadType: personalZaloThreadGroup, ThreadID: "group",
		SenderID: "customer", SenderName: "Khách", MessageID: "reply-2", Text: "Bổ sung size XXL", SentAt: now,
		ZaloReply: &engine.ZaloReply{MessageID: "old-work-message"},
		InternbotTurnMessages: []personalZaloRecentMessage{
			{MessageID: "reply-1", SenderID: "customer", SenderName: "Khách", Text: "Bổ sung màu đen", SentAt: now.Add(-time.Second), ZaloReply: &engine.ZaloReply{MessageID: "other-message"}},
			{MessageID: "reply-2", SenderID: "customer", SenderName: "Khách", Text: "Bổ sung size XXL", SentAt: now},
		},
	}
	matched, _, err := personalZaloRecordQuotedWork(t.Context(), models.Channel{ID: "channel"}, &req, "internbot")
	if err != nil || !matched || len(calls) != 2 {
		t.Fatalf("matched=%t calls=%+v err=%v", matched, calls, err)
	}
	if calls[0].turn.TurnID != "reply-1" || calls[0].turn.Text != "Bổ sung màu đen" || calls[0].original != "other-message" ||
		calls[1].turn.TurnID != "reply-2" || calls[1].turn.Text != "Bổ sung size XXL" || calls[1].original != "old-work-message" {
		t.Fatalf("collected reply relationships were merged: %+v", calls)
	}
	mixed := req
	mixed.InternbotTurnMessages = append([]personalZaloRecentMessage{{
		MessageID: "fresh-request", SenderID: "customer", SenderName: "Khách", Text: "Kiểm tra thêm đơn khác", SentAt: now.Add(-2 * time.Second),
	}}, mixed.InternbotTurnMessages...)
	matched, _, err = personalZaloRecordQuotedWork(t.Context(), models.Channel{ID: "channel"}, &mixed, "internbot")
	if err != nil || matched {
		t.Fatalf("a distinct unquoted message was swallowed: matched=%t err=%v", matched, err)
	}
	if mixed.Text != "Kiểm tra thêm đơn khác" || mixed.WorkMessageID != "fresh-request" || len(mixed.InternbotTurnMessages) != 1 ||
		mixed.InternbotTurnMessages[0].MessageID != "fresh-request" || len(personalZaloInternalWorkMessageIDs(mixed)) != 1 ||
		personalZaloInternalWorkMessageIDs(mixed)[0] != "fresh-request" {
		t.Fatalf("matched bubbles remained in the fresh subturn: %+v", mixed)
	}
}

func TestPersonalZaloRecordQuotedWorkKeepsTextlessAnchorSeparate(t *testing.T) {
	previous := recordPersonalZaloInternalWorkReply
	t.Cleanup(func() { recordPersonalZaloInternalWorkReply = previous })
	recordPersonalZaloInternalWorkReply = func(_ context.Context, turn engine.InternalWorkTurn, original, _ string) (casework.ReplyResult, error) {
		if original != "900" || turn.TurnID != "902" || turn.Text != "[Ảnh đính kèm]" ||
			len(turn.Attachments) != 1 || turn.Attachments[0].MessageID != "902" {
			t.Fatalf("image-only reply took unrelated text or lost its media: original=%q turn=%+v", original, turn)
		}
		return casework.ReplyResult{Matched: true}, nil
	}
	now := time.Now()
	request := personalZaloChatbotRequest{
		TenantID: "tenant", ThreadType: personalZaloThreadGroup, ThreadID: "group",
		SenderID: "customer", MessageID: "902", SentAt: now, Text: "Nhờ kiểm tra đơn khác",
		ZaloReply: &engine.ZaloReply{MessageID: "900"}, ImageAttachments: []personalZaloPhoto{{URL: testPersonalPhotoURL}},
		InternbotTurnMessages: []personalZaloRecentMessage{
			{MessageID: "901", SenderID: "customer", SentAt: now.Add(-time.Second), Text: "Nhờ kiểm tra đơn khác"},
			{MessageID: "902", SenderID: "customer", SentAt: now},
		},
	}
	matched, _, err := personalZaloRecordQuotedWork(t.Context(), models.Channel{ID: "channel"}, &request, "internbot")
	if err != nil || matched || request.WorkMessageID != "901" || request.Text != "Nhờ kiểm tra đơn khác" ||
		len(personalZaloWorkAttachments(request)) != 0 {
		t.Fatalf("unmatched reply remainder = %+v, handled=%t, error=%v", request, matched, err)
	}
}

// A collected turn keeps tags in the order the customer sent them, so the
// first bubble's staff is the default person in charge.
func TestPersonalZaloTurnMentionsFollowTheCollectedTurn(t *testing.T) {
	mia := engine.InternalWorkMention{UserID: "21001", DisplayName: "Bbi Mia Huệ"}
	vi := engine.InternalWorkMention{UserID: "21002", DisplayName: "Hue Vi"}
	other := engine.InternalWorkMention{UserID: "21003", DisplayName: "Người khác"}
	req := personalZaloChatbotRequest{
		MessageID: "second", SenderID: "customer", ThreadType: personalZaloThreadGroup, AccountExternalID: "10003",
		Mentions: []engine.InternalWorkMention{vi},
		InternbotTurnMessages: []personalZaloRecentMessage{
			{MessageID: "first", SenderID: "customer", Mentions: []engine.InternalWorkMention{mia}},
			{MessageID: "staff", SenderID: "staff", Mentions: []engine.InternalWorkMention{other}},
			{MessageID: "bot", SenderID: "customer", FromAccount: true, Mentions: []engine.InternalWorkMention{other}},
			{MessageID: "second", SenderID: "customer"},
		},
	}
	got := personalZaloTurnMentions(req)
	if len(got) != 2 || got[0].UserID != "21001" || got[1].UserID != "21002" {
		t.Fatalf("turn mentions = %+v", got)
	}
	// The anchor is not in the collected list: its tags come last.
	req.InternbotTurnMessages = req.InternbotTurnMessages[:1]
	if got := personalZaloTurnMentions(req); len(got) != 2 || got[0].UserID != "21001" || got[1].UserID != "21002" {
		t.Fatalf("turn mentions without anchor = %+v", got)
	}
}

// A complaint with many or repeated tags keeps the first distinct ones.
func TestPersonalZaloComplaintMentionsKeepTheFirstDistinctTags(t *testing.T) {
	req := personalZaloChatbotRequest{MessageID: "anchor", SenderID: "customer", ThreadType: personalZaloThreadGroup, AccountExternalID: "10003"}
	req.Mentions = append(req.Mentions, engine.InternalWorkMention{UserID: "10003", DisplayName: "Shop"})
	for i := range 25 {
		id := strconv.Itoa(30001 + i)
		req.Mentions = append(req.Mentions, engine.InternalWorkMention{UserID: id}, engine.InternalWorkMention{UserID: id})
	}
	got := personalZaloComplaintMentions(req)
	if len(got) != personalZaloComplaintMentionLimit || got[0].UserID != "30001" || got[len(got)-1].UserID != "30020" {
		t.Fatalf("complaint mentions = %+v", got)
	}
}

func TestPersonalGroupHistoryPinnedToClassification(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	req := personalZaloChatbotRequest{ThreadType: "group", ThreadID: "789", SenderID: "456", RecentMessages: []personalZaloRecentMessage{{Text: "old", SentAt: now.Add(-time.Minute)}, {Text: "new", SentAt: now}}}
	a := engine.ZaloGroupAccess{Allowed: true, CRMGroupID: "group", CustomerCodes: []string{"S001"}}
	bindPersonalGroupHistory(&req, &a)
	old := req
	b := a
	b.CustomerCodes = []string{"S002"}
	b.GroupUpdatedMillis = now.UnixMilli()
	bindPersonalGroupHistory(&req, &b)
	if personalZaloSessionKey(old) == personalZaloSessionKey(req) || personalZaloLegacyFlowScope(old) == personalZaloLegacyFlowScope(req) || personalZaloSessionFlowScope(old, "session") == personalZaloSessionFlowScope(req, "session") || len(req.RecentMessages) != 1 || req.RecentMessages[0].Text != "new" {
		t.Fatal("previous group history survived a scope change")
	}
	code, _, err := personalZaloChatScope(t.Context(), models.Channel{}, old, personalZaloERPIdentity{})
	if err != nil || code != "S001" {
		t.Fatalf("original scope lost: %s %v", code, err)
	}
}
