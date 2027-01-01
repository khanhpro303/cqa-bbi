package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/salesmissions"
	"github.com/vietbui/chat-quality-agent/workers"
	"gorm.io/gorm"
)

// email_customer in a staff member's own Zalo chat with the bot, on any kind
// of Zalo channel: a draft on one message, sent on a later one, the way a
// notice to an internal group is (internal_notice.go). Only agents the tool is
// ticked on have it.

// The app itself shows every draft under the bot's answer, in one message on
// every kind of Zalo channel (workers.CustomerEmailDrafts), and a yes counts
// only after that and a moment to read: what the person typed sooner was about
// something else.
const customerEmailReadTime = 2 * time.Second

// An email still "sending" after this lost its process: it may have gone out.
const customerEmailSendingFor = customerEmailSendTime + 15*time.Second

// customerEmailCaller is a verified staff member who may email customers.
type customerEmailCaller struct {
	internalNoticeCaller
	agentKey string
	// mayServe tells the customers the bot serves this person.
	mayServe func(customer string) bool
}

// personalZaloCustomerEmails is the sender's own chat, empty for a group.
func personalZaloCustomerEmails(req personalZaloChatbotRequest) workers.CustomerEmailChat {
	if req.ThreadType != personalZaloThreadUser || req.SenderID != req.ThreadID {
		return workers.CustomerEmailChat{}
	}
	return workers.CustomerEmailChat{TenantID: req.TenantID, ChannelID: req.ChannelID, SenderID: req.SenderID}
}

// customerEmailShown is what a delivery receipt of the gateway stands for: the
// emails shown under an answer.
type customerEmailShown struct {
	Binding string   `json:"binding"`
	IDs     []string `json:"ids"`
}

func customerEmailShownKey(receipt string) string { return "customer-email-shown:" + receipt }

// stageCustomerEmails is the receipt the gateway returns once Zalo has taken
// the answer with these emails. Without it they count as never shown, and are
// shown again.
func stageCustomerEmails(ctx context.Context, req personalZaloChatbotRequest, drafts workers.CustomerEmailDrafts) string {
	if drafts.None() || db.RedisClient == nil {
		return ""
	}
	receipt := uuid.NewString()
	value, _ := json.Marshal(customerEmailShown{Binding: personalZaloDeliveryBinding(req), IDs: drafts.IDs()})
	if err := db.RedisClient.Set(ctx, customerEmailShownKey(receipt), value, internalNoticeOpenFor).Err(); err != nil {
		log.Printf("[customer-email] channel %s: stage what is shown: %v", req.ChannelID, err)
		return ""
	}
	return receipt
}

// acknowledgeCustomerEmails notes when the emails behind a receipt reached the
// person. It reports false for a receipt of something else.
func acknowledgeCustomerEmails(ctx context.Context, req personalZaloChatbotRequest, now time.Time) (bool, error) {
	chat := personalZaloCustomerEmails(req)
	if db.RedisClient == nil || chat.SenderID == "" || req.DeliverySentAt.IsZero() {
		return false, nil
	}
	raw, err := db.RedisClient.Get(ctx, customerEmailShownKey(req.DeliveryReceipt)).Bytes()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var shown customerEmailShown
	if json.Unmarshal(raw, &shown) != nil || shown.Binding != personalZaloDeliveryBinding(req) ||
		req.DeliverySentAt.Before(req.SentAt) || req.DeliverySentAt.After(now.Add(30*time.Second)) {
		return true, nil
	}
	return true, chat.Shown(ctx, shown.IDs, req.DeliverySentAt)
}

// drafts are what this person asked for in this chat, emails and messages.
func (c internalNoticeCaller) drafts(tx *gorm.DB) *gorm.DB {
	return tx.Model(&models.CustomerEmail{}).
		Where("tenant_id = ? AND source_channel_id = ? AND sender_zalo_id = ? AND actor_user_id = ?",
			c.scope.channel.TenantID, c.scope.channel.ID, c.sender, c.userID)
}

func (c customerEmailCaller) emails(tx *gorm.DB) *gorm.DB {
	return c.drafts(tx).Where("kind = ?", "")
}

