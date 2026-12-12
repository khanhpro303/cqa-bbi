package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
)

func TestPersonalZaloDongNghiepMiaChauThreePDFsMySQL(t *testing.T) {
	tenant := connectAgentsConsoleMySQL(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 12, 7, 0, 0, 0, time.UTC)
	channelID, oaID := uuid.NewString(), uuid.NewString()
	group := models.CRMGroup{ID: uuid.NewString(), TenantID: tenant, ChannelID: oaID, ZaloGroupID: "gmf-mia-chau", Name: "Nhóm khuyến mãi nội bộ"}
	manager, mia, chau := uuid.NewString(), uuid.NewString(), uuid.NewString()
	const account, managerZalo, miaZalo, chauZalo = "99222", "99111", "99112", "99113"
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	create := func(row any) { t.Helper(); must(db.DB.Create(row).Error) }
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
	channel := models.Channel{ID: channelID, TenantID: tenant, Name: "Đồng nghiệp", ChannelType: "personal_zalo_import",
		ExternalID: account, IsActive: true, PersonalZaloAutoReplyEnabled: true, Metadata: `{"sync_scope":"direct"}`, CredentialsEncrypted: []byte("fixture")}
	create(&channel)
	create(&models.Channel{ID: oaID, TenantID: tenant, Name: "OA nội bộ", ChannelType: "zalo_oa", IsActive: true, Metadata: "{}", CredentialsEncrypted: []byte("fixture")})
	create(&group)
	for _, staff := range []struct{ id, zalo, name, role string }{
		{manager, managerZalo, "Quản lý fixture", "owner"}, {mia, miaZalo, "Bbi Mia Mỹ Anh", "member"}, {chau, chauZalo, "Bbi - Châu Châu", "member"},
	} {
		create(&models.User{ID: staff.id, Name: staff.name, Email: staff.id + "@example.test"})
		create(&models.UserTenant{TenantID: tenant, UserID: staff.id, Role: staff.role})
		create(&models.ZaloWhitelist{ID: uuid.NewString(), TenantID: tenant, ChannelID: channelID, UserID: staff.id, ZaloUserID: staff.zalo, Name: staff.name, Status: "active"})
		if staff.id != manager {
			whitelist := models.ZaloWhitelist{ID: uuid.NewString(), TenantID: tenant, ChannelID: oaID, UserID: staff.id, ZaloUserID: staff.zalo, Name: staff.name, Status: "active"}
			create(&whitelist)
			create(&models.CRMGroupEmployee{GroupID: group.ID, ZaloWhitelistID: whitelist.ID})
		}
		create(&models.PersonalZaloThreadApproval{ChannelID: channelID,
			AccountExternalID: account, ThreadType: personalZaloThreadUser, ThreadID: staff.zalo, Present: true,
			Status: personalZaloApproved, FirstSeenAt: now.Add(-time.Hour)})
	}
	agent, err := agents.SaveAgent(ctx, tenant, manager, agents.Agent{Key: "dong-nghiep-test", Name: "Đồng nghiệp",
		Audience: agents.AudienceStaff, IsActive: true, SystemPrompt: "Hỗ trợ việc nội bộ.",
		Tools: []string{agents.ToolInternalWorkCommit, agents.ToolInternalWorkFind, agents.ToolInternalWorkPlan}})
	must(err)
	team, err := agents.SaveTeam(ctx, tenant, manager, agents.TeamInput{Name: "Đồng nghiệp", DefaultAgentID: agent.ID,
		Members: []agents.MemberInput{{AgentID: agent.ID, Enabled: true}}})
	must(err)
	must(db.DB.Model(&channel).Update("ai_team_id", team.ID).Error)
	must(agents.SetEnabled(ctx, tenant, manager, true))
	permission := &engine.GroupPermissionContext{
		TenantID: tenant, ChannelID: channelID, ZaloUserID: managerZalo, AgentType: agents.TierPrivate,
		PersonalZalo: true, AgentKey: agent.Key, AgentTools: agent.Tools,
	}
	if got := visibleDongNghiepMCPTools(ctx, tenant, agents.TierPrivate, mcpTurn{}); len(got) != 0 {
		t.Fatalf("unsigned discovery = %+v", got)
	}
	if got := visibleDongNghiepMCPTools(ctx, tenant, agents.TierPrivate, mcpTurn{permissions: permission}); len(got) != 2 {
		t.Fatalf("verified staff discovery = %+v", got)
	}
	permission.GroupChat = true
	if got := visibleDongNghiepMCPTools(ctx, tenant, agents.TierPrivate, mcpTurn{permissions: permission}); len(got) != 0 {
		t.Fatalf("group discovery = %+v", got)
	}
	permission.GroupChat = false
	rejected := handleDongNghiepMCPTool(ctx, tenant, agents.TierPrivate, permission, agents.ToolInternalWorkCommit, nil)
	raw, err := json.Marshal(rejected)
	must(err)
	if !strings.Contains(string(raw), "confirmed_user_turn_required") {
		t.Fatalf("unconfirmed tool write = %s", raw)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	handler := newPersonalZaloChatbotHandler(&config.Config{EncryptionKey: stockFixtureSigningKey}, func() time.Time { return now })
	router.POST("/turn", func(c *gin.Context) {
		c.Set("internal_request_id", c.GetHeader("X-Request-ID"))
		handler(c)
	})
	send := func(turn personalZaloChatbotRequest) map[string]string {
		t.Helper()
		payload, err := json.Marshal(turn)
		must(err)
		request := httptest.NewRequest(http.MethodPost, "/turn", bytes.NewReader(payload))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-Request-ID", turn.RequestID)
		res := httptest.NewRecorder()
		router.ServeHTTP(res, request)
		if res.Code != http.StatusOK {
			t.Fatalf("turn %q status %d: %s", turn.Text, res.Code, res.Body.String())
		}
		var result map[string]string
		must(json.Unmarshal(res.Body.Bytes(), &result))
		return result
	}
	turn := func(sender, text string) personalZaloChatbotRequest {
		now = now.Add(time.Second)
		return personalZaloChatbotRequest{SchemaVersion: personalZaloDirectProtocol, TenantID: tenant, ChannelID: channelID,
			AccountExternalID: account, ThreadType: personalZaloThreadUser, ThreadID: sender, SenderID: sender,
			RequestID: uuid.NewString(), MessageID: uuid.NewString(), Text: text, SentAt: now}
	}
	start := turn(managerZalo, "Chào @Bbi Mia Mỹ Anh và @Bbi - Châu Châu. Hạn thông báo khách về 3 CTKM KM2702, KM2701, KM2612 (file PDF) là 15:00 hôm nay. Hai bạn đã báo khách mình phụ trách chưa?")
	// Personal Zalo direct messages ordinarily have text tags only. A native
	// UID in the source account must not depend on a numerically equal OA UID.
	foreignUID := models.ZaloWhitelist{ID: uuid.NewString(), TenantID: tenant, ChannelID: oaID, UserID: chau,
		ZaloUserID: "99118", Name: "Nguồn OA khác", Status: "active"}
	create(&foreignUID)
	foreignMention := start
	foreignMention.Mentions = []engine.InternalWorkMention{{UserID: foreignUID.ZaloUserID, DisplayName: foreignUID.Name}}
	if _, _, _, _, err := resolveDongNghiepAssignees(ctx, foreignMention, channel, manager, "", false); err == nil {
		t.Fatal("OA UID used as a Personal Zalo UID")
	}
	must(db.DB.Delete(&foreignUID).Error)
	first := send(start)
	if !strings.Contains(first["reply"], "gửi các file PDF") {
		t.Fatalf("clarification = %v", first)
	}
	attachment := turn(managerZalo, "")
	for _, pdf := range []string{"KM2702.pdf", "KM2701.pdf", "KM2612.pdf"} {
		attachment.SourceAttachments = append(attachment.SourceAttachments, models.WorkAttachmentSource{MessageID: attachment.MessageID,
			Type: "file", Name: pdf, URL: "https://file.zalo.me/" + pdf})
	}
	preview := send(attachment)
	if !strings.Contains(preview["reply"], "2 thẻ") || !strings.Contains(preview["reply"], "3 file") ||
		!strings.Contains(preview["reply"], "15:00") || !strings.Contains(preview["reply"], "14:30") {
		t.Fatalf("preview = %v", preview)
	}
	groupPreview := send(turn(managerZalo, "Gửi vào nhóm: Nhóm khuyến mãi nội bộ"))
	if !strings.Contains(groupPreview["reply"], "gửi vào nhóm nội bộ Nhóm khuyến mãi nội bộ") ||
		!strings.Contains(groupPreview["reply"], "tag người phụ trách") {
		t.Fatalf("group preview = %v", groupPreview)
	}
	var cards int64
	must(db.DB.Model(&models.ManagedInternalWork{}).Where("tenant_id = ?", tenant).Count(&cards).Error)
	if cards != 0 {
		t.Fatalf("cards without confirmation = %d", cards)
	}
	changeUID := func(uid string) {
		t.Helper()
		must(db.DB.Model(&models.ZaloWhitelist{}).Where("channel_id = ? AND user_id = ?", oaID, chau).
			Update("zalo_user_id", uid).Error)
	}
	changeUID("99119")
	if rejected := send(turn(managerZalo, "Giao việc")); !strings.Contains(rejected["reply"], "Chưa thể giao việc") {
		t.Fatalf("relinked UID accepted after preview: %v", rejected)
	}
	must(db.DB.Model(&models.ManagedInternalWork{}).Where("tenant_id = ?", tenant).Count(&cards).Error)
	if cards != 0 {
		t.Fatalf("cards after changed UID = %d", cards)
	}
	changeUID(chauZalo)
	if refreshed := send(turn(managerZalo, "Gửi vào nhóm: Nhóm khuyến mãi nội bộ")); !strings.Contains(refreshed["reply"], "tag người phụ trách") {
		t.Fatalf("updated preview = %v", refreshed)
	}
	confirmation := turn(managerZalo, "Giao việc")
	posted := send(confirmation)
	if !strings.Contains(posted["reply"], "Đã giao 2 việc") {
		t.Fatalf("confirmation = %v", posted)
	}
	confirmation.RequestID = uuid.NewString()
	if replay := send(confirmation); replay["reply"] != posted["reply"] {
		t.Fatalf("replay = %v", replay)
	}

	items, err := casework.ListManagedWork(ctx, casework.ManagedWorkScope{TenantID: tenant, UserID: manager})
	must(err)
	if len(items) != 2 {
		t.Fatalf("items = %+v", items)
	}
	byAssignee := map[string]casework.ManagedWorkView{}
	for _, item := range items {
		if item.AttachmentCount != 3 || item.BatchID != items[0].BatchID || item.DeliveryGroupID != group.ID {
			t.Fatalf("group+files = %+v", item)
		}
		byAssignee[item.AssigneeID] = item
	}
	if byAssignee[mia].AssigneeZaloID != miaZalo || byAssignee[chau].AssigneeZaloID != chauZalo {
		t.Fatalf("incorrect final OA UIDs: %+v", byAssignee)
	}
	miaRef, chauRef := byAssignee[mia].DisplayRef(), byAssignee[chau].DisplayRef()
	if reply := send(turn(miaZalo, miaRef+" đã xong")); !strings.Contains(reply["reply"], "hoàn thành") {
		t.Fatalf("Mia progress = %v", reply)
	}
	if reply := send(turn(chauZalo, chauRef+" chưa xong, dự kiến 14:50 hôm nay")); !strings.Contains(reply["reply"], "14:50") {
		t.Fatalf("Châu progress = %v", reply)
	}
	if reply := send(turn(managerZalo, "Việc KM2702 tới đâu rồi?")); !strings.Contains(reply["reply"], "Đã xong") || !strings.Contains(reply["reply"], "14:50") {
		t.Fatalf("lookup = %v", reply)
	}
	create(&models.AppSetting{ID: uuid.NewString(), TenantID: tenant, SettingKey: "chatbot_active", ValuePlain: "false"})
	if _, enabled, err := loadDongNghiepScope(ctx, turn(managerZalo, "Giao việc")); err != nil || enabled {
		t.Fatalf("disabled personal chatbot enabled=%v err=%v", enabled, err)
	}
	if got := visibleDongNghiepMCPTools(ctx, tenant, agents.TierPrivate, mcpTurn{permissions: permission}); len(got) != 0 {
		t.Fatalf("disabled personal chatbot tools = %+v", got)
	}
}
