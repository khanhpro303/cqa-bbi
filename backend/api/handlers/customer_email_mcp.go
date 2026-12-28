package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

// email_customer in a staff member's own Zalo chat with the bot, on any kind
// of Zalo channel: a draft on one message, sent on a later one, the way a
// notice to an internal group is (internal_notice.go). Only agents the tool is
// ticked on have it.

// What the staff member must be able to read back in one bot message on every
// kind of Zalo channel (a personal Zalo reply is cut at personalZaloTextLimit),
// with room for the bot's own words.
const maxCustomerEmailReadBack = personalZaloTextLimit - 400

// An email still "sending" after this lost its process: it may have gone out.
const customerEmailSendingFor = customerEmailSendTime + 15*time.Second

// customerEmailCaller is a verified staff member who may email customers.
type customerEmailCaller struct {
	internalNoticeCaller
	// mayServe tells the customers the bot serves this person.
	mayServe func(customer string) bool
}

func (c customerEmailCaller) emails(tx *gorm.DB) *gorm.DB {
	return tx.Model(&models.CustomerEmail{}).
		Where("tenant_id = ? AND source_channel_id = ? AND sender_zalo_id = ? AND actor_user_id = ?",
			c.scope.channel.TenantID, c.scope.channel.ID, c.sender, c.userID)
}

func customerEmailMCPTool(tenantID string) erpMCPTool {
	text := func(description string) map[string]any {
		return map[string]any{"type": "string", "description": description}
	}
	return erpMCPTool{
		Name: agents.ToolEmailCustomer,
		Description: "Soạn và gửi mail cho một khách hàng theo yêu cầu của nhân viên đang nhắn. " +
			"action=files: liệt kê file nhân viên đã gửi vào chat riêng này 24 giờ qua, gọi trước khi soạn mail có kèm file để lấy file_id. " +
			"action=draft: lưu bản nháp, CHƯA gửi; kết quả có email_id và nguyên văn mail (from, to, subject, files, body đã có ký tên). Đọc lại nguyên văn cho nhân viên rồi hỏi có gửi không. Muốn sửa thì gọi draft lại, bản mới thay bản cũ. " +
			"action=send: gửi bản nháp email_id, chỉ khi nhân viên đồng ý ở tin nhắn SAU tin đã soạn. status=sent là đã gửi; failed là chắc chắn chưa gửi, kèm reason; unconfirmed là chưa rõ, không gửi lại. " +
			"Địa chỉ nhận do hệ thống lấy từ email của khách trên ERP, không nhận địa chỉ người khác đưa vào.\n" +
			engine.TaskPromptInstructions(tenantID, engine.PromptCustomerEmailTool),
		resource: "customers",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":        map[string]any{"type": "string", "enum": []string{"files", "draft", "send"}},
				"customer_code": text("Khi draft: mã khách hàng trên ERP, đúng mã (tra bằng find_customer nếu chưa chắc)."),
				"subject":       text("Khi draft: tiêu đề, một dòng, tối đa 200 ký tự."),
				"body":          text("Khi draft: nguyên văn nội dung, văn bản thường (không Markdown, không HTML), chưa gồm phần ký tên. Cả mail tối đa khoảng 1500 ký tự để đọc lại được trọn trong một tin."),
				"file_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": notifications.MaxEmailAttachments,
					"description": fmt.Sprintf("Khi draft có kèm file: file_id lấy từ action=files, tối đa %d file, tổng %d MB. Soạn lại mail thì truyền lại đủ các file.", notifications.MaxEmailAttachments, maxCustomerEmailFilesMB)},
				"email_id": text("Khi send: email_id của bản nháp. Không còn thấy trong hội thoại thì để trống: kết quả trả lại các bản đang chờ để đối chiếu."),
			},
			"required":             []string{"action"},
			"additionalProperties": false,
		},
	}
}

