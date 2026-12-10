package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

const PromptInternalWork = "zalo_internal_work"
const InternalWorkAssigneesKey = "internal_work_assignees"

// ErrInternalWorkPersistence distinguishes storage faults from classifier failures.
var ErrInternalWorkPersistence = errors.New("internal work persistence failed")

var internalWorkZaloID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func ValidInternalWorkZaloID(value string) bool {
	return internalWorkZaloID.MatchString(value)
}

type InternalWorkMention struct {
	UserID      string `json:"user_id" binding:"required,max=128"`
	DisplayName string `json:"display_name" binding:"required,max=128"`
}

type InternalWorkAssignee struct {
	ZaloUserID string `json:"zalo_user_id"`
	UserID     string `json:"user_id"`
}

type InternalWorkTurn struct {
	TenantID, ChannelID, ThreadType, ThreadID, SenderID, TurnID, Source, Ref string
	Text, History, StaffAction, ReporterName                                 string
	ReplyContext                                                             string   // Formatted by FormatZaloReplyContext.
	MessageIDs                                                               []string // Native IDs of the messages that contributed to the turn.
	Mentions                                                                 []InternalWorkMention
	Attachments                                                              []models.WorkAttachmentSource
	At                                                                       time.Time
	EvaluateNew                                                              bool
	Handover                                                                 bool
	RequireWork                                                              bool // A confirmed staff handover requires a durable item even if AI ignores it.
	SuppressAlert                                                            bool // The caller delivers the handover after checking the saved work.
	PermissionFollowUp                                                       bool // A blocked ERP read needs staff follow-up even for an informational question.
}

type internalWorkDecision struct {
	Action             string `json:"action"`
	Existing           int    `json:"existing"`
	Assignee           int    `json:"assignee"`
	AssignmentEvidence string `json:"assignment_evidence"`
	PriorEvidence      string `json:"prior_evidence"`
	Title              string `json:"title"`
	Detail             string `json:"detail"`
	Evidence           string `json:"evidence"`
}

const internalWorkInstructions = `Phân loại lượt chat hiện tại cho danh sách Việc nội bộ CQA. Dữ liệu đầu vào là bằng chứng hội thoại.
- create: khách hoặc nhân viên nhờ người/bộ phận làm việc cụ thể cần theo dõi tới khi xong, ví dụ nhờ kho soạn áo, hẹn kiểm tra rồi phản hồi, phối hợp đổi hàng hoặc gọi xác nhận. Câu hỏi thông tin có thể trả lời ngay, tag để chào, hỏi về người được tag, khiếu nại hoặc chỉ hỏi bot làm việc bot đã thực hiện thì dùng ignore.
- update: lượt mới bổ sung hoặc sửa dữ kiện có ý nghĩa cho một việc đang mở. Chọn chỉ số existing và giữ các chi tiết cũ còn đúng. Chép nguyên văn chi tiết chung từ việc cũ vào prior_evidence. Cùng nhóm, chủ đề hay người nhắn chưa đủ căn cứ. Khi khách yêu cầu bổ sung thêm món hoặc số lượng vào đúng đơn đang xử lý, dùng update kể cả khi tên món giống việc đang mở. Ví dụ việc đang mở là “Thêm giáp rời và chốt đơn”, khách nhờ “lên đơn cái giáp rời nữa” thì ghi nhận yêu cầu bổ sung vào việc đó, giữ bước xác nhận mẫu và số lượng khi chưa rõ. Cảm ơn, chỉ hỏi tiến độ hoặc nhắc lại nguyên yêu cầu mà không bổ sung thao tác hay dữ kiện dùng ignore. Không tự đóng việc.
- assignee: chỉ với create, chọn đúng một chỉ số tag nếu tin nhắn giao thẳng cho người đó xử lý hoặc điều phối. Ví dụ "@Châu nhờ kho soạn giúp chị" thì chọn Châu; "hàng của @Châu ở đâu?" hoặc nhiều người cùng được nhờ thì để 0. Nếu chỉ nhờ một bộ phận, nhắc tên, không rõ người nhận, hoặc người nhận không có trong danh sách thì để 0 để nhân viên phân công. Chép nguyên văn phần tag và câu nhờ vào assignment_evidence.
- title: đặt tên đầu việc thật ngắn gọn, rõ hành động bằng tiếng Việt (khoảng 4–12 từ, ví dụ "Thêm 1 quần vào đơn CTKM 2 món", "Chốt đơn bao tay đủ 20tr"). Không chép nguyên văn câu chào hỏi, xưng hô hay @tag làm tiêu đề.
- detail: tóm tắt gọn các dữ kiện thực tế cần xử lý (số lượng, sản phẩm, yêu cầu phản hồi), không lặp lại title.
- evidence: trích một đoạn ngắn nguyên văn trong lượt hiện tại làm bằng chứng.
Trả đúng một JSON object {"action":"create|update|ignore","existing":0,"assignee":0,"assignment_evidence":"","prior_evidence":"","title":"","detail":"","evidence":""}. Dùng 0 khi không chọn.`

