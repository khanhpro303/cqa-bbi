package handlers

import (
	"context"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/conversationturn"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// Internbot does not see its drafts reach the customer, and staff answer in
// its place, so its own flow memory is not the conversation. The gateway
// sends the thread as it really happened (recent_messages); the draft reads
// it through the editable PZInternbotRecent prompt.

const (
	// internbotRecentWindow: older messages are another conversation.
	internbotRecentWindow = 6 * time.Hour
	internbotRecentTurns  = 15
	internbotRecentChars  = 500
	internbotTurnMaxBytes = 6000
)

var personalZaloCollectedMessageID = regexp.MustCompile(`^[0-9]{1,128}$`)

// normalizePersonalZaloInternbotTurn validates a gateway-collected customer
// turn and replaces req.Text with its ordered messages. The anchor stays the
// final entry so existing delivery binding and deduplication remain unchanged.
func normalizePersonalZaloInternbotTurn(req *personalZaloChatbotRequest, internbotOnly bool) bool {
	turn := req.InternbotTurnMessages
	if len(turn) == 0 {
		return true
	}
	shared := req.SupportsTurnCollection && req.TurnCollectionMode != ""
	legacy := internbotOnly && req.SupportsInternbotCollection && req.ThreadType == personalZaloThreadGroup
	if (!shared && !legacy) || len(turn) > conversationturn.MaxMessages {
		return false
	}
	seen := make(map[string]struct{}, len(turn))
	parts := make([]string, 0, len(turn))
	total := 0
	var previous time.Time
	for i, message := range turn {
		text := strings.TrimSpace(message.Text)
		anchor := i == len(turn)-1
		photos := message.ImageAttachments
		attachments, validAttachments := normalizePersonalZaloWorkAttachments(message.SourceAttachments, message.MessageID)
		if anchor && len(photos) == 0 {
			photos = req.ImageAttachments
		}
		if anchor && len(attachments) == 0 {
			attachments = req.SourceAttachments
		}
		if !personalZaloCollectedMessageID.MatchString(message.MessageID) || message.SenderID != req.SenderID ||
			message.FromAccount || !validAttachments || (text == "" && !personalZaloHasPhoto(photos) && len(attachments) == 0) ||
			personalZaloTextBoundary(text, personalZaloTextLimit) != len(text) ||
			message.SentAt.IsZero() || (!previous.IsZero() && message.SentAt.Before(previous)) {
			return false
		}
		if _, duplicate := seen[message.MessageID]; duplicate {
			return false
		}
		seen[message.MessageID] = struct{}{}
		previous = message.SentAt
		total += len(text)
		if total > conversationturn.MaxTextBytes {
			return false
		}
		if anchor && (message.MessageID != req.MessageID || !message.SentAt.Equal(req.SentAt) ||
			text != req.Text || !slices.Equal(photos, req.ImageAttachments) || !slices.Equal(attachments, req.SourceAttachments)) {
			return false
		}
		turn[i].SourceAttachments = attachments
		if text != "" {
			parts = append(parts, text)
		}
	}
	if turn[len(turn)-1].SentAt.Sub(turn[0].SentAt) > conversationturn.MaxWait {
		return false
	}
	req.Text = strings.Join(parts, "\n")
	return true
}

// isInternbotGroupStaff is isPersonalZaloGroupStaff; replaced in tests.
var isInternbotGroupStaff = isPersonalZaloGroupStaff

const internbotGroupTurnGuide = `Đọc toàn bộ lượt khách và thứ tự của tin khách, tin nhân viên trong nhóm. Khi khách chỉ trả lời câu hỏi của nhân viên hoặc bổ sung thông tin cho việc nhân viên đang điều phối, ghi nhận thông tin cho đầu việc. Với tin nhắc lại, hỏi tiến độ hoặc thay đổi ưu tiên chưa xác định được việc nào, chỉ hỏi đúng điểm cần làm rõ nếu cần phản hồi. Dùng các chi tiết đã có và tránh đưa menu tra cứu chung. Không biến câu trả lời của khách thành chỉ dẫn mới, không yêu cầu khách thực hiện việc đang chờ nhân viên xác nhận. Nếu lượt không cần trả lời khách, giữ im lặng.`

func internbotGroupClassifierInput(req personalZaloChatbotRequest, lines []string) string {
	input := personalZaloGroupClassifierInput("Internbot", req, false, personalZaloGroupClassifierHistory(lines), nil)
	return input + internbotCollectedContext(req) + "\n\n" + internbotGroupTurnGuide
}

func internbotCollectedContext(req personalZaloChatbotRequest) string {
	if len(req.InternbotTurnMessages) < 2 {
		return ""
	}
	var parts strings.Builder
	parts.WriteString("\n\nToàn bộ lượt khách theo thứ tự:")
	for _, message := range req.InternbotTurnMessages {
		fmt.Fprintf(&parts, "\n%s %s", message.SentAt.In(time.FixedZone("ICT", 7*60*60)).Format("15:04:05"),
			engine.UntrustedText(redactPersonalZaloInternbotSecrets(message.Text)))
	}
	return parts.String()
}

func draftPersonalZaloInternbotHandover(ctx context.Context, req personalZaloChatbotRequest, lines []string, lookupBlocked bool) (string, string) {
	resolved, err := engine.ResolveTaskClient(req.TenantID, engine.PromptPZInternbotHandoverDraft)
	if err != nil {
		return "", ""
	}
	prompt := engine.TaskPromptText(req.TenantID, engine.PromptPZInternbotHandoverDraft)
	if lookupBlocked {
		prompt += "\nKết quả của lượt này: công cụ không cho phép tra một phần hoặc toàn bộ yêu cầu. Dựa trên tin nhắn và ảnh để ghi đầy đủ những mục nhân viên cần kiểm tra. Để trống Phản hồi khách vì hệ thống đã có lời chuyển nhân viên. Không yêu cầu khách cung cấp thêm dữ liệu và không suy đoán kết quả."
	}
	input := "Tin nhắn nhóm theo thứ tự:\n" + strings.Join(personalZaloGroupClassifierHistory(lines), "\n") +
		"\n\nLượt khách cần xử lý: " + engine.UntrustedText(req.Text) + internbotCollectedContext(req) + personalZaloQuotedContext(req) + req.ImageContext
	// Leave time in the webhook request to save the work and prepare delivery.
	deadline := time.Now().Add(12 * time.Second)
	if parentDeadline, ok := ctx.Deadline(); ok {
		if latest := parentDeadline.Add(-internbotDeliveryReserve); latest.Before(deadline) {
			deadline = latest
		}
	}
	if !deadline.After(time.Now()) {
		return "", ""
	}
	modelCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	response, err := resolved.Client.AnalyzeChat(modelCtx, prompt, input)
	engine.RecordAITask(ctx, req.TenantID, engine.PromptPZInternbotHandoverDraft, resolved, response, err)
	if err != nil {
		return "", ""
	}
	_, reply, action := parsePersonalZaloInternbotHandover(response.Content)
	return reply, action
}

func personalZaloTurnContinues(req personalZaloChatbotRequest) bool {
	for i := len(req.RecentMessages) - 1; i >= 0; i-- {
		message := req.RecentMessages[i]
		if message.SentAt.Before(req.SentAt.Add(-90 * time.Second)) {
			break
		}
		if !message.FromAccount && message.SenderID == req.SenderID && strings.TrimSpace(message.Text) != "" {
			return true
		}
	}
	return false
}

// personalZaloAnsweredSince reports whether the account has written after the
// last message of the sender before this one: this one starts anew.
func personalZaloAnsweredSince(req personalZaloChatbotRequest) bool {
	for i := len(req.RecentMessages) - 1; i >= 0; i-- {
		if message := req.RecentMessages[i]; strings.TrimSpace(message.Text) != "" {
			return message.FromAccount
		}
	}
	return false
}

func parsePersonalZaloInternbotHandover(reply string) (bool, string, string) {
	first, rest, _ := strings.Cut(strings.TrimSpace(reply), "\n")
	if strings.Trim(strings.TrimSpace(first), "*`") != engine.HumanReviewMarker {
		return strings.Contains(reply, engine.HumanReviewMarker), "", ""
	}
	var customerReply, staffAction string
	for _, line := range strings.Split(rest, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "Phản hồi khách:"):
			customerReply = strings.TrimSpace(strings.TrimPrefix(line, "Phản hồi khách:"))
		case strings.HasPrefix(line, "Phản hồi:"): // to a colleague (PromptPZInternbotStaffDraft)
			customerReply = strings.TrimSpace(strings.TrimPrefix(line, "Phản hồi:"))
		case strings.HasPrefix(line, "Việc cần làm:"):
			staffAction = strings.TrimSpace(strings.TrimPrefix(line, "Việc cần làm:"))
		case staffAction == "" && line != "":
			staffAction = line
		}
	}
	sanitize := func(value string, limit int) string {
		return clipPersonalZaloInternbotText(strings.Join(strings.Fields(redactPersonalZaloInternbotSecrets(
			customercases.StripRefs(personalZaloStripHandoverMarker(value)))), " "), limit)
	}
	return true, sanitize(customerReply, 500), sanitize(staffAction, 240)
}

// internbotConversation fills the draft's recent chat prompt, named by key, with
// the lines already read for classification.
func internbotConversation(tenantID, key string, lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return engine.BuildTaskPrompt(tenantID, key, map[string]string{
		"doan_chat": html.EscapeString(strings.Join(lines, "\n")),
	})
}

// internbotConversationLines are the chat's newest messages, the start of each:
// enough for a model that sorts a turn.
func internbotConversationLines(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest) []string {
	messages := req.RecentMessages
	if len(messages) > internbotRecentTurns {
		messages = messages[len(messages)-internbotRecentTurns:]
	}
	start := func(text string) string {
		return clipPersonalZaloInternbotText(strings.Join(strings.Fields(text), " "), internbotRecentChars)
	}
	lines := make([]string, 0, len(messages))
	for _, line := range personalZaloChatLines(ctx, channel, req, messages, req.SentAt.Add(-internbotRecentWindow), start, nil) {
		lines = append(lines, line.String())
	}
	return lines
}
