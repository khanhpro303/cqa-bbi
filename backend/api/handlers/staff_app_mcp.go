package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/workers"
)

// app_find, app_do and give_agent_work in a staff member's own Zalo chat with
// the bot are those of the in-app chat: the same pages, buttons, agents and
// rights (app_chat_pages.go, app_chat_agents.go). A Zalo chat has no card to
// confirm on, so what an action would do is read back whole by the app itself
// and waits for a yes in a later message, as an email to a customer does
// (customer_email_mcp.go); app_commit then carries it out. What a word in a
// chat is not enough for stays in the app (appPageAction.InApp).

// staffAppCaller is a verified staff member in their own Zalo chat, with the
// rights they have in the app now.
type staffAppCaller struct {
	internalNoticeCaller
	agentKey string
	person   workspacePerson
	pages    *appPages
}

func (c staffAppCaller) actions(tx *gorm.DB) *gorm.DB {
	return c.drafts(tx).Where("kind IN ?", draftedActions.kinds)
}

// staffAppMCPCaller is the staff member the turn was signed for, when tool came
// with it.
func staffAppMCPCaller(ctx context.Context, tenantID, agentType string, p *engine.GroupPermissionContext, tool string) (staffAppCaller, bool, error) {
	var none staffAppCaller
	app := servedAppChat.Load()
	if app == nil || app.pages == nil || p == nil || p.AgentKey == "" || p.AgentTaskID != "" || !p.ToolAllowed(tool) ||
		(p.StaffMessage == nil && (p.InternalWorkTurnID == "" || p.InternalWorkTurnAt <= 0)) {
		return none, false, nil
	}
	staff, ok := internalNoticeCaller{}, false
	if m := p.StaffMessage; m != nil {
		staff, ok = internbotStaffCaller(ctx, tenantID, agentType, p, *m)
	} else {
		staff, ok = internalGroupMCPCaller(ctx, tenantID, agentType, p)
	}
	if !ok {
		return none, false, nil
	}
	person, err := appChatPerson(ctx, appchat.Owner{TenantID: tenantID, UserID: staff.userID})
	if err != nil || person.role == "" {
		return none, false, err
	}
	person.from = fromZalo
	return staffAppCaller{internalNoticeCaller: staff, agentKey: p.AgentKey, person: person, pages: app.pages}, true, nil
}

// messageActions are the buttons message_customer presses in this chat.
var messageActions = []string{"message_send", "message_cancel"}

// offers are the buttons app_do presses here, and the ones that stay in the
// app.
func (c staffAppCaller) offers() (here, inApp []appPageAction) {
	for _, action := range c.pages.offers(c.person) {
		switch {
		case slices.Contains(messageActions, action.Name):
		case action.InApp.Why != "" && action.InApp.When == nil:
			inApp = append(inApp, action)
		default:
			here = append(here, action)
		}
	}
	return here, inApp
}

// givesWork reports whether the member may give the company's agents work, as
// the in-app chat decides it.
func (c staffAppCaller) givesWork() bool {
	return agents.AppChatRuleFor(agents.ToolGiveAgentWork).Allows(c.person.role, c.person.may)
}

func staffAppFindTool(modules []appPageModule) erpMCPTool {
	spec := appPageFindTool(nil, modules)
	return worded(toolWords(engine.PromptToolAppFindZalo, appPageFindWords(modules, false)), erpMCPTool{Name: spec.Name, InputSchema: spec.Parameters})
}

func staffAppDoTool(offers []appPageAction) erpMCPTool {
	spec := appPageDoTool(nil, offers)
	return worded(toolWords(engine.PromptToolAppDoZalo, nil), erpMCPTool{Name: spec.Name, InputSchema: spec.Parameters})
}