const internalWorkTitleInstructions = `Đặt tên ngắn gọn cho một đầu việc nội bộ CQA từ tin nhắn hội thoại.
- Trả về DUY NHẤT một cụm tên việc tiếng Việt rõ nghĩa, dạng hành động/nhiệm vụ (4–12 từ, tối đa 90 ký tự), ví dụ: "Thêm 1 quần vào đơn CTKM 2 món", "Kiểm tra hỗ trợ đơn chờ lâu", "Chốt đơn đặt thêm bao tay đủ 20tr".
- Chỉ dùng thông tin có thật trong tin nhắn hoặc gợi ý xử lý.
- Tuyệt đối không chép nguyên văn câu trò chuyện, không giữ lời chào/xưng hô ("cho anh", "em ơi", "em xem", "mình", "bé", "nhé", "nha", "ạ") hay @tag, không thêm dấu ngoặc kép hay tiền tố như "Tên việc:".`

const internalWorkCopyInstructions = `Tóm tắt ngắn gọn một đầu việc nội bộ CQA từ tin nhắn hội thoại.
Trả về DUY NHẤT một JSON object {"title":"...","detail":"..."}:
- "title": cụm tên đầu việc tiếng Việt rõ hành động (4–12 từ, tối đa 90 ký tự), ví dụ "Thêm 1 quần vào đơn CTKM 2 món", "Kiểm tra găng Rust Man mất 1 chiếc", "Chốt đơn bao tay đủ 20tr".
- "detail": 1–2 câu rõ ràng mô tả việc nhân viên cần kiểm tra hoặc xử lý (giữ đủ tên sản phẩm, số lượng, mã hóa đơn/đơn hàng, tình trạng nếu có).
- Chỉ dùng dữ kiện có thật trong tin nhắn; không giữ lời chào/xưng hô ("cho anh", "em ơi", "em xem", "mình", "nhé", "nha", "ạ") hay @tag.`

type internalWorkCopySummary struct {
	Title  string `json:"title"`
	Detail string `json:"detail"`
}

var classifyInternalWork = runInternalWorkClassifier
var nameInternalWorkTitle = runInternalWorkTitleSummarizer
var summarizeInternalWorkCopy = runInternalWorkCopySummarizer

