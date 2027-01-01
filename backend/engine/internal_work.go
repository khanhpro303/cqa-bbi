package engine

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/caselink"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"golang.org/x/text/unicode/norm"
)

const PromptInternalWork = "zalo_internal_work"
const InternalWorkAssigneesKey = "internal_work_assignees"

// ErrInternalWorkPersistence distinguishes storage faults from classifier failures.
var ErrInternalWorkPersistence = errors.New("internal work persistence failed")

// errUnverifiedInternalWorkUpdate means the model proposed a continuation without naming an open work.
var errUnverifiedInternalWorkUpdate = errors.New("internal work update has no verified case link")

var internalWorkRefToken = regexp.MustCompile(`#[A-Za-z0-9_-]+`)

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
	ReplyContext                                                             string                                // Formatted by FormatZaloReplyContext.
	LoadContext                                                              func() (history, replyContext string) // Fills History and ReplyContext of a native reply, once its work is known.
	MessageIDs                                                               []string                              // Native IDs of the messages that contributed to the turn.
	LinkEvidence                                                             caselink.Evidence                     // Original authenticated messages, before adding context.
	verifiedWorkIndex                                                        int
	mayContinue                                                              bool // Without a quote or code, the model may still put the turn on an open work.
	Mentions                                                                 []InternalWorkMention
	Attachments                                                              []models.WorkAttachmentSource
	At                                                                       time.Time
	EvaluateNew                                                              bool
	Handover                                                                 bool
	RequireWork                                                              bool                  // A confirmed staff handover requires a durable item even if AI ignores it.
	SuppressAlert                                                            bool                  // The caller delivers the handover after checking the saved work.
	PermissionFollowUp                                                       bool                  // A blocked ERP read needs staff follow-up even for an informational question.
	due                                                                      *internalWorkDueRules // Set when the channel gives its work a due time.
}

type internalWorkDecision struct {
	Action             string `json:"action"`
	Existing           int    `json:"existing"`
	Assignee           int    `json:"assignee"`
	AssignmentEvidence string `json:"assignment_evidence"`
	Title              string `json:"title"`
	Detail             string `json:"detail"`
	Evidence           string `json:"evidence"`
	// Due is read apart, so that a malformed deadline never costs the work.
	Due internalWorkDue `json:"-"`
}

const internalWorkInstructions = `Phân loại lượt chat hiện tại cho danh sách Việc nội bộ CQA. Dữ liệu đầu vào là bằng chứng hội thoại.
- create: khách hoặc nhân viên nhờ người/bộ phận làm việc cụ thể cần theo dõi tới khi xong, ví dụ nhờ kho soạn áo, hẹn kiểm tra rồi phản hồi, phối hợp đổi hàng hoặc gọi xác nhận. Câu hỏi thông tin có thể trả lời ngay, tag để chào, hỏi về người được tag, khiếu nại hoặc chỉ hỏi bot làm việc bot đã thực hiện thì dùng ignore.
- update: lượt mới nối tiếp đúng một việc đang mở: bổ sung hoặc sửa dữ kiện, trả lời câu hỏi, giải thích hay báo tình hình của việc đó. Đọc tin được trả lời và hội thoại gần đây để hiểu câu ngắn: đồng nghiệp hỏi "đơn LS22 sao chưa xử lý", người kia trả lời "mới có đơn mới á chị" là nối tiếp việc LS22, không phải việc mới. existing là số thứ tự của việc; detail chỉ mô tả phần mới. Cảm ơn, chỉ hỏi tiến độ hoặc nhắc lại nguyên yêu cầu mà không bổ sung dữ kiện dùng ignore. Không tự đóng việc.
- assignee: chỉ với create. Danh sách "Nhân viên được tag" chỉ gồm nhân viên đã xác minh mà người nhắn tag bằng tag Zalo trong lượt này; khi tạo việc, hệ thống luôn giao cho một người trong danh sách. Chọn chỉ số người phụ trách chính: người được nhờ làm phần việc chính hoặc điều phối. Ví dụ "@Mia ơi thanh toán đơn này, với xác nhận cashback nhé @Vi" thì chọn Mia. Để 0 khi không phân biệt được người chính; hệ thống giao cho người được tag đầu tiên. Chép phần tag và câu nhờ vào assignment_evidence.
- title: đặt tên đầu việc thật ngắn gọn, rõ hành động bằng tiếng Việt (khoảng 4–12 từ, ví dụ "Thêm 1 quần vào đơn CTKM 2 món", "Chốt đơn bao tay đủ 20tr"). Không chép nguyên văn câu chào hỏi, xưng hô hay @tag làm tiêu đề.
- detail: tóm tắt gọn các dữ kiện thực tế cần xử lý (số lượng, sản phẩm, yêu cầu phản hồi), không lặp lại title. Nếu gợi ý chuyển người đề xuất cách đáp ứng nhu cầu hàng hóa, giữ phương án phù hợp và ghi rõ đó là đề xuất cần kiểm tra.
- evidence: trích một đoạn ngắn nguyên văn trong lượt hiện tại làm bằng chứng.
- Ảnh, video, tệp: phần trong ngoặc vuông cho biết nội dung đính kèm của lượt. Đính kèm không có chữ chỉ là bằng chứng của một việc khi nội dung của nó khớp đúng việc đó. Không gắn ảnh vào yêu cầu trước đó của người khác trong hội thoại chỉ vì đó là tin gần nhất. Nếu chưa rõ ảnh nói về việc gì, đặt title và detail theo nội dung ảnh (ví dụ "Kiểm tra ảnh 2 mũ E8 khách gửi").`

