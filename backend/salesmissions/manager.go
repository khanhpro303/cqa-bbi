package salesmissions

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/channels/zalotoken"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// The bot and the person in charge of a mission talk through one Zalo
// channel chosen in the sales coordinator (a Zalo OA or a personal Zalo
// account): the bot asks for direction (Ask), the person answers in that chat
// (HandleManagerReply), the answer becomes an instruction and possibly an
// approved price, and the bot follows up with the customer (followUp). The
// person in charge also gets the mission's progress reports there.

// Question statuses.
const (
	QuestionPending   = "pending"
	QuestionAnswered  = "answered"
	QuestionExpired   = "expired"
	QuestionCancelled = "cancelled"
)

// Event kinds of the conversation with the person in charge.
const (
	EventAskedManager  = "asked_manager"
	EventManagerAnswer = "manager_answer"
	EventFollowUp      = "follow_up"
	// Sales test console only: what would have been sent.
	EventReportPreview  = "report_preview"
	EventConfirmPreview = "confirm_preview"
)

// Ways a message reached someone.
const (
	viaOA       = "oa_dm"
	viaPersonal = "personal_zalo"
	viaGroup    = "group"
	// ViaConsole: a sales test-console question, answered in the console.
	ViaConsole = "console"
)

// SendPersonalZaloText posts text into a personal Zalo thread through the
// gateway ("user" or "group" thread) and returns the gateway's status. The
// API package sets it; it skips the message when staff have answered the
// thread by hand since idleSince.
var SendPersonalZaloText func(ctx context.Context, channel models.Channel, threadType, threadID, text string, idleSince time.Time) (string, error)

// sendOAText sends text from a Zalo OA to a follower (userID) or into a Zalo
// group (groupID); replaced in tests.
var sendOAText = func(ctx context.Context, oa models.Channel, userID, groupID, text string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	raw, err := pkg.Decrypt(oa.CredentialsEncrypted, cfg.EncryptionKey)
	if err != nil {
		return err
	}
	var creds channels.ZaloOACredentials
	if err := json.Unmarshal(raw, &creds); err != nil {
		return err
	}
	adapter := zalotoken.NewAdapter(oa.ID, creds, cfg.EncryptionKey)
	if groupID != "" {
		return adapter.SendGroupMessage(ctx, groupID, text)
	}
	return adapter.SendTextMessage(ctx, userID, text)
}

// writeFollowUp asks the AI for the message to the customer; replaced in
// tests.
var writeFollowUp = func(ctx context.Context, m models.SalesMission, q models.SalesMissionQuestion) (string, error) {
	provider, err := engine.ResolveTaskClient(m.TenantID, engine.PromptSalesMissionFollowup)
	if err != nil || provider.Client == nil {
		return "", fmt.Errorf("follow-up model unavailable: %v", err)
	}
	loc := tenantLocation(m.TenantID)
	approved := ""
	if q.ApprovedPrice > 0 {
		approved = orderactions.FormatVND(q.ApprovedPrice)
	}
	input := fmt.Sprintf("%s\n<cau_hoi>%s</cau_hoi>\n<chi_thi>%s</chi_thi>\n<gia_duyet>%s</gia_duyet>",
		Brief(m, loc), engine.UntrustedText(q.Question), engine.UntrustedText(q.Answer), approved)
	modelCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, err := provider.Client.AnalyzeChat(modelCtx, engine.BuildTaskPrompt(m.TenantID, engine.PromptSalesMissionFollowup, nil), input)
	engine.RecordAITask(ctx, m.TenantID, engine.PromptSalesMissionFollowup, provider, resp, err)
	if err != nil {
		if !m.Sandbox {
			engine.ReportAIFailure(ctx, engine.AIFailure{TenantID: m.TenantID, ChannelID: q.ChatChannelID, Task: engine.PromptSalesMissionFollowup, Err: err})
		}
		return "", err
	}
	text := strings.TrimSpace(resp.Content)
	if text == "" {
		return "", errors.New("empty follow-up")
	}
	return channels.ZaloPlainText(text), nil
}

func tenantLocation(tenantID string) *time.Location {
	loc, err := time.LoadLocation(engine.TenantTimezone(tenantID))
	if err != nil || loc == nil {
		return time.Local
	}
	return loc
}