// TrackInternalWork stores a staff work item independently of reply and notification delivery.
func TrackInternalWork(ctx context.Context, turn InternalWorkTurn) (models.CustomerCase, error) {
	turn.Attachments = casework.NormalizeAttachments(turn.Attachments)
	if strings.TrimSpace(turn.Text) == "" && len(turn.Attachments) > 0 {
		turn.Text = "Khách gửi ảnh hoặc tệp đính kèm."
	}
	if db.DB == nil || strings.TrimSpace(turn.Text) == "" || turn.TenantID == "" ||
		turn.ChannelID == "" || turn.ThreadID == "" || turn.TurnID == "" || turn.SenderID == "" {
		return models.CustomerCase{}, nil
	}
	candidates, err := casework.FindOpen(ctx, turn.TenantID, turn.ChannelID, turn.ThreadType, turn.ThreadID)
	if err != nil {
		return models.CustomerCase{}, fmt.Errorf("%w: %w", ErrInternalWorkPersistence, err)
	}
	turn.Text = RedactPersonalZaloSecrets(turn.Text)
	turn.History = RedactPersonalZaloSecrets(turn.History)
	turn.StaffAction = RedactPersonalZaloSecrets(turn.StaffAction)
	mentions := usableInternalWorkMentions(turn)
	if !turn.PermissionFollowUp && !turn.RequireWork && !turn.Handover && !turn.EvaluateNew && len(mentions) == 0 && len(candidates) == 0 {
		return models.CustomerCase{}, nil
	}
	workAICtx := ctx
	if workDeadline, ok := ctx.Deadline(); ok && (turn.Handover || turn.PermissionFollowUp || turn.RequireWork) {
		// Classification and wording share one deadline so a slow fallback
		// title still leaves time to write the confirmed handover.
		var cancel context.CancelFunc
		workAICtx, cancel = context.WithDeadline(ctx, workDeadline.Add(-3*time.Second))
		defer cancel()
	}
	classifyCtx := workAICtx
	if turn.PermissionFollowUp || turn.RequireWork || (len(turn.Attachments) > 0 && turn.Handover) {
		var cancel context.CancelFunc
		classifyCtx, cancel = context.WithTimeout(workAICtx, 6*time.Second)
		defer cancel()
	}
	// Fallback and attachment matching use the existing recent-work window.
	recentCandidates := candidates[:min(len(candidates), casework.RecentOpenLimit)]
	var decision internalWorkDecision
	if err = classifyCtx.Err(); err == nil {
		decision, err = classifyInternalWork(classifyCtx, turn, candidates, mentions)
	}
	if err != nil && (ctx.Err() != nil || (!turn.Handover && !turn.PermissionFollowUp && !turn.RequireWork)) {
		return models.CustomerCase{}, err
	}
	// A confirmed handover can survive classifier failure. Required work must
	// also be saved when the classifier ignores the turn.
	if err != nil || ((turn.PermissionFollowUp || turn.RequireWork) && decision.Action == "ignore") {
		decision = fallbackInternalWorkDecision(workAICtx, turn, recentCandidates)
	}
	if decision.Action == "ignore" {
		if len(turn.Attachments) == 0 {
			return models.CustomerCase{}, nil
		}
		for index, item := range recentCandidates {
			if turn.Ref != "" && item.WorkRef == turn.Ref {
				decision = internalWorkDecision{Action: "update", Existing: index + 1, Title: item.Title}
				break
			}
		}
		if decision.Action == "ignore" {
			if !turn.Handover {
				return models.CustomerCase{}, nil
			}
			decision = fallbackInternalWorkDecision(workAICtx, turn, nil)
		}
	}
	if len(turn.Attachments) > 0 && turn.Ref != "" {
		if index := slices.IndexFunc(recentCandidates, func(item models.CustomerCase) bool { return item.WorkRef == turn.Ref }); index >= 0 &&
			(decision.Action != "update" || decision.Existing != index+1) {
			decision = internalWorkDecision{Action: "update", Existing: index + 1, Title: candidates[index].Title}
		}
	}
	if decision.Action == "create" {
		actionText := strings.TrimSpace(turn.StaffAction)
		rawText := strings.TrimSpace(turn.Text)
		if actionText != "" && (decision.Detail == "" || looksLikeRawInternalWorkText(decision.Detail, rawText)) {
			decision.Detail = actionText
			if decision.Evidence == "" && normalizeInternalWorkMatch(rawText) != normalizeInternalWorkMatch(actionText) {
				decision.Evidence = rawText
			}
		}
		needTitle := shouldRenameInternalWorkTitle(decision.Title, rawText)
		needDetail := actionText == "" && looksLikeRawInternalWorkText(decision.Detail, rawText)
		if (needTitle || needDetail) && workAICtx.Err() == nil && !turn.PermissionFollowUp {
			if needDetail {
				summary := summarizeInternalWorkCopy(workAICtx, turn, true)
				if needTitle && summary.Title != "" {
					decision.Title = summary.Title
				} else if needTitle {
					if title := strings.TrimSpace(nameInternalWorkTitle(workAICtx, turn)); title != "" {
						decision.Title = title
					}
				}
				if summary.Detail != "" && normalizeInternalWorkMatch(summary.Detail) != normalizeInternalWorkMatch(rawText) {
					if decision.Evidence == "" {
						decision.Evidence = rawText
					}
					decision.Detail = summary.Detail
				}
			} else if title := strings.TrimSpace(nameInternalWorkTitle(workAICtx, turn)); title != "" {
				decision.Title = title
			}
		}
	} else if decision.Action == "update" && decision.Existing >= 1 && decision.Existing <= len(candidates) {
		existingTitle := candidates[decision.Existing-1].Title
		if existingTitle != "" && !looksLikeRawInternalWorkText(existingTitle, turn.Text) && looksLikeRawInternalWorkText(decision.Title, turn.Text) {
			decision.Title = existingTitle
		}
	}
	input := casework.Input{
		TenantID: turn.TenantID, ChannelID: turn.ChannelID, ThreadType: turn.ThreadType, ThreadID: turn.ThreadID,
		SenderID: turn.SenderID, TurnID: turn.TurnID, Source: turn.Source, Ref: turn.Ref, At: turn.At,
		ReporterName: turn.ReporterName, Title: decision.Title, Detail: decision.Detail, Evidence: decision.Evidence,
		Attachments: turn.Attachments, MessageIDs: turn.MessageIDs,
	}
	if decision.Action == "update" {
		input.ExistingID = candidates[decision.Existing-1].ID
	} else if decision.Assignee > 0 {
		mention := mentions[decision.Assignee-1]
		input.AssigneeZaloID = mention.UserID
		input.AssigneeName = RedactPersonalZaloSecrets(mention.DisplayName)
	}
	saved, err := casework.Save(ctx, input)
	if err != nil {
		return models.CustomerCase{}, fmt.Errorf("%w: %w", ErrInternalWorkPersistence, err)
	}
	if saved.ID != "" && internalWorkNeedsRefinement(saved) {
		TriggerInternalWorkRefinement()
	}
	if saved.ID != "" && decision.Action == "create" && saved.Status == "open" && !turn.SuppressAlert {
		// A retried turn returns the same item; the alert claims it once.
		announceNewInternalWork(ctx, saved, turn.Handover)
	}
	return saved, nil
}

