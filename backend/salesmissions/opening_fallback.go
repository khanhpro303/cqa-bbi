package salesmissions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/realtime"
)

// When the bot cannot write to the customer first by itself (the mission's
// chat cannot be reached, sending fails, the chat stays busy), it does not
// fail quietly: it asks the person in charge through the same question flow
// as negotiation questions. The question lists every way still open: each
// chat of the customer the bot can write to (any Zalo OA, personal Zalo
// account or CRM group, also outside the mission's chat scope), waiting for
// the customer to write first, or pausing the mission. The person answers in
// their own words; an AI task (sales_opening_choice) reads the answer into
// one of the listed choices, the mission is changed to match and the bot
// tries again, asking again if that fails too.

// KindOpening marks a question about where the bot writes first.
const KindOpening = "opening"

// Choices that are not a chat.
const (
	choiceWait  = "wait"
	choicePause = "pause"
)

// openingChoices lists what the person in charge can pick: every chat the
// bot can write to, then waiting and pausing.
func openingChoices(ctx context.Context, m models.SalesMission, failedKey string) ([]models.SalesQuestionOption, error) {
	contacts, err := Contacts(ctx, m.TenantID, m.CustomerCode, m.AlertGroupID, ScopeAll)
	if err != nil {
		return nil, err
	}
	var out []models.SalesQuestionOption
	add := func(key, label string) {
		out = append(out, models.SalesQuestionOption{ID: strconv.Itoa(len(out) + 1), Key: key, Label: label})
	}
	for _, c := range contacts {
		if !c.Usable {
			continue
		}
		label := "Nhắn ở " + c.Label()
		if c.Key == failedKey {
			label += " (thử lại chỗ này)"
		}
		if !ScopeAllows(m.ChatScope, c.Kind == ContactGroup) {
			if c.Kind == ContactGroup {
				label += ", bot sẽ tư vấn cả trong nhóm"
			} else {
				label += ", bot sẽ tư vấn cả chat riêng"
			}
		}
		add(c.Key, label)
	}
	add(choiceWait, "Không nhắn trước, chờ khách nhắn rồi bot mới tư vấn")
	add(choicePause, "Tạm dừng nhiệm vụ")
	return out, nil
}

func optionLines(options []models.SalesQuestionOption) string {
	lines := make([]string, 0, len(options))
	for _, o := range options {
		lines = append(lines, o.ID+". "+o.Label)
	}
	return strings.Join(lines, "\n")
}