// ChatAddress is where the customer of a turn is, so the bot can write to
// them again after the person in charge answers.
type ChatAddress struct {
	ChannelID    string
	UserID       string
	GroupID      string
	PersonalZalo bool
}

// AskInput is the bot's question.
type AskInput struct {
	Question string
	// Price asks approval for this price (usually the customer's bid).
	Price float64
	Chat  ChatAddress
	Turn  Turn
}

// AskResult is what the bot is told.
type AskResult struct {
	Code    string
	Message string
}

// ownerOf is the person in charge of a mission.
func ownerOf(m models.SalesMission) string {
	if m.OwnerUserID != "" {
		return m.OwnerUserID
	}
	return m.CreatedBy
}

// Ask sends the bot's question to the person in charge of the mission. One
// question waits at a time per mission.
func Ask(ctx context.Context, tenantID, missionID string, in AskInput) (AskResult, error) {
	in.Question = strings.TrimSpace(in.Question)
	if r := []rune(in.Question); len(r) > 1000 {
		in.Question = string(r[:1000])
	}
	if in.Question == "" {
		return AskResult{Code: "invalid_question", Message: "Cần question: câu hỏi ngắn cho người phụ trách."}, nil
	}
	if in.Price < 0 || in.Price > maxPrice || math.IsNaN(in.Price) {
		in.Price = 0
	}
	settings := agentsSalesSettings(ctx, tenantID)
	if settings.NoManagerQuestions {
		return AskResult{Code: "questions_off", Message: "Không xin ý kiến được lúc này. Giữ giá đang chào; cần người thì dùng sales_mission_close với outcome=needs_manager."}, nil
	}
	var q models.SalesMissionQuestion
	var m models.SalesMission
	var refusal *AskResult
	err := conn(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		if m, err = lock(tx, tenantID, missionID); err != nil {
			return err
		}
		if m.Status != StatusActive && m.Status != StatusNeedsManager {
			refusal = &AskResult{Code: "not_active", Message: "Nhiệm vụ không còn đàm phán; không cần xin ý kiến."}
			return nil
		}
		if ownerOf(m) == "" {
			refusal = &AskResult{Code: "no_owner", Message: "Nhiệm vụ chưa có người phụ trách. Dùng outcome=needs_manager."}
			return nil
		}
		// The customer is talking now: where to write first no longer matters.
		if !in.Turn.Simulate && !m.Sandbox {
			if err := tx.Model(&models.SalesMissionQuestion{}).Where("tenant_id = ? AND mission_id = ? AND status = ? AND kind = ?", tenantID, m.ID, QuestionPending, KindOpening).
				Update("status", QuestionCancelled).Error; err != nil {
				return err
			}
		}
		var waiting models.SalesMissionQuestion
		err = tx.Where("tenant_id = ? AND mission_id = ? AND status = ? AND expires_at > ?", tenantID, m.ID, QuestionPending, now()).
			Order("asked_at DESC").Take(&waiting).Error
		if err == nil {
			refusal = &AskResult{Code: "already_waiting", Message: "Đang chờ người phụ trách trả lời câu hỏi trước (" + oneLine(waiting.Question) +
				"). Nói khách chờ thêm chút; không hỏi lại."}
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if in.Turn.Simulate {
			refusal = &AskResult{Code: "ok", Message: "Giả lập: câu hỏi sẽ được gửi người phụ trách."}
			return nil
		}
		at := now()
		q = models.SalesMissionQuestion{
			ID: uuid.NewString(), TenantID: tenantID, MissionID: m.ID, Code: questionCode(), OwnerUserID: ownerOf(m),
			Status: QuestionPending, Question: in.Question, Price: in.Price, Sandbox: m.Sandbox,
			ChatChannelID: in.Chat.ChannelID, ChatUserID: in.Chat.UserID, ChatGroupID: in.Chat.GroupID, PersonalZalo: in.Chat.PersonalZalo,
			AgentKey: in.Turn.AgentKey, NeedsCode: true, AskedAt: at, ExpiresAt: at.Add(time.Duration(settings.QuestionHours) * time.Hour),
		}
		if err := tx.Create(&q).Error; err != nil {
			return err
		}
		return addEvent(tx, &m, botEvent(in.Turn, EventAskedManager, in.Price, 0, in.Question))
	})
	if err != nil {
		return AskResult{}, err
	}
	if refusal != nil {
		return *refusal, nil
	}
	if m.Sandbox {
		// Test console: the tester answers as the person in charge.
		conn(ctx).Model(&models.SalesMissionQuestion{}).Where("id = ?", q.ID).Update("sent_via", ViaConsole)
		return AskResult{Code: "asked", Message: "Đã hỏi người phụ trách. Nói khách chờ một chút để em xin ý kiến; không hứa giá. Khi có trả lời, hệ thống sẽ nhắn tiếp cho khách."}, nil
	}
	via := deliverQuestion(ctx, m, q, settings)
	conn(ctx).Model(&models.SalesMissionQuestion{}).Where("id = ?", q.ID).Update("sent_via", via)
	if via == "" {
		conn(ctx).Model(&models.SalesMissionQuestion{}).Where("id = ?", q.ID).Update("status", QuestionCancelled)
		return AskResult{Code: "unreachable", Message: "Chưa liên lạc được người phụ trách. Giữ giá đang chào; nếu khách cần câu trả lời ngay thì dùng outcome=needs_manager."}, nil
	}
	return AskResult{Code: "asked", Message: "Đã hỏi người phụ trách. Nói khách chờ một chút để em xin ý kiến; không hứa giá. Khi có trả lời, hệ thống sẽ nhắn tiếp cho khách."}, nil
}

const codeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

func questionCode() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	out := []byte("NV")
	for _, c := range b {
		out = append(out, codeAlphabet[int(c)%len(codeAlphabet)])
	}
	return string(out)
}

// deliverQuestion sends the question to the person in charge, else to the
// mission's alert group. It returns how it went out ("" = nowhere).
func deliverQuestion(ctx context.Context, m models.SalesMission, q models.SalesMissionQuestion, settings agents.SalesOptions) string {
	if m.Sandbox || q.Sandbox {
		return ViaConsole
	}
	var waiting int64
	conn(ctx).Model(&models.SalesMissionQuestion{}).
		Where("tenant_id = ? AND owner_user_id = ? AND status = ? AND expires_at > ? AND sandbox = ?", m.TenantID, q.OwnerUserID, QuestionPending, now(), false).
		Count(&waiting)
	// Read while this question waits, which holds the assistants' next message.
	needsCode, err := agenttask.MayAnswerByChat(ctx, m.TenantID, q.OwnerUserID, assistantNews)
	if err == nil && !needsCode {
		needsCode, err = emailWaits(ctx, m.TenantID, q.OwnerUserID, nil)
	}
	if err == nil && !needsCode {
		err = conn(ctx).Model(&models.SalesMissionQuestion{}).Where("id = ?", q.ID).Update("needs_code", false).Error
	}
	if err != nil {
		log.Printf("[sales-missions] mission %s: the answer to question %s keeps needing the code: %v", m.ID, q.ID, err)
		needsCode = true
	}
	loc := tenantLocation(m.TenantID)
	question := oneLine(channels.ZaloPlainText(q.Question))
	vars := map[string]string{
		"ma": q.Code, "nhiem_vu": oneLine(m.Title), "khach": customerText(m.CustomerCode, m.CustomerName),
		"gia_dang_chao": orderactions.FormatVND(currentOffer(m)), "gia_hoi": orderactions.FormatVND(q.Price),
		"cau_hoi": question, "het_han": q.ExpiresAt.In(loc).Format("15:04 02/01"),
	}
	show := map[string]bool{"neu_gia": q.Price > 0, "neu_khong_gia": q.Price <= 0, "neu_nhieu": waiting > 1 || needsCode}
	template := engine.PromptSalesMissionQuestion
	if q.Kind == KindOpening {
		template = engine.PromptSalesOpeningQuestion
		vars["ly_do"] = question
		vars["lua_chon"] = optionLines(q.Options)
	}
	text := engine.FillMessageTemplate(engine.TaskPromptInstructions(m.TenantID, template), vars, show)
	if via, err := sendToOwner(ctx, m.TenantID, q.OwnerUserID, settings, text); err == nil {
		return via
	} else {
		log.Printf("[sales-missions] mission %s: question to person in charge not delivered: %v", m.ID, err)
	}
	if sendToGroup(ctx, m, text) == nil {
		return viaGroup
	}
	return ""
}