func staffGiveWorkTool() erpMCPTool {
	spec := appChatGiveMCPTool(nil)
	schemaObject(spec.Parameters["properties"])["conversation_id"] = gin.H{"type": "string",
		"description": "Hội thoại khách mà việc này xử lý: id lấy từ app_find module=conversations. Agent đọc được hội thoại đó và soạn được tin trả lời để người giao duyệt, nhưng việc như vậy không tìm được trên web. Việc không cần đọc hội thoại nào thì bỏ trống."}
	return worded(toolWords(engine.PromptToolGiveAgentWorkZalo, nil), erpMCPTool{Name: spec.Name, InputSchema: spec.Parameters})
}

func staffAppCommitTool() erpMCPTool {
	return worded(toolWords(engine.PromptToolAppCommit, nil), erpMCPTool{
		Name: agents.ToolAppCommit,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"draft_id": map[string]any{"type": "string", "description": "draft_id của bản nháp. Không còn thấy trong hội thoại thì để trống: kết quả trả lại các bản đang chờ để đối chiếu."},
				"discard":  map[string]any{"type": "boolean", "description": "true: bỏ bản nháp, không làm."},
			},
			"additionalProperties": false,
		},
	})
}

func visibleStaffAppMCPTools(ctx context.Context, tenantID, agentType string, turn mcpTurn) []erpMCPTool {
	if turn.permissions == nil || len(turn.filter([]erpMCPTool{{Name: agents.ToolAppFind}})) == 0 {
		return nil
	}
	caller, ok, err := staffAppMCPCaller(ctx, tenantID, agentType, turn.permissions, agents.ToolAppFind)
	if err != nil {
		log.Printf("[staff-app] tenant %s: list: %v", tenantID, err)
	}
	if err != nil || !ok {
		return nil
	}
	var tools []erpMCPTool
	if modules := caller.pages.readable(caller.person); len(modules) > 0 {
		tools = append(tools, staffAppFindTool(modules))
	}
	offers, _ := caller.offers()
	if len(offers) > 0 {
		tools = append(tools, staffAppDoTool(offers))
	}
	if caller.givesWork() {
		tools = append(tools, staffGiveWorkTool())
	}
	if len(offers) > 0 || caller.givesWork() {
		tools = append(tools, staffAppCommitTool().and(caller.waitingNote(ctx)))
	}
	return turn.filter(tools)
}

// waitingNote tells the agent which actions wait in this chat: the yes may come
// in a new session, which holds nothing of the draft.
func (c staffAppCaller) waitingNote(ctx context.Context) string {
	var rows []models.CustomerEmail
	if err := c.actions(db.DB.WithContext(ctx)).Select("id", "customer_name", "subject", "shown_at").Where("status = ? AND expires_at > ?", models.WorkNoticeDraft, dongNghiepClock()).
		Order("created_at, id").Limit(5).Find(&rows).Error; err != nil {
		log.Printf("[staff-app] channel %s: read what waits: %v", c.scope.channel.ID, err)
	}
	if len(rows) == 0 {
		return ""
	}
	note := "\nBản nháp đang chờ chính nhân viên này duyệt trong chat:"
	var shown time.Time
	for _, row := range rows {
		if row.ShownAt != nil && row.ShownAt.After(shown) {
			shown = *row.ShownAt
		}
		note += "\n- draft_id " + row.ID + ", " + staffActionLine(row)
	}
	return note + strings.NewReplacer("đồng ý gửi thao tác", "đồng ý làm thao tác", "thì chưa gửi", "thì chưa làm").Replace(c.waitsBeside(ctx, draftedActions, shown))
}

// isStaffAppTool reports whether name is one of the tools of this file. The
// in-app chat serves its own app_find, app_do and give_agent_work itself.
func isStaffAppTool(name string) bool {
	return slices.Contains([]string{agents.ToolAppFind, agents.ToolAppDo, agents.ToolGiveAgentWork, agents.ToolAppCommit}, name)
}