// askOpening hands an automatic opening that did not go out to the person in
// charge. Without a way to ask (questions off, no person in charge, another
// question waiting), it reports the problem as before.
func askOpening(ctx context.Context, m models.SalesMission, problem, failedKey string) {
	ctx = context.WithoutCancel(ctx)
	if m.Sandbox {
		return
	}
	report := func() { notify(ctx, m, "Bot chưa mở lời được", problem) }
	settings := agentsSalesSettings(ctx, m.TenantID)
	if settings.NoManagerQuestions || ownerOf(m) == "" {
		report()
		return
	}
	options, err := openingChoices(ctx, m, failedKey)
	if err != nil {
		log.Printf("[sales-missions] mission %s: opening choices: %v", m.ID, err)
		report()
		return
	}
	var q models.SalesMissionQuestion
	var waiting models.SalesMissionQuestion
	err = conn(ctx).Transaction(func(tx *gorm.DB) error {
		locked, err := lock(tx, m.TenantID, m.ID)
		if err != nil {
			return err
		}
		if !Open(locked.Status) {
			return nil
		}
		err = tx.Where("tenant_id = ? AND mission_id = ? AND status = ? AND expires_at > ?", m.TenantID, m.ID, QuestionPending, now()).
			Order("asked_at DESC").Take(&waiting).Error
		if err == nil {
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		at := now()
		q = models.SalesMissionQuestion{
			ID: uuid.NewString(), TenantID: m.TenantID, MissionID: m.ID, Code: questionCode(), OwnerUserID: ownerOf(locked),
			Status: QuestionPending, Kind: KindOpening, Options: options, Question: truncate(problem, 1000),
			NeedsCode: true, AskedAt: at, ExpiresAt: at.Add(time.Duration(settings.QuestionHours) * time.Hour),
		}
		if err := tx.Create(&q).Error; err != nil {
			return err
		}
		m = locked
		return addEvent(tx, &locked, models.SalesMissionEvent{Kind: EventAskedManager, Actor: ActorBot, Text: "Bot chưa mở lời được: " + problem})
	})
	switch {
	case err != nil:
		log.Printf("[sales-missions] mission %s: opening question not saved: %v", m.ID, err)
		report()
		return
	case q.ID == "" && waiting.ID != "" && waiting.Kind == KindOpening:
		// Already asked; the answer to that question still counts.
		return
	case q.ID == "":
		if waiting.ID != "" {
			report()
		}
		return
	}
	via := deliverQuestion(ctx, m, q, settings)
	conn(ctx).Model(&models.SalesMissionQuestion{}).Where("id = ?", q.ID).Update("sent_via", via)
	if via == "" {
		conn(ctx).Model(&models.SalesMissionQuestion{}).Where("id = ?", q.ID).Update("status", QuestionCancelled)
	}
	realtime.Publish(ctx, m.TenantID, realtime.EventSalesMissionsUpdated)
}

// openingChoice is the AI's reading of the person in charge's answer.
type openingChoice struct {
	Option   string
	Greeting string
	Reply    string
}

// readOpeningChoice asks the AI which listed choice the answer means;
// replaced in tests.
var readOpeningChoice = func(ctx context.Context, m models.SalesMission, q models.SalesMissionQuestion, text string) (openingChoice, error) {
	provider, err := engine.ResolveTaskClient(m.TenantID, engine.PromptSalesOpeningChoice)
	if err != nil || provider.Client == nil {
		return openingChoice{}, fmt.Errorf("opening choice model unavailable: %v", err)
	}
	input := fmt.Sprintf("<ly_do>%s</ly_do>\n<lua_chon>\n%s\n</lua_chon>\n<tra_loi_nguoi_phu_trach>%s</tra_loi_nguoi_phu_trach>",
		engine.UntrustedText(q.Question), engine.UntrustedText(optionLines(q.Options)), engine.UntrustedText(RedactPrice(text, m.FloorPrice)))
	modelCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, err := provider.Client.AnalyzeChat(modelCtx, engine.BuildTaskPrompt(m.TenantID, engine.PromptSalesOpeningChoice, nil), input)
	engine.RecordAITask(ctx, m.TenantID, engine.PromptSalesOpeningChoice, provider, resp, err)
	if err != nil {
		engine.ReportAIFailure(ctx, engine.AIFailure{TenantID: m.TenantID, Task: engine.PromptSalesOpeningChoice, Err: err})
		return openingChoice{}, err
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(engine.ExtractJSONObject(resp.Content)), &raw); err != nil {
		return openingChoice{}, fmt.Errorf("opening choice is not JSON: %w", err)
	}
	return openingChoice{Option: jsonText(raw["lua_chon"]), Greeting: jsonText(raw["loi_chao"]), Reply: jsonText(raw["tra_loi"])}, nil
}

func jsonText(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	}
	return ""
}

// pickOption finds a listed choice by its number ("2", "2.", "số 2").
func pickOption(options []models.SalesQuestionOption, id string) (models.SalesQuestionOption, bool) {
	id = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(id), "."))
	if f := strings.Fields(id); len(f) > 0 {
		id = f[len(f)-1]
	}
	for _, o := range options {
		if o.ID == id {
			return o, true
		}
	}
	return models.SalesQuestionOption{}, false
}