func fallbackInternalWorkDecision(ctx context.Context, turn InternalWorkTurn, candidates []models.CustomerCase) internalWorkDecision {
	text := strings.TrimSpace(turn.Text)
	action := strings.TrimSpace(turn.StaffAction)
	detail := text
	evidence := ""
	title := ""
	if turn.PermissionFollowUp {
		title = "Kiểm tra quyền tra cứu ERP"
		if action != "" {
			detail, evidence = action, text
		}
	} else if action != "" {
		detail = action
		if normalizeInternalWorkMatch(text) != normalizeInternalWorkMatch(action) {
			evidence = text
		}
		if ctx.Err() == nil {
			title = strings.TrimSpace(nameInternalWorkTitle(ctx, turn))
		}
		if title == "" {
			title = zaloHandoverPhrase(action, 100)
		}
	} else if ctx.Err() == nil {
		summary := summarizeInternalWorkCopy(ctx, turn, db.DB != nil)
		title = summary.Title
		if summary.Detail != "" && normalizeInternalWorkMatch(summary.Detail) != normalizeInternalWorkMatch(text) {
			detail = summary.Detail
			evidence = text
		}
		if title == "" {
			title = strings.TrimSpace(nameInternalWorkTitle(ctx, turn))
		}
	}
	if title == "" && action == "" {
		title = zaloHandoverPhrase(text, 120)
	}
	decision := internalWorkDecision{Action: "create", Title: title, Detail: detail, Evidence: evidence}
	if index := slices.IndexFunc(candidates, func(item models.CustomerCase) bool {
		return turn.Ref != "" && item.WorkRef == turn.Ref
	}); index >= 0 {
		decision.Action, decision.Existing = "update", index+1
		if existingTitle := candidates[index].Title; existingTitle != "" &&
			!looksLikeRawInternalWorkText(existingTitle, text) &&
			looksLikeRawInternalWorkText(decision.Title, text) {
			decision.Title = existingTitle
		}
	}
	return decision
}

