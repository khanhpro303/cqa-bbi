package handlers

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// callDongNghiepTool runs one internal_work tool call as the agent would and
// returns the decoded JSON body and whether the tool refused.
func callDongNghiepTool(t *testing.T, ctx context.Context, tenant string, permission *engine.GroupPermissionContext,
	name string, args map[string]any) (map[string]any, bool) {
	t.Helper()
	raw := map[string]json.RawMessage{}
	for key, value := range args {
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		raw[key] = encoded
	}
	result := handleDongNghiepMCPTool(ctx, tenant, agents.TierPrivate, permission, name, raw)
	content := result["content"].([]gin.H)
	var body map[string]any
	if err := json.Unmarshal([]byte(content[0]["text"].(string)), &body); err != nil {
		t.Fatalf("%s body: %v", name, err)
	}
	return body, result["isError"].(bool)
}

func TestPersonalZaloDongNghiepAgentToolsMySQL(t *testing.T) {
	tenant := connectAgentsConsoleMySQL(t)
	ctx := context.Background()
	// Saturday 12/12/2026 14:00 in Vietnam.
	now := time.Date(2026, 12, 12, 7, 0, 0, 0, time.UTC)
	previousClock := dongNghiepClock
	dongNghiepClock = func() time.Time { return now }
	t.Cleanup(func() { dongNghiepClock = previousClock })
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
			&models.InternalWorkManagerReport{}, &models.InternalWorkAttachment{}, &models.CustomerCaseEvent{},
			&models.ManagedInternalWork{}, &models.InternalWorkBatch{}, &models.CustomerCase{}, &models.ZaloWhitelist{},
			&models.AppSetting{}, &models.UserTenant{}, &models.Channel{}} {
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
		whitelist := models.ZaloWhitelist{ID: uuid.NewString(), TenantID: tenant, ChannelID: oaID, UserID: staff.id, ZaloUserID: staff.zalo, Name: staff.name, Status: "active"}
		create(&whitelist)
		if staff.id != manager {
			create(&models.CRMGroupEmployee{GroupID: group.ID, ZaloWhitelistID: whitelist.ID})
		}
		create(&models.PersonalZaloThreadApproval{ChannelID: channelID,
			AccountExternalID: account, ThreadType: personalZaloThreadUser, ThreadID: staff.zalo, Present: true,
			Status: personalZaloApproved, FirstSeenAt: now.Add(-time.Hour)})
	}
	tools := []string{agents.ToolInternalWorkCommit, agents.ToolInternalWorkFind, agents.ToolInternalWorkPlan,
		agents.ToolInternalWorkProgress, agents.ToolInternalWorkReminder}
	agent, err := agents.SaveAgent(ctx, tenant, manager, agents.Agent{Key: "dong-nghiep-test", Name: "Đồng nghiệp",
		Audience: agents.AudienceStaff, IsActive: true, SystemPrompt: "Hỗ trợ việc nội bộ.", Tools: tools})
	must(err)
	team, err := agents.SaveTeam(ctx, tenant, manager, agents.TeamInput{Name: "Đồng nghiệp", DefaultAgentID: agent.ID,
		Members: []agents.MemberInput{{AgentID: agent.ID, Enabled: true}}})
	must(err)
	must(db.DB.Model(&channel).Update("ai_team_id", team.ID).Error)
	must(agents.SetEnabled(ctx, tenant, manager, true))
	// signed is the token of one staff message: each message has its own
	// turn ID, as the personal Zalo grant signs it.
	signed := func(sender string) *engine.GroupPermissionContext {
		return &engine.GroupPermissionContext{
			TenantID: tenant, ChannelID: channelID, ZaloUserID: sender, AgentType: agents.TierPrivate,
			PersonalZalo: true, AgentKey: agent.Key, AgentTools: agent.Tools, InternalWorkTurnID: "pz-" + uuid.NewString(),
		}
	}
	permission := signed(managerZalo)
	if got := visibleDongNghiepMCPTools(ctx, tenant, agents.TierPrivate, mcpTurn{}); len(got) != 0 {
		t.Fatalf("unsigned discovery = %+v", got)
	}
	if got := visibleDongNghiepMCPTools(ctx, tenant, agents.TierPrivate, mcpTurn{permissions: permission}); len(got) != 5 {
		t.Fatalf("verified staff discovery = %+v", got)
	}
	permission.GroupChat = true
	if got := visibleDongNghiepMCPTools(ctx, tenant, agents.TierPrivate, mcpTurn{permissions: permission}); len(got) != 0 {
		t.Fatalf("group discovery = %+v", got)
	}
	permission.GroupChat = false

	// A staff record with no CQA account is still staff: the agent is told why
	// it has no internal work tools, and a call to one says the same.
	const unlinkedZalo = "99114"
	create(&models.ZaloWhitelist{ID: uuid.NewString(), TenantID: tenant, ChannelID: channelID, ZaloUserID: unlinkedZalo, Name: "Chưa gắn", Status: "active"})
	must(db.DB.Take(&channel, "id = ?", channelID).Error)
	turnPlan, err := agents.PlanTurn(ctx, tenant, channelID, agents.TierPrivate)
	must(err)
	for _, tc := range []struct {
		zalo           string
		served, linked bool
	}{{managerZalo, true, true}, {unlinkedZalo, false, false}} {
		if served, linked := personalZaloInternalWorkServed(ctx, channel, personalZaloChatbotRequest{SenderID: tc.zalo}, turnPlan, false); served != tc.served || linked != tc.linked {
			t.Fatalf("%s: served=%v linked=%v", tc.zalo, served, linked)
		}
		// One recognition: the 1:1 turn and the transactional recheck agree.
		staff, err := engine.ResolveZaloStaff(ctx, channel, tc.zalo)
		must(err)
		again, err := dongNghiepStaffUser(db.DB, channel, tc.zalo, false)
		must(err)
		if !staff.Known() || staff.UserID != again {
			t.Fatalf("%s: turn says %q, recheck %q", tc.zalo, staff.UserID, again)
		}
	}
	if got := visibleDongNghiepMCPTools(ctx, tenant, agents.TierPrivate, mcpTurn{permissions: signed(unlinkedZalo)}); len(got) != 0 {
		t.Fatalf("unlinked staff discovery = %+v", got)
	}
	if body, refused := callDongNghiepTool(t, ctx, tenant, signed(unlinkedZalo), agents.ToolInternalWorkFind, nil); !refused ||
		body["error"] != "forbidden_token" || body["message"] != engine.StaffAccountUnlinked {
		t.Fatalf("unlinked staff call = %v", body)
	}

	// The manager sends the three PDFs, then the message the agent reads.
	turn := func(sender, text string) personalZaloChatbotRequest {
		now = now.Add(time.Second)
		return personalZaloChatbotRequest{SchemaVersion: personalZaloDirectProtocol, TenantID: tenant, ChannelID: channelID,
			AccountExternalID: account, ThreadType: personalZaloThreadUser, ThreadID: sender, SenderID: sender,
			RequestID: uuid.NewString(), MessageID: uuid.NewString(), Text: text, SentAt: now}
	}
	files := turn(managerZalo, "")
	for _, pdf := range []string{"KM2702.pdf", "KM2701.pdf", "KM2612.pdf"} {
		files.SourceAttachments = append(files.SourceAttachments, models.WorkAttachmentSource{MessageID: files.MessageID,
			Type: "file", Name: pdf, URL: "https://file.zalo.me/" + pdf})
	}
	must(notePersonalZaloDongNghiep(ctx, files, now))
	message := turn(managerZalo, "Chào @Bbi Mia Mỹ Anh và @Bbi - Châu Châu. Hạn thông báo khách về 3 CTKM KM2702, KM2701, KM2612 (file PDF) là 15:00 hôm nay.")
	message.Mentions = []engine.InternalWorkMention{{UserID: miaZalo, DisplayName: "Bbi Mia Mỹ Anh"}}
	must(notePersonalZaloDongNghiep(ctx, message, now))

	// Names the agent cannot resolve come back as problems with the staff list.
	unknown, refused := callDongNghiepTool(t, ctx, tenant, permission, agents.ToolInternalWorkPlan, map[string]any{
		"assignees": []string{"Mai"}, "title": "Báo khách 3 CTKM", "due_at": "2026-12-12 15:00"})
	if refused || unknown["ready"] != false || !strings.Contains(dongNghiepJSON(t, unknown["problems"]), "assignee_not_found") ||
		len(unknown["assignable_staff"].([]any)) != 3 {
		t.Fatalf("unknown assignee = %v", unknown)
	}
	ambiguous, _ := callDongNghiepTool(t, ctx, tenant, permission, agents.ToolInternalWorkPlan, map[string]any{
		"assignees": []string{"Bbi"}, "title": "Báo khách 3 CTKM", "due_at": "2026-12-12 13:00"})
	if !strings.Contains(dongNghiepJSON(t, ambiguous["problems"]), "assignee_ambiguous") ||
		!strings.Contains(dongNghiepJSON(t, ambiguous["problems"]), "due_at_passed") {
		t.Fatalf("ambiguous name and past due = %v", ambiguous)
	}

	planArgs := map[string]any{
		"assignees": []string{"@Bbi Mia Mỹ Anh", "chau chau"}, "title": "Báo khách 3 CTKM KM2702, KM2701, KM2612",
		"detail": "Hạn thông báo khách về 3 CTKM KM2702, KM2701, KM2612 là 15:00 hôm nay. Bạn nào chưa xong cho mình biết khi nào xong nha.",
		"due_at": "2026-12-12 15:00", "remind_at": "2026-12-12 14:30", "files": []string{"all"}, "group": "nhóm khuyến mãi nội bộ",
	}
	plan, refused := callDongNghiepTool(t, ctx, tenant, permission, agents.ToolInternalWorkPlan, planArgs)
	summary, _ := plan["summary"].(map[string]any)
	if refused || plan["ready"] != true || plan["plan_id"] == "" || summary["due"] != "15:00 12/12/2026" ||
		summary["remind_at"] != "14:30 12/12/2026" || len(summary["files"].([]any)) != 3 ||
		len(summary["assignees"].([]any)) != 2 || summary["group"] != "Nhóm khuyến mãi nội bộ" {
		t.Fatalf("plan = %v", plan)
	}
	planID := plan["plan_id"].(string)
	// The same message that drafted the plan cannot confirm it.
	if body, refused := callDongNghiepTool(t, ctx, tenant, permission, agents.ToolInternalWorkCommit,
		map[string]any{"plan_id": planID}); !refused || body["error"] != "confirm_in_a_later_message" {
		t.Fatalf("same-turn commit = %v", body)
	}
	var cards int64
	must(db.DB.Model(&models.ManagedInternalWork{}).Where("tenant_id = ?", tenant).Count(&cards).Error)
	if cards != 0 {
		t.Fatalf("cards before confirmation = %d", cards)
	}
	now = now.Add(time.Minute)
	confirmation := signed(managerZalo)
	committed, refused := callDongNghiepTool(t, ctx, tenant, confirmation, agents.ToolInternalWorkCommit, map[string]any{"plan_id": planID})
	if refused || committed["count"] != float64(2) {
		t.Fatalf("commit = %v", committed)
	}
	again, refused := callDongNghiepTool(t, ctx, tenant, confirmation, agents.ToolInternalWorkCommit, map[string]any{"plan_id": planID})
	if refused || again["already_created"] != true || again["count"] != float64(2) {
		t.Fatalf("retried commit = %v", again)
	}
	for _, item := range committed["created"].([]any) {
		if !strings.Contains(dongNghiepJSON(t, again["created"]), item.(map[string]any)["ref"].(string)) {
			t.Fatalf("retried commit %v lacks %v", again, item)
		}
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
	var dueReports int64
	must(db.DB.Model(&models.InternalWorkManagerReport{}).Where("tenant_id = ? AND batch_id = ? AND kind = ? AND next_run_at = ?",
		tenant, items[0].BatchID, casework.ManagedReportDue, time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)).Count(&dueReports).Error)
	if dueReports != 1 {
		t.Fatalf("due report rows = %d", dueReports)
	}
	miaRef, chauRef := byAssignee[mia].DisplayRef(), byAssignee[chau].DisplayRef()

	// Mia answers "Em xong rồi ạ": the agent looks up her open work, then
	// marks it done.
	miaTurn := signed(miaZalo)
	mine, _ := callDongNghiepTool(t, ctx, tenant, miaTurn, agents.ToolInternalWorkFind, map[string]any{"mine": "assigned_to_me"})
	if mine["count"] != float64(1) || !strings.Contains(dongNghiepJSON(t, mine["items"]), miaRef) {
		t.Fatalf("Mia's open work = %v", mine)
	}
	if done, refused := callDongNghiepTool(t, ctx, tenant, miaTurn, agents.ToolInternalWorkProgress,
		map[string]any{"ref": miaRef, "status": "resolved"}); refused || done["assigner_notified"] != true {
		t.Fatalf("Mia progress = %v", done)
	}
	chauTurn := signed(chauZalo)
	if body, refused := callDongNghiepTool(t, ctx, tenant, chauTurn, agents.ToolInternalWorkProgress,
		map[string]any{"ref": miaRef, "status": "resolved"}); !refused || body["error"] != "not_found" {
		t.Fatalf("Châu updated Mia's card: %v", body)
	}
	if late, refused := callDongNghiepTool(t, ctx, tenant, chauTurn, agents.ToolInternalWorkProgress,
		map[string]any{"ref": chauRef, "status": "in_progress", "eta": "2026-12-12 14:50", "note": "còn 2 khách chưa nghe máy"}); refused ||
		!strings.Contains(dongNghiepJSON(t, late["updated"]), "14:50 12/12/2026") {
		t.Fatalf("Châu progress = %v", late)
	}
	var progress models.InternalWorkManagerReport
	must(db.DB.Where("tenant_id = ? AND batch_id = ? AND kind = ?", tenant, items[0].BatchID, casework.ManagedReportProgress).Take(&progress).Error)
	changes := casework.DecodeManagedReportChanges(progress.Changes)
	if progress.NextRunAt == nil || len(changes) != 2 || changes[1].Note != "còn 2 khách chưa nghe máy" {
		t.Fatalf("progress report = %+v changes=%+v", progress, changes)
	}

	// "KM2702 tới đâu rồi?"
	status, _ := callDongNghiepTool(t, ctx, tenant, signed(managerZalo), agents.ToolInternalWorkFind,
		map[string]any{"query": "KM2702", "scope": "all"})
	if status["count"] != float64(2) || status["done"] != float64(1) {
		t.Fatalf("lookup = %v", status)
	}
	if body, refused := callDongNghiepTool(t, ctx, tenant, signed(managerZalo), agents.ToolInternalWorkReminder,
		map[string]any{"ref": chauRef, "now": true}); refused {
		t.Fatalf("remind now = %v", body)
	}
	var manual int64
	must(db.DB.Model(&models.InternalWorkReminderSchedule{}).Where("tenant_id = ? AND case_id = ? AND kind = ? AND is_active = ?",
		tenant, byAssignee[chau].ID, "manual", true).Count(&manual).Error)
	if manual != 1 {
		t.Fatalf("manual reminders = %d", manual)
	}
	if body, refused := callDongNghiepTool(t, ctx, tenant, chauTurn, agents.ToolInternalWorkReminder,
		map[string]any{"ref": chauRef, "stop": true}); !refused || body["error"] != "permission_denied" {
		t.Fatalf("assignee changed the reminders: %v", body)
	}

	directDraft, refused := callDongNghiepTool(t, ctx, tenant, signed(managerZalo), agents.ToolInternalWorkPlan, map[string]any{
		"assignees": []string{"Châu Châu"}, "title": "Báo Châu qua Đồng nghiệp",
		"remind_at": "2026-12-12 14:45", "reminder_channel": "OA nội bộ",
	})
	directSummary, _ := directDraft["summary"].(map[string]any)
	if refused || directDraft["ready"] != true || directSummary["assignment_channel"] != channel.Name ||
		directSummary["report_channel"] != channel.Name || directSummary["reminder_channel"] != "OA nội bộ" {
		t.Fatalf("direct plan with alternate reminder channel = %v", directDraft)
	}
	directWork, refused := callDongNghiepTool(t, ctx, tenant, signed(managerZalo), agents.ToolInternalWorkCommit,
		map[string]any{"plan_id": directDraft["plan_id"]})
	if refused || directWork["count"] != float64(1) {
		t.Fatalf("direct commit = %v", directWork)
	}
	var directCard models.ManagedInternalWork
	must(db.DB.Where("tenant_id = ? AND batch_id = ?", tenant, directWork["batch_id"]).Take(&directCard).Error)
	if directCard.AssignmentTarget == nil || directCard.AssignmentTarget.ChannelID != channelID || directCard.AssignmentTarget.RecipientID != chauZalo ||
		directCard.ReminderTarget == nil || directCard.ReminderTarget.ChannelID != oaID {
		t.Fatalf("direct card targets = assignment %+v, reminder %+v", directCard.AssignmentTarget, directCard.ReminderTarget)
	}
	var directBatch models.InternalWorkBatch
	must(db.DB.Where("tenant_id = ? AND id = ?", tenant, directWork["batch_id"]).Take(&directBatch).Error)
	if directBatch.ReportTarget == nil || directBatch.ReportTarget.ChannelID != channelID || directBatch.ReportTarget.RecipientID != managerZalo {
		t.Fatalf("direct batch report target = %+v", directBatch.ReportTarget)
	}
	directRef := directWork["created"].([]any)[0].(map[string]any)["ref"]
	if result, refused := callDongNghiepTool(t, ctx, tenant, signed(managerZalo), agents.ToolInternalWorkReminder,
		map[string]any{"ref": directRef, "reminder_channel": "default"}); refused || result["reminder_channel"] != "default" ||
		!strings.Contains(dongNghiepJSON(t, result["updated"]), "14:45 12/12/2026") {
		t.Fatalf("resetting the channel preserved the scheduled reminder = %v", result)
	}

	must(agentswitch.Set(db.DB, tenant, false))
	if _, enabled, err := loadDongNghiepScope(ctx, turn(managerZalo, "Giao việc")); err != nil || enabled {
		t.Fatalf("disabled personal chatbot enabled=%v err=%v", enabled, err)
	}
	if got := visibleDongNghiepMCPTools(ctx, tenant, agents.TierPrivate, mcpTurn{permissions: permission}); len(got) != 0 {
		t.Fatalf("disabled personal chatbot tools = %+v", got)
	}
}

func dongNghiepJSON(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}
