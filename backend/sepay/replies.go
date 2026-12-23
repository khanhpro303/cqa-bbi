package sepay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/jobevents"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// A staff member confirms whose money a transfer is by replying to the bot's
// notice in the internal Zalo group. CaptureStaffReply is the one path for
// every surface (Zalo OA, personal Zalo Chatbot and Internbot): the surfaces
// only hand over the message.

const (
	// A reply may confirm several transfers at once: the AI also sees what the
	// bot reported to the same group in this window.
	replyWindow          = 3 * 24 * time.Hour
	maxReplyTransactions = 20
	maxReplyRunes        = 4000
	maxReplyRounds       = 6
	maxReplyToolCalls    = 40
	// The personal Zalo gateway waits 55 seconds for the whole turn.
	replyTimeout       = 35 * time.Second
	maxSearchResults   = 10
	maxQuestionLength  = 600
	answerDeliveryName = "sepay-reply:"
)

// StaffReply is one Zalo group message that quotes another.
type StaffReply struct {
	Channel   models.Channel
	ThreadID  string // Zalo group id
	SenderID  string
	MessageID string
	QuotedID  string
	Text      string
}

// ReplyAnswer is what the bot says back in the group.
type ReplyAnswer struct {
	tx     models.SePayTransaction
	output notifications.OutputConfig
	text   string
}

// ReplyModel picks the AI that reads replies. Tests replace it.
var ReplyModel = func(tenantID string, cfg *config.Config) (engine.TenantAIProvider, error) {
	return engine.ResolveTenantAIProvider(tenantID, cfg, engine.PromptSePayReplyReader)
}

// CaptureStaffReply reads a reply to a transfer notice and records the
// customers it confirms. handled is false for any other message, which then
// takes its usual path. A returned answer still has to be sent. An error means
// the reply was not read and may be tried again.
func CaptureStaffReply(ctx context.Context, database *gorm.DB, cfg *config.Config, reply StaffReply) (answer *ReplyAnswer, handled bool, err error) {
	text := clipText(reply.Text, maxReplyRunes)
	if text == "" || reply.QuotedID == "" || reply.MessageID == "" || reply.ThreadID == "" || reply.SenderID == "" ||
		reply.Channel.ID == "" || !reply.Channel.IsActive {
		return nil, false, nil
	}
	tenantID := reply.Channel.TenantID
	query := database.WithContext(ctx)
	var quoted models.SePayNoticeMessage
	err = query.Where("tenant_id = ? AND channel_id = ? AND thread_id = ? AND message_id = ? AND kind <> ?",
		tenantID, reply.Channel.ID, reply.ThreadID, reply.QuotedID, models.SePayMessageReply).Take(&quoted).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("find the quoted transfer notice: %w", err)
	}
	// The group was internal when the notice went out; it must still be.
	if err := db.CheckInternalZaloGroup(query, tenantID, reply.ThreadID); err != nil {
		log.Printf("[sepay] reply ignored: channel=%s group=%s is not an internal group: %v", reply.Channel.ID, reply.ThreadID, err)
		return nil, false, nil
	}
	staffID, err := engine.ZaloStaffID(ctx, reply.Channel, reply.SenderID)
	if err != nil {
		return nil, false, fmt.Errorf("check the replying staff member: %w", err)
	}
	if staffID == "" {
		log.Printf("[sepay] reply ignored: channel=%s sender=%s is not linked to a staff member", reply.Channel.ID, reply.SenderID)
		return nil, false, nil
	}
	staffName, err := replyStaffName(query, tenantID, staffID)
	if err != nil {
		return nil, false, err
	}
	scope, err := loadReplyScope(query, tenantID, quoted)
	if err != nil {
		return nil, false, err
	}
	if scope == nil { // the transaction was deleted
		return nil, false, nil
	}

	// Zalo may deliver a message twice: the row lets one delivery through.
	claim := models.SePayNoticeMessage{
		ID: pkg.NewUUID(), TenantID: tenantID, TransactionID: quoted.TransactionID, ChannelID: reply.Channel.ID,
		ThreadID: reply.ThreadID, OutputGroupID: quoted.OutputGroupID, MessageID: &reply.MessageID,
		Kind: models.SePayMessageReply, SenderID: reply.SenderID, Body: text, CreatedAt: time.Now().UTC(),
	}
	res := query.Clauses(clause.OnConflict{DoNothing: true}).Create(&claim)
	if res.Error != nil {
		return nil, false, fmt.Errorf("record the reply: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return nil, true, nil
	}

	turn := &replyTurn{
		database: database, tenantID: tenantID, scope: scope, changed: map[string]replyChange{},
		choice: CustomerChoice{Source: CustomerFromReply, By: staffName, Ref: staffID, MessageID: reply.MessageID},
	}
	runCtx, cancel := context.WithTimeout(engine.WithAIUsageScope(ctx, engine.AIUsageScope{ChannelID: reply.Channel.ID}), replyTimeout)
	defer cancel()
	readErr := turn.run(runCtx, cfg, staffName, text)
	if readErr != nil {
		log.Printf("[sepay] tenant %s: reading a customer confirmation failed: %v", tenantID, readErr)
	}
	if readErr == nil && len(turn.order) == 0 && turn.question == "" {
		// Not about the customer: let the usual path have the message.
		if err := query.Delete(&claim).Error; err != nil {
			log.Printf("[sepay] release reply %s: %v", claim.ID, err)
		}
		return nil, false, nil
	}
	return &ReplyAnswer{
		tx:     scope.items[0].tx,
		output: notifications.OutputConfig{Type: "zalo", ChannelID: reply.Channel.ID, GroupID: quoted.OutputGroupID, DeliveryKey: answerDeliveryName + claim.ID},
		text:   turn.answer(staffName, readErr != nil),
	}, true, nil
}