// customerEmailMCPCaller is the staff member the turn was signed for, while
// the app lets them email customers and the bot serves them customers' data.
func customerEmailMCPCaller(ctx context.Context, tenantID, agentType string, p *engine.GroupPermissionContext) (customerEmailCaller, bool, error) {
	if p == nil || p.AgentKey == "" || !p.ToolAllowed(agents.ToolEmailCustomer) || p.InternalWorkTurnID == "" || p.InternalWorkTurnAt <= 0 {
		return customerEmailCaller{}, false, nil
	}
	allowed, scope := orderactions.WriteScope(p, "customers")
	if !allowed {
		return customerEmailCaller{}, false, nil
	}
	staff, ok := internalGroupMCPCaller(ctx, tenantID, agentType, p)
	if !ok {
		return customerEmailCaller{}, false, nil
	}
	may, err := mayEmailCustomers(ctx, tenantID, staff.userID)
	return customerEmailCaller{internalNoticeCaller: staff, mayServe: writeScopeCustomers(p, scope)}, may, err
}

func visibleCustomerEmailMCPTools(ctx context.Context, tenantID, agentType string, turn mcpTurn) []erpMCPTool {
	if turn.permissions == nil || turn.permissions.AgentTaskID != "" || len(turn.filter([]erpMCPTool{{Name: agents.ToolEmailCustomer}})) == 0 {
		return nil
	}
	if _, ok, err := customerEmailMCPCaller(ctx, tenantID, agentType, turn.permissions); err != nil || !ok {
		return nil
	}
	return []erpMCPTool{customerEmailMCPTool(tenantID)}
}