// contact is how the bot reaches one employee.
type contact struct {
	channel   models.Channel
	recipient string
}

// resolveContact finds the employee on the sales coordinator's contact
// channel: their Zalo OA staff entry, or their staff link on a personal Zalo
// account.
func resolveContact(ctx context.Context, tenantID, userID string, settings agents.SalesOptions) (contact, error) {
	if userID == "" {
		return contact{}, errors.New("no person in charge")
	}
	var ch models.Channel
	q := conn(ctx).Where("tenant_id = ? AND is_active = ?", tenantID, true)
	if settings.ContactChannelID != "" {
		if err := q.Where("id = ? AND channel_type IN ?", settings.ContactChannelID, []string{"zalo_oa", "personal_zalo_import"}).Take(&ch).Error; err != nil {
			return contact{}, fmt.Errorf("contact channel %s unusable: %w", settings.ContactChannelID, err)
		}
	} else {
		var choices []models.Channel
		if err := q.Where("channel_type IN ?", agents.ChatChannelTypes).Find(&choices).Error; err != nil {
			return contact{}, err
		}
		// Only the company's accounts are a choice.
		choices = slices.DeleteFunc(choices, models.Channel.StaffZalo)
		var oas []models.Channel
		for _, candidate := range choices {
			if candidate.ChannelType == "zalo_oa" {
				oas = append(oas, candidate)
			}
		}
		if len(oas) == 1 {
			ch = oas[0]
		} else if len(oas) == 0 && len(choices) == 1 {
			ch = choices[0]
		} else {
			return contact{}, errors.New("choose a unique active Zalo contact channel")
		}
	}
	if ch.ChannelType == "zalo_oa" {
		var staff models.ZaloWhitelist
		err := conn(ctx).Where("tenant_id = ? AND user_id = ? AND status = ? AND COALESCE(TRIM(zalo_user_id), '') <> ''", tenantID, userID, "active").
			Where("channel_id = ? OR channel_id = '' OR channel_id IS NULL", ch.ID).Order("updated_at DESC").Take(&staff).Error
		if err != nil {
			return contact{}, fmt.Errorf("person in charge is not a staff member of Zalo OA %s: %w", ch.ID, err)
		}
		return contact{channel: ch, recipient: strings.TrimSpace(staff.ZaloUserID)}, nil
	}
	target, err := casework.ResolveManagedWorkDeliveryTarget(ctx, tenantID, ch.ID, userID)
	if err != nil {
		return contact{}, err
	}
	return contact{channel: ch, recipient: target.RecipientID}, nil
}

// sendToOwner writes to the person in charge on the contact channel.
func sendToOwner(ctx context.Context, tenantID, userID string, settings agents.SalesOptions, text string) (string, error) {
	c, err := resolveContact(ctx, tenantID, userID, settings)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), alertTimeout)
	defer cancel()
	if c.channel.ChannelType == "zalo_oa" {
		return viaOA, sendOAText(ctx, c.channel, c.recipient, "", text)
	}
	return viaPersonal, sendPersonal(ctx, c.channel, "user", c.recipient, text, now().Add(-time.Second))
}

func sendPersonal(ctx context.Context, ch models.Channel, threadType, threadID, text string, idleSince time.Time) error {
	if SendPersonalZaloText == nil {
		return errors.New("personal Zalo sending is not set up")
	}
	status, err := SendPersonalZaloText(ctx, ch, threadType, threadID, text, idleSince)
	if err != nil {
		return err
	}
	if strings.Contains(strings.ToLower(status), "skip") {
		return fmt.Errorf("gateway skipped the message: %s", status)
	}
	return nil
}

// sendToGroup writes into the mission's alert group.
func sendToGroup(ctx context.Context, m models.SalesMission, text string) error {
	if m.Sandbox {
		return errors.New("sandbox mission: nothing is sent")
	}
	groupID := strings.TrimSpace(m.AlertGroupID)
	if groupID == "" {
		return errors.New("no alert group")
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), alertTimeout)
	defer cancel()
	target, id, _, err := engine.ResolveZaloStaffRecipientChannel(ctx, m.TenantID, engine.ZaloStaffRecipient{Kind: "group", ID: groupID})
	if err != nil {
		return fmt.Errorf("alert group %s unavailable: %w", groupID, err)
	}
	return sendGroupMessage(ctx, target, id, text)
}