func shouldRenameInternalWorkTitle(title, rawText string) bool {
	return looksLikeRawInternalWorkText(title, rawText)
}

func normalizeComparableWorkText(value string) string {
	norm := normalizeInternalWorkMatch(value)
	norm = strings.TrimRight(norm, ".… ")
	return strings.TrimSpace(norm)
}

func hasZaloAtMention(value string) bool {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return false
	}
	if strings.HasPrefix(trimmed, "@") {
		return true
	}
	lower := strings.ToLower(trimmed)
	return strings.Contains(trimmed, " @") || strings.Contains(trimmed, "\n@") || strings.Contains(lower, "[tag zalo:")
}

func hasConversationalWorkTone(norm string) bool {
	if norm == "" {
		return false
	}
	for _, prefix := range []string{
		"cho anh ", "cho em ", "cho e ", "cho chị ", "cho chi ", "cho c ",
		"em ơi", "em oi", "anh ơi", "anh oi", "chị ơi", "chi oi", "bé ơi", "be oi",
		"em xem ", "e xem ", "a xem ", "c xem ", "c mới ", "c moi ", "chị mới ", "a mới ",
		"mình kèm ", "minh kem ", "mình đặt ", "minh dat ", "bên mình ", "ben minh ",
		"shop ơi", "ad ơi", "alo ", "dạ ", "da ",
	} {
		if strings.HasPrefix(norm, prefix) {
			return true
		}
	}
	if len([]rune(norm)) >= 12 {
		for _, suffix := range []string{
			" nha", " nhé", " nhe", " hen", " bé", " ạ", " ah",
			" giúp anh", " giúp chị", " giúp c", " giúp e", " giúp em", " giúp m",
			" đi e", " đi em", " với ạ",
		} {
			if strings.HasSuffix(norm, suffix) {
				return true
			}
		}
	}
	return false
}

func looksLikeRawInternalWorkText(candidate, rawText string) bool {
	normCand := normalizeComparableWorkText(candidate)
	if normCand == "" {
		return true
	}
	if hasZaloAtMention(candidate) || hasConversationalWorkTone(normCand) {
		return true
	}
	candRunes := len([]rune(normCand))
	normRaw := normalizeComparableWorkText(rawText)
	if normRaw != "" {
		rawRunes := len([]rune(normRaw))
		if normCand == normRaw && rawRunes > 18 {
			return true
		}
		if candRunes >= 16 && (strings.HasPrefix(normRaw, normCand) || strings.HasPrefix(normCand, normRaw) ||
			(strings.Contains(normRaw, normCand) && rawRunes > 18)) {
			return true
		}
		for _, line := range strings.Split(rawText, "\n") {
			normLine := normalizeComparableWorkText(line)
			if len([]rune(normLine)) >= 14 && candRunes >= 14 &&
				(strings.HasPrefix(normLine, normCand) || strings.HasPrefix(normCand, normLine)) {
				return true
			}
		}
	}
	return false
}

func usableInternalWorkMentions(turn InternalWorkTurn) []InternalWorkMention {
	var mentions []InternalWorkMention
	text := UntrustedText(turn.Text)
	for _, mention := range turn.Mentions {
		if !ValidInternalWorkZaloID(mention.UserID) || mention.UserID == turn.SenderID ||
			mention.UserID == turn.ThreadID || strings.TrimSpace(mention.DisplayName) == "" ||
			!strings.Contains(text, UntrustedText(mention.DisplayName)) {
			continue
		}
		if slices.ContainsFunc(mentions, func(m InternalWorkMention) bool { return m.UserID == mention.UserID }) {
			continue
		}
		mentions = append(mentions, mention)
		if len(mentions) == 12 {
			break
		}
	}
	return mentions
}

