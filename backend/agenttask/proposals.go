package agenttask

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/notifications"
)

// A proposal is a change outside the task that an agent only prepares: an
// order, a complaint, a message to a customer (personal assistants), an email
// to a customer or answers to conversations (any agent with the tool). Like an email
// (draftEmail), it waits until a person approves it on the app, and is then
// carried out once.

// Proposal is a change as its approver reads it.
type Proposal struct {
	// Args is what Carry needs to do exactly what was shown.
	Args any
	// Summary says it in a line, Text in full.
	Summary, Text string
	// Items are its parts, when the approver decides on each.
	Items []ActionItem
}

// ProposalRefused is why a change is not proposed or, once approved, not
// carried out: nothing was changed. The assistant and its owner read it.
type ProposalRefused struct{ Reason string }

func (e ProposalRefused) Error() string { return e.Reason }

// Proposer prepares and carries out the changes of the proposing tools.
type Proposer interface {
	// Propose checks what the assistant of t asks for and writes it out,
	// changing nothing.
	Propose(ctx context.Context, t models.AgentTask, tool string, args map[string]json.RawMessage) (Proposal, error)
	// Carry does what was approved and says what it did. ProposalRefused means
	// nothing was done; any other error, that it may have been.
	Carry(ctx context.Context, t models.AgentTask, a Action) (string, error)
}

// proposeTimeout bounds the reads behind a proposal (ERP, stock, debt): a run
// has four minutes for all it does.
const proposeTimeout = time.Minute

var (
	errProposeOff   = errors.New("công cụ này chỉ dùng cho trợ lý riêng")
	errProposeLater = errors.New("chưa kiểm tra được dữ liệu lúc này, thử lại sau; vẫn không được thì nói rõ với người giao")
)

var proposingTools = []string{agents.ToolProposeOrder, agents.ToolProposeComplaint, agents.ToolProposeCustomerMessage, agents.ToolEmailCustomer, agents.ToolProposeReply}

func proposes(tool string) bool { return slices.Contains(proposingTools, tool) }

// proposalOff reports a proposing tool that t may not use: the personal ones
// belong to personal assistants, the others also to the company's agents.
func proposalOff(t models.AgentTask, tool string) bool {
	info, ok := agents.LookupTool(tool)
	return !ok || (info.Personal && t.OwnerUserID == "")
}

// propose checks a change and parks the task until a person approves it.
func (b Toolbox) propose(ctx context.Context, t models.AgentTask, actor, tool string, args map[string]json.RawMessage) Result {
	if b.Proposer == nil || proposalOff(t, tool) {
		return refuse("unavailable", errProposeOff)
	}
	checkCtx, cancel := context.WithTimeout(ctx, proposeTimeout)
	defer cancel()
	p, err := b.Proposer.Propose(checkCtx, t, tool, args)
	var refused ProposalRefused
	if errors.As(err, &refused) {
		return refuse("refused", refused)
	}
	var data []byte
	if err == nil {
		data, err = json.Marshal(p.Args)
	}
	if err != nil {
		log.Printf("[agent-tasks] %s: %s: %v", t.ID, tool, err)
		return refuse("unavailable", errProposeLater)
	}
	limits, _, _ := LoadLimits(ctx, b.Store.DB, t.TenantID)
	q := Question{Kind: AskApproval, Text: strings.TrimSpace(p.Summary + "\n\n" + p.Text), Action: &Action{Tool: tool, Args: data, Summary: p.Summary, Items: p.Items}}
	if _, err := b.Store.Ask(ctx, t.TenantID, t.ID, actor, q, limits.HumanWait()); err != nil {
		return refuse("task_unavailable", err)
	}
	return ok(map[string]string{"status": WaitingHuman, "next": "Bản nháp chờ người giao việc duyệt trên trang, chưa có gì được ghi hay gửi. Dừng lượt; bạn sẽ được gọi lại với kết quả."})
}

// carry does an approved change and says what it did.
func (b Toolbox) carry(ctx context.Context, t models.AgentTask, a Action) (string, error) {
	if b.Proposer == nil || proposalOff(t, a.Tool) {
		return "", errProposeOff
	}
	outcome, err := b.Proposer.Carry(ctx, t, a)
	var refused ProposalRefused
	if errors.As(err, &refused) {
		return "Chưa thực hiện: " + refused.Reason, nil
	}
	return outcome, err
}