func customerEmailMCPTool(tenantID string) erpMCPTool {
	text := func(description string) map[string]any {
		return map[string]any{"type": "string", "description": description}
	}
	return worded(toolWords(engine.PromptToolEmailCustomer, nil), erpMCPTool{
		Name:     agents.ToolEmailCustomer,
		resource: "customers",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":        map[string]any{"type": "string", "enum": []string{"files", "drive", "draft", "send", "cancel"}},
				"query":         text("Khi drive: vài từ trong tên hoặc nội dung file cần tìm, ví dụ catalogue LS2 2026."),
				"customer_code": text("Khi draft: mã khách hàng trên ERP, đúng mã (tra bằng find_customer nếu chưa chắc)."),
				"subject":       text("Khi draft: tiêu đề, một dòng, tối đa 200 ký tự."),
				"body":          text("Khi draft: nguyên văn nội dung, văn bản thường (không Markdown, không HTML), chưa gồm phần ký tên. Cả mail tối đa khoảng 1500 ký tự để hiện được trọn trong một tin."),
				"file_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": notifications.MaxEmailAttachments,
					"description": fmt.Sprintf("Khi draft có kèm file: file_id lấy từ action=files hoặc action=drive, hoặc nguyên link Google Drive nhân viên gửi; tối đa %d file, tổng %d MB. Soạn lại mail thì truyền lại đủ các file.", notifications.MaxEmailAttachments, maxCustomerEmailFilesMB)},
				"email_id": text("Khi send, cancel: email_id của bản nháp. Không còn thấy trong hội thoại thì vẫn gọi send và để trống: kết quả trả lại các bản đang chờ để đối chiếu."),
			},
			"required":             []string{"action"},
			"additionalProperties": false,
		},
	}).and("\n" + engine.TaskPromptInstructions(tenantID, engine.PromptCustomerEmailTool))
}

// customerEmailMCPCaller is the staff member the turn was signed for, while
// the app lets them email customers and the bot serves them customers' data.
func customerEmailMCPCaller(ctx context.Context, tenantID, agentType string, p *engine.GroupPermissionContext) (customerEmailCaller, bool, error) {
	if p == nil || p.AgentKey == "" || !p.ToolAllowed(agents.ToolEmailCustomer) ||
		(p.StaffMessage == nil && (p.InternalWorkTurnID == "" || p.InternalWorkTurnAt <= 0)) {
		return customerEmailCaller{}, false, nil
	}
	allowed, scope := orderactions.WriteScope(p, "customers")
	if !allowed {
		return customerEmailCaller{}, false, nil
	}
	staff, ok := internalGroupMCPCaller(ctx, tenantID, agentType, p)
	if m := p.StaffMessage; m != nil {
		staff, ok = internbotStaffCaller(ctx, tenantID, agentType, p, *m)
	}
	if !ok {
		return customerEmailCaller{}, false, nil
	}
	may, err := mayEmailCustomers(ctx, tenantID, staff.userID)
	return customerEmailCaller{internalNoticeCaller: staff, agentKey: p.AgentKey, mayServe: writeScopeCustomers(p, scope)}, may, err
}

// internbotAnswersStaff reports whether channel is an Internbot at work: it
// drafts for customers and answers linked staff 1:1 itself.
func internbotAnswersStaff(channel models.Channel) bool {
	mode, err := decodePersonalZaloInternbotConfig(channel.Metadata)
	return err == nil && channel.IsActive && channel.ChannelType == "personal_zalo_import" &&
		mode.Mode == personalZaloInternbotMode && mode.Enabled && !channel.PersonalZaloAutoReplyEnabled
}

// internbotStaffCaller is the staff member an Internbot answers in their own
// chat. Their turn is signed as StaffMessage, also when the orders and
// complaints of the same turn are only simulated.
func internbotStaffCaller(ctx context.Context, tenantID, agentType string, p *engine.GroupPermissionContext, m engine.StaffMessage) (internalNoticeCaller, bool) {
	channel, userID, ok := staffChatMCPScope(ctx, tenantID, agentType, p, internbotAnswersStaff)
	if !ok || !p.PersonalZalo || userID != m.UserID || m.TurnID == "" || m.TurnAt <= 0 {
		return internalNoticeCaller{}, false
	}
	return internalNoticeCaller{dongNghiepCaller: dongNghiepCaller{scope: dongNghiepScope{channel: channel}, userID: userID,
		sender: p.ZaloUserID, turnID: m.TurnID, retry: p.Retry}, turnAt: m.TurnAt}, true
}

func visibleCustomerEmailMCPTools(ctx context.Context, tenantID, agentType string, turn mcpTurn) []erpMCPTool {
	if turn.permissions == nil || turn.permissions.AgentTaskID != "" || len(turn.filter([]erpMCPTool{{Name: agents.ToolEmailCustomer}})) == 0 {
		return nil
	}
	caller, ok, err := customerEmailMCPCaller(ctx, tenantID, agentType, turn.permissions)
	if err != nil || !ok {
		return nil
	}
	return []erpMCPTool{customerEmailMCPTool(tenantID).and(caller.waitingNote(ctx))}
}

// waitingNote tells the agent which emails wait in this chat: its yes may come
// in a new session, which holds nothing of the draft.
func (c customerEmailCaller) waitingNote(ctx context.Context) string {
	var rows []models.CustomerEmail
	if err := c.emails(db.DB.WithContext(ctx)).Select("id", "customer_name", "subject", "shown_at").Where("status = ? AND expires_at > ?", models.WorkNoticeDraft, dongNghiepClock()).
		Order("created_at, id").Limit(5).Find(&rows).Error; err != nil {
		log.Printf("[customer-email] channel %s: read what waits: %v", c.scope.channel.ID, err)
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
		note += fmt.Sprintf("\n- email_id %s, gửi %s, tiêu đề \"%s\"", row.ID, engine.UntrustedText(row.CustomerName), engine.UntrustedText(row.Subject))
	}
	return note + c.waitsBeside(ctx, draftedEmails, shown)
}