// Send posts the answer in the group. Staff can reply to it as well.
func (a *ReplyAnswer) Send(ctx context.Context, database *gorm.DB) {
	if a == nil || strings.TrimSpace(a.text) == "" {
		return
	}
	receipt, err := jobevents.SendFunc(ctx, a.tx.TenantID, a.output, jobevents.Message{Body: a.text})
	if err != nil {
		log.Printf("[sepay] tenant %s: answer to a customer confirmation not sent: %v", a.tx.TenantID, err)
		return
	}
	trackMessage(ctx, database, a.tx, a.output, receipt, models.SePayMessageAnswer)
}

// trackMessage remembers which transaction a sent Zalo message is about.
func trackMessage(ctx context.Context, database *gorm.DB, tx models.SePayTransaction, output notifications.OutputConfig, receipt jobevents.Receipt, kind string) {
	if output.Type != "zalo" || receipt.ThreadID == "" || tx.ID == "" {
		return
	}
	row := models.SePayNoticeMessage{
		ID: pkg.NewUUID(), TenantID: tx.TenantID, TransactionID: tx.ID, ChannelID: output.ChannelID,
		ThreadID: receipt.ThreadID, OutputGroupID: output.GroupID, Kind: kind, CreatedAt: time.Now().UTC(),
	}
	if receipt.MessageID != "" {
		row.MessageID = &receipt.MessageID
	} else {
		log.Printf("[sepay] transaction %s: Zalo gave no id for the %s, replies to it cannot be read", tx.ID, kind)
	}
	if err := database.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
		log.Printf("[sepay] transaction %s: remember the sent %s: %v", tx.ID, kind, err)
	}
}

func replyStaffName(query *gorm.DB, tenantID, staffID string) (string, error) {
	var names []string
	var err error
	if userID, owner := strings.CutPrefix(staffID, engine.ZaloOwnerStaffPrefix); owner {
		err = query.Model(&models.User{}).Where("id = ?", userID).Pluck("name", &names).Error
	} else {
		err = query.Model(&models.ZaloWhitelist{}).Where("id = ? AND tenant_id = ?", staffID, tenantID).Pluck("name", &names).Error
	}
	if err != nil {
		return "", fmt.Errorf("read the replying staff member's name: %w", err)
	}
	if len(names) == 0 || strings.TrimSpace(names[0]) == "" {
		return "nhân viên", nil
	}
	return strings.TrimSpace(names[0]), nil
}