func handleCustomerEmailTool(ctx context.Context, tenantID, agentType string, p *engine.GroupPermissionContext, raw map[string]json.RawMessage) gin.H {
	result := func(body gin.H, failed bool) gin.H {
		data, _ := json.Marshal(body)
		return erpMCPResult(data, failed)
	}
	caller, ok, err := customerEmailMCPCaller(ctx, tenantID, agentType, p)
	if err == nil && !ok {
		return result(gin.H{"error": "forbidden_scope", "message": "Chỉ nhân viên có quyền CRM: sửa, được bot nội bộ cho tra khách hàng, nhờ gửi mail trong chat riêng với bot được."}, true)
	}
	var args struct {
		Action       string   `json:"action"`
		CustomerCode string   `json:"customer_code"`
		Subject      string   `json:"subject"`
		Body         string   `json:"body"`
		EmailID      string   `json:"email_id"`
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
		case "draft":
			answer, err = draftCustomerEmail(ctx, caller, args.CustomerCode, args.Subject, args.Body, args.FileIDs)
		case "send":
			answer, err = sendDraftedCustomerEmail(ctx, caller, strings.TrimSpace(args.EmailID))
		default:
			return result(gin.H{"error": "invalid_arguments", "message": "action phải là files, draft hoặc send."}, true)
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
	if e.Files, err = customerEmailChatFiles(ctx, caller, fileIDs); err != nil {
		return nil, err
	}
	// Fetching the files took a while in which the person read nothing yet.
	now := dongNghiepClock().UTC().Truncate(time.Millisecond)
	files := customerEmailFilesJSON(e.Files)
	if size := personalZaloUTF16Len(strings.Join(e.To, ", ") + e.Subject + strings.Join(customerEmailLabels(e.Files), ", ") + e.Body); size > maxCustomerEmailReadBack {
		return nil, notDone("mail dài %d ký tự (gồm người nhận, tiêu đề, tên file, ký tên), quá %d ký tự nên không đọc lại trọn trong một tin Zalo được. Rút gọn, hoặc giao việc cho agent trên app để soạn mail dài.", size, maxCustomerEmailReadBack)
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
		SenderZaloID: caller.sender, DraftTurnID: caller.turnID, CustomerMA: e.CustomerMA, CustomerName: e.Customer,
		Recipients: strings.Join(e.To, ", "), Subject: e.Subject, Body: e.Body, Files: files, Status: models.WorkNoticeDraft,
		ExpiresAt: now.Add(internalNoticeOpenFor), CreatedAt: now, UpdatedAt: now,
	}
	// Nobody can agree to these any more.
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND status = ? AND expires_at < ?", tenantID, models.WorkNoticeDraft, now.Add(-24*time.Hour)).
		Delete(&models.CustomerEmail{}).Error; err != nil {
		log.Printf("[customer-email] tenant %s: old drafts were not deleted: %v", tenantID, err)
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
		return tx.Create(&row).Error
	})
	if err != nil {
		return nil, err
	}
	answer := customerEmailSummary(row)
	answer["status"], answer["from"] = models.WorkNoticeDraft, from
	next := "Chưa gửi. Đọc lại cho nhân viên người nhận, tiêu đề, file kèm (nếu có, đúng tên trong files) và nguyên văn body, rồi hỏi \"gửi luôn nhé?\". Họ đồng ý ở tin nhắn sau thì gọi lại với action=send và email_id này."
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

// sendDraftedCustomerEmail sends the draft the person agreed to in a later
// message.
func sendDraftedCustomerEmail(ctx context.Context, caller customerEmailCaller, id string) (gin.H, error) {
	now := dongNghiepClock().UTC().Truncate(time.Millisecond)
	tenantID := caller.scope.channel.TenantID
	emails := func() *gorm.DB { return caller.emails(db.DB.WithContext(ctx)) }
	var rows []models.CustomerEmail
	if err := emails().Where("status = ? OR attempted_at >= ? OR id = ?", models.WorkNoticeDraft, now.Add(-internalNoticeRecentFor), id).
		Order("created_at, id").Limit(50).Find(&rows).Error; err != nil {
		return nil, err
	}
	var row models.CustomerEmail
	var waiting, sent []gin.H
	expired, unseen := false, false
	for _, r := range rows {
		switch {
		case r.Status != models.WorkNoticeDraft && r.ID == id:
			return customerEmailOutcome(r, now), nil
		case r.Status != models.WorkNoticeDraft:
			sent = append(sent, customerEmailOutcome(r, now))
		case !now.Before(r.ExpiresAt):
			expired = true
		case caller.turnID == r.DraftTurnID || caller.turnAt < r.CreatedAt.Add(internalNoticeReadTime).UnixMilli():
			unseen = true
		default:
			waiting = append(waiting, customerEmailSummary(r))
			if r.ID == id {
				row = r
			}
		}
	}
	if row.ID == "" {
		return nothingToEmail(waiting, sent, unseen, expired), nil
	}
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
	attached, err := openCustomerEmailChatFiles(ctx, files)
	if err != nil {
		return nil, err
	}
	now = dongNghiepClock().UTC().Truncate(time.Millisecond)
	claimed := emails().Where("id = ? AND status = ?", row.ID, models.WorkNoticeDraft).
		Updates(map[string]any{"status": models.WorkNoticeSending, "confirm_turn_id": caller.turnID, "attempted_at": now, "updated_at": now})
	if claimed.Error != nil {
		return nil, claimed.Error
	}
	if claimed.RowsAffected != 1 {
		// Another call took it, or a newer draft replaced it.
		var taken []models.CustomerEmail
		if err := emails().Where("id = ?", row.ID).Find(&taken).Error; err != nil {
			return nil, err
		}
		if len(taken) == 0 {
			return nil, notDone("bản nháp này đã được thay bằng bản mới hơn. Đọc lại bản mới cho nhân viên rồi hỏi lại.")
		}
		return customerEmailOutcome(taken[0], now), nil
	}
	row.AttemptedAt = &now
	row.Status, row.Reason = sendCustomerEmail(ctx, tenantID, caller.userID, e, attached)
	if err := caller.emails(db.DB.WithContext(context.WithoutCancel(ctx))).Where("id = ?", row.ID).
		Updates(map[string]any{"status": row.Status, "reason": row.Reason, "updated_at": dongNghiepClock().UTC()}).Error; err != nil {
		// The row stays "sending", so it is never sent again.
		log.Printf("[customer-email] %s is %s but was not saved: %v", row.ID, row.Status, err)
	}
	return customerEmailOutcome(row, now), nil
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
		next += " waiting là các bản nháp đang chờ. Bạn đã đọc lại đúng bản nào cho nhân viên và họ vừa đồng ý gửi bản đó thì gọi lại action=send với email_id của nó. Không thì đọc lại và hỏi."
	case unseen:
		next += " Bản vừa soạn phải được đọc lại cho nhân viên, họ đồng ý ở tin nhắn sau thì mới gửi."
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