const internalWorkDecisionFormat = `Chỉ số việc được hệ thống xác minh khác 0 nghĩa là lượt này nêu mã hoặc trích dẫn tin của đúng việc đó. Nội dung nối tiếp việc đó thì chọn update với đúng chỉ số này; không cần chép lại chữ của việc cũ. Nội dung nhờ một việc độc lập thì chọn create, dù có trích dẫn. Một lượt gom có vấn đề độc lập không được dùng để cập nhật việc cũ.
Khi chỉ số đó là 0, tự đọc hiểu tin được trả lời, hội thoại gần đây và các việc đang mở:
- Biết chắc lượt này bổ sung, sửa hoặc trả lời cho chính phần việc của đúng một việc đang mở, và có dữ kiện mới: chọn update với existing là số của việc đó, không cần trích dẫn hay mã việc. Nếu dòng "được tự nối vào việc đang mở" ghi "không" thì không dùng update: còn việc cần nhân viên xử lý thì chọn create và đặt existing, chỉ trả lời hay báo tình hình thì chọn ignore.
- Nhờ thêm một việc khác thì chọn create, dù cùng đơn, cùng món hay cùng khách. Lượt có cả phần nói tiếp việc cũ thì ghi luôn phần đó vào detail, kèm mã việc cũ.
- Tag nhân viên khác người phụ trách của việc đó để nhờ làm: chọn create, đặt existing là số của việc đó.
- Cần nhân viên xử lý nhưng chưa chắc là việc mới hay việc cũ, hoặc khớp nhiều việc: chọn create, chỉ dùng dữ kiện của lượt mới, đặt existing là số của việc giống nhất để nhân viên đối chiếu.
- Cảm ơn, "dạ", "ok", hứa sẽ làm, hỏi tiến độ hoặc nhắc lại yêu cầu mà không có dữ kiện mới: chọn ignore, dù biết rõ của việc nào.
- Chỉ trả lời, giải thích hoặc báo tình hình, không rõ của việc nào và không còn việc gì cần ai làm: chọn ignore.
Cùng nhóm, cùng người nhắn hay việc vừa cập nhật chưa đủ để coi là cùng việc: tin “gửi lại nón này” không liên quan việc “đổi áo Apollo Man XL”, chọn create và để existing là 0.{{deadline_rules}}
Trả đúng một JSON object {"action":"create|update|ignore","existing":0,"assignee":0,"assignment_evidence":"","title":"","detail":"","evidence":""{{deadline_fields}}}. Dùng 0 khi không chọn.`

type internalWorkCopySummary struct {
	Title  string `json:"title"`
	Detail string `json:"detail"`
}

var classifyInternalWork = runInternalWorkClassifier
var nameInternalWorkTitle = runInternalWorkTitleSummarizer
var summarizeInternalWorkCopy = runInternalWorkCopySummarizer

// TrackInternalWork stores a staff work item independently of reply and notification delivery.
func TrackInternalWork(ctx context.Context, turn InternalWorkTurn) (models.CustomerCase, error) {
	outcome, err := TrackInternalWorkOutcome(ctx, turn)
	return outcome.Work, err
}

func TrackInternalWorkOutcome(ctx context.Context, turn InternalWorkTurn) (casework.Result, error) {
	return trackInternalWorkOutcome(ctx, turn, models.CustomerCase{}, nil, "")
}

// TrackInternalWorkFollowup can short-circuit an ordinary chatbot path only
// when it persists an update to the exact independently verified case.
func TrackInternalWorkFollowup(ctx context.Context, turn InternalWorkTurn, caseID string) (casework.Result, error) {
	if caseID == "" {
		return casework.Result{}, nil
	}
	return trackInternalWorkOutcome(ctx, turn, models.CustomerCase{}, nil, caseID)
}