// replyItem is one transaction the reply may be about.
type replyItem struct {
	ref       string // GD1, GD2...
	tx        models.SePayTransaction
	suggested []models.CachedCustomer
}

type replyScope struct {
	items     []replyItem // the quoted transaction first
	customers []models.CachedCustomer
}

// loadReplyScope returns the quoted transaction and the others reported to
// the same group lately, or nil when the quoted one is gone.
func loadReplyScope(query *gorm.DB, tenantID string, quoted models.SePayNoticeMessage) (*replyScope, error) {
	var ids []string
	if err := query.Model(&models.SePayNoticeMessage{}).Select("transaction_id").
		Where("tenant_id = ? AND channel_id = ? AND thread_id = ? AND kind = ? AND created_at >= ? AND transaction_id <> ?",
			tenantID, quoted.ChannelID, quoted.ThreadID, models.SePayMessageNotice, time.Now().UTC().Add(-replyWindow), quoted.TransactionID).
		Group("transaction_id").Order("MAX(created_at) DESC").Limit(maxReplyTransactions-1).Pluck("transaction_id", &ids).Error; err != nil {
		return nil, fmt.Errorf("list recent transfer notices: %w", err)
	}
	var rows []models.SePayTransaction
	if err := query.Omit("raw_payload").Where("tenant_id = ? AND id IN ?", tenantID, append([]string{quoted.TransactionID}, ids...)).
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("read the reported transactions: %w", err)
	}
	customers, err := loadCustomers(query.Statement.Context, query, tenantID)
	if err != nil {
		return nil, fmt.Errorf("read ERP customers: %w", err)
	}
	byID := map[string]models.SePayTransaction{}
	for _, tx := range rows {
		byID[tx.ID] = tx
	}
	if _, ok := byID[quoted.TransactionID]; !ok {
		return nil, nil
	}
	scope := &replyScope{customers: customers}
	for _, id := range append([]string{quoted.TransactionID}, ids...) {
		if tx, ok := byID[id]; ok {
			scope.items = append(scope.items, replyItem{
				ref: fmt.Sprintf("GD%d", len(scope.items)+1), tx: tx, suggested: matchCustomers(customers, tx),
			})
		}
	}
	return scope, nil
}

func (s *replyScope) item(ref string) *replyItem {
	for i := range s.items {
		if strings.EqualFold(s.items[i].ref, strings.TrimSpace(ref)) {
			return &s.items[i]
		}
	}
	return nil
}

// input is the JSON the AI reads. The transfer memo is typed by whoever sends
// money, so it stays out: only the ERP customers found in it are listed.
func (s *replyScope) input(staffName, text string) string {
	type transaction struct {
		Ref       string     `json:"ma"`
		Direction string     `json:"chieu"`
		Amount    string     `json:"so_tien"`
		Time      string     `json:"gio"`
		Recorded  *Customer  `json:"khach_da_ghi"`
		Suggested []Customer `json:"khach_goi_y"`
	}
	list := make([]transaction, 0, len(s.items))
	for _, item := range s.items {
		row := transaction{
			Ref: item.ref, Direction: "tiền vào", Amount: FormatVND(item.tx.TransferAmount),
			Time: noticeTime(item.tx), Suggested: []Customer{},
		}
		if item.tx.TransferType == DirectionOut {
			row.Direction = "tiền ra"
		}
		if item.tx.CustomerCode != "" {
			row.Recorded = &Customer{Code: item.tx.CustomerCode, Name: item.tx.CustomerName}
		}
		for _, c := range item.suggested[:min(len(item.suggested), maxSearchResults)] {
			row.Suggested = append(row.Suggested, Customer{Code: strings.TrimSpace(c.MA), Name: strings.TrimSpace(c.HO_VA_TEN)})
		}
		list = append(list, row)
	}
	raw, _ := json.Marshal(map[string]any{
		"tin_nhan_vien": text, "nguoi_gui": staffName, "giao_dich_duoc_tra_loi": s.items[0].ref, "giao_dich": list,
	})
	return string(raw)
}