// draftKind is what the rows of a kind are to the person: an action of the app
// and work for an agent are agreed to by the same tool.
type draftKind struct {
	kinds []string
	// what names them in "sau mail này", waits in "họ còn mail chờ gửi".
	what, waits string
}

var (
	draftedEmails   = draftKind{[]string{""}, "mail", "mail chờ gửi"}
	draftedMessages = draftKind{[]string{models.CustomerChatMessage}, "tin nhắn", "tin nhắn chờ gửi, đổi giờ hoặc hủy"}
	draftedActions  = draftKind{[]string{agents.ToolAppDo, agents.ToolGiveAgentWork}, "thao tác", "thao tác trong ứng dụng chờ duyệt"}
	draftKinds      = []draftKind{draftedEmails, draftedMessages, draftedActions}
)

func draftKindOf(kind string) draftKind {
	at := slices.IndexFunc(draftKinds, func(k draftKind) bool { return slices.Contains(k.kinds, kind) })
	return draftKinds[max(at, 0)]
}

// waitsBeside tells what else the next words of this person may be a yes to,
// next to the drafts of one kind they were shown at that time.
func (c internalNoticeCaller) waitsBeside(ctx context.Context, of draftKind, shown time.Time) string {
	what := of.what
	before, after, err := salesmissions.Asked(ctx, c.scope.channel.TenantID, c.userID, shown)
	var notes int64
	var others []string
	if err == nil {
		err = db.DB.WithContext(ctx).Model(&models.DriveNoteDraft{}).Where("tenant_id = ? AND user_id = ? AND status = ? AND code <> ? AND created_at > ? AND expires_at > ?",
			c.scope.channel.TenantID, c.userID, models.NoteDraft, "", shown, time.Now()).Count(&notes).Error
	}
	if err == nil {
		err = c.drafts(db.DB.WithContext(ctx)).Where("kind NOT IN ? AND status = ? AND expires_at > ?", of.kinds, models.WorkNoticeDraft, dongNghiepClock()).Distinct().Pluck("kind", &others).Error
	}
	var work []string
	if err == nil {
		work, err = c.waitingWork(ctx)
	}
	if err != nil {
		log.Printf("[customer-email] channel %s: read what else waits: %v", c.scope.channel.ID, err)
	}
	note := ""
	if len(before) > 0 {
		note += "\nHọ còn câu hỏi về nhiệm vụ bán hàng chờ trả lời từ trước " + what + " này: " + strings.Join(before, ", ") +
			". Tin nói về giá hay việc bán hàng là trả lời câu đó, không phải đồng ý gửi " + what + ": nhờ họ nhắn lại kèm mã câu hỏi."
	}
	if len(after) > 0 {
		note += "\nHọ còn câu hỏi về nhiệm vụ bán hàng chờ trả lời, hỏi sau " + what + " này: " + strings.Join(after, ", ") +
			". Tin chỉ nói đồng ý mà không nhắc tới " + what + " thì chưa gửi: hỏi lại họ đồng ý điều nào, trả lời câu hỏi kia thì nhắn kèm mã của nó."
	}
	if notes > 0 {
		note += "\nHọ còn bản ghi second brain chờ lưu bằng LƯU kèm mã số hoặc bằng nút Lưu trên liên kết đã gửi, soạn sau " + what + " này. Tin chỉ nói đồng ý mà không nhắc tới " + what + " thì chưa gửi: hỏi lại họ đồng ý điều nào."
	}
	if len(others) > 0 || len(work) > 0 {
		waits := work
		for _, kind := range draftKinds {
			if slices.ContainsFunc(others, func(other string) bool { return slices.Contains(kind.kinds, other) }) {
				waits = append(waits, kind.waits)
			}
		}
		note += "\nHọ còn " + strings.Join(waits, ", ") + " trong chat này. Tin chỉ nói đồng ý mà không rõ là " + what + " hay thứ kia, hay cả hai, thì chưa gửi: hỏi lại họ đồng ý điều nào."
	}
	return note
}

// waitingWork names what the tools of internal work wait for a yes to in this
// chat.
func (c internalNoticeCaller) waitingWork(ctx context.Context) (waits []string, err error) {
	now := dongNghiepClock()
	session, err := c.session(ctx)
	if err != nil {
		return nil, err
	}
	var plan dongNghiepPlan
	if now.Before(session.ExpiresAt) && session.Draft != "" && json.Unmarshal([]byte(session.Draft), &plan) == nil && plan.ID != "" && !plan.Superseded {
		waits = append(waits, "việc nội bộ chờ giao")
	}
	var notices int64
	if err := c.notices(ctx).Where("status = ? AND expires_at > ?", models.WorkNoticeDraft, now).Count(&notices).Error; err != nil {
		return nil, err
	}
	if notices > 0 {
		waits = append(waits, "tin báo nhóm chờ gửi")
	}
	return waits, nil
}