func handleStaffAppTool(ctx context.Context, tenantID, agentType string, p *engine.GroupPermissionContext, name string, raw map[string]json.RawMessage) gin.H {
	result := func(body gin.H, failed bool) gin.H {
		data, _ := json.Marshal(body)
		return erpMCPResult(data, failed)
	}
	caller, ok, err := staffAppMCPCaller(ctx, tenantID, agentType, p, name)
	if err == nil && !ok {
		message := "Chỉ nhân viên có tài khoản CQA làm được việc này, trong chat riêng với bot."
		if staffAccountUnlinked(ctx, tenantID, agentType, p) {
			message = engine.StaffAccountUnlinked
		}
		return result(gin.H{"error": "forbidden_scope", "message": message}, true)
	}
	var answer gin.H
	if err == nil {
		switch name {
		case agents.ToolAppFind:
			answer, err = findStaffAppItems(ctx, caller, raw)
		case agents.ToolAppDo, agents.ToolGiveAgentWork:
			answer, err = draftStaffAction(ctx, caller, name, raw)
		default:
			var args struct {
				DraftID string `json:"draft_id"`
				Discard bool   `json:"discard"`
			}
			if !decodeToolArgs(raw, &args) {
				return result(gin.H{"error": "invalid_arguments", "message": "Tham số không hợp lệ."}, true)
			}
			id := strings.TrimSpace(args.DraftID)
			switch {
			case args.Discard:
				answer, err = discardStaffAction(ctx, caller, id)
			case p.SecondBrain != nil && p.SecondBrain.OnlyNote:
				err = notDone("tin này nói về lưu ghi chú, chưa phải đồng ý làm thao tác đang chờ. Hỏi lại nhân viên về thao tác đó.")
			default:
				answer, err = commitStaffAction(ctx, caller, id)
			}
		}
	}
	var refused agenttask.ProposalRefused
	switch {
	case errors.As(err, &refused):
		return result(gin.H{"error": "refused", "message": "Chưa làm gì: " + refused.Reason}, true)
	case err != nil:
		body := appChatRefusalBody(name, err)
		if message, ok := body["message"].(string); ok {
			body["message"] = staffActionWords.Replace(message)
		}
		return result(body, true)
	}
	return result(answer, false)
}

// staffActionWords turns what the app says to the in-app chat into the words of
// a chat without cards.
var staffActionWords = strings.NewReplacer(
	"từ lúc thẻ được soạn", "từ lúc bản nháp được soạn", "Nhờ trợ lý soạn lại để xem nội dung mới", "Soạn lại để nhân viên xem nội dung mới", "Nhờ trợ lý soạn lại", "Soạn lại")

// findStaffAppItems answers app_find, and says which buttons of the page stay
// in the app.
func findStaffAppItems(ctx context.Context, caller staffAppCaller, raw map[string]json.RawMessage) (gin.H, error) {
	found, err := caller.pages.find(ctx, caller.person, raw)
	if err != nil {
		return nil, appPageRefusal(err)
	}
	module, _ := found["module"].(string)
	here, inApp := caller.offers()
	found["actions"] = describeAppPageActions(here, module)
	elsewhere := []string{}
	for _, action := range inApp {
		if action.Module == module {
			elsewhere = append(elsewhere, strings.TrimSuffix(action.Does, ".")+". "+action.InApp.Why)
		}
	}
	for _, action := range here {
		if action.Module == module && action.InApp.Why != "" {
			elsewhere = append(elsewhere, action.Name+" để "+action.InApp.Uses+". "+action.InApp.Why)
		}
	}
	if len(elsewhere) > 0 {
		found["only_in_app"] = elsewhere
	}
	if slices.ContainsFunc(appPageActions, func(action appPageAction) bool {
		return action.Module == module && slices.Contains(messageActions, action.Name)
	}) {
		found["messages"] = "Gửi, hẹn giờ, đổi hay hủy tin cho khách thì dùng message_customer, nếu có."
	}
	return found, nil
}

