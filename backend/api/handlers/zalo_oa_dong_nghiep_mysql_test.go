package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/workers"
)

func TestZaloOAInboxDongNghiepMiaChauThreePDFsMySQL(t *testing.T) {
	tenant := connectAgentsConsoleMySQL(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Millisecond)
	manager, mia, chau := uuid.NewString(), uuid.NewString(), uuid.NewString()
	const oaExternalID, managerZalo, miaZalo, chauZalo = "99222", "99111", "99112", "99113"
	const appID, webhookSecret, encryptionKey = "111", "oa-webhook-fixture", "0123456789abcdef0123456789abcdef"

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	create := func(row any) {
		t.Helper()
		must(db.DB.Create(row).Error)
	}

	credentials, err := pkg.Encrypt([]byte(`{"app_id":"`+appID+`","oa_id":"`+oaExternalID+`","access_token":"fixture"}`), encryptionKey)
	must(err)
	oa := models.Channel{ID: uuid.NewString(), TenantID: tenant, Name: "OA Đồng nghiệp", ChannelType: "zalo_oa",
		ExternalID: oaExternalID, IsActive: true, AutoReplyEnabled: true, Metadata: "{}", CredentialsEncrypted: credentials}
	group := models.CRMGroup{ID: uuid.NewString(), TenantID: tenant, ChannelID: oa.ID,
		ZaloGroupID: "99114", Name: "Nhóm khuyến mãi nội bộ"}
	create(&oa)
	create(&group)
	for _, staff := range []struct{ id, zalo, name, role string }{
		{manager, managerZalo, "Quản lý fixture", "owner"},
		{mia, miaZalo, "Bbi Mia Mỹ Anh", "member"},
		{chau, chauZalo, "Bbi - Châu Châu", "member"},
	} {
		create(&models.User{ID: staff.id, Name: staff.name, Email: staff.id + "@oa.example.test"})
		create(&models.UserTenant{TenantID: tenant, UserID: staff.id, Role: staff.role})
		whitelist := models.ZaloWhitelist{ID: uuid.NewString(), TenantID: tenant, ChannelID: oa.ID,
			UserID: staff.id, ZaloUserID: staff.zalo, Name: staff.name, Avatar: "https://photo.zdn.vn/fixture.jpg", Status: "active"}
		create(&whitelist)
		if staff.id != manager {
			create(&models.CRMGroupEmployee{GroupID: group.ID, ZaloWhitelistID: whitelist.ID})
		}
	}
	t.Cleanup(func() {
		db.DB.Where("group_id = ?", group.ID).Delete(&models.CRMGroupEmployee{})
		db.DB.Unscoped().Delete(&group)
		for _, model := range []any{&models.DongNghiepSession{}, &models.InternalWorkReminderSchedule{},
			&models.InternalWorkAttachment{}, &models.CustomerCaseEvent{}, &models.ManagedInternalWork{},
			&models.InternalWorkBatch{}, &models.CustomerCase{}, &models.ZaloWhitelist{},
			&models.UserTenant{}, &models.Channel{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(model)
		}
		db.DB.Where("id IN ?", []string{manager, mia, chau}).Delete(&models.User{})
	})

	agent, err := agents.SaveAgent(ctx, tenant, manager, agents.Agent{Key: "dong-nghiep-oa-test", Name: "Đồng nghiệp OA",
		Audience: agents.AudienceStaff, IsActive: true, SystemPrompt: "Hỗ trợ việc nội bộ.",
		Tools: []string{agents.ToolInternalWorkCommit, agents.ToolInternalWorkFind, agents.ToolInternalWorkPlan}})
	must(err)
	team, err := agents.SaveTeam(ctx, tenant, manager, agents.TeamInput{Name: "Đồng nghiệp OA", DefaultAgentID: agent.ID,
		Members: []agents.MemberInput{{AgentID: agent.ID, Enabled: true}}})
	must(err)
	must(db.DB.Model(&oa).Update("ai_team_id", team.ID).Error)
	must(agents.SetEnabled(ctx, tenant, manager, true))

	var captured []workers.ZaloWebhookPayload
	previousSink := zaloWebhookSink
	zaloWebhookSink = func(payload workers.ZaloWebhookPayload) { captured = append(captured, payload) }
	t.Cleanup(func() { zaloWebhookSink = previousSink })
	webhookConfig := &config.Config{EncryptionKey: encryptionKey, ZaloOAWebhookSecret: webhookSecret, ZaloWebhookSignature: "enforce"}
	gin.SetMode(gin.TestMode)
	webhook := gin.New()
	webhook.POST("/zalo", ZaloWebhookHandler(webhookConfig))
	postWebhook := func(input workers.ZaloOAInboxTurn, secret string) int {
		t.Helper()
		timestamp := strconv.FormatInt(input.SentAt.UnixMilli(), 10)
		event := "user_send_text"
		message := map[string]any{"msg_id": input.MessageID, "text": input.Text}
		if len(input.Attachments) != 0 {
			event = "user_send_file"
			attachments := make([]map[string]any, 0, len(input.Attachments))
			for _, file := range input.Attachments {
				attachments = append(attachments, map[string]any{
					"type": file.Type, "payload": map[string]string{"url": file.URL, "name": file.Name, "type": "pdf"},
				})
			}
			message["attachments"] = attachments
		}
		wire := map[string]any{
			"app_id": appID, "event_name": event, "timestamp": timestamp, "message": message,
			"sender": map[string]string{"id": input.SenderID}, "recipient": map[string]string{"id": input.AccountExternalID},
		}
		body, err := json.Marshal(wire)
		must(err)
		request := httptest.NewRequest(http.MethodPost, "/zalo", bytes.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		if secret != "" {
			request.Header.Set("X-ZEvent-Signature", zaloMAC(appID, string(body), timestamp, secret))
		}
		response := httptest.NewRecorder()
		webhook.ServeHTTP(response, request)
		return response.Code
	}
	turn := func(sender, text string) workers.ZaloOAInboxTurn {
		now = now.Add(time.Second)
		return workers.ZaloOAInboxTurn{TenantID: tenant, ChannelID: oa.ID, AccountExternalID: oaExternalID,
			SenderID: sender, MessageID: uuid.NewString(), Text: text, SentAt: now}
	}
	unsigned := turn(managerZalo, "Giao việc cho [@99112]")
	if status := postWebhook(unsigned, ""); status != http.StatusUnauthorized || len(captured) != 0 {
		t.Fatalf("unsigned OA webhook status=%d captured=%d", status, len(captured))
	}
	var inbound workers.ZaloOAInboxTurn
	var replies []string
	var handled bool
	worker := workers.HandleZaloWebhookTaskWithDongNghiep(webhookConfig, engine.NewLangflowClient(webhookConfig),
		func(ctx context.Context, inbox workers.ZaloOAInboxTurn, _ func(context.Context, string) error) (bool, error) {
			inbound = inbox
			var err error
			handled, err = HandleZaloOADongNghiep(ctx, inbox, func(_ context.Context, reply string) error {
				replies = append(replies, reply)
				return nil
			})
			return handled, err
		})
	send := func(input workers.ZaloOAInboxTurn) (bool, string, error) {
		t.Helper()
		inbound, replies, handled = workers.ZaloOAInboxTurn{}, nil, false
		before := len(captured)
		if status := postWebhook(input, webhookSecret); status != http.StatusOK || len(captured) != before+1 {
			t.Fatalf("signed OA webhook status=%d captured=%d", status, len(captured)-before)
		}
		task, err := workers.NewZaloWebhookTask(captured[before])
		must(err)
		err = worker(ctx, task)
		if inbound.TenantID != tenant || inbound.ChannelID != oa.ID || inbound.AccountExternalID != oaExternalID ||
			inbound.SenderID != input.SenderID || inbound.MessageID != input.MessageID ||
			len(inbound.Attachments) != len(input.Attachments) || len(replies) > 1 {
			t.Fatalf("unexpected normalized OA turn or replies: msg=%q files=%d replies=%d", inbound.MessageID, len(inbound.Attachments), len(replies))
		}
		if len(replies) == 1 {
			return handled, replies[0], err
		}
		return handled, "", err
	}
	mustReply := func(input workers.ZaloOAInboxTurn) string {
		t.Helper()
		handled, reply, err := send(input)
		if err != nil || !handled || reply == "" {
			t.Fatalf("turn %q handled=%v reply=%q err=%v", input.Text, handled, reply, err)
		}
		return reply
	}

	start := turn(managerZalo, "Chào [@99112] và [@99113]. Hạn thông báo khách về 3 CTKM KM2702, KM2701, KM2612 (file PDF) là 15:00 ngày mai. Hai bạn đã báo khách mình phụ trách chưa?")
	if reply := mustReply(start); !strings.Contains(reply, "gửi các file PDF") {
		t.Fatalf("clarification = %q", reply)
	}
	var pdfs []workers.ZaloOAInboxTurn
	for _, pdf := range []string{"KM2702.pdf", "KM2701.pdf", "KM2612.pdf"} {
		attachment := turn(managerZalo, "")
		attachment.Attachments = []models.WorkAttachmentSource{{
			MessageID: attachment.MessageID, Type: "file", Name: pdf, URL: "https://file.zalo.me/" + pdf,
		}}
		pdfs = append(pdfs, attachment)
	}
	// Concurrent OA jobs can finish in a different order from webhook receipt.
	for i, attachment := range []workers.ZaloOAInboxTurn{pdfs[1], pdfs[0], pdfs[2]} {
		if reply := mustReply(attachment); !strings.Contains(reply, "2 thẻ") || !strings.Contains(reply, strconv.Itoa(i+1)+" file") ||
			!strings.Contains(reply, "15:00") || !strings.Contains(reply, "14:30") {
			t.Fatalf("attachment preview = %q", reply)
		}
	}
	if reply := mustReply(turn(managerZalo, "Gửi vào nhóm: Nhóm khuyến mãi nội bộ")); !strings.Contains(reply, "gửi vào nhóm nội bộ Nhóm khuyến mãi nội bộ") || !strings.Contains(reply, "tag người phụ trách") {
		t.Fatalf("group preview = %q", reply)
	}

	var cards int64
	must(db.DB.Model(&models.ManagedInternalWork{}).Where("tenant_id = ?", tenant).Count(&cards).Error)
	if cards != 0 {
		t.Fatalf("cards before explicit confirmation = %d", cards)
	}
	if reply := mustReply(turn(managerZalo, "đồng ý")); strings.Contains(reply, "Đã giao") {
		t.Fatalf("generic assent confirmed a task: %q", reply)
	}
	session := db.DB.Model(&models.DongNghiepSession{}).Where("tenant_id = ? AND channel_id = ? AND user_id = ?", tenant, oa.ID, manager)
	must(session.UpdateColumn("oa_preview_delivered_at", nil).Error)
	if reply := mustReply(turn(managerZalo, "Giao việc")); !strings.Contains(reply, "3 file") || strings.Contains(reply, "Đã giao") {
		t.Fatalf("confirmation against unacknowledged preview = %q", reply)
	}
	must(db.DB.Model(&models.ManagedInternalWork{}).Where("tenant_id = ?", tenant).Count(&cards).Error)
	if cards != 0 {
		t.Fatalf("confirmation against unacknowledged preview created %d cards", cards)
	}
	confirm := turn(managerZalo, "Giao việc")
	confirmed := mustReply(confirm)
	if !strings.Contains(confirmed, "Đã giao 2 việc") {
		t.Fatalf("confirmation = %q", confirmed)
	}
	if handled, replay, err := send(confirm); err != nil || !handled || replay != "" {
		t.Fatalf("confirmation replay handled=%v reply=%q err=%v", handled, replay, err)
	}

	items, err := casework.ListManagedWork(ctx, casework.ManagedWorkScope{TenantID: tenant, UserID: manager})
	must(err)
	if len(items) != 2 {
		t.Fatalf("created work = %+v", items)
	}
	byAssignee := map[string]casework.ManagedWorkView{}
	for _, item := range items {
		if item.AttachmentCount != 3 || item.BatchID != items[0].BatchID || item.DeliveryGroupID != group.ID {
			t.Fatalf("group PDF work = %+v", item)
		}
		byAssignee[item.AssigneeID] = item
	}
	if byAssignee[mia].AssigneeZaloID != miaZalo || byAssignee[chau].AssigneeZaloID != chauZalo {
		t.Fatalf("final assignee UIDs = %+v", byAssignee)
	}

	miaRef := byAssignee[mia].DisplayRef()
	if reply := mustReply(turn(chauZalo, miaRef+" đã xong")); !strings.Contains(reply, "không tìm thấy đúng một việc") {
		t.Fatalf("cross-assignee update = %q", reply)
	}
	miaProgress := turn(miaZalo, miaRef+" đã xong")
	if reply := mustReply(miaProgress); !strings.Contains(reply, "hoàn thành") {
		t.Fatalf("Mia progress = %q", reply)
	}
	if handled, reply, err := send(miaProgress); err != nil || !handled || reply != "" {
		t.Fatalf("progress replay handled=%v reply=%q err=%v", handled, reply, err)
	}
	var progress models.ManagedInternalWork
	must(db.DB.Where("tenant_id = ? AND case_id = ?", tenant, byAssignee[mia].ID).Take(&progress).Error)
	if progress.Version != byAssignee[mia].Version+1 {
		t.Fatalf("progress replay advanced version to %d", progress.Version)
	}
	if reply := mustReply(turn(chauZalo, byAssignee[chau].DisplayRef()+" chưa xong, dự kiến 14:50 ngày mai")); !strings.Contains(reply, "14:50") {
		t.Fatalf("Châu progress = %q", reply)
	}
	if reply := mustReply(turn(managerZalo, "Giao việc cho [@99112], đối chiếu giá. Hạn 15:00 ngày mai.")); !strings.Contains(reply, "1 thẻ") {
		t.Fatalf("second draft = %q", reply)
	}
	if reply := mustReply(turn(managerZalo, byAssignee[chau].DisplayRef()+" đang làm")); !strings.Contains(reply, "Đã cập nhật") {
		t.Fatalf("progress while drafting = %q", reply)
	}
	if reply := mustReply(turn(managerZalo, "Hủy")); !strings.Contains(reply, "Đã hủy bản nháp") {
		t.Fatalf("progress replaced the pending draft: %q", reply)
	}
	unknownTag := turn(managerZalo, "Giao việc cho [@99887]")
	if reply := mustReply(unknownTag); !strings.Contains(reply, "chưa liên kết duy nhất") {
		t.Fatalf("unknown OA native tag = %q", reply)
	}
	must(db.DB.Model(&models.ManagedInternalWork{}).Where("tenant_id = ?", tenant).Count(&cards).Error)
	if cards != 2 {
		t.Fatalf("unknown OA native tag created work: %d", cards)
	}

	for _, invalid := range []workers.ZaloOAInboxTurn{
		turn("99888", "Giao việc cho @Bbi Mia Mỹ Anh"),
		func() workers.ZaloOAInboxTurn {
			bad := turn(managerZalo, "Giao việc cho @Bbi Mia Mỹ Anh")
			bad.AccountExternalID = "99889"
			return bad
		}(),
	} {
		handled, err := HandleZaloOADongNghiep(ctx, invalid, func(context.Context, string) error {
			t.Fatal("invalid OA turn replied")
			return nil
		})
		if err != nil || handled {
			t.Fatalf("invalid OA inbox turn handled=%v err=%v", handled, err)
		}
	}

	permission := &engine.GroupPermissionContext{TenantID: tenant, ChannelID: oa.ID, ZaloUserID: managerZalo,
		AgentType: agents.TierPrivate, VerifiedZaloOAInbox: true, AgentKey: agent.Key, AgentTools: agent.Tools}
	if got := visibleDongNghiepMCPTools(ctx, tenant, agents.TierPrivate, mcpTurn{permissions: permission}); len(got) != 2 {
		t.Fatalf("verified OA staff discovery = %+v", got)
	}
	permission.PersonalZalo = true
	if got := visibleDongNghiepMCPTools(ctx, tenant, agents.TierPrivate, mcpTurn{permissions: permission}); len(got) != 0 {
		t.Fatalf("ambiguous transport exposed tools = %+v", got)
	}
	permission.PersonalZalo = false
	permission.GroupChat = true
	if got := visibleDongNghiepMCPTools(ctx, tenant, agents.TierPrivate, mcpTurn{permissions: permission}); len(got) != 0 {
		t.Fatalf("OA group discovery = %+v", got)
	}
	permission.GroupChat = false
	var managerLink models.ZaloWhitelist
	must(db.DB.Where("tenant_id = ? AND channel_id = ? AND user_id = ?", tenant, oa.ID, manager).Take(&managerLink).Error)
	must(db.DB.Model(&managerLink).Update("status", "inactive").Error)
	if handled, err := HandleZaloOADongNghiep(ctx, turn(managerZalo, "Giao việc"), func(context.Context, string) error {
		t.Fatal("revoked OA staff received a task reply")
		return nil
	}); err != nil || handled {
		t.Fatalf("revoked OA staff handled=%v err=%v", handled, err)
	}
	if got := visibleDongNghiepMCPTools(ctx, tenant, agents.TierPrivate, mcpTurn{permissions: permission}); len(got) != 0 {
		t.Fatalf("revoked OA staff tools = %+v", got)
	}
	must(db.DB.Model(&managerLink).Update("status", "active").Error)
	create(&models.AppSetting{ID: uuid.NewString(), TenantID: tenant, SettingKey: "chatbot_active", ValuePlain: "false"})
	if got := visibleDongNghiepMCPTools(ctx, tenant, agents.TierPrivate, mcpTurn{permissions: permission}); len(got) != 0 {
		t.Fatalf("disabled chatbot exposed OA tools = %+v", got)
	}
	if handled, err := HandleZaloOADongNghiep(ctx, turn(managerZalo, "Giao việc"), func(context.Context, string) error {
		t.Fatal("disabled chatbot replied")
		return nil
	}); err != nil || handled {
		t.Fatalf("disabled chatbot handled=%v err=%v", handled, err)
	}
}