func trackInternalWorkOutcome(ctx context.Context, turn InternalWorkTurn, replyTarget models.CustomerCase, reply *casework.ReplyInput, onlyCaseID string) (casework.Result, error) {
	turn = composedInternalWorkTurn(turn)
	turn.Attachments = casework.NormalizeAttachments(turn.Attachments)
	if strings.TrimSpace(turn.Text) == "" && len(turn.Attachments) > 0 {
		turn.Text = "Khách gửi ảnh hoặc tệp đính kèm."
	}
	if db.DB == nil || strings.TrimSpace(turn.Text) == "" || turn.TenantID == "" ||
		turn.ChannelID == "" || turn.ThreadID == "" || turn.TurnID == "" || turn.SenderID == "" {
		return casework.Result{}, nil
	}
	input := casework.Input{
		TenantID: turn.TenantID, ChannelID: turn.ChannelID, ThreadType: turn.ThreadType, ThreadID: turn.ThreadID,
		SenderID: turn.SenderID, TurnID: turn.TurnID, Source: turn.Source, At: turn.At,
		ReporterName: turn.ReporterName, Attachments: turn.Attachments, MessageIDs: turn.MessageIDs,
	}
	prior, err := casework.FindTurnOutcome(ctx, input)
	if err != nil {
		return casework.Result{}, fmt.Errorf("%w: %w", ErrInternalWorkPersistence, err)
	}
	if prior.Event.ID != "" {
		if onlyCaseID != "" && (prior.Work.ID != onlyCaseID || prior.Event.Kind != "followup") {
			return casework.Result{}, nil
		}
		notifyInternalWorkOpened(ctx, turn, prior)
		if prior.Event.Kind == "followup" && reply == nil && onlyCaseID == "" && len(internalWorkReferenceCodes(turn.LinkEvidence)) == 0 {
			quoted, _, err := quotedInternalWork(ctx, turn)
			if err != nil {
				return casework.Result{}, fmt.Errorf("%w: %w", ErrInternalWorkPersistence, err)
			}
			if quoted.ID == "" {
				return quietInternalWorkNote(ctx, turn, prior), nil
			}
		}
		return prior, nil
	}
	candidates, err := casework.FindOpen(ctx, turn.TenantID, turn.ChannelID, turn.ThreadType, turn.ThreadID)
	if err != nil {
		return casework.Result{}, fmt.Errorf("%w: %w", ErrInternalWorkPersistence, err)
	}
	refs := internalWorkReferenceCodes(turn.LinkEvidence)
	matches, err := casework.FindByRefs(ctx, input, refs)
	if err != nil {
		return casework.Result{}, fmt.Errorf("%w: %w", ErrInternalWorkPersistence, err)
	}
	target, conflict := resolveInternalWorkTarget(refs, matches, replyTarget)
	if reply == nil && target.ID != "" && (!internalWorkBatchHasOneTarget(turn) || len(turn.LinkEvidence.QuoteIDs()) != 0) {
		target, conflict = models.CustomerCase{}, true
	}
	if target.ID != "" && (target.Status == "open" || target.Status == "in_progress") {
		index := slices.IndexFunc(candidates, func(item models.CustomerCase) bool { return item.ID == target.ID })
		if index < 0 {
			index = len(candidates)
			candidates = append(candidates, target)
		}
		turn.verifiedWorkIndex = index + 1
	}
	if onlyCaseID != "" && (target.ID != onlyCaseID || turn.verifiedWorkIndex == 0) {
		return casework.Result{}, nil
	}
	turn.Text = RedactPersonalZaloSecrets(turn.Text)
	turn.History = RedactPersonalZaloSecrets(turn.History)
	turn.StaffAction = RedactPersonalZaloSecrets(turn.StaffAction)
	mentions := usableInternalWorkMentions(turn)
	required := turn.PermissionFollowUp || turn.RequireWork || turn.Handover
	if !required && !turn.EvaluateNew && len(mentions) == 0 && len(candidates) == 0 && len(refs) == 0 && replyTarget.ID == "" {
		return casework.Result{}, nil
	}
	ambient := !required && !turn.SuppressAlert && reply == nil && onlyCaseID == "" && len(refs) == 0
	// Internbot has a drafted reply by now, which an update would replace.
	turn.mayContinue = ambient && turn.Source != "internbot"
	// Only tagged people who are verified staff of this channel can be put in
	// charge. The model may pick the main one; the first is the default.
	staff, err := verifiedInternalWorkStaff(ctx, turn, mentions)
	if err != nil {
		return casework.Result{}, fmt.Errorf("%w: %w", ErrInternalWorkPersistence, err)
	}
	turn.due = loadInternalWorkDueRules(ctx, turn)
	workAICtx := ctx
	if workDeadline, ok := ctx.Deadline(); ok {
		// Classification and wording share one deadline so a slow fallback
		// title still leaves time to write the work.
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
	var decision internalWorkDecision
	rawText := internalWorkRawText(turn.LinkEvidence)
	if reply != nil && turn.verifiedWorkIndex > 0 && rawText == "" && len(turn.Attachments) > 0 {
		// An attachment with no text on an exact native reply is itself new evidence.
		decision = internalWorkDecision{Action: "update", Existing: turn.verifiedWorkIndex, Title: target.Title}
	} else if err = classifyCtx.Err(); err == nil {
		decision, err = classifyInternalWork(classifyCtx, turn, candidates, staff)
	}
	// The open work this turn seems to continue; named on a new card so staff can compare.
	related := relatedCandidate(decision, candidates)
	if target.ID != "" && (turn.verifiedWorkIndex == 0 && related.ID == "" ||
		errors.Is(err, errUnverifiedInternalWorkUpdate) ||
		decision.Action == "update" && decision.Existing != turn.verifiedWorkIndex) {
		// The quoted work is closed, so the model was not shown it, or the
		// model took the turn for a continuation of another one.
		related = target
	}
	if turn.mayContinue && (err == nil && decision.Action != "ignore" || errors.Is(err, errUnverifiedInternalWorkUpdate)) {
		// Two messages sent seconds apart are read at the same time: the quoted
		// one may have got its card while the model read this one.
		late, lateReply, lateErr := quotedInternalWork(ctx, turn)
		if lateErr != nil {
			return casework.Result{}, fmt.Errorf("%w: %w", ErrInternalWorkPersistence, lateErr)
		}
		if late.ID != "" {
			related = late
		}
		if late.Status == "open" || late.Status == "in_progress" {
			index := slices.IndexFunc(candidates, func(item models.CustomerCase) bool { return item.ID == late.ID })
			if index < 0 {
				index = len(candidates)
				candidates = append(candidates, late)
			}
			linked := turn
			linked.verifiedWorkIndex = index + 1
			again, againErr := internalWorkDecision{}, classifyCtx.Err()
			if againErr == nil {
				again, againErr = classifyInternalWork(classifyCtx, linked, candidates, staff)
			}
			if againErr == nil {
				turn, target, reply, decision, err = linked, late, &lateReply, again, nil
				related = relatedCandidate(decision, candidates)
			}
		}
	}
	// What the message says about time holds whichever work it ends up on.
	due := decision.Due
	inferred := false
	if turn.mayContinue && err == nil && decision.Action == "update" && turn.verifiedWorkIndex == 0 {
		// No quote or code, but the model read the chat and is sure which open
		// work this continues. A quote of another card outweighs that, and so
		// does a tag of someone the work would not reach.
		if match := relatedCandidate(decision, candidates); match.ID != "" && match.ID == related.ID && internalWorkReachesTagged(match, staff) {
			inferred = true
			target, turn.verifiedWorkIndex = match, decision.Existing
			log.Printf("[internal-work] turn %s continues #%s without a quote or code", turn.TurnID, match.DisplayRef())
		}
	}
	unverified := errors.Is(err, errUnverifiedInternalWorkUpdate) ||
		decision.Action == "update" && (turn.verifiedWorkIndex == 0 || decision.Existing != turn.verifiedWorkIndex)
	if err == nil && decision.Action == "ignore" && turn.verifiedWorkIndex > 0 && len(staff) > 0 &&
		(onlyCaseID == "" || target.ID == onlyCaseID) {
		// A message on verified work that only tags staff ("@Vi xử lý giúp")
		// adds no facts, but still names the person in charge.
		if allowed, err := currentWorkAccess(ctx, turn.Source); err != nil || !allowed {
			return casework.Result{}, err
		}
		assigned, err := assignInternalWorkFromTurn(ctx, input, target, staff)
		if err == nil && turn.RequireWork && assigned.Work.ID == "" {
			// The verified work already covers this turn; keep its current owner.
			assigned.Work = target
		}
		return assigned, err
	}
	if onlyCaseID != "" && (err != nil || unverified || decision.Action != "update") {
		return casework.Result{}, nil
	}
	if err != nil && (ctx.Err() != nil || (!required && !unverified)) {
		return casework.Result{}, err
	}
	if unverified || conflict && decision.Action == "create" {
		// Wording from the provisional matcher can describe the wrong ticket.
		turn.StaffAction, turn.History, turn.ReplyContext = "", "", ""
		decision = fallbackInternalWorkDecision(workAICtx, turn)
	} else if err != nil || ((turn.PermissionFollowUp || turn.RequireWork || len(turn.Attachments) > 0 && turn.Handover) && decision.Action == "ignore") {
		decision = fallbackInternalWorkDecision(workAICtx, turn)
	}
	if decision.Action == "ignore" {
		return casework.Result{}, nil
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
	}
	input.Title, input.Detail, input.Evidence = decision.Title, decision.Detail, decision.Evidence
	input.CreateOnly = decision.Action == "create"
	if input.CreateOnly {
		if ambient && reply == nil {
			// Wording takes seconds too: at least name a card opened meanwhile.
			late, _, lateErr := quotedInternalWork(ctx, turn)
			if lateErr != nil {
				return casework.Result{}, fmt.Errorf("%w: %w", ErrInternalWorkPersistence, lateErr)
			}
			if late.ID != "" {
				related = late
			}
		}
		input.Detail = withRelatedWork(input.Detail, related)
	}
	// A verified staff tag is enough evidence to put that person in charge,
	// also when the model failed or the work continues an unassigned item.
	input.AssigneeCandidates = internalWorkAssigneeCandidates(staff, decision.Assignee)
	input.Deadline = turn.due.deadline(ctx, turn, due, inferred)
	if decision.Action == "update" {
		var saved casework.Result
		if reply != nil {
			reply.ExpectedCaseID = target.ID
			reply.AssigneeCandidates, reply.Deadline = input.AssigneeCandidates, input.Deadline
			if allowed, err := currentWorkAccess(ctx, turn.Source); err != nil || !allowed {
				return casework.Result{}, err
			}
			result, replyErr := casework.RecordReply(ctx, *reply)
			saved, err = casework.Result{Work: result.Work, Event: result.Event, Repeated: result.Repeated}, replyErr
			if err != nil {
				err = fmt.Errorf("%w: %w", ErrInternalWorkPersistence, err)
			}
		} else {
			input.ExistingID = target.ID
			// Keep the durable note grounded in the original messages.
			input.FollowupText = RedactPersonalZaloSecrets(rawText)
			if input.FollowupText == "" {
				input.FollowupText = turn.Text // An attachment: what it shows.
			}
			saved, err = saveInternalWorkOutcome(ctx, turn, input)
			if inferred && err == nil && saved.Event.Kind == "followup" {
				saved = quietInternalWorkNote(ctx, turn, saved)
			}
		}
		if !errors.Is(err, casework.ErrUpdateTargetUnavailable) {
			return saved, err
		}
		if onlyCaseID != "" {
			return casework.Result{}, nil
		}
		// A staff member may close the work while the model reads the turn.
		turn.StaffAction, turn.History, turn.ReplyContext = "", "", ""
		fresh := fallbackInternalWorkDecision(workAICtx, turn)
		input.Title, input.Detail, input.Evidence = fresh.Title, withRelatedWork(fresh.Detail, target), fresh.Evidence
		input.ExistingID, input.FollowupText, input.CreateOnly = "", "", true
		input.Deadline = turn.due.deadline(ctx, turn, due, false)
	}
	return saveInternalWorkOutcome(ctx, turn, input)
}

// quotedInternalWork finds the work of the message that this one natively
// quotes. A collected turn has no single quote and is left as it is.
func quotedInternalWork(ctx context.Context, turn InternalWorkTurn) (models.CustomerCase, casework.ReplyInput, error) {
	quotes := turn.LinkEvidence.QuoteIDs()
	if len(quotes) != 1 || len(turn.LinkEvidence.Messages) != 1 || len(turn.MessageIDs) > 1 || !ValidZaloReplyID(quotes[0]) {
		return models.CustomerCase{}, casework.ReplyInput{}, nil
	}
	// The note keeps the person's own words, without what AI read in a picture.
	turn.Text = internalWorkRawText(turn.LinkEvidence)
	input := internalWorkReplyInput(turn, quotes[0], "")
	if input.Text == "" && len(input.Attachments) == 0 {
		return models.CustomerCase{}, casework.ReplyInput{}, nil
	}
	work, err := casework.FindReplyTarget(ctx, input)
	return work, input, err
}

// quietInternalWorkNote alerts staff about a note the model placed by itself
// the way a new work does, and returns it marked so that the caller does not.
func quietInternalWorkNote(ctx context.Context, turn InternalWorkTurn, saved casework.Result) casework.Result {
	announceInternalWorkNote(ctx, turn, saved)
	saved.Quiet = true
	return saved
}

// internalWorkReachesTagged reports whether a note on work reaches the staff
// tagged in the turn: one is in charge already, or the tag puts one in charge.
func internalWorkReachesTagged(work models.CustomerCase, staff []InternalWorkMention) bool {
	if len(staff) == 0 || work.AssigneeID == "" && work.AssigneeWhitelistID == "" && work.AssigneeZaloID == "" && work.AssigneeName == "" {
		return true
	}
	return slices.ContainsFunc(staff, func(person InternalWorkMention) bool { return person.UserID == work.AssigneeZaloID })
}

func relatedCandidate(decision internalWorkDecision, candidates []models.CustomerCase) models.CustomerCase {
	if decision.Existing < 1 || decision.Existing > len(candidates) {
		return models.CustomerCase{}
	}
	return candidates[decision.Existing-1]
}

const relatedWorkPrefix = "Có thể trùng với #"

// withRelatedWork names the open work a new card may repeat on the first line
// of its detail, where the board and the staff alert show it.
func withRelatedWork(detail string, related models.CustomerCase) string {
	if related.ID == "" || related.DisplayRef() == "" {
		return detail
	}
	line := relatedWorkPrefix + related.DisplayRef()
	if title := UntrustedText(related.Title); title != "" {
		line += ": " + strings.TrimRight(clipInternalWorkRunes(title, 120), ". ")
	}
	line += "."
	return strings.TrimSpace(line + "\n" + detail)
}

// splitRelatedWork separates the line of withRelatedWork from the detail.
func splitRelatedWork(detail string) (line, rest string) {
	if !strings.HasPrefix(detail, relatedWorkPrefix) {
		return "", detail
	}
	line, rest, _ = strings.Cut(detail, "\n")
	return line, strings.TrimSpace(rest)
}

func assignInternalWorkFromTurn(ctx context.Context, input casework.Input, target models.CustomerCase, staff []InternalWorkMention) (casework.Result, error) {
	if target.AssigneeID != "" || target.AssigneeWhitelistID != "" || target.AssigneeZaloID != "" || target.AssigneeName != "" {
		return casework.Result{}, nil
	}
	input.ExistingID, input.Title = target.ID, target.Title
	if strings.TrimSpace(input.Title) == "" {
		input.Title = target.DisplayRef()
	}
	input.AssigneeCandidates = internalWorkAssigneeCandidates(staff, 0)
	saved, err := casework.AssignFromTurn(ctx, input)
	if err != nil {
		return casework.Result{}, fmt.Errorf("%w: %w", ErrInternalWorkPersistence, err)
	}
	if saved.Event.ID == "" {
		return casework.Result{}, nil
	}
	return saved, nil
}

// verifyInternalWorkStaff is casework.VerifiedMentionStaff; replaced in tests.
var verifyInternalWorkStaff = casework.VerifiedMentionStaff

// verifiedInternalWorkStaff keeps the tagged people who resolve to active,
// verified staff of the receiving channel, in message order.
func verifiedInternalWorkStaff(ctx context.Context, turn InternalWorkTurn, mentions []InternalWorkMention) ([]InternalWorkMention, error) {
	if len(mentions) == 0 {
		return nil, nil
	}
	candidates := make([]casework.AssigneeCandidate, 0, len(mentions))
	for _, mention := range mentions {
		candidates = append(candidates, casework.AssigneeCandidate{ZaloID: mention.UserID, Name: mention.DisplayName})
	}
	verified, err := verifyInternalWorkStaff(ctx, turn.TenantID, turn.ChannelID, turn.Source, candidates)
	if err != nil {
		return nil, err
	}
	staff := make([]InternalWorkMention, 0, len(verified))
	for _, mention := range mentions {
		if slices.ContainsFunc(verified, func(v casework.AssigneeCandidate) bool { return v.ZaloID == mention.UserID }) {
			staff = append(staff, mention)
		}
	}
	return staff, nil
}

// internalWorkAssigneeCandidates puts the model's choice first, then every
// other tagged staff member in message order.
func internalWorkAssigneeCandidates(staff []InternalWorkMention, chosen int) []casework.AssigneeCandidate {
	candidates := make([]casework.AssigneeCandidate, 0, len(staff))
	add := func(mention InternalWorkMention) {
		candidates = append(candidates, casework.AssigneeCandidate{
			ZaloID: mention.UserID, Name: RedactPersonalZaloSecrets(mention.DisplayName),
		})
	}
	if chosen > 0 && chosen <= len(staff) {
		add(staff[chosen-1])
	}
	for index, mention := range staff {
		if index != chosen-1 {
			add(mention)
		}
	}
	return candidates
}

// composedInternalWorkTurn puts Vietnamese text in one Unicode form, so a
// quote from the model still matches a message typed with combining marks.
func composedInternalWorkTurn(turn InternalWorkTurn) InternalWorkTurn {
	turn.Text = norm.NFC.String(turn.Text)
	turn.History = norm.NFC.String(turn.History)
	turn.StaffAction = norm.NFC.String(turn.StaffAction)
	turn.ReplyContext = norm.NFC.String(turn.ReplyContext)
	turn.ReporterName = norm.NFC.String(turn.ReporterName)
	if len(turn.Mentions) > 0 {
		mentions := make([]InternalWorkMention, len(turn.Mentions))
		for index, mention := range turn.Mentions {
			mention.DisplayName = norm.NFC.String(mention.DisplayName)
			mentions[index] = mention
		}
		turn.Mentions = mentions
	}
	return turn
}

type zaloWorkCheckKey struct{}

// WithZaloGroupWorkCheck pins the source group and sender at ingress. The
// transport reloads their access after classification, just before each write.
// check returns false when the group no longer admits the turn (nothing is
// written) and an error when it could not tell, e.g. a database error: the
// write is then reported as ErrInternalWorkPersistence, which every surface
// retries, never as "no work".
func WithZaloGroupWorkCheck(ctx context.Context, check func(context.Context, string) (bool, error)) context.Context {
	return context.WithValue(ctx, zaloWorkCheckKey{}, check)
}

func currentWorkAccess(ctx context.Context, source string) (bool, error) {
	check, ok := ctx.Value(zaloWorkCheckKey{}).(func(context.Context, string) (bool, error))
	if !ok {
		return true, nil
	}
	allowed, err := check(ctx, source)
	if err != nil {
		return false, fmt.Errorf("%w: recheck Zalo group access: %w", ErrInternalWorkPersistence, err)
	}
	return allowed, nil
}

func saveInternalWorkOutcome(ctx context.Context, turn InternalWorkTurn, input casework.Input) (casework.Result, error) {
	if allowed, err := currentWorkAccess(ctx, turn.Source); err != nil || !allowed {
		return casework.Result{}, err
	}
	saved, err := casework.SaveOutcome(ctx, input)
	if err != nil {
		return casework.Result{}, fmt.Errorf("%w: %w", ErrInternalWorkPersistence, err)
	}
	if saved.Work.ID != "" && internalWorkNeedsRefinement(saved.Work) {
		TriggerInternalWorkRefinement()
	}
	notifyInternalWorkOpened(ctx, turn, saved)
	return saved, nil
}

func notifyInternalWorkOpened(ctx context.Context, turn InternalWorkTurn, result casework.Result) {
	if result.Event.Kind == "opened" && result.Work.Status == "open" && !turn.SuppressAlert {
		announceNewInternalWork(ctx, result.Work, turn.Handover)
	}
}

// VerifiedInternalWorkTarget exposes only a scoped reference lookup to the live
// handover route. The classifier still decides whether the text adds to that work.
func VerifiedInternalWorkTarget(ctx context.Context, turn InternalWorkTurn) (models.CustomerCase, error) {
	refs := internalWorkReferenceCodes(turn.LinkEvidence)
	if db.DB == nil || len(refs) == 0 || !internalWorkBatchHasOneTarget(turn) || len(turn.LinkEvidence.QuoteIDs()) != 0 {
		return models.CustomerCase{}, nil
	}
	matches, err := casework.FindByRefs(ctx, casework.Input{
		TenantID: turn.TenantID, ChannelID: turn.ChannelID, ThreadType: turn.ThreadType, ThreadID: turn.ThreadID,
	}, refs)
	if err != nil {
		return models.CustomerCase{}, err
	}
	match, _ := resolveInternalWorkTarget(refs, matches, models.CustomerCase{})
	return match, nil
}

// Each original bubble must support the selected ticket before the batched
// operation can append all of its text, message links, and attachments.
func internalWorkBatchHasOneTarget(turn InternalWorkTurn) bool {
	if len(turn.LinkEvidence.Messages) <= 1 && len(turn.MessageIDs) <= 1 {
		return true
	}
	covered := turn.LinkEvidence.MessageIDs()
	for _, id := range turn.MessageIDs {
		if !slices.Contains(covered, strings.TrimSpace(id)) {
			return false
		}
	}
	for _, source := range turn.LinkEvidence.Messages {
		if len(internalWorkReferenceCodes(caselink.Evidence{Messages: []caselink.Message{source}})) == 0 {
			return false
		}
	}
	return true
}

func internalWorkRawText(evidence caselink.Evidence) string {
	parts := make([]string, 0, len(evidence.Messages))
	for _, message := range evidence.Messages {
		if content := strings.TrimSpace(message.Text); content != "" {
			parts = append(parts, content)
		}
	}
	return strings.Join(parts, "\n")
}

// The older WorkRef values were derived from hexadecimal turn digests.
// They remain exact aliases for existing receipts.
func internalWorkReferenceCodes(evidence caselink.Evidence) []string {
	codes := evidence.Codes()
	for _, message := range evidence.Messages {
		for _, token := range internalWorkRefToken.FindAllString(message.Text, -1) {
			token = strings.ToUpper(token[1:])
			if len(token) != 12 && len(token) != 36 {
				continue
			}
			if _, err := hex.DecodeString(token); err == nil && !slices.Contains(codes, token) {
				codes = append(codes, token)
			}
		}
	}
	return codes
}

func resolveInternalWorkTarget(refs []string, matches []models.CustomerCase, replyTarget models.CustomerCase) (models.CustomerCase, bool) {
	target := replyTarget
	for _, ref := range refs {
		var byCode models.CustomerCase
		for _, match := range matches {
			if !strings.EqualFold(ref, match.DisplayRef()) && !strings.EqualFold(ref, match.WorkRef) {
				continue
			}
			if byCode.ID != "" && byCode.ID != match.ID {
				return models.CustomerCase{}, true
			}
			byCode = match
		}
		if byCode.ID == "" || target.ID != "" && target.ID != byCode.ID {
			return models.CustomerCase{}, true
		}
		target = byCode
	}
	return target, false
}

func fallbackInternalWorkDecision(ctx context.Context, turn InternalWorkTurn) internalWorkDecision {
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
	return internalWorkDecision{Action: "create", Title: title, Detail: detail, Evidence: evidence}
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

// internalWorkMentionLookups bounds the distinct tags checked against staff
// for one turn; the staff found are capped again after verification.
const internalWorkMentionLookups = 40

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
		if len(mentions) == internalWorkMentionLookups {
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
	input.WriteString("Nhân viên được tag trong lượt hiện tại (đã xác minh, theo thứ tự trong tin):\n")
	for index, mention := range mentions {
		fmt.Fprintf(&input, "%d. %s\n", index+1, UntrustedText(mention.DisplayName))
	}
	input.WriteString("Việc đang mở:\n")
	for index, item := range candidates {
		// The other card a detail names is not what this work is about.
		_, detail := splitRelatedWork(item.Detail)
		fmt.Fprintf(&input, "%d. #%s %s — %s%s\n", index+1, UntrustedText(item.DisplayRef()),
			UntrustedText(item.Title), UntrustedText(zaloHandoverPhrase(detail, 550)), internalWorkCandidateNote(item, turn.At))
	}
	fmt.Fprintf(&input, "Chỉ số việc được hệ thống xác minh và cho phép xem xét cập nhật (0 nếu không có): %d\n", turn.verifiedWorkIndex)
	mayContinue := "không"
	if turn.mayContinue {
		mayContinue = "có"
	}
	fmt.Fprintf(&input, "Khi chỉ số đó là 0, được tự nối vào việc đang mở: %s\n", mayContinue)
	input.WriteString(turn.due.promptInput(turn.TenantID))
	provider, err := ResolveTaskClient(turn.TenantID, PromptInternalWork)
	if err != nil {
		return internalWorkDecision{}, err
	}
	modelCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	response, err := provider.Client.AnalyzeChat(modelCtx, BuildTaskPrompt(turn.TenantID, PromptInternalWork, turn.due.promptVars()), input.String())
	RecordAITask(ctx, turn.TenantID, PromptInternalWork, provider, response, err)
	if err != nil {
		return internalWorkDecision{}, err
	}
	return parseInternalWorkDecision(response.Content, turn, candidates, mentions)
}

// internalWorkCandidateNote says who an open work involves and how recent it
// is, which tells apart works about the same thing.
func internalWorkCandidateNote(item models.CustomerCase, now time.Time) string {
	var parts []string
	if name := UntrustedText(item.ReporterName); name != "" {
		parts = append(parts, "người nhắn: "+name)
	}
	if name := UntrustedText(item.AssigneeName); name != "" {
		parts = append(parts, "phụ trách: "+name)
	}
	if now.IsZero() {
		now = time.Now()
	}
	if age := now.Sub(item.UpdatedAt); !item.UpdatedAt.IsZero() {
		switch {
		case age < time.Hour:
			parts = append(parts, fmt.Sprintf("cập nhật %d phút trước", max(0, int(age.Minutes()))))
		case age < 24*time.Hour:
			parts = append(parts, fmt.Sprintf("cập nhật %d giờ trước", int(age.Hours())))
		default:
			parts = append(parts, fmt.Sprintf("cập nhật %d ngày trước", int(age.Hours()/24)))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, "; ") + ")"
}

func runInternalWorkTitleSummarizer(ctx context.Context, turn InternalWorkTurn) string {
	return runInternalWorkCopySummarizer(ctx, turn, false).Title
}

func runInternalWorkCopySummarizer(ctx context.Context, turn InternalWorkTurn, includeDetail bool) internalWorkCopySummary {
	provider, err := ResolveTaskClient(turn.TenantID, AITaskNaming)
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
	if wantDetail {
		fmt.Fprintln(&input, "Cần trả về: tên việc và chi tiết")
	} else {
		fmt.Fprintln(&input, "Cần trả về: chỉ tên việc")
	}
	modelCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	response, err := provider.Client.AnalyzeChat(modelCtx, TaskPromptText(turn.TenantID, PromptInternalWorkTitle), input.String())
	RecordAITask(ctx, turn.TenantID, PromptInternalWorkTitle, provider, response, err)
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
		for _, prefix := range []string{"Tên việc:", "Tên khiếu nại:", "Tên:", "Tiêu đề:", "Việc cần làm:", "Title:"} {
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

func parseInternalWorkDecision(raw string, turn InternalWorkTurn, candidates []models.CustomerCase, mentions []InternalWorkMention) (internalWorkDecision, error) {
	var decision internalWorkDecision
	current := norm.NFC.String(turn.Text)
	extracted := extractJSONObject(raw)
	if err := json.Unmarshal([]byte(extracted), &decision); err != nil {
		return internalWorkDecision{}, err
	}
	decision.Due = parseInternalWorkDue(extracted)
	// After decoding, so escaped combining marks are composed too.
	for _, field := range []*string{&decision.Title, &decision.Detail, &decision.Evidence,
		&decision.AssignmentEvidence} {
		*field = norm.NFC.String(*field)
	}
	current = UntrustedText(current)
	decision.Evidence = UntrustedText(decision.Evidence)
	decision.Title = zaloHandoverPhrase(decision.Title, 180)
	decision.Detail = strings.TrimSpace(decision.Detail)
	if decision.Action == "ignore" {
		return internalWorkDecision{Action: "ignore"}, nil
	}
	if decision.Action == "review" {
		return internalWorkDecision{Due: decision.Due}, errUnverifiedInternalWorkUpdate
	}
	switch decision.Action {
	case "create":
		if decision.Title == "" || decision.Detail == "" {
			return internalWorkDecision{}, errors.New("internal work decision has no description")
		}
		if decision.Evidence == "" || !groundedInternalWorkEvidence(current, decision.Evidence) {
			// A quote of an older line is that line's work, not this turn's. A
			// loose quote of this turn is fine: the turn itself is the evidence.
			if decision.Evidence != "" && groundedInternalWorkEvidence(turn.History, decision.Evidence) &&
				!groundedInternalWorkEvidence(turn.ReplyContext, decision.Evidence) {
				return internalWorkDecision{}, errors.New("internal work decision describes an earlier message")
			}
			decision.Evidence = clipInternalWorkRunes(current, 1000)
		}
		// On a new work, existing only names one it may repeat.
		if decision.Existing < 1 || decision.Existing > len(candidates) {
			decision.Existing = 0
		}
		// The list holds verified staff only, so the index just names the main
		// one; an index the model cannot tell apart falls back to the first tag.
		if decision.Assignee < 1 || decision.Assignee > len(mentions) {
			decision.Assignee = 0
		}
		if decision.Assignee > 0 {
			name := UntrustedText(norm.NFC.String(mentions[decision.Assignee-1].DisplayName))
			for index, mention := range mentions {
				if index != decision.Assignee-1 && UntrustedText(norm.NFC.String(mention.DisplayName)) == name {
					decision.Assignee = 0
					break
				}
			}
		}
	case "update":
		if decision.Existing == 0 {
			// A quote or a code already says which work it is.
			decision.Existing = turn.verifiedWorkIndex
		}
		if decision.Existing < 1 || decision.Existing > len(candidates) {
			return internalWorkDecision{Due: decision.Due}, errUnverifiedInternalWorkUpdate
		}
		if decision.Title == "" {
			decision.Title = candidates[decision.Existing-1].Title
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
	return strings.ToLower(strings.Join(strings.Fields(UntrustedText(norm.NFC.String(value))), " "))
}

// groundedInternalWorkEvidence reports whether a quote occurs in the source
// text. Both sides are composed (NFC), so work saved with combining marks
// still matches a quote in precomposed form and the other way round.
func groundedInternalWorkEvidence(current, evidence string) bool {
	current, evidence = norm.NFC.String(current), norm.NFC.String(evidence)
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