func handleCustomerEmailTool(ctx context.Context, tenantID, agentType string, p *engine.GroupPermissionContext, raw map[string]json.RawMessage) gin.H {
	result := func(body gin.H, failed bool) gin.H {
		data, _ := json.Marshal(body)
		return erpMCPResult(data, failed)
	}
	caller, ok, err := customerEmailMCPCaller(ctx, tenantID, agentType, p)
	if err == nil && !ok && staffAccountUnlinked(ctx, tenantID, agentType, p) {
		return result(gin.H{"error": "forbidden_scope", "message": engine.StaffAccountUnlinked}, true)
	}
	if err == nil && !ok {
		return result(gin.H{"error": "forbidden_scope", "message": "Chỉ nhân viên có quyền CRM: sửa, được bot nội bộ cho tra khách hàng, nhờ gửi mail trong chat riêng với bot được."}, true)
	}
	var args struct {
		Action       string   `json:"action"`
		CustomerCode string   `json:"customer_code"`
		Subject      string   `json:"subject"`
		Body         string   `json:"body"`
		EmailID      string   `json:"email_id"`
		Query        string   `json:"query"`
		FileIDs      []string `json:"file_ids"`
	}
	var answer gin.H
	if err == nil {
		if !decodeToolArgs(raw, &args) {
			return result(gin.H{"error": "invalid_arguments", "message": "Tham số không hợp lệ."}, true)
		}
		switch args.Action {
		case "files":
			answer, err = listCustomerEmailFiles(ctx, caller)
		case "drive":
			// The chat is the person's own: only they read what is found.
			answer, err = findCustomerEmailDriveFiles(ctx, tenantID, caller.userID, args.Query, func() error { return nil })
		case "draft":
			answer, err = draftCustomerEmail(ctx, caller, args.CustomerCode, args.Subject, args.Body, args.FileIDs)
		case "send":
			if p.SecondBrain != nil && p.SecondBrain.OnlyNote {
				err = notDone("tin này nói về lưu ghi chú, chưa phải đồng ý gửi mail. Hỏi lại nhân viên về mail.")
				break
			}
			answer, err = sendDraftedCustomerEmail(ctx, caller, strings.TrimSpace(args.EmailID))
		case "cancel":
			answer, err = cancelDraftedCustomerEmail(ctx, caller, strings.TrimSpace(args.EmailID))
		default:
			return result(gin.H{"error": "invalid_arguments", "message": "action phải là files, drive, draft, send hoặc cancel."}, true)
		}
	}
	var refused agenttask.ProposalRefused
	switch {
	case errors.As(err, &refused):
		return result(gin.H{"error": "refused", "message": "Chưa gửi gì: " + refused.Reason}, true)
	case err != nil:
		log.Printf("[customer-email] tenant %s: %s: %v", tenantID, args.Action, err)
		return result(gin.H{"error": "tool_unavailable", "message": "Chưa làm được lúc này. Vui lòng thử lại sau."}, true)
	}
	return result(answer, false)
}

func (c customerEmailCaller) serves(code string) error {
	if short := leadingCustomerCode(code); short == "" || !c.mayServe(short) {
		return notDone("cần customer_code là mã một khách trong phạm vi nhân viên này được xem.")
	}
	return nil
}