// draftStaffAction keeps what a card of the in-app chat would do for the
// person's yes. What an earlier message left waiting is dropped, so a later yes
// can only mean what they were asked last.
func draftStaffAction(ctx context.Context, caller staffAppCaller, tool string, raw map[string]json.RawMessage) (gin.H, error) {
	tenantID := caller.scope.channel.TenantID
	var prepared appChatDraft
	var err error
	switch {
	case tool == agents.ToolGiveAgentWork && !caller.givesWork():
		return nil, errPermissionDenied
	case tool == agents.ToolGiveAgentWork:
		prepared, err = prepareAppChatAgentWork(ctx, caller.person, "", raw)
	default:
		var in struct {
			Action string `json:"action"`
		}
		if decodeToolArgs(raw, &in) && slices.Contains(messageActions, strings.TrimSpace(in.Action)) {
			return nil, notDone("gửi, hẹn giờ, đổi hay hủy tin cho khách thì dùng message_customer.")
		}
		prepared, err = caller.pages.prepareAppPageAction(ctx, caller.person, "", raw)
		err = appPageRefusal(err)
	}
	if err != nil {
		return nil, err
	}
	now := dongNghiepClock().UTC().Truncate(time.Millisecond)
	action := staffActionOf(tool, prepared.Card)
	readBack := engine.StaffActionReadBack(tenantID, action)
	if size := personalZaloUTF16Len(readBack); size > workers.CustomerEmailTextLimit {
		return nil, notDone("nội dung cần duyệt dài %d ký tự, quá %d ký tự nên không hiện trọn trong một tin Zalo để duyệt được. Rút gọn, hoặc mời họ nhờ Hỏi CQA trong ứng dụng hay làm ngay trên trang.", size, workers.CustomerEmailTextLimit)
	}
	row := models.CustomerEmail{
		ID: pkg.NewUUID(), TenantID: tenantID, ActorUserID: caller.userID, Kind: tool, SourceChannelID: caller.scope.channel.ID,
		SenderZaloID: caller.sender, AgentKey: caller.agentKey, DraftTurnID: caller.turnID, CustomerName: truncateRunes(prepared.Card.Subject, 500),
		Subject: truncateRunes(action.Does, 250), Args: string(prepared.Arguments), ReadBack: readBack, Status: models.WorkNoticeDraft,
		ExpiresAt: now.Add(internalNoticeOpenFor), CreatedAt: now, UpdatedAt: now,
	}
	if until := prepared.ExpiresAt; !until.IsZero() && until.Before(row.ExpiresAt) {
		row.ExpiresAt = until.UTC()
	}
	done, dropped, err := caller.keepDraft(ctx, row, sameStaffAction, nil, "Mời nhân viên duyệt hoặc bỏ bản đã soạn trước (kể cả mail, tin nhắn), rồi nhắn tiếp để soạn bản này.")
	if err != nil {
		return nil, err
	}
	if done != nil {
		return staffActionOutcome(*done, now), nil
	}
	answer := staffActionSummary(row)
	answer["status"] = models.WorkNoticeDraft
	next := "Chưa làm gì. Hệ thống tự hiện nguyên văn bản này và câu hỏi duyệt ngay dưới câu trả lời của bạn: chỉ viết một câu ngắn, không chép lại, không nói là đã làm. Họ đồng ý ở tin nhắn sau thì gọi app_commit với draft_id này."
	if len(dropped) > 0 {
		lines := make([]string, len(dropped))
		for i, before := range dropped {
			lines[i] = staffActionLine(before)
		}
		answer["dropped_not_done"] = lines
		next += " dropped_not_done là các bản nháp trước đó, đã bỏ và chưa làm: nói cho họ biết."
	}
	answer["next"] = next
	return answer, nil
}

// sameStaffAction reports whether two drafts are one wish, as two cards of the
// in-app chat are (appChatTools.supersede).
func sameStaffAction(a, b models.CustomerEmail) bool {
	if a.Kind != b.Kind || a.Args == b.Args || a.Kind != agents.ToolAppDo {
		return a.Kind == b.Kind && a.Args == b.Args
	}
	one, _, _ := readAppPageStored(json.RawMessage(a.Args))
	two, _, _ := readAppPageStored(json.RawMessage(b.Args))
	return one.ID != "" && one.Action == two.Action && one.ID == two.ID
}