// ManagerReply is the outcome of a message from an employee.
type ManagerReply struct {
	// Handled: the message answered (or tried to answer) a question; the
	// chatbot must not answer it as an ordinary staff message.
	Handled bool
	// Ack is the text to send back to the employee ("" = nothing).
	Ack string
	// followUp sends the bot's next message to the customer.
	followUp func(context.Context)
}

// FollowUp writes to the customer, if the answer calls for it. Run it after
// the Ack is sent; it may take a few seconds (one AI call).
func (r ManagerReply) FollowUp(ctx context.Context) {
	if r.followUp != nil {
		r.followUp(ctx)
	}
}

// waitingFor lists the questions the employee userID has not answered yet.
func waitingFor(ctx context.Context, tenantID, userID string) ([]models.SalesMissionQuestion, error) {
	var waiting []models.SalesMissionQuestion
	err := conn(ctx).Where("tenant_id = ? AND owner_user_id = ? AND status = ? AND expires_at > ? AND sandbox = ?", tenantID, userID, QuestionPending, now(), false).
		Order("asked_at").Limit(20).Find(&waiting).Error
	return waiting, err
}

// ExpectsReply reports whether the next message of the employee userID to a
// bot answers a sales question (HandleManagerReply).
func ExpectsReply(ctx context.Context, tenantID, userID string) (bool, error) {
	waiting, err := waitingFor(ctx, tenantID, userID)
	return len(waiting) > 0, err
}

// assistantNews is how long after a message of their own assistants an answer
// of the person in charge may still be about that.
const assistantNews = 12 * time.Hour

// notRecorded asks for an answer again that could not be kept.
const notRecorded = "Chưa ghi được chỉ thị, anh/chị nhắn lại giúp em."

// Chat is where an employee writes to a bot: one Zalo account on one channel.
type Chat struct{ ChannelID, SenderID string }

// emailWaits reports whether an email or a message to a customer waits for the yes of the
// employee userID, which their "ok" may be: in any chat of theirs, or one that
// they were shown in this one.
func emailWaits(ctx context.Context, tenantID, userID string, in *Chat) (bool, error) {
	var n int64
	q := conn(ctx).Model(&models.CustomerEmail{}).Where("tenant_id = ? AND actor_user_id = ? AND status = ? AND expires_at > ?", tenantID, userID, models.WorkNoticeDraft, now())
	if in != nil {
		q = q.Where("source_channel_id = ? AND sender_zalo_id = ? AND shown_at IS NOT NULL", in.ChannelID, in.SenderID)
	}
	err := q.Count(&n).Error
	return n > 0, err
}

// Asked lists the codes of the questions that the employee userID has not
// answered: those asked by that time, and those asked after it.
func Asked(ctx context.Context, tenantID, userID string, at time.Time) (before, after []string, err error) {
	waiting, err := waitingFor(ctx, tenantID, userID)
	for _, q := range waiting {
		if q.AskedAt.After(at) {
			after = append(after, q.Code)
		} else {
			before = append(before, q.Code)
		}
	}
	return before, after, err
}

// noteNotSaved ends the acknowledgement of a message that also answered a note
// draft: only the bot saves those, and this message did not reach it.
const noteNotSaved = "Ghi chú trong tin này chưa được lưu: anh/chị nhắn riêng dòng LƯU kèm mã số nhé."

// notWaiting answers a code that nothing waits for, while an email waits for a
// yes: the bot would take the rest of the message for that.
const notWaiting = "Câu hỏi %s không còn chờ trả lời nên em chưa ghi gì. Mail hoặc tin đang chờ duyệt thì anh/chị nhắn riêng, không kèm mã này."

var codeInText = regexp.MustCompile(`(?i)\bNV[A-Z0-9]{4}\b`)

