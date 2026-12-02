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
	"gorm.io/gorm"
)

const PromptInternalWork = "zalo_internal_work"
const InternalWorkAssigneesKey = "internal_work_assignees"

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
	Mentions                                                                 []InternalWorkMention
	At                                                                       time.Time
	EvaluateNew                                                              bool
	Handover                                                                 bool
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
- update: lượt mới bổ sung hoặc sửa dữ kiện có ý nghĩa cho một việc đang mở. Chọn chỉ số existing và giữ các chi tiết cũ còn đúng. Chép nguyên văn chi tiết chung từ việc cũ vào prior_evidence. Cùng nhóm, chủ đề hay người nhắn chưa đủ căn cứ. Cảm ơn, nhắc lại nguyên việc và nói đã xong mà không có dữ kiện mới dùng ignore. Không tự đóng việc.
- assignee: chỉ với create, chọn đúng một chỉ số tag nếu tin nhắn giao thẳng cho người đó xử lý hoặc điều phối. Ví dụ "@Châu nhờ kho soạn giúp chị" thì chọn Châu; "hàng của @Châu ở đâu?" hoặc nhiều người cùng được nhờ thì để 0. Nếu chỉ nhờ một bộ phận, nhắc tên, không rõ người nhận, hoặc người nhận không có trong danh sách thì để 0 để nhân viên phân công. Chép nguyên văn phần tag và câu nhờ vào assignment_evidence.
- Evidence là đoạn nguyên văn ngắn trong lượt hiện tại cho thấy yêu cầu hoặc thông tin mới. Title nêu việc ngắn gọn. Detail ghi các dữ kiện có thật, gồm số lượng, sản phẩm và yêu cầu phản hồi.
Trả đúng một JSON object {"action":"create|update|ignore","existing":0,"assignee":0,"assignment_evidence":"","prior_evidence":"","title":"","detail":"","evidence":""}. Dùng 0 khi không chọn.`

var classifyInternalWork = runInternalWorkClassifier

// TrackInternalWork stores a staff work item independently of reply and notification delivery.
func TrackInternalWork(ctx context.Context, turn InternalWorkTurn) (models.CustomerCase, error) {
	if db.DB == nil || strings.TrimSpace(turn.Text) == "" || turn.TenantID == "" ||
		turn.ChannelID == "" || turn.ThreadID == "" || turn.TurnID == "" || turn.SenderID == "" {
		return models.CustomerCase{}, nil
	}
	candidates, err := casework.FindOpen(ctx, turn.TenantID, turn.ChannelID, turn.ThreadType, turn.ThreadID)
	if err != nil {
		return models.CustomerCase{}, err
	}
	turn.Text = RedactPersonalZaloSecrets(turn.Text)
	turn.History = RedactPersonalZaloSecrets(turn.History)
	turn.StaffAction = RedactPersonalZaloSecrets(turn.StaffAction)
	mentions := usableInternalWorkMentions(turn)
	if !turn.Handover && !turn.EvaluateNew && len(mentions) == 0 && len(candidates) == 0 {
		return models.CustomerCase{}, nil
	}
	decision, err := classifyInternalWork(ctx, turn, candidates, mentions)
	if err != nil {
		// A confirmed handover still gets a manual work item if classification fails.
		if !turn.Handover || ctx.Err() != nil {
			return models.CustomerCase{}, err
		}
		detail := strings.TrimSpace(turn.Text)
		if strings.TrimSpace(turn.StaffAction) != "" {
			detail += "\n" + strings.TrimSpace(turn.StaffAction)
		}
		decision = internalWorkDecision{Action: "create", Title: zaloHandoverPhrase(turn.Text, 120), Detail: detail}
		if index := slices.IndexFunc(candidates, func(item models.CustomerCase) bool {
			return turn.Ref != "" && item.WorkRef == turn.Ref
		}); index >= 0 {
			decision.Action, decision.Existing = "update", index+1
		}
	}
	if decision.Action == "ignore" {
		return models.CustomerCase{}, nil
	}
	input := casework.Input{
		TenantID: turn.TenantID, ChannelID: turn.ChannelID, ThreadType: turn.ThreadType, ThreadID: turn.ThreadID,
		SenderID: turn.SenderID, TurnID: turn.TurnID, Source: turn.Source, Ref: turn.Ref, At: turn.At,
		ReporterName: turn.ReporterName, Title: decision.Title, Detail: decision.Detail, Evidence: decision.Evidence,
	}
	if decision.Action == "update" {
		input.ExistingID = candidates[decision.Existing-1].ID
	} else if decision.Assignee > 0 {
		input.AssigneeID, input.AssigneeName, err = resolveInternalWorkAssignee(ctx, turn, mentions[decision.Assignee-1].UserID)
		if err != nil {
			input.AssigneeID, input.AssigneeName = "", ""
		}
	}
	return casework.Save(ctx, input)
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
	modelCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	response, err := provider.Client.AnalyzeChat(modelCtx, TaskPromptText(turn.TenantID, PromptInternalWork), input.String())
	RecordAITask(ctx, turn.TenantID, PromptInternalWork, provider, response, err)
	if err != nil {
		return internalWorkDecision{}, err
	}
	return parseInternalWorkDecision(response.Content, turn.Text, candidates, mentions)
}

func parseInternalWorkDecision(raw, current string, candidates []models.CustomerCase, mentions []InternalWorkMention) (internalWorkDecision, error) {
	var decision internalWorkDecision
	raw = strings.TrimSpace(raw)
	raw = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(raw, "```json"), "```"))
	if err := json.Unmarshal([]byte(raw), &decision); err != nil {
		return internalWorkDecision{}, err
	}
	current = UntrustedText(current)
	decision.Evidence = UntrustedText(decision.Evidence)
	decision.Title = zaloHandoverPhrase(decision.Title, 180)
	decision.Detail = strings.TrimSpace(decision.Detail)
	if decision.Action == "ignore" {
		return internalWorkDecision{Action: "ignore"}, nil
	}
	if decision.Title == "" || decision.Detail == "" || decision.Evidence == "" || !strings.Contains(current, decision.Evidence) {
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
		if len([]rune(quote)) < 5 || !strings.Contains(UntrustedText(prior.Title+" "+prior.Detail), quote) {
			return internalWorkDecision{}, errors.New("internal work update has no evidence from the open case")
		}
		decision.Assignee = 0
	default:
		return internalWorkDecision{}, errors.New("unknown internal work decision")
	}
	return decision, nil
}

func resolveInternalWorkAssignee(ctx context.Context, turn InternalWorkTurn, zaloUserID string) (string, string, error) {
	var metadata string
	err := db.DB.WithContext(ctx).Model(&models.Channel{}).Select("metadata").
		Where("tenant_id = ? AND id = ?", turn.TenantID, turn.ChannelID).Scan(&metadata).Error
	if err != nil || strings.TrimSpace(metadata) == "" {
		return "", "", err
	}
	var config struct {
		Assignees []InternalWorkAssignee `json:"internal_work_assignees"`
		Owners    []struct {
			ZaloUserID string `json:"account_external_id"`
			UserID     string `json:"user_id"`
		} `json:"account_owners"`
	}
	if err := json.Unmarshal([]byte(metadata), &config); err != nil {
		return "", "", err
	}
	userID := ""
	for _, item := range config.Assignees {
		if item.ZaloUserID == zaloUserID {
			userID = item.UserID
			break
		}
	}
	if userID == "" && turn.Source != "zalo_oa" {
		for _, item := range config.Owners {
			if item.ZaloUserID == zaloUserID {
				userID = item.UserID
				break
			}
		}
	}
	if userID == "" {
		return "", "", nil
	}
	var user models.User
	err = db.DB.WithContext(ctx).Model(&models.User{}).Select("users.id", "users.name", "users.email").
		Joins("JOIN user_tenants ON user_tenants.user_id = users.id AND user_tenants.tenant_id = ?", turn.TenantID).
		Where("users.id = ?", userID).Take(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	if strings.TrimSpace(user.Name) == "" {
		return user.ID, user.Email, nil
	}
	return user.ID, user.Name, nil
}

// InternalWorkReference derives the same visible reference as the live handover notice.
func (scope ZaloHandoverScope) InternalWorkReference() string {
	_, turn := scope.keys()
	if turn == "" {
		return ""
	}
	return turn[:12]
}