// staffActionOf is a card in words: every line of it, as the app names them.
func staffActionOf(tool string, card appChatCard) engine.StaffAction {
	action := engine.StaffAction{Does: appChatWordOf(appChatToolWord(tool), "apc_a_"+card.Action), About: card.Subject, Effect: appChatWords["apc_e_"+card.Action]}
	var lines []string
	for _, field := range card.Fields {
		value := appChatFieldWord(field)
		if value == card.Subject && tool == agents.ToolGiveAgentWork {
			action.About = "" // the agent has a line of its own
		}
		gap := " "
		if strings.Contains(value, "\n") {
			gap = "\n"
		}
		lines = append(lines, appChatFieldLabel(card, field.Key)+":"+gap+value)
	}
	if card.Body != "" {
		lines = append(lines, card.Body)
	}
	action.Details = strings.Join(lines, "\n")
	return action
}

func staffActionLine(row models.CustomerEmail) string {
	if row.CustomerName == "" {
		return row.Subject
	}
	return row.Subject + ": " + dongNghiepShort(engine.UntrustedText(row.CustomerName), 120)
}

const (
	// staffActionWait is how long a yes waits for the outcome: a page that
	// takes longer goes on by itself, and a later call tells what became of it.
	staffActionWait = 25 * time.Second
	// staffActionSendingFor is when an action still running has lost its
	// process.
	staffActionSendingFor = appPageSlowTime + 30*time.Second
)

// commitStaffAction carries out the draft the person agreed to in a later
// message.
func commitStaffAction(ctx context.Context, caller staffAppCaller, id string) (gin.H, error) {
	now := dongNghiepClock().UTC().Truncate(time.Millisecond)
	found, err := caller.agreed(caller.actions(db.DB.WithContext(ctx)), id, now)
	switch {
	case err != nil:
		return nil, err
	case found.done != nil:
		return staffActionOutcome(*found.done, now), nil
	case found.row == nil:
		return nothingToCommit(found, now), nil
	}
	row := *found.row
	if taken, err := caller.claimDraft(ctx, row.ID, now); err != nil {
		return nil, err
	} else if taken != nil {
		return staffActionOutcome(*taken, now), nil
	}
	action := models.AppChatAction{ID: row.ID, TenantID: row.TenantID, UserID: row.ActorUserID, Tool: row.Kind, Arguments: json.RawMessage(row.Args)}
	// From here on it is done once or not at all, also when the turn ends.
	type ended struct {
		row   models.CustomerEmail
		again bool
	}
	end := make(chan ended, 1)
	go func() {
		run, cancel := context.WithTimeout(context.WithoutCancel(ctx), appChatRunTime(action))
		defer cancel()
		outcome := caller.runStaffAction(run, action)
		end <- ended{caller.closeDraft(ctx, row, now, outcome, staffActionWords), outcome.Again}
	}()
	select {
	case e := <-end:
		if e.again {
			return nil, notDone("ứng dụng đang bận. Bản nháp vẫn còn, gọi lại app_commit với draft_id này sau ít phút hoặc khi họ nhắn lại.")
		}
		return staffActionOutcome(e.row, now), nil
	case <-time.After(staffActionWait):
		running := row // the goroutine still reads row
		running.Status, running.AttemptedAt = models.WorkNoticeSending, &now
		return staffActionOutcome(running, now), nil
	}
}

// runStaffAction presses the button, or gives the work.
func (c staffAppCaller) runStaffAction(ctx context.Context, action models.AppChatAction) (outcome appChatOutcome) {
	defer func() {
		if problem := recover(); problem != nil { // no request stands behind it to catch this
			log.Printf("[staff-app] action %s: %v", action.ID, problem)
			outcome = appChatOutcome{Status: appchat.Unknown, Text: appPageUnsure}
		}
	}()
	if work, ok := appChatGives(action); ok {
		return giveAppChatWork(ctx, c.person, "", "zalo:"+action.ID, work, appChatDone("Đã giao việc. Khi xong hoặc cần hỏi, agent báo trong Hỏi CQA trên ứng dụng. Theo dõi ở trang Giao việc."))
	}
	return c.pages.runAppPageAction(ctx, c.person, action)
}