func noticeTime(tx models.SePayTransaction) string {
	return tx.TransactionDate.In(vietnam).Format("15:04 02/01/2006")
}

// replyChange is what one reply did to one transaction.
type replyChange struct{ before, after models.SePayTransaction }

// replyTurn runs the AI over one reply.
type replyTurn struct {
	database *gorm.DB
	tenantID string
	scope    *replyScope
	choice   CustomerChoice
	changed  map[string]replyChange // by transaction id
	order    []string
	question string
}

// Tools of the reply reader.
const (
	toolSearchCustomers = "search_customers"
	toolRecordCustomer  = "record_customer"
	toolClearCustomer   = "clear_customer"
	toolAskStaff        = "ask_staff"
)

func replyTools() []ai.ToolSpec {
	object := func(fields map[string]string) map[string]any {
		properties, required := map[string]any{}, []string{}
		for _, name := range []string{"query", "transaction", "customer_code", "question"} {
			if description, ok := fields[name]; ok {
				properties[name] = map[string]any{"type": "string", "description": description}
				required = append(required, name)
			}
		}
		return map[string]any{"type": "object", "properties": properties, "required": required}
	}
	const transaction = "Mã giao dịch trong đầu vào, ví dụ GD1."
	return []ai.ToolSpec{
		{Name: toolSearchCustomers, Description: "Tra khách hàng ERP theo mã KH hoặc tên. Trả về mã đầy đủ và tên.",
			Parameters: object(map[string]string{"query": "Mã KH hoặc tên khách như nhân viên viết."})},
		{Name: toolRecordCustomer, Description: "Ghi khách hàng của một giao dịch theo xác nhận của nhân viên. Ghi đè khách đã ghi trước đó.",
			Parameters: object(map[string]string{"transaction": transaction, "customer_code": "Mã KH đầy đủ, đúng nguyên văn trong kết quả search_customers hoặc khach_goi_y."})},
		{Name: toolClearCustomer, Description: "Bỏ khách đã ghi của một giao dịch khi nhân viên nói ghi nhầm hoặc không phải tiền của khách.",
			Parameters: object(map[string]string{"transaction": transaction})},
		{Name: toolAskStaff, Description: "Hỏi lại nhân viên một câu ngắn trong nhóm khi chưa rõ khách hoặc giao dịch.",
			Parameters: object(map[string]string{"question": "Câu hỏi tiếng Việt, ngắn, nêu rõ số tiền và các mã KH cần chọn."})},
	}
}

func (t *replyTurn) run(ctx context.Context, cfg *config.Config, staffName, text string) error {
	resolved, err := ReplyModel(t.tenantID, cfg)
	if err != nil {
		return err
	}
	if resolved.Client == nil {
		return errors.New("no AI key is configured")
	}
	model, ok := resolved.Client.(ai.ToolCaller)
	if !ok {
		return errors.New("the selected AI model cannot call tools")
	}
	messages := []ai.ToolChatMessage{{Role: ai.RoleUser, Text: t.scope.input(staffName, text)}}
	calls := 0
	for round := 0; round < maxReplyRounds; round++ {
		resp, err := model.ChatWithTools(ctx, ai.ToolChatRequest{
			System: engine.TaskPromptText(t.tenantID, engine.PromptSePayReplyReader), Messages: messages, Tools: replyTools(),
		})
		engine.RecordAITask(ctx, t.tenantID, engine.PromptSePayReplyReader, resolved, resp.AIResponse, err)
		if err != nil {
			return err
		}
		if len(resp.ToolCalls) == 0 {
			return nil
		}
		messages = append(messages, resp.Message)
		for _, call := range resp.ToolCalls {
			calls++
			result, toolErr := "", error(errors.New("đã hết lượt gọi công cụ"))
			if calls <= maxReplyToolCalls {
				result, toolErr = t.call(ctx, call)
			}
			if toolErr != nil {
				result = toolErr.Error()
			}
			messages = append(messages, ai.ToolChatMessage{Role: ai.RoleTool, ToolCallID: call.ID, ToolName: call.Name, Text: result, IsError: toolErr != nil})
		}
	}
	return errors.New("the AI did not finish reading the reply")
}