// draftCustomerEmail keeps the exact email for the person's yes. What an
// earlier message left waiting is dropped, so a later yes can only mean what
// they were asked last.
func draftCustomerEmail(ctx context.Context, caller customerEmailCaller, code, subject, body string, fileIDs []string) (gin.H, error) {
	tenantID := caller.scope.channel.TenantID
	if err := caller.serves(code); err != nil {
		return nil, err
	}
	from, err := customerEmailFrom(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	e, err := composeCustomerEmail(ctx, tenantID, caller.userID, code, subject, body)
	if err != nil {
		return nil, err
	}
	var held []models.AgentTaskFile
	if e.Files, held, err = customerEmailChatFiles(ctx, caller, fileIDs); err != nil {
		return nil, err
	}
	// Fetching the files took a while in which the person read nothing yet.
	now := dongNghiepClock().UTC().Truncate(time.Millisecond)
	files := customerEmailFilesJSON(e.Files)
	readBack := engine.CustomerEmailReadBack(tenantID, e.Customer+" ("+strings.Join(e.To, ", ")+")", e.Subject, customerEmailFileLines(e.Files), e.Body)
	if size := personalZaloUTF16Len(readBack); size > workers.CustomerEmailTextLimit {
		return nil, notDone("mail dài %d ký tự (gồm người nhận, tiêu đề, file kèm, ký tên và câu hỏi duyệt), quá %d ký tự nên không hiện trọn trong một tin Zalo được. Rút gọn, hoặc giao việc cho agent trên app để soạn mail dài.", size, workers.CustomerEmailTextLimit)
	}
	// What this customer was just sent, whoever asked for it.
	var recent []models.CustomerEmail
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND customer_ma = ? AND attempted_at >= ? AND status <> ?",
		tenantID, e.CustomerMA, now.Add(-internalNoticeRecentFor), models.WorkNoticeFailed).
		Order("attempted_at DESC, id").Limit(5).Find(&recent).Error; err != nil {
		return nil, err
	}
	for _, row := range recent {
		// The message that confirmed it is processed again.
		if row.ActorUserID == caller.userID && row.ConfirmTurnID == caller.turnID && row.Subject == e.Subject && row.Body == e.Body && row.Files == files {
			return customerEmailOutcome(row, now), nil
		}
	}
	row := models.CustomerEmail{
		ID: pkg.NewUUID(), TenantID: tenantID, ActorUserID: caller.userID, SourceChannelID: caller.scope.channel.ID,
		SenderZaloID: caller.sender, AgentKey: caller.agentKey, DraftTurnID: caller.turnID, CustomerMA: e.CustomerMA, CustomerName: e.Customer,
		Recipients: strings.Join(e.To, ", "), Subject: e.Subject, Body: e.Body, Files: files, ReadBack: readBack, Status: models.WorkNoticeDraft,
		ExpiresAt: now.Add(internalNoticeOpenFor), CreatedAt: now, UpdatedAt: now,
	}
	var dropped []string
	err = db.TransactionRetryingDeadlock(db.DB.WithContext(ctx), func(tx *gorm.DB) error {
		dropped = nil
		var earlier []models.CustomerEmail
		if err := caller.emails(tx).Where("status = ? AND (draft_turn_id <> ? OR customer_ma = ?)", models.WorkNoticeDraft, caller.turnID, e.CustomerMA).
			Order("created_at, id").Find(&earlier).Error; err != nil {
			return err
		}
		for _, old := range earlier {
			// Not when a send took it meanwhile.
			gone := caller.emails(tx).Where("id = ? AND status = ?", old.ID, models.WorkNoticeDraft).Delete(&models.CustomerEmail{})
			if gone.Error != nil {
				return gone.Error
			}
			if gone.RowsAffected == 1 && old.CustomerMA != e.CustomerMA && now.Before(old.ExpiresAt) {
				dropped = append(dropped, old.CustomerName+": "+old.Subject)
			}
		}
		// All that one message of the person asks for is shown in one answer.
		if beside, err := caller.shownBeside(tx, readBack); err != nil {
			return err
		} else if !beside {
			return notDone("các bản nháp đang chờ không hiện trọn trong một tin Zalo được. Mời nhân viên duyệt hoặc bỏ bản đã soạn trước (kể cả tin nhắn), rồi nhắn tiếp để soạn mail này.")
		}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		return keepCustomerEmailFiles(tx, row.ID, e.Files, held, now)
	})
	if err != nil {
		return nil, err
	}
	answer := customerEmailSummary(row)
	answer["status"], answer["from"] = models.WorkNoticeDraft, from
	next := "Chưa gửi. Hệ thống tự hiện nguyên văn mail này và câu hỏi duyệt ngay dưới câu trả lời của bạn: chỉ viết một câu ngắn, không chép lại mail, không nói là đã gửi. Họ đồng ý ở tin nhắn sau thì gọi lại với action=send và email_id này."
	if len(recent) > 0 {
		answer["recent_email_to_this_customer"] = customerEmailOutcome(recent[0], now)
		next = "Khách này vừa được gửi mail trong recent_email_to_this_customer: nói rõ điều đó trước. " + next
	}
	if len(dropped) > 0 {
		answer["dropped_not_sent"] = dropped
		next += " dropped_not_sent là các bản nháp trước đó, đã bỏ và chưa gửi; còn muốn gửi thì soạn lại."
	}
	answer["next"] = next
	return answer, nil
}

// shownBeside reports whether readBack still fits in the one message that shows
// all that this message of the person asks for, and any draft of either kind
// that no answer has shown yet (workers.CustomerEmailChat.Drafted).
func (c internalNoticeCaller) shownBeside(tx *gorm.DB, readBack string) (bool, error) {
	room, _, err := c.roomBeside(tx)
	return err == nil && personalZaloUTF16Len(readBack) <= room, err
}

// roomBeside is the room left in that message, and what else is shown in it.
func (c internalNoticeCaller) roomBeside(tx *gorm.DB) (room int, beside []models.CustomerEmail, err error) {
	err = c.drafts(tx).Select("id", "tenant_id", "kind", "customer_name", "body", "read_back", "shown_at").
		Where("status = ? AND expires_at > ? AND (draft_turn_id = ? OR shown_at IS NULL)", models.WorkNoticeDraft, dongNghiepClock().UTC(), c.turnID).
		Order("created_at, id").Find(&beside).Error
	room = workers.CustomerEmailTextLimit
	for _, other := range beside {
		room -= personalZaloUTF16Len(workers.CustomerEmailGap + other.ReadBack)
	}
	return room, beside, err
}