// discardStaffAction drops a draft the person does not want.
func discardStaffAction(ctx context.Context, caller staffAppCaller, id string) (gin.H, error) {
	gone := caller.actions(db.DB.WithContext(ctx)).Where("id = ? AND status = ?", id, models.WorkNoticeDraft).Delete(&models.CustomerEmail{})
	if gone.Error != nil {
		return nil, gone.Error
	}
	if gone.RowsAffected == 0 {
		return nil, notDone("không có bản nháp %s đang chờ. Gọi app_commit không kèm draft_id để xem các bản đang chờ và các bản đã duyệt.", id)
	}
	return gin.H{"status": "discarded", "draft_id": id, "next": "Đã bỏ bản nháp, không làm gì."}, nil
}

// nothingToCommit is the answer when this call names no draft that may be
// carried out, with what the chat did lately.
func nothingToCommit(found agreedDraft, now time.Time) gin.H {
	answer := gin.H{"status": "nothing_done"}
	next := "Lần gọi này không làm gì."
	switch {
	case len(found.waiting) > 0:
		var waiting []gin.H
		for _, row := range found.waiting {
			waiting = append(waiting, staffActionSummary(row))
		}
		answer["waiting"] = waiting
		next += " waiting là các bản nháp đang chờ. Nhân viên đã được xem nguyên văn từng bản. Họ vừa đồng ý đúng bản nào thì gọi lại app_commit với draft_id của nó. Chưa rõ bản nào thì nêu tên thao tác rồi hỏi lại."
	case found.unseen:
		next += " Nhân viên chưa kịp đọc bản đang chờ. Bản nào chưa hiện thì hệ thống hiện nguyên văn ngay dưới câu trả lời này: mời họ đọc rồi đồng ý ở tin nhắn sau, không nói là đã làm."
	case found.expired:
		next += " Bản nháp đã quá hạn 30 phút, soạn lại rồi hỏi lại."
	default:
		next += " Không có bản nháp nào đang chờ."
	}
	if len(found.sent) > 0 {
		var done []gin.H
		for _, row := range found.sent {
			done = append(done, staffActionOutcome(row, now))
		}
		answer["already_confirmed"] = done
		next += " already_confirmed là các bản họ đã đồng ý trước đó và kết quả từng bản."
	}
	answer["next"] = next
	return answer
}

func staffActionSummary(row models.CustomerEmail) gin.H {
	return gin.H{"draft_id": row.ID, "does": row.Subject, "about": engine.UntrustedText(row.CustomerName)}
}

// staffActionOutcome is what became of a draft that was agreed to. None invites
// doing the same again.
func staffActionOutcome(row models.CustomerEmail, now time.Time) gin.H {
	if row.Status == models.WorkNoticeSending && (row.AttemptedAt == nil || now.Sub(*row.AttemptedAt) >= staffActionSendingFor) {
		row.Status = models.WorkNoticeUnconfirmed
	}
	answer := staffActionSummary(row)
	if row.AttemptedAt != nil {
		answer["confirmed_at"] = dongNghiepToolTime(row.AttemptedAt, row.TenantID)
	}
	switch row.Status {
	case models.WorkNoticeSent:
		answer["status"], answer["result"], answer["next"] = "done", row.Reason, "Báo nhân viên đúng như result."
	case models.WorkNoticeFailed:
		answer["status"], answer["reason"], answer["next"] = "failed", row.Reason, "Chắc chắn chưa làm. Nói rõ lý do; muốn làm lại thì soạn lại sau khi đã xử lý lý do đó."
	case models.WorkNoticeSending:
		answer["status"], answer["next"] = "running", "Đang thực hiện, chưa có kết quả. Nói đúng như vậy, không làm lại. Họ hỏi lại thì gọi app_commit với draft_id này để xem kết quả."
	default:
		answer["status"], answer["reason"], answer["next"] = "unconfirmed", row.Reason, "Chưa rõ đã xong hay chưa. Nhờ nhân viên mở trang đó trong ứng dụng xem lại, không tự làm lại."
	}
	return answer
}