func (t *replyTurn) call(ctx context.Context, call ai.ToolCall) (string, error) {
	var args struct {
		Query       string `json:"query"`
		Transaction string `json:"transaction"`
		Code        string `json:"customer_code"`
		Question    string `json:"question"`
	}
	if err := json.Unmarshal(call.Arguments, &args); err != nil {
		return "", errors.New("tham số không phải JSON hợp lệ")
	}
	switch call.Name {
	case toolSearchCustomers:
		found, total := searchCustomers(t.scope.customers, args.Query, maxSearchResults)
		raw, _ := json.Marshal(map[string]any{"customers": found, "total": total})
		return string(raw), nil
	case toolRecordCustomer:
		code := strings.TrimSpace(args.Code)
		if code == "" {
			return "", errors.New("thiếu mã KH")
		}
		for _, c := range t.scope.customers {
			if strings.EqualFold(strings.TrimSpace(c.MA), code) {
				return t.set(ctx, args.Transaction, c.MA)
			}
		}
		return "", errors.New(ErrUnknownCustomer.Error() + ", hãy tra bằng search_customers và dùng đúng mã đầy đủ")
	case toolClearCustomer:
		return t.set(ctx, args.Transaction, "")
	case toolAskStaff:
		if t.question = clipText(strings.Join(strings.Fields(args.Question), " "), maxQuestionLength); t.question == "" {
			return "", errors.New("thiếu câu hỏi")
		}
		return "Câu hỏi sẽ được gửi vào nhóm.", nil
	}
	return "", errors.New("không có công cụ này")
}

func (t *replyTurn) set(ctx context.Context, ref, code string) (string, error) {
	item := t.scope.item(ref)
	if item == nil {
		return "", errors.New("không có giao dịch này trong đầu vào")
	}
	choice := t.choice
	choice.Code = code
	before, after, err := SetCustomer(ctx, t.database, t.tenantID, item.tx.ID, choice, time.Now())
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", errors.New("giao dịch này đã bị xoá")
	}
	if err != nil {
		if !errors.Is(err, ErrUnknownCustomer) {
			log.Printf("[sepay] tenant %s: record customer of transaction %s: %v", t.tenantID, item.tx.ID, err)
			err = errors.New("chưa lưu được, thử lại một lần")
		}
		return "", err
	}
	db.LogActivity(t.tenantID, "", "", "sepay.customer_confirmed", "sepay_transaction", item.tx.ID,
		CustomerChange(before, after)+" (theo tin của "+t.choice.By+" trong nhóm Zalo)", "", "")
	change, seen := t.changed[item.tx.ID]
	if !seen {
		change.before = before
		t.order = append(t.order, item.tx.ID)
	}
	change.after = after
	t.changed[item.tx.ID] = change
	return "Đã lưu.", nil
}

// answer tells the group what was written, read from the saved rows.
func (t *replyTurn) answer(staffName string, failed bool) string {
	var lines []string
	for _, id := range t.order {
		before, after := t.changed[id].before, t.changed[id].after
		line := fmt.Sprintf("• %s (%s): ", FormatVND(after.TransferAmount), noticeTime(after))
		if after.CustomerCode == "" {
			line += "đã bỏ khách"
		} else {
			line += customerLabel(after.CustomerCode, after.CustomerName)
		}
		if before.CustomerCode != "" && before.CustomerCode != after.CustomerCode {
			line += " (trước đó: " + customerLabel(before.CustomerCode, before.CustomerName) + ")"
		}
		lines = append(lines, line)
	}
	return strings.TrimSpace(engine.FillMessageTemplate(engine.TaskPromptInstructions(t.tenantID, engine.PromptSePayReplyAnswer),
		map[string]string{"nhan_vien": staffName, "danh_sach": strings.Join(lines, "\n"), "cau_hoi": t.question},
		map[string]bool{"neu_ghi": len(lines) > 0, "neu_hoi": t.question != "", "neu_loi": failed}))
}