// draftShortener words a draft in less room than all of it takes, "" when it
// cannot; beside is what the same answer shows too, shorter what of that gives
// way, with its new read back.
type draftShortener func(room int, beside []models.CustomerEmail) (readBack string, shorter []models.CustomerEmail)

// agreedDraft is the draft a yes names, and what else the chat holds.
type agreedDraft struct {
	// row may be carried out now; done was, by an earlier call.
	row, done *models.CustomerEmail
	// waiting may be agreed to now, sent was agreed to lately.
	waiting, sent []models.CustomerEmail
	// unseen: one waits that the person has not had the time to read.
	unseen, expired bool
}

// agreed finds draft id among query, the person's drafts of one kind. Nobody
// agrees to what they were not shown, or in the message that asked for it.
func (c internalNoticeCaller) agreed(query *gorm.DB, id string, now time.Time) (agreedDraft, error) {
	var found agreedDraft
	var rows []models.CustomerEmail
	if err := query.Where("status = ? OR attempted_at >= ? OR id = ?", models.WorkNoticeDraft, now.Add(-internalNoticeRecentFor), id).
		Order("created_at, id").Limit(50).Find(&rows).Error; err != nil {
		return found, err
	}
	for i, r := range rows {
		switch {
		case r.Status != models.WorkNoticeDraft && r.ID == id:
			return agreedDraft{done: &rows[i]}, nil
		case r.Status != models.WorkNoticeDraft:
			found.sent = append(found.sent, r)
		case !now.Before(r.ExpiresAt):
			found.expired = true
		case r.ShownAt == nil || c.turnID == r.DraftTurnID || c.turnAt < r.ShownAt.Add(customerEmailReadTime).UnixMilli():
			found.unseen = true
		default:
			found.waiting = append(found.waiting, r)
			if r.ID == id {
				found.row = &rows[i]
			}
		}
	}
	return found, nil
}

// claimDraft takes a draft for this turn to carry out, once. taken is what
// another call made of it meanwhile.
func (c internalNoticeCaller) claimDraft(ctx context.Context, id string, now time.Time) (taken *models.CustomerEmail, err error) {
	rows := func() *gorm.DB { return c.drafts(db.DB.WithContext(ctx)).Where("id = ?", id) }
	claimed := rows().Where("status = ?", models.WorkNoticeDraft).
		Updates(map[string]any{"status": models.WorkNoticeSending, "confirm_turn_id": c.turnID, "attempted_at": now, "updated_at": now})
	if claimed.Error != nil || claimed.RowsAffected == 1 {
		return nil, claimed.Error
	}
	var found []models.CustomerEmail
	if err := rows().Find(&found).Error; err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, notDone("bản nháp này đã được thay bằng bản mới hơn. Đọc lại bản mới cho nhân viên rồi hỏi lại.")
	}
	return &found[0], nil
}

// keepDraft keeps row, an action of the Messages or another page, for the yes of
// a later message, in place of what earlier messages left waiting of its kind
// and of the same wish (same) of this one. dropped are those that say something
// else and were not carried out. done is the same row when this very message
// agreed to it: it is processed again. full is what to do when the answer has no
// room for it, and shorten, if any, could not help.
func (c internalNoticeCaller) keepDraft(ctx context.Context, row models.CustomerEmail, same func(a, b models.CustomerEmail) bool, shorten draftShortener, full string) (done *models.CustomerEmail, dropped []models.CustomerEmail, err error) {
	rows := func(tx *gorm.DB) *gorm.DB { return c.drafts(tx).Where("kind IN ?", draftKindOf(row.Kind).kinds) }
	var confirmed []models.CustomerEmail
	if err := rows(db.DB.WithContext(ctx)).Where("confirm_turn_id = ? AND status NOT IN ?", c.turnID, []string{models.WorkNoticeDraft, models.WorkNoticeFailed}).
		Find(&confirmed).Error; err != nil {
		return nil, nil, err
	}
	for i, before := range confirmed {
		if before.Kind == row.Kind && before.Args == row.Args {
			return &confirmed[i], nil, nil
		}
	}
	err = db.TransactionRetryingDeadlock(db.DB.WithContext(ctx), func(tx *gorm.DB) error {
		dropped = nil
		var earlier []models.CustomerEmail
		if err := rows(tx).Where("status = ?", models.WorkNoticeDraft).Order("created_at, id").Find(&earlier).Error; err != nil {
			return err
		}
		for _, before := range earlier {
			if before.DraftTurnID == c.turnID && !same(before, row) {
				continue
			}
			// Not when a yes took it meanwhile.
			gone := rows(tx).Where("id = ? AND status = ?", before.ID, models.WorkNoticeDraft).Delete(&models.CustomerEmail{})
			if gone.Error != nil {
				return gone.Error
			}
			if gone.RowsAffected == 1 && before.Args != row.Args && row.CreatedAt.Before(before.ExpiresAt) {
				dropped = append(dropped, before)
			}
			if gone.RowsAffected == 1 && before.Body != row.Body {
				lost, err := c.pointingAt(tx, before)
				if err != nil {
					return err
				}
				for _, other := range lost {
					if err := rows(tx).Where("id = ?", other.ID).Delete(&models.CustomerEmail{}).Error; err != nil {
						return err
					}
					dropped = append(dropped, other)
				}
			}
		}
		// All that one message of the person asks for is shown in one answer.
		room, beside, err := c.roomBeside(tx)
		if err != nil {
			return err
		}
		kept := row // the transaction may run again
		size := personalZaloUTF16Len(row.ReadBack)
		if size > room || shorten != nil && len(beside) > 0 && size > room-customerMessageSaid {
			kept.ReadBack = ""
			var shorter []models.CustomerEmail
			if shorten != nil {
				kept.ReadBack, shorter = shorten(room-customerMessageSaid, beside)
			}
			if kept.ReadBack == "" && size <= room {
				kept.ReadBack, shorter = row.ReadBack, nil
			}
			if kept.ReadBack == "" {
				return notDone("các bản nháp đang chờ không hiện trọn trong một tin Zalo được. %s", full)
			}
			for _, other := range shorter {
				if err := c.drafts(tx).Where("id = ?", other.ID).Update("read_back", other.ReadBack).Error; err != nil {
					return err
				}
			}
		}
		return tx.Create(&kept).Error
	})
	return nil, dropped, err
}