// HandleManagerReply treats a message from the employee userID as the answer
// to their waiting question, when they have one: with one question waiting
// any message answers it; with several, or with one that says so (NeedsCode),
// the message must carry the code. "Ok lưu 4821" answers a note draft instead,
// and must not approve a price: only what else it says next to a code does. An
// "ok" while an email to a customer waits for one in that chat is not taken
// either.
func HandleManagerReply(ctx context.Context, tenantID, userID, text string, in Chat) ManagerReply {
	text = strings.TrimSpace(text)
	if userID == "" || text == "" || conn(ctx) == nil {
		return ManagerReply{}
	}
	waiting, err := waitingFor(ctx, tenantID, userID)
	if err != nil || (len(waiting) == 0 && !codeInText.MatchString(text)) {
		return ManagerReply{}
	}
	if len(waiting) == 0 {
		return otherReply(ctx, tenantID, userID, codeInText.FindString(text), nil, in)
	}
	text, note := agents.WithoutNoteAnswer(ctx, tenantID, userID, text)
	if !note {
		return takeReply(ctx, tenantID, userID, text, waiting, in)
	}
	if !codeInText.MatchString(text) {
		needCode(ctx, waiting)
		return ManagerReply{}
	}
	reply := takeReply(ctx, tenantID, userID, text, waiting, in)
	if reply.Ack != "" {
		reply.Ack += "\n\n" + noteNotSaved
	}
	return reply
}

// needCode has the questions that wait take only an answer with their code: the
// person is talking with the bot about something else, and their next "ok" may
// be about that too.
func needCode(ctx context.Context, waiting []models.SalesMissionQuestion) {
	ids := make([]string, len(waiting))
	for i, q := range waiting {
		ids[i] = q.ID
	}
	if err := conn(ctx).Model(&models.SalesMissionQuestion{}).Where("id IN ?", ids).Update("needs_code", true).Error; err != nil {
		log.Printf("[sales-missions] questions %v: an answer without the code still counts: %v", ids, err)
	}
}

// otherReply is for a message that answers none of the waiting questions while
// an email may wait for a yes in that chat: the bot takes it, and tells which of
// the two they mean. The code of a question that was settled is no yes to it.
func otherReply(ctx context.Context, tenantID, userID, code string, waiting []models.SalesMissionQuestion, in Chat) ManagerReply {
	email, err := emailWaits(ctx, tenantID, userID, &in)
	if err != nil {
		log.Printf("[sales-missions] tenant %s: read the emails that wait: %v", tenantID, err)
	}
	if email && code != "" {
		var asked int64
		if err := conn(ctx).Model(&models.SalesMissionQuestion{}).Where("tenant_id = ? AND owner_user_id = ? AND code = ?", tenantID, userID, strings.ToUpper(code)).Count(&asked).Error; err != nil || asked > 0 {
			return ManagerReply{Handled: true, Ack: fmt.Sprintf(notWaiting, strings.ToUpper(code))}
		}
	}
	if len(waiting) > 0 {
		needCode(ctx, waiting)
	}
	return ManagerReply{}
}

