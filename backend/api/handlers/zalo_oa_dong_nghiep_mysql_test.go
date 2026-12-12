package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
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
		for _, model := range []any{&models.DongNghiepSession{}, &models.InternalWorkReminderSchedule{}, &models.InternalWorkManagerReport{},
			&models.InternalWorkAttachment{}, &models.CustomerCaseEvent{}, &models.ManagedInternalWork{},
			&models.InternalWorkBatch{}, &models.CustomerCase{}, &models.ZaloWhitelist{},
			&models.UserTenant{}, &models.Channel{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(model)
		}
		db.DB.Where("id IN ?", []string{manager, mia, chau}).Delete(&models.User{})
	})

	agent, err := agents.SaveAgent(ctx, tenant, manager, agents.Agent{Key: "dong-nghiep-oa-test", Name: "Đồng nghiệp OA",
		Audience: agents.AudienceStaff, IsActive: true, SystemPrompt: "Hỗ trợ việc nội bộ.",
		Tools: []string{agents.ToolInternalWorkCommit, agents.ToolInternalWorkFind, agents.ToolInternalWorkPlan,
			agents.ToolInternalWorkProgress, agents.ToolInternalWorkReminder}})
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
	// The hook keeps the message's files and tags, then the test stops the
	// worker before the agent (no model runs here).
	errAgentNext := errors.New("agent answers next")
	var inbound workers.ZaloOAInboxTurn
	var served bool
	worker := workers.HandleZaloWebhookTaskWithDongNghiep(webhookConfig, engine.NewLangflowClient(webhookConfig),
		func(ctx context.Context, inbox workers.ZaloOAInboxTurn) (bool, error) {
			inbound = inbox
			var err error
			if served, err = HandleZaloOADongNghiep(ctx, inbox); err != nil {
				return false, err
			}
			return served, errAgentNext
		})
	send := func(input workers.ZaloOAInboxTurn) {
		t.Helper()
		inbound, served = workers.ZaloOAInboxTurn{}, false
		before := len(captured)
		if status := postWebhook(input, webhookSecret); status != http.StatusOK || len(captured) != before+1 {
			t.Fatalf("signed OA webhook status=%d captured=%d", status, len(captured)-before)
		}
		task, err := workers.NewZaloWebhookTask(captured[before])
		must(err)
		if err := worker(ctx, task); !errors.Is(err, errAgentNext) || !served {
			t.Fatalf("OA staff turn %q served=%v err=%v", input.Text, served, err)
		}
		if inbound.TenantID != tenant || inbound.ChannelID != oa.ID || inbound.AccountExternalID != oaExternalID ||
			inbound.SenderID != input.SenderID || inbound.MessageID != input.MessageID ||
			len(inbound.Attachments) != len(input.Attachments) {
			t.Fatalf("unexpected normalized OA turn: msg=%q files=%d", inbound.MessageID, len(inbound.Attachments))
		}
	}
	attachment := turn(managerZalo, "")
	for _, pdf := range []string{"KM2702.pdf", "KM2701.pdf", "KM2612.pdf"} {
		attachment.Attachments = append(attachment.Attachments, models.WorkAttachmentSource{
			MessageID: attachment.MessageID, Type: "file", Name: pdf, URL: "https://file.zalo.me/" + pdf,
		})
	}
	send(attachment)
	send(turn(managerZalo, "Chào [@99112] và [@99113]. Hạn thông báo khách về 3 CTKM KM2702, KM2701, KM2612 là 15:00 hôm nay."))

	signed := func(sender string) *engine.GroupPermissionContext {
		return &engine.GroupPermissionContext{TenantID: tenant, ChannelID: oa.ID, ZaloUserID: sender,
			AgentType: agents.TierPrivate, VerifiedZaloOAInbox: true, AgentKey: agent.Key, AgentTools: agent.Tools,
			InternalWorkTurnID: "m" + uuid.NewString()}
	}
	permission := signed(managerZalo)
	if got := visibleDongNghiepMCPTools(ctx, tenant, agents.TierPrivate, mcpTurn{permissions: permission}); len(got) != 5 {
		t.Fatalf("verified OA staff discovery = %+v", got)
	}
	due := dongNghiepLocal(now.Add(2*time.Hour), tenant).Format("2006-01-02 15:04")
	// OA tags arrive as [@uid]; the agent may pass them as they are.
	plan, refused := callDongNghiepTool(t, ctx, tenant, permission, agents.ToolInternalWorkPlan, map[string]any{
		"assignees": []string{"[@99112]", "[@99113]"}, "title": "Báo khách 3 CTKM", "due_at": due, "files": []string{"all"},
	})
	if refused || plan["ready"] != true || len(plan["available_files"].([]any)) != 3 {
		t.Fatalf("OA plan = %v", plan)
	}
	if body, refused := callDongNghiepTool(t, ctx, tenant, permission, agents.ToolInternalWorkCommit,
		map[string]any{"plan_id": plan["plan_id"]}); !refused || body["error"] != "confirm_in_a_later_message" {
		t.Fatalf("same-turn OA commit = %v", body)
	}
	if body, refused := callDongNghiepTool(t, ctx, tenant, signed(managerZalo), agents.ToolInternalWorkCommit,
		map[string]any{"plan_id": plan["plan_id"]}); refused || body["count"] != float64(2) {
		t.Fatalf("OA commit = %v", body)
	}
	items, err := casework.ListManagedWork(ctx, casework.ManagedWorkScope{TenantID: tenant, UserID: manager})
	must(err)
	byAssignee := map[string]casework.ManagedWorkView{}
	for _, item := range items {
		if item.AttachmentCount != 3 || item.DeliveryGroupID != "" {
			t.Fatalf("OA PDF work = %+v", item)
		}
		byAssignee[item.AssigneeID] = item
	}
	if len(items) != 2 || byAssignee[mia].AssigneeZaloID != miaZalo || byAssignee[chau].AssigneeZaloID != chauZalo {
		t.Fatalf("created work = %+v", items)
	}
	if body, refused := callDongNghiepTool(t, ctx, tenant, signed(miaZalo), agents.ToolInternalWorkProgress,
		map[string]any{"ref": byAssignee[mia].DisplayRef(), "status": "resolved"}); refused {
		t.Fatalf("Mia OA progress = %v", body)
	}

	for _, invalid := range []workers.ZaloOAInboxTurn{
		turn("99888", "Giao việc cho Mia"),
		func() workers.ZaloOAInboxTurn {
			bad := turn(managerZalo, "Giao việc cho Mia")
			bad.AccountExternalID = "99889"
			return bad
		}(),
	} {
		if served, err := HandleZaloOADongNghiep(ctx, invalid); err != nil || served {
			t.Fatalf("invalid OA inbox turn served=%v err=%v", served, err)
		}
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
	if served, err := HandleZaloOADongNghiep(ctx, turn(managerZalo, "Giao việc")); err != nil || served {
		t.Fatalf("revoked OA staff served=%v err=%v", served, err)
	}
	if got := visibleDongNghiepMCPTools(ctx, tenant, agents.TierPrivate, mcpTurn{permissions: permission}); len(got) != 0 {
		t.Fatalf("revoked OA staff tools = %+v", got)
	}
	must(db.DB.Model(&managerLink).Update("status", "active").Error)
	create(&models.AppSetting{ID: uuid.NewString(), TenantID: tenant, SettingKey: "chatbot_active", ValuePlain: "false"})
	if got := visibleDongNghiepMCPTools(ctx, tenant, agents.TierPrivate, mcpTurn{permissions: permission}); len(got) != 0 {
		t.Fatalf("disabled chatbot exposed OA tools = %+v", got)
	}
	if served, err := HandleZaloOADongNghiep(ctx, turn(managerZalo, "Giao việc")); err != nil || served {
		t.Fatalf("disabled chatbot served=%v err=%v", served, err)
	}
}