// closeDraft notes what became of row, which claimDraft took at that time.
func (c internalNoticeCaller) closeDraft(ctx context.Context, row models.CustomerEmail, at time.Time, outcome appChatOutcome, words *strings.Replacer) models.CustomerEmail {
	row.AttemptedAt = &at
	update := map[string]any{"updated_at": dongNghiepClock().UTC()}
	switch {
	case outcome.Again:
		// Nothing was done: the same yes may be carried out again.
		row.Status, row.Reason, row.AttemptedAt = models.WorkNoticeDraft, "", nil
		update["attempted_at"], update["confirm_turn_id"] = nil, ""
	case outcome.Status == appchat.Succeeded:
		row.Status = models.WorkNoticeSent
	case outcome.Status == appchat.Refused:
		row.Status = models.WorkNoticeFailed
	default:
		row.Status = models.WorkNoticeUnconfirmed
	}
	if !outcome.Again {
		row.Reason = truncateRunes(words.Replace(outcome.Text), 1000)
	}
	update["status"], update["reason"] = row.Status, row.Reason
	if err := c.drafts(db.DB.WithContext(context.WithoutCancel(ctx))).Where("id = ?", row.ID).Updates(update).Error; err != nil {
		// The row stays "sending", so it is never carried out again.
		log.Printf("[staff-app] %s is %s but was not saved: %v", row.ID, row.Status, err)
	}
	return row
}

// sendDraftedCustomerEmail sends the draft the person agreed to in a later
// message.
func sendDraftedCustomerEmail(ctx context.Context, caller customerEmailCaller, id string) (gin.H, error) {
	now := dongNghiepClock().UTC().Truncate(time.Millisecond)
	tenantID := caller.scope.channel.TenantID
	found, err := caller.agreed(caller.emails(db.DB.WithContext(ctx)), id, now)
	switch {
	case err != nil:
		return nil, err
	case found.done != nil:
		return customerEmailOutcome(*found.done, now), nil
	case found.row == nil:
		var waiting, sent []gin.H
		for _, r := range found.waiting {
			waiting = append(waiting, customerEmailSummary(r))
		}
		for _, r := range found.sent {
			sent = append(sent, customerEmailOutcome(r, now))
		}
		return nothingToEmail(waiting, sent, found.unseen, found.expired), nil
	}
	row := *found.row
	files, err := customerEmailFilesOf(row)
	if err != nil {
		return nil, err
	}
	e := customerEmail{Files: files, CustomerMA: row.CustomerMA, Customer: row.CustomerName, To: strings.Split(row.Recipients, ", "), Subject: row.Subject, Body: row.Body}
	if err := caller.serves(row.CustomerMA); err != nil {
		return nil, err
	}
	if err := checkCustomerEmail(ctx, tenantID, e); err != nil {
		return nil, err
	}
	attached, err := openCustomerEmailChatFiles(ctx, row.ID, files)
	if err != nil {
		return nil, err
	}
	now = dongNghiepClock().UTC().Truncate(time.Millisecond)
	if taken, err := caller.claimDraft(ctx, row.ID, now); err != nil {
		return nil, err
	} else if taken != nil {
		return customerEmailOutcome(*taken, now), nil
	}
	row.AttemptedAt = &now
	row.Status, row.Reason = sendCustomerEmail(ctx, tenantID, caller.userID, e, attached)
	if err := caller.emails(db.DB.WithContext(context.WithoutCancel(ctx))).Where("id = ?", row.ID).
		Updates(map[string]any{"status": row.Status, "reason": row.Reason, "updated_at": dongNghiepClock().UTC()}).Error; err != nil {
		// The row stays "sending", so it is never sent again.
		log.Printf("[customer-email] %s is %s but was not saved: %v", row.ID, row.Status, err)
	}
	dropCustomerEmailFiles(ctx, row.ID)
	return customerEmailOutcome(row, now), nil
}