// answerOpening reads the person in charge's answer to an opening question,
// changes the mission to match and, for a chat, writes to the customer
// there (after the Ack is sent).
func answerOpening(ctx context.Context, q models.SalesMissionQuestion, userID, text string) ManagerReply {
	var m models.SalesMission
	if err := conn(ctx).Where("id = ? AND tenant_id = ?", q.MissionID, q.TenantID).Take(&m).Error; err != nil {
		return ManagerReply{Handled: true, Ack: "Không tìm thấy nhiệm vụ của câu hỏi " + q.Code + "."}
	}
	choice, err := readOpeningChoice(ctx, m, q, text)
	if err != nil {
		// Without the AI a bare number still works.
		log.Printf("[sales-missions] question %s: opening choice not read: %v", q.ID, err)
		choice = openingChoice{Option: text}
	}
	opt, ok := pickOption(q.Options, choice.Option)
	if !ok {
		ack := choice.Reply
		if ack == "" {
			ack = "Em chưa rõ anh/chị chọn cách nào. Anh/chị trả lời số thứ tự giúp em (mã " + q.Code + "):\n" + optionLines(q.Options)
		}
		return ManagerReply{Handled: true, Ack: ack}
	}
	greeting := strings.TrimSpace(choice.Greeting)
	if greeting != "" && (leaksFloor(m, greeting) || strings.Contains(greeting, "[giá nội bộ]")) {
		return ManagerReply{Handled: true, Ack: "Lời chào có giá sàn nên em không gửi khách. Anh/chị bỏ giá sàn rồi nhắn lại giúp em (mã " + q.Code + ")."}
	}
	m, err = applyOpeningChoice(ctx, q, m, opt, userID, text)
	if err != nil {
		log.Printf("[sales-missions] question %s: opening choice not applied: %v", q.ID, err)
		return ManagerReply{Handled: true, Ack: "Chưa đổi được nhiệm vụ theo lựa chọn này, anh/chị nhắn lại giúp em."}
	}
	realtime.Publish(context.WithoutCancel(ctx), q.TenantID, realtime.EventSalesMissionsUpdated)
	ack := choice.Reply
	if ack == "" {
		ack = "Dạ, em làm theo: " + opt.Label + "."
	}
	out := ManagerReply{Handled: true, Ack: ack}
	if m.Offers > 0 || m.CustomerBid > 0 || m.OpeningStatus == OpeningSent {
		// The customer is already talking with the bot: keep the new chat
		// for later, write nothing more.
		out.Ack += "\nKhách đã nói chuyện với bot rồi nên em không nhắn chào thêm."
		return out
	}
	if opt.Key != choiceWait && opt.Key != choicePause {
		key := opt.Key
		out.followUp = func(ctx context.Context) {
			if !MarkOpening(ctx, m.TenantID, m.ID) {
				return
			}
			if _, err := SendOpening(ctx, m.TenantID, m.ID, OpeningRequest{Contact: key, Text: greeting, UserID: userID, AskOnFail: true}); err != nil {
				log.Printf("[sales-missions] mission %s: opening after the person in charge's choice not sent: %v", m.ID, err)
			}
			realtime.Publish(context.WithoutCancel(ctx), m.TenantID, realtime.EventSalesMissionsUpdated)
		}
	}
	return out
}

// applyOpeningChoice records the answer and changes the mission: a chat
// becomes the mission's opening chat (widening its chat scope when needed),
// waiting turns the opening off, pausing pauses the mission.
func applyOpeningChoice(ctx context.Context, q models.SalesMissionQuestion, m models.SalesMission, opt models.SalesQuestionOption, userID, text string) (models.SalesMission, error) {
	err := conn(ctx).Transaction(func(tx *gorm.DB) error {
		locked, err := lock(tx, q.TenantID, q.MissionID)
		if err != nil {
			return err
		}
		at := now()
		res := tx.Model(&models.SalesMissionQuestion{}).Where("id = ? AND status = ?", q.ID, QuestionPending).
			Updates(map[string]any{"status": QuestionAnswered, "answer": text, "answered_at": at})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errors.New("question already answered")
		}
		updates := map[string]any{"updated_by": userID, "updated_at": at}
		switch opt.Key {
		case choiceWait:
			updates["open_first"] = false
			locked.OpenFirst = false
		case choicePause:
		default:
			updates["open_first"], updates["opening_contact"] = true, opt.Key
			locked.OpenFirst, locked.OpeningContact = true, opt.Key
			group := strings.HasPrefix(opt.Key, ContactGroup+":")
			if !ScopeAllows(locked.ChatScope, group) {
				updates["chat_scope"] = ScopeAll
				locked.ChatScope = ScopeAll
			}
		}
		if err := tx.Model(&models.SalesMission{}).Where("id = ?", locked.ID).Updates(updates).Error; err != nil {
			return err
		}
		m = locked
		return addEvent(tx, &locked, models.SalesMissionEvent{Kind: EventManagerAnswer, Actor: ActorManager, UserID: userID, Text: "Chọn: " + opt.Label})
	})
	if err != nil {
		return m, err
	}
	if opt.Key == choicePause {
		paused, err := SetStatus(ctx, q.TenantID, q.MissionID, userID, StatusPaused, "người phụ trách tạm dừng vì bot chưa mở lời được")
		if err != nil {
			return m, err
		}
		m = *paused
	}
	return m, nil
}