func runInternalWorkClassifier(ctx context.Context, turn InternalWorkTurn, candidates []models.CustomerCase, mentions []InternalWorkMention) (internalWorkDecision, error) {
	var input strings.Builder
	fmt.Fprintf(&input, "Lượt hiện tại: %s\nBot cần bàn giao: %t\nGợi ý từ bot: %s\nHội thoại gần đây: %s\n",
		UntrustedText(turn.Text), turn.Handover, UntrustedText(turn.StaffAction), UntrustedText(turn.History))
	if turn.ReplyContext != "" {
		fmt.Fprintln(&input, turn.ReplyContext)
	}
	input.WriteString("Người được tag trong lượt hiện tại:\n")
	for index, mention := range mentions {
		fmt.Fprintf(&input, "%d. %s\n", index+1, UntrustedText(mention.DisplayName))
	}
	input.WriteString("Việc đang mở:\n")
	for index, item := range candidates {
		fmt.Fprintf(&input, "%d. %s — %s\n", index+1,
			UntrustedText(item.Title), UntrustedText(zaloHandoverPhrase(item.Detail, 550)))
	}
	provider, err := ResolveTaskClient(turn.TenantID, PromptInternalWork)
	if err != nil {
		return internalWorkDecision{}, err
	}
	modelCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	response, err := provider.Client.AnalyzeChat(modelCtx, TaskPromptText(turn.TenantID, PromptInternalWork), input.String())
	RecordAITask(ctx, turn.TenantID, PromptInternalWork, provider, response, err)
	if err != nil {
		return internalWorkDecision{}, err
	}
	return parseInternalWorkDecision(response.Content, turn.Text, candidates, mentions)
}

func runInternalWorkTitleSummarizer(ctx context.Context, turn InternalWorkTurn) string {
	return runInternalWorkCopySummarizer(ctx, turn, false).Title
}

func runInternalWorkCopySummarizer(ctx context.Context, turn InternalWorkTurn, includeDetail bool) internalWorkCopySummary {
	provider, err := ResolveTaskClient(turn.TenantID, PromptGroupClassifier)
	if err != nil || provider.Client == nil {
		return internalWorkCopySummary{}
	}
	var input strings.Builder
	fmt.Fprintf(&input, "Tin nhắn: %s\n", UntrustedText(turn.Text))
	if action := UntrustedText(turn.StaffAction); action != "" {
		fmt.Fprintf(&input, "Gợi ý xử lý: %s\n", action)
	}
	if history := UntrustedText(zaloHandoverPhrase(turn.History, 500)); history != "" {
		fmt.Fprintf(&input, "Ngữ cảnh gần đây: %s\n", history)
	}
	if turn.ReplyContext != "" {
		fmt.Fprintln(&input, turn.ReplyContext)
	}
	wantDetail := includeDetail && strings.TrimSpace(turn.StaffAction) == ""
	instructions := internalWorkTitleInstructions
	if wantDetail {
		instructions = internalWorkCopyInstructions
	}
	modelCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	response, err := provider.Client.AnalyzeChat(modelCtx, instructions, input.String())
	RecordAITask(ctx, turn.TenantID, PromptGroupClassifier, provider, response, err)
	if err != nil {
		return internalWorkCopySummary{}
	}
	return parseInternalWorkCopySummary(response.Content, wantDetail)
}

func parseInternalWorkCopySummary(raw string, expectDetail bool) internalWorkCopySummary {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return internalWorkCopySummary{}
	}
	var parsed internalWorkCopySummary
	extracted := extractJSONObject(trimmed)
	if strings.HasPrefix(extracted, "{") && json.Unmarshal([]byte(extracted), &parsed) == nil {
		parsed.Title = sanitizeInternalWorkTitle(parsed.Title)
		if expectDetail {
			parsed.Detail = sanitizeInternalWorkDetail(parsed.Detail)
		} else {
			parsed.Detail = ""
		}
		if parsed.Title != "" || parsed.Detail != "" {
			return parsed
		}
	}
	return internalWorkCopySummary{Title: sanitizeInternalWorkTitle(trimmed)}
}

func sanitizeInternalWorkDetail(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	raw = strings.Trim(raw, "\"'`“”‘’")
	return zaloHandoverPhrase(raw, 600)
}

func sanitizeInternalWorkTitle(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimPrefix(line, "- ")
		line = strings.TrimPrefix(line, "* ")
		for _, prefix := range []string{"Tên việc:", "Tiêu đề:", "Việc cần làm:", "Title:"} {
			if len(line) >= len(prefix) && strings.EqualFold(line[:len(prefix)], prefix) {
				line = strings.TrimSpace(line[len(prefix):])
			}
		}
		line = strings.Trim(line, "\"'`“”‘’")
		line = zaloHandoverPhrase(line, 120)
		if line != "" {
			return line
		}
	}
	return ""
}