// cancelDraftedCustomerEmail drops a draft the person does not want sent.
func cancelDraftedCustomerEmail(ctx context.Context, caller customerEmailCaller, id string) (gin.H, error) {
	gone := caller.emails(db.DB.WithContext(ctx)).Where("id = ? AND status = ?", id, models.WorkNoticeDraft).Delete(&models.CustomerEmail{})
	if gone.Error != nil {
		return nil, gone.Error
	}
	if gone.RowsAffected == 0 {
		return nil, notDone("không có bản nháp %s đang chờ. Gọi action=send không kèm email_id để xem các bản đang chờ và các mail đã gửi.", id)
	}
	return gin.H{"status": "cancelled", "email_id": id, "next": "Đã bỏ bản nháp, không gửi gì cho khách."}, nil
}

// nothingToEmail is the answer when this call names no draft that may be sent.
// It tells what the chat sent lately, so that the agent neither reports an
// email that did not go out nor sends one again.
func nothingToEmail(waiting, sent []gin.H, unseen, expired bool) gin.H {
	answer := gin.H{"status": "nothing_sent"}
	next := "Lần gọi này không gửi gì."
	switch {
	case len(waiting) > 0:
		answer["waiting"] = waiting
		next += " waiting là các bản nháp đang chờ. Nhân viên đã được xem nguyên văn từng bản. Họ vừa đồng ý gửi đúng bản nào thì gọi lại action=send với email_id của nó. Chưa rõ bản nào thì nêu người nhận và tiêu đề rồi hỏi lại."
	case unseen:
		next += " Nhân viên chưa kịp đọc bản đang chờ. Bản nào chưa hiện thì hệ thống hiện nguyên văn ngay dưới câu trả lời này: mời họ đọc rồi đồng ý ở tin nhắn sau, không nói là đã gửi."
	case expired:
		next += " Bản nháp đã quá hạn 30 phút, soạn lại rồi hỏi lại."
	default:
		next += " Không có bản nháp nào đang chờ."
	}
	if len(sent) > 0 {
		answer["already_confirmed"] = sent
		next += " already_confirmed là các mail họ đã đồng ý trước đó và kết quả từng mail."
	}
	answer["next"] = next
	return answer
}

// customerEmailHead names an email, with the files it carries.
func customerEmailHead(row models.CustomerEmail) gin.H {
	head := gin.H{"email_id": row.ID, "customer": engine.UntrustedText(row.CustomerName), "to": row.Recipients, "subject": row.Subject}
	if files, err := customerEmailFilesOf(row); err == nil && len(files) > 0 {
		head["files"] = customerEmailLabels(files)
	}
	return head
}

func customerEmailSummary(row models.CustomerEmail) gin.H {
	summary := customerEmailHead(row)
	summary["body"] = row.Body
	return summary
}

// customerEmailOutcome is what became of a confirmed email. No outcome invites
// sending the same email again.
func customerEmailOutcome(row models.CustomerEmail, now time.Time) gin.H {
	if row.Status == models.WorkNoticeSending && (row.AttemptedAt == nil || now.Sub(*row.AttemptedAt) >= customerEmailSendingFor) {
		row.Status = models.WorkNoticeUnconfirmed
	}
	answer := customerEmailHead(row)
	answer["status"] = row.Status
	if row.AttemptedAt != nil {
		answer["confirmed_at"] = dongNghiepToolTime(row.AttemptedAt, row.TenantID)
	}
	if row.Reason != "" {
		answer["reason"] = row.Reason
	}
	switch row.Status {
	case models.WorkNoticeSent:
		answer["next"] = "Báo nhân viên là mail đã gửi đi, tới địa chỉ nào."
	case models.WorkNoticeFailed:
		answer["next"] = "Mail chắc chắn chưa gửi. Nói rõ lý do; muốn gửi lại thì soạn lại sau khi đã xử lý lý do đó."
	case models.WorkNoticeSending:
		answer["next"] = "Mail đang được gửi, chưa có kết quả. Không gửi lại."
	default:
		answer["next"] = "Chưa rõ mail đã gửi đi hay chưa. Nhờ nhân viên kiểm tra hộp thư đã gửi hoặc hỏi khách, không tự gửi lại."
	}
	return answer
}