// proposalSpecs are the proposing tools.
func proposalSpecs() []ToolSpec {
	customer := field("string", "Mã khách hàng trên ERP, đúng mã (tra bằng find_customer nếu chưa chắc).")
	group := field("string", "Mã nhóm Zalo của khách, chỉ khi công cụ trả về nhiều nhóm để chọn.")
	return []ToolSpec{
		{agents.ToolProposeOrder, worded(engine.PromptToolProposeOrder),
			schema([]string{"action"}, map[string]any{
				"action":            map[string]any{"type": "string", "enum": []string{"create", "update", "cancel"}},
				"customer_code":     customer,
				"order_code":        field("string", "Mã đơn cần sửa hoặc huỷ, ví dụ ĐH000016."),
				"parent_order_code": field("string", "Mã đơn gốc khi đặt thêm cho đơn đã có. Không suy đoán mã."),
				"items": map[string]any{"type": "array", "maxItems": 30, "items": schema([]string{"sku", "quantity"}, map[string]any{
					"sku":      field("string", "Mã SKU chính xác."),
					"quantity": field("integer", "Số lượng."),
				})},
				"note":      field("string", "Ghi chú cho đơn (địa chỉ, giờ giao...)."),
				"note_mode": map[string]any{"type": "string", "enum": []string{"append", "replace"}, "description": "Khi sửa đơn: append (mặc định) thêm vào ghi chú cũ, replace thay ghi chú cũ."},
				"status":    map[string]any{"type": "string", "enum": []string{"0", "1", "2", "4", "5"}, "description": "Khi sửa đơn: 0 Chưa thực hiện, 1 Đang thực hiện, 2 Hoàn thành, 4 Chờ giao, 5 Đang giao."},
				"reason":    field("string", "Lý do huỷ, nếu có."),
			})},
		{agents.ToolProposeComplaint, worded(engine.PromptToolProposeCase),
			schema([]string{"customer_code", "title", "detail"}, map[string]any{
				"customer_code": customer,
				"title":         field("string", "Một câu ngắn nêu vấn đề."),
				"detail":        field("string", "Chi tiết: đơn nào, sản phẩm nào, chuyện gì xảy ra, khách muốn gì. Chỉ ghi điều có trong dữ liệu."),
				"type":          map[string]any{"type": "string", "enum": []string{"complaint", "delivery", "product_defect", "price", "payment", "staff_request", "other"}, "description": "complaint (dịch vụ, thái độ), delivery (giao sai, thiếu, chậm), product_defect (hàng lỗi), price, payment (tiền, công nợ, chứng từ), staff_request, other."},
				"severity":      map[string]any{"type": "string", "enum": []string{"low", "medium", "high"}, "description": "high khi khách bức xúc, sai tiền, có nguy cơ mất đơn hoặc cần xử lý trong ngày."},
				"evidence":      field("string", "Nguyên văn lời khách, nếu có."),
				"group":         group,
			})},
		{agents.ToolProposeCustomerMessage, worded(engine.PromptToolProposeMessage),
			schema([]string{"customer_code", "text"}, map[string]any{
				"customer_code": customer,
				"text":          field("string", "Nguyên văn tin gửi khách, tối đa 1800 ký tự, văn bản thường, xưng hô như nhân viên công ty nói với khách."),
				"group":         group,
			})},
		{agents.ToolEmailCustomer, worded(engine.PromptToolEmailCustomerTask),
			schema(nil, map[string]any{
				"action":        map[string]any{"type": "string", "enum": []string{"draft", "drive"}, "description": "draft (mặc định): soạn email. drive: tìm file trên Google Drive."},
				"query":         field("string", "Khi drive: vài từ trong tên hoặc nội dung file cần tìm, ví dụ catalogue LS2 2026."),
				"customer_code": customer,
				"subject":       field("string", "Tiêu đề email, một dòng, tối đa 200 ký tự."),
				"body":          field("string", "Nguyên văn nội dung email, tối đa 5000 ký tự, văn bản thường (không Markdown, không HTML), chưa gồm phần ký tên."),
				"file_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": notifications.MaxEmailAttachments,
					"description": fmt.Sprintf("File kèm: file_id của file trong việc này hoặc file tìm bằng action=drive, hay nguyên link Google Drive người giao đưa (tối đa %d file, tổng %d MB).", notifications.MaxEmailAttachments, notifications.MaxEmailAttachmentBytes>>20)},
			})},
		{agents.ToolProposeReply, worded(engine.PromptToolProposeReply),
			schema([]string{"replies"}, map[string]any{
				"replies": map[string]any{"type": "array", "minItems": 1, "maxItems": MaxReplies, "items": schema(nil, map[string]any{
					"conversation_id": field("string", "Mã hội thoại nhận tin. Để trống là hội thoại gắn với việc này."),
					"last_message_id": field("string", "id của tin mới nhất bạn đã đọc trong hội thoại đó: tin cuối trong messages của action=read, hoặc trong latest_messages của action=list. Có tin mới hơn thì phải đọc lại rồi mới soạn được."),
					"text":            field("string", "Nguyên văn tin khách sẽ đọc, văn bản thường, không Markdown, dài tối đa max_text trong reply của read_conversations. Để trống nếu chỉ gửi file."),
					"file_ids":        stringList("File gửi kèm: file_id của file trong việc này, hoặc file_id trong files của tin nhắn. Loại và cỡ file theo reply của read_conversations."),
				})},
			})},
	}
}