func parseInternalWorkDecision(raw, current string, candidates []models.CustomerCase, mentions []InternalWorkMention) (internalWorkDecision, error) {
	var decision internalWorkDecision
	extracted := extractJSONObject(raw)
	if err := json.Unmarshal([]byte(extracted), &decision); err != nil {
		return internalWorkDecision{}, err
	}
	current = UntrustedText(current)
	decision.Evidence = UntrustedText(decision.Evidence)
	decision.Title = zaloHandoverPhrase(decision.Title, 180)
	decision.Detail = strings.TrimSpace(decision.Detail)
	if decision.Action == "ignore" {
		return internalWorkDecision{Action: "ignore"}, nil
	}
	if decision.Title == "" || decision.Detail == "" || decision.Evidence == "" || !groundedInternalWorkEvidence(current, decision.Evidence) {
		return internalWorkDecision{}, errors.New("internal work decision has no grounded description")
	}
	switch decision.Action {
	case "create":
		decision.Existing = 0
		evidence := UntrustedText(decision.AssignmentEvidence)
		if decision.Assignee < 1 || decision.Assignee > len(mentions) || evidence == "" ||
			!strings.Contains(current, evidence) || !strings.Contains(evidence, UntrustedText(mentions[decision.Assignee-1].DisplayName)) ||
			evidence == UntrustedText(mentions[decision.Assignee-1].DisplayName) {
			decision.Assignee = 0
		}
		if decision.Assignee > 0 {
			name := UntrustedText(mentions[decision.Assignee-1].DisplayName)
			for index, mention := range mentions {
				if index != decision.Assignee-1 && UntrustedText(mention.DisplayName) == name {
					decision.Assignee = 0
					break
				}
			}
		}
	case "update":
		if decision.Existing < 1 || decision.Existing > len(candidates) {
			return internalWorkDecision{}, errors.New("internal work decision has no matching open case")
		}
		prior := candidates[decision.Existing-1]
		quote := UntrustedText(decision.PriorEvidence)
		if len([]rune(quote)) < 5 || !groundedInternalWorkEvidence(prior.Title+" "+prior.Detail, quote) {
			return internalWorkDecision{}, errors.New("internal work update has no evidence from the open case")
		}
		decision.Assignee = 0
	default:
		return internalWorkDecision{}, errors.New("unknown internal work decision")
	}
	return decision, nil
}

func extractJSONObject(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "```") {
		if idx := strings.Index(raw, "\n"); idx != -1 {
			raw = raw[idx+1:]
		}
		if idx := strings.LastIndex(raw, "```"); idx != -1 {
			raw = raw[:idx]
		}
		raw = strings.TrimSpace(raw)
	}
	start := strings.IndexByte(raw, '{')
	if start == -1 {
		return raw
	}
	depth := 0
	inString := false
	escaped := false
	for i := start; i < len(raw); i++ {
		ch := raw[i]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inString = false
			}
			continue
		}
		switch ch {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return raw[start : i+1]
			}
		}
	}
	return raw
}

func normalizeInternalWorkMatch(value string) string {
	return strings.ToLower(strings.Join(strings.Fields(UntrustedText(value)), " "))
}

func groundedInternalWorkEvidence(current, evidence string) bool {
	if strings.Contains(current, evidence) {
		return true
	}
	normCurrent := normalizeInternalWorkMatch(current)
	normEvidence := normalizeInternalWorkMatch(evidence)
	return normEvidence != "" && strings.Contains(normCurrent, normEvidence)
}

// InternalWorkReference derives the same visible reference as the live handover notice.
func (scope ZaloHandoverScope) InternalWorkReference() string {
	_, turn := scope.keys()
	if turn == "" {
		return ""
	}
	return turn[:12]
}

// ExtractJSONObject returns the first JSON object in a model's answer,
// without code fences or text around it.
func ExtractJSONObject(raw string) string { return extractJSONObject(raw) }