// takeReply is HandleManagerReply for a message about nothing else, with the
// questions that wait for them.
func takeReply(ctx context.Context, tenantID, userID, text string, waiting []models.SalesMissionQuestion, in Chat) ManagerReply {
	var picked *models.SalesMissionQuestion
	code := strings.ToUpper(codeInText.FindString(text))
	if code != "" {
		for i := range waiting {
			if waiting[i].Code == code {
				picked = &waiting[i]
			}
		}
		text = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(codeInText.ReplaceAllString(text, "")), ":,.-"))
	}
	if picked == nil {
		if email, err := emailWaits(ctx, tenantID, userID, &in); err != nil {
			return ManagerReply{Handled: true, Ack: notRecorded}
		} else if email {
			return otherReply(ctx, tenantID, userID, code, waiting, in)
		}
		needsCode := slices.ContainsFunc(waiting, func(q models.SalesMissionQuestion) bool { return q.NeedsCode })
		if needsCode {
			// Maybe what their own assistant asked them.
			asked, err := agenttask.AsksByChat(ctx, tenantID, userID)
			if err != nil {
				return ManagerReply{Handled: true, Ack: notRecorded}
			}
			if asked {
				return ManagerReply{}
			}
		}
		if len(waiting) > 1 || needsCode {
			codes := make([]string, 0, len(waiting))
			for _, q := range waiting {
				codes = append(codes, q.Code)
			}
			return ManagerReply{Handled: true, Ack: "Anh/chị đang có " + fmt.Sprint(len(waiting)) + " câu hỏi chờ (" + strings.Join(codes, ", ") +
				"). Nhắn lại kèm mã ở đầu câu, ví dụ: " + codes[0] + " đồng ý."}
		}
		picked = &waiting[0]
	}
	if text == "" {
		return ManagerReply{Handled: true, Ack: "Anh/chị nhắn kèm chỉ thị sau mã " + picked.Code + " nhé."}
	}
	if picked.Kind == KindOpening {
		return answerOpening(ctx, *picked, userID, text)
	}
	q, m, ok := answer(ctx, *picked, userID, text)
	if !ok {
		return ManagerReply{Handled: true, Ack: notRecorded}
	}
	reachable := q.ChatChannelID != "" && (q.ChatUserID != "" || q.ChatGroupID != "") && Open(m.Status)
	vars := map[string]string{"ma": q.Code, "nhiem_vu": oneLine(m.Title), "khach": customerText(m.CustomerCode, m.CustomerName),
		"gia_duyet": orderactions.FormatVND(q.ApprovedPrice)}
	show := map[string]bool{"neu_gia": q.ApprovedPrice > 0, "neu_nhan_khach": reachable, "neu_cho_khach": !reachable}
	out := ManagerReply{Handled: true, Ack: engine.FillMessageTemplate(engine.TaskPromptInstructions(tenantID, engine.PromptSalesMissionAck), vars, show)}
	if reachable {
		out.followUp = func(ctx context.Context) { followUp(ctx, q, m) }
	} else {
		conn(ctx).Model(&models.SalesMissionQuestion{}).Where("id = ?", q.ID).Update("follow_up", "skipped")
	}
	return out
}

// answer records the reply: the question is answered, the mission carries
// the instruction and the price it allows, a mission handed to people goes
// back to the bot.
func answer(ctx context.Context, q models.SalesMissionQuestion, userID, text string) (models.SalesMissionQuestion, models.SalesMission, bool) {
	var m models.SalesMission
	err := conn(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		if m, err = lock(tx, q.TenantID, q.MissionID); err != nil {
			return err
		}
		res := tx.Model(&models.SalesMissionQuestion{}).Where("id = ? AND status = ?", q.ID, QuestionPending).
			Updates(map[string]any{"status": QuestionAnswered})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errors.New("question already answered")
		}
		at := now()
		q.Status, q.Answer, q.AnsweredAt = QuestionAnswered, text, &at
		q.ApprovedPrice = ApprovedPrice(text, q.Price, m)
		instruction := RedactPrice(text, m.FloorPrice)
		updates := map[string]any{"last_instruction": instruction, "instruction_at": at}
		if q.ApprovedPrice > 0 {
			updates["manager_price"] = q.ApprovedPrice
			m.ManagerPrice = q.ApprovedPrice
		}
		if m.Status == StatusNeedsManager {
			updates["status"] = StatusActive
			m.Status = StatusActive
		}
		m.LastInstruction, m.InstructionAt = instruction, &at
		if err := tx.Model(&models.SalesMissionQuestion{}).Where("id = ?", q.ID).
			Updates(map[string]any{"answer": text, "answered_at": at, "approved_price": q.ApprovedPrice}).Error; err != nil {
			return err
		}
		if err := tx.Model(&models.SalesMission{}).Where("id = ?", m.ID).Updates(updates).Error; err != nil {
			return err
		}
		return addEvent(tx, &m, models.SalesMissionEvent{Kind: EventManagerAnswer, Actor: ActorManager, UserID: userID, Price: q.ApprovedPrice, Text: instruction})
	})
	if err != nil {
		log.Printf("[sales-missions] answer to question %s: %v", q.ID, err)
		return q, m, false
	}
	return q, m, true
}

// followUp writes the bot's next message to the customer and sends it into
// the chat the question came from.
func followUp(ctx context.Context, q models.SalesMissionQuestion, m models.SalesMission) {
	if m.Sandbox || q.Sandbox {
		return
	}
	status := "failed"
	defer func() {
		conn(ctx).Model(&models.SalesMissionQuestion{}).Where("id = ?", q.ID).Update("follow_up", status)
	}()
	text, err := writeFollowUp(ctx, m, q)
	if err != nil {
		log.Printf("[sales-missions] mission %s: follow-up not written: %v", m.ID, err)
		return
	}
	var ch models.Channel
	if err := conn(ctx).Where("id = ? AND tenant_id = ? AND is_active = ?", q.ChatChannelID, m.TenantID, true).Take(&ch).Error; err != nil {
		log.Printf("[sales-missions] mission %s: chat channel %s unusable: %v", m.ID, q.ChatChannelID, err)
		return
	}
	// The switch may be turned off while the AI writes.
	if err := agentswitch.Require(conn(ctx), m.TenantID); err != nil {
		if errors.Is(err, agentswitch.ErrOff) {
			status = "skipped"
		}
		log.Printf("[sales-missions] mission %s: follow-up not sent: %v", m.ID, err)
		return
	}
	sendCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	switch {
	case ch.ChannelType == "zalo_oa" && !q.PersonalZalo:
		err = sendOAText(sendCtx, ch, q.ChatUserID, q.ChatGroupID, text)
	case ch.ChannelType == "personal_zalo_import" && q.PersonalZalo:
		threadType, threadID := "user", q.ChatUserID
		if q.ChatGroupID != "" {
			threadType, threadID = "group", q.ChatGroupID
		}
		// Skipped when staff have taken the chat over since the question.
		err = sendPersonal(sendCtx, ch, threadType, threadID, text, q.AskedAt)
	default:
		err = errors.New("chat address does not match its channel")
	}
	if err != nil {
		log.Printf("[sales-missions] mission %s: follow-up not sent: %v", m.ID, err)
		return
	}
	status = "sent"
	_ = addEvent(conn(ctx), &m, models.SalesMissionEvent{Kind: EventFollowUp, Actor: ActorBot, AgentKey: q.AgentKey, ChannelID: ch.ID, Text: text})
}

var (
	approveWords = []string{"dong y", "duyet", "ok", "oke", "okay", "chot", "duoc", "dc", "yes", "ban di", "ban luon", "u ban", "uh", "um"}
	rejectWords  = []string{"khong", "ko", "k", "no", "tu choi", "thoi", "dung ban", "chua"}
)

// ApprovedPrice reads the price an answer allows below the mission's floor:
// a plain yes to a question about a price approves that price; an answer
// naming one price below the floor (and not refusing it) approves that one.
// 0 means the answer approves no price below the floor.
func ApprovedPrice(text string, asked float64, m models.SalesMission) float64 {
	plain := " " + foldText(text) + " "
	starts := func(words []string) bool {
		trimmed := strings.TrimLeft(plain, " ")
		for _, w := range words {
			if strings.HasPrefix(trimmed, w+" ") {
				return true
			}
		}
		return false
	}
	if starts(rejectWords) {
		return 0
	}
	// Prices the answer names, within reason for this lot.
	var named []float64
	for _, v := range PriceCandidates(text) {
		if v >= m.OpeningPrice*0.3 && v <= m.OpeningPrice && !containsPrice(named, v) {
			named = append(named, v)
		}
	}
	switch {
	case len(named) == 1:
		if named[0] < m.FloorPrice {
			return named[0]
		}
		return 0
	case len(named) == 0 && asked > 0 && asked < m.FloorPrice && starts(approveWords):
		return asked
	}
	return 0
}

func containsPrice(list []float64, v float64) bool {
	for _, x := range list {
		if samePrice(x, v) {
			return true
		}
	}
	return false
}

// foldText lowercases and removes Vietnamese diacritics.
func foldText(s string) string {
	s = strings.ToLower(norm.NFD.String(s))
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == 'đ':
			b.WriteRune('d')
		case r >= 0x300 && r <= 0x36f:
		case strings.ContainsRune(",.!?;:-()\"'", r):
			b.WriteRune(' ')
		default:
			b.WriteRune(r)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

var priceTokenAnyCase = regexp.MustCompile(`(?i)` + priceToken.String())

// RedactPrice hides every way text writes price, so an instruction that
// names the floor does not hand it to the bot.
func RedactPrice(text string, price float64) string {
	if !MentionsPrice(text, price) {
		return text
	}
	return priceTokenAnyCase.ReplaceAllStringFunc(text, func(token string) string {
		if MentionsPrice(token, price) {
			return "[giá nội bộ]"
		}
		return token
	})
}
