package handlers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/inbox"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/workers"
)

// message_customer in a staff member's own Zalo chat with the bot is what
// app_do (message_send, message_cancel) is in the in-app chat: the same
// buttons of the Messages page, pressed with the same rights, now or at the
// time they name (app_chat_schedule.go). A Zalo chat has no card to confirm
// on, so the draft waits for a yes in a later message the way an email to a
// customer does (customer_email_mcp.go): the app itself shows it, whole, but
// for a long one that is already written somewhere (customerMessageLong).

// customerMessageLong is how a message too long for one Zalo message is agreed
// to when its words are not the agent's: one they quoted, or one scheduled
// before. true: by its start, its end and its length; they have all of it in
// the chat. false: not in Zalo at all, only where it shows whole.
const customerMessageLong = true

// customerMessageCaller is a verified staff member who may answer customers on
// the Messages page.
type customerMessageCaller struct{ staffAppCaller }

func (c customerMessageCaller) messages(tx *gorm.DB) *gorm.DB {
	return c.drafts(tx).Where("kind = ?", models.CustomerChatMessage)
}

// customerMessageMCPCaller is the staff member the turn was signed for, while
// the app lets them press "send" on the Messages page.
func customerMessageMCPCaller(ctx context.Context, tenantID, agentType string, p *engine.GroupPermissionContext) (customerMessageCaller, bool, error) {
	caller, ok, err := staffAppMCPCaller(ctx, tenantID, agentType, p, agents.ToolMessageCustomer)
	ok = ok && slices.ContainsFunc(caller.pages.offers(caller.person), func(action appPageAction) bool { return action.Name == "message_send" })
	return customerMessageCaller{caller}, ok, err
}

func customerMessageMCPTool() erpMCPTool {
	text := func(description string) map[string]any {
		return map[string]any{"type": "string", "description": description}
	}
	return worded(toolWords(engine.PromptToolMessageCustomer, nil), erpMCPTool{
		Name:     agents.ToolMessageCustomer,
		resource: "messages",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":          map[string]any{"type": "string", "enum": []string{"find", "scheduled", "draft", "cancel", "send", "discard"}},
				"query":           text("Khi find: tên khách hoặc tên nhóm."),
				"conversation_id": text("Khi draft: hội thoại nhận tin, lấy từ find. Có replaces thì bỏ trống được."),
				"text":            text("Khi draft: đúng nguyên văn người nhận sẽ đọc, văn bản thường. Có source_id thì chỉ là lời nhắn thêm đặt trước tin gốc, không có thì bỏ trống. Có replaces mà nội dung không đổi thì bỏ trống, không chép lại."),
				"source_id":       text("Khi draft: mã của tin trong chat này cần gửi tiếp nguyên văn: mã tin gốc trong <tin_duoc_tra_loi>, hoặc source_id trong sources của find và scheduled. Ứng dụng tự lấy đủ nội dung tin đó."),
				"send_at":         text("Khi draft: giờ gửi YYYY-MM-DD HH:MM theo giờ công ty. Bỏ trống là gửi ngay khi họ đồng ý; có replaces thì bỏ trống là giữ giờ cũ."),
				"replaces":        text("Khi draft: scheduled_id của tin đã hẹn mà tin này thay cho."),
				"send_now":        map[string]any{"type": "boolean", "description": "Khi draft có replaces: true nếu họ muốn tin đã hẹn đi ngay thay vì chờ giờ."},
				"scheduled_id":    text("Khi cancel: tin đã hẹn cần hủy, lấy từ scheduled."),
				"draft_id":        text("Khi send, discard: draft_id của bản nháp. Không còn thấy trong hội thoại thì vẫn gọi send và để trống: kết quả trả lại các bản đang chờ để đối chiếu."),
			},
			"required":             []string{"action"},
			"additionalProperties": false,
		},
	})
}

func visibleCustomerMessageMCPTools(ctx context.Context, tenantID, agentType string, turn mcpTurn) []erpMCPTool {
	if turn.permissions == nil || len(turn.filter([]erpMCPTool{{Name: agents.ToolMessageCustomer}})) == 0 {
		return nil
	}
	caller, ok, err := customerMessageMCPCaller(ctx, tenantID, agentType, turn.permissions)
	if err != nil {
		log.Printf("[customer-message] tenant %s: list: %v", tenantID, err)
	}
	if err != nil || !ok {
		return nil
	}
	return []erpMCPTool{customerMessageMCPTool().and(caller.waitingNote(ctx))}
}

// waitingNote tells the agent which messages wait in this chat: the yes may
// come in a new session, which holds nothing of the draft.
func (c customerMessageCaller) waitingNote(ctx context.Context) string {
	var rows []models.CustomerEmail
	if err := c.messages(db.DB.WithContext(ctx)).Select("id", "customer_name", "subject", "body", "shown_at").Where("status = ? AND expires_at > ?", models.WorkNoticeDraft, dongNghiepClock()).
		Order("created_at, id").Limit(5).Find(&rows).Error; err != nil {
		log.Printf("[customer-message] channel %s: read what waits: %v", c.scope.channel.ID, err)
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
		note += "\n- draft_id " + row.ID + ", tới " + engine.UntrustedText(row.CustomerName) + ", " + row.Subject + ": \"" + dongNghiepShort(engine.UntrustedText(row.Body), 80) + "\""
	}
	return note + c.waitsBeside(ctx, draftedMessages, shown)
}

type customerMessageArgs struct {
	Action         string `json:"action"`
	Query          string `json:"query"`
	ConversationID string `json:"conversation_id"`
	Text           string `json:"text"`
	SourceID       string `json:"source_id"`
	SendAt         string `json:"send_at"`
	Replaces       string `json:"replaces"`
	SendNow        bool   `json:"send_now"`
	ScheduledID    string `json:"scheduled_id"`
	DraftID        string `json:"draft_id"`
}

func handleCustomerMessageTool(ctx context.Context, tenantID, agentType string, p *engine.GroupPermissionContext, raw map[string]json.RawMessage) gin.H {
	result := func(body gin.H, failed bool) gin.H {
		data, _ := json.Marshal(body)
		return erpMCPResult(data, failed)
	}
	caller, ok, err := customerMessageMCPCaller(ctx, tenantID, agentType, p)
	if err == nil && !ok {
		message := "Chỉ nhân viên có quyền Sửa ở mục Hội thoại nhờ gửi tin trong chat riêng với bot được. Cần thì nhờ quản trị viên bật quyền này ở trang Người dùng."
		if staffAccountUnlinked(ctx, tenantID, agentType, p) {
			message = engine.StaffAccountUnlinked
		}
		return result(gin.H{"error": "forbidden_scope", "message": message}, true)
	}
	var args customerMessageArgs
	var answer gin.H
	if err == nil {
		if !decodeToolArgs(raw, &args) {
			return result(gin.H{"error": "invalid_arguments", "message": "Tham số không hợp lệ."}, true)
		}
		switch args.Action {
		case "find":
			answer, err = findCustomerMessageTargets(ctx, caller, "conversations", args.Query)
		case "scheduled":
			answer, err = findCustomerMessageTargets(ctx, caller, "scheduled_messages", "")
		case "draft", "cancel":
			answer, err = draftCustomerMessage(ctx, caller, args)
		case "send":
			if p.SecondBrain != nil && p.SecondBrain.OnlyNote {
				err = notDone("tin này nói về lưu ghi chú, chưa phải đồng ý gửi tin nhắn. Hỏi lại nhân viên về tin nhắn.")
				break
			}
			answer, err = sendDraftedCustomerMessage(ctx, caller, strings.TrimSpace(args.DraftID))
		case "discard":
			answer, err = discardCustomerMessage(ctx, caller, strings.TrimSpace(args.DraftID))
		default:
			return result(gin.H{"error": "invalid_arguments", "message": "action phải là find, scheduled, draft, cancel, send hoặc discard."}, true)
		}
	}
	var refused agenttask.ProposalRefused
	var page appChatRefusal
	switch {
	case errors.As(err, &refused):
		return result(gin.H{"error": "refused", "message": "Chưa gửi, chưa hẹn và chưa hủy gì: " + refused.Reason}, true)
	case errors.As(err, &page):
		return result(gin.H{"error": page.code, "message": "Chưa gửi, chưa hẹn và chưa hủy gì. " + customerMessageWords.Replace(page.Error())}, true)
	case err != nil:
		log.Printf("[customer-message] tenant %s: %s: %v", tenantID, args.Action, err)
		return result(gin.H{"error": "tool_unavailable", "message": "Chưa làm được lúc này. Vui lòng thử lại sau."}, true)
	}
	return result(answer, false)
}

// customerMessageWords turns what the pages say to the in-app chat into the
// words of this tool, which has no cards and no app_find.
var customerMessageWords = strings.NewReplacer(
	"app_find module=conversations", "action=find", "app_find module=scheduled_messages", "action=scheduled", "app_find", "action=find hoặc action=scheduled",
	"id của message_send", "conversation_id", "trường của message_send", "trường của action=draft",
	"từ lúc thẻ được soạn", "từ lúc bản nháp được soạn", "Nhờ trợ lý soạn lại để xem nội dung mới", "Soạn lại để nhân viên xem nội dung mới",
	"Nhờ trợ lý soạn lại", "Soạn lại", appMessageUnsentHere, "Không gửi được thì ứng dụng báo lại trong Hỏi CQA trên app.")

// findCustomerMessageTargets reads the Messages page as its member sees it.
func findCustomerMessageTargets(ctx context.Context, caller customerMessageCaller, module, query string) (gin.H, error) {
	look, _ := json.Marshal(strings.TrimSpace(query))
	name, _ := json.Marshal(module)
	found, err := caller.pages.find(ctx, caller.person, map[string]json.RawMessage{"module": name, "query": look})
	if err != nil {
		return nil, appPageRefusal(err)
	}
	id, next := "conversation_id", "Đúng một hội thoại khớp thì soạn bằng action=draft. Nhiều hội thoại khớp thì nêu tên và kênh rồi hỏi gửi vào đâu. Không có ai khớp thì thử một phần tên khác, rồi nói người đó chưa có hội thoại ở trang Tin nhắn; không đổi sang giao việc nội bộ khi họ không nhờ."
	if module == "scheduled_messages" {
		id, next = "scheduled_id", "Chỉ gồm tin do chính nhân viên này hẹn. Đổi thì action=draft với replaces, hủy thì action=cancel."
	}
	items, _ := found["items"].([]any)
	for _, item := range items {
		if row, ok := item.(map[string]any); ok {
			row[id] = row["id"]
			delete(row, "id")
		}
	}
	answer := gin.H{"items": items, "data_note": found["data_note"], "now": time.Now().In(tenantLocation(caller.person.tenantID)).Format("2006-01-02 15:04"), "next": next}
	if module == "conversations" {
		answer["note"] = "Chỉ gồm các hội thoại mới nhất khớp query."
	}
	sources, err := caller.messageSources(ctx)
	if err != nil {
		log.Printf("[customer-message] channel %s: messages to send on: %v", caller.scope.channel.ID, err)
	}
	if len(sources) > 0 {
		answer["sources"], answer["sources_note"] = sources, messageSourcesNote+" Gửi tiếp: truyền source_id khi draft."
	}
	return answer, nil
}

// customerMessageRoute is what the in-app chat would be asked to do: an action
// of appPageActions, on what, with which fields.
func customerMessageRoute(args customerMessageArgs, old scheduledMessage) (action, id string, fields map[string]any) {
	if args.Action == "cancel" {
		return "message_cancel", strings.TrimSpace(args.ScheduledID), nil
	}
	fields = map[string]any{}
	for name, value := range map[string]string{"text": args.Text, "send_at": args.SendAt, "replaces": args.Replaces} {
		if value = strings.TrimSpace(value); value != "" {
			fields[name] = value
		}
	}
	if args.SendNow && args.Replaces != "" {
		fields["send_now"] = true
	}
	return "message_send", cmp.Or(strings.TrimSpace(args.ConversationID), old.ConversationID), fields
}

// draftCustomerMessage keeps what the button would do for the person's yes.
// What an earlier message left waiting is dropped, so a later yes can only mean
// what they were asked last.
func draftCustomerMessage(ctx context.Context, caller customerMessageCaller, args customerMessageArgs) (gin.H, error) {
	tenantID := caller.scope.channel.TenantID
	// The one scheduled message it is about is the one read back: action=scheduled
	// calls it scheduled_id, and so may a draft that replaces it.
	about := strings.TrimSpace(args.ScheduledID)
	if args.Action == "draft" {
		about = cmp.Or(strings.TrimSpace(args.Replaces), about)
		args.Replaces = about
	}
	var old scheduledMessage
	if id := about; id != "" {
		mine, err := scheduledMessages(ctx, caller.person, "")
		if err != nil {
			return nil, err
		}
		at := slices.IndexFunc(mine, func(m scheduledMessage) bool { return m.ID == id })
		if at < 0 {
			return nil, notDone("không có tin nào đang hẹn mang id này, hoặc tin không do nhân viên này hẹn. Xem lại bằng action=scheduled.")
		}
		old = mine[at]
	}
	// kept: the words come from where they are kept, not from the agent.
	var origin *messageSource
	kept := args.Action == "cancel" || old.ID != "" && strings.TrimSpace(args.Text) == ""
	if source := strings.TrimSpace(args.SourceID); args.Action == "draft" && source != "" {
		original, from, err := caller.messageSourceText(ctx, source)
		if err != nil {
			return nil, err
		}
		text, why := withOriginal(args.Text, original)
		if why != "" {
			return nil, notDone("%s", why)
		}
		// What the agent adds must show, whatever is left out of the original.
		kept = text == original || personalZaloUTF16Len(args.Text) <= customerMessageAdded
		args.Text, origin = text, &from
	}
	action, id, fields := customerMessageRoute(args, old)
	if id == "" {
		return nil, notDone("thiếu conversation_id (khi draft) hoặc scheduled_id (khi cancel). Lấy từ action=find hoặc action=scheduled.")
	}
	given := map[string]json.RawMessage{}
	for key, value := range map[string]any{"action": action, "id": id, "fields": fields} {
		given[key], _ = json.Marshal(value)
	}
	prepared, err := caller.pages.prepareAppPageAction(ctx, caller.person, "", given)
	if err != nil {
		return nil, appPageRefusal(err)
	}
	now := dongNghiepClock().UTC().Truncate(time.Millisecond)
	message := customerMessageOf(prepared, old)
	readBack := engine.CustomerMessageReadBack(tenantID, message)
	var shorten draftShortener
	if kept {
		shorten = shortenCustomerMessage(tenantID, message)
	} else if size := personalZaloUTF16Len(readBack); size > workers.CustomerEmailTextLimit {
		return nil, notDone("tin dài %d ký tự (gồm nơi nhận và câu hỏi duyệt), quá %d ký tự nên không hiện trọn trong một tin Zalo để duyệt được. Rút gọn, hoặc mời họ gửi ở trang Tin nhắn hay nhờ Hỏi CQA trên app.", size, workers.CustomerEmailTextLimit)
	}
	row := models.CustomerEmail{
		ID: pkg.NewUUID(), TenantID: tenantID, ActorUserID: caller.userID, Kind: models.CustomerChatMessage, SourceChannelID: caller.scope.channel.ID,
		SenderZaloID: caller.sender, AgentKey: caller.agentKey, DraftTurnID: caller.turnID, CustomerName: truncateRunes(message.To, 500), Recipients: message.From,
		Subject: customerMessageWhat(message), Body: message.Text, Args: string(prepared.Arguments), ReadBack: readBack, Status: models.WorkNoticeDraft,
		ExpiresAt: now.Add(internalNoticeOpenFor), CreatedAt: now, UpdatedAt: now,
	}
	if until := prepared.ExpiresAt; !until.IsZero() && until.Before(row.ExpiresAt) {
		row.ExpiresAt = until.UTC()
	}
	done, dropped, err := caller.keepDraft(ctx, row, sameCustomerMessage, shorten, "Mời nhân viên duyệt hoặc bỏ bản đã soạn trước (kể cả mail), rồi nhắn tiếp để soạn bản này; hoặc rút gọn, gửi ở trang Tin nhắn hay nhờ Hỏi CQA trên app.")
	if err != nil {
		return nil, err
	}
	if done != nil {
		return customerMessageOutcome(*done, now), nil
	}
	answer := customerMessageSummary(row)
	answer["status"] = models.WorkNoticeDraft
	next := "Chưa làm gì. Hệ thống tự hiện bản này và câu hỏi duyệt ngay dưới câu trả lời của bạn (tin gốc quá dài thì hiện đoạn đầu, đoạn cuối và số ký tự, khi gửi vẫn đủ nguyên văn): chỉ viết một câu ngắn, không chép lại tin, không nói là đã gửi, đã hẹn hay đã hủy. Họ đồng ý ở tin nhắn sau thì gọi lại với action=send và draft_id này."
	if len(dropped) > 0 {
		lines := make([]string, len(dropped))
		for i, before := range dropped {
			lines[i] = customerMessageLine(before)
		}
		answer["dropped_not_sent"] = lines
		next += " dropped_not_sent là các bản nháp trước đó, đã bỏ và chưa gửi: nói cho họ biết. Hai tin gửi ngay tới cùng một nơi thì gộp vào một bản, hoặc soạn tin sau khi tin trước đã được duyệt."
	}
	if origin != nil {
		answer["source"] = gin.H{"at": origin.At, "by": origin.By, "length": origin.Length}
	}
	answer["next"] = next
	return answer, nil
}

const (
	// customerMessageStartEnd is how much of a long message shows, in UTF-16
	// units, and customerMessageStartEndLess how much when one answer shows
	// several.
	customerMessageStartEnd     = 1200
	customerMessageStartEndLess = 500
	// customerMessageAdded is always within the start that shows
	// (engine.CustomerMessageLongText).
	customerMessageAdded = 150
	// customerMessageSaid is left in such an answer, when it can be, for what the
	// bot says itself.
	customerMessageSaid = 300
)

// shownCustomerMessage is how much of row's words its read back shows: all of
// them or their start and end, "" when it only points at another one.
func shownCustomerMessage(row models.CustomerEmail) string {
	if row.Kind != models.CustomerChatMessage {
		return ""
	}
	for _, words := range []string{row.Body, engine.CustomerMessageLongText(row.TenantID, row.Body, customerMessageStartEnd), engine.CustomerMessageLongText(row.TenantID, row.Body, customerMessageStartEndLess)} {
		if words != "" && strings.Contains(row.ReadBack, words) {
			return words
		}
	}
	return ""
}

// shortenCustomerMessage shows a message whose words are kept elsewhere when
// the answer has no room for all of it: as the same one that is shown beside
// it, or by its start and end. Others shown by theirs make room for it.
func shortenCustomerMessage(tenantID string, message engine.CustomerMessage) draftShortener {
	return func(row *models.CustomerEmail, room int, beside []models.CustomerEmail) ([]models.CustomerEmail, bool) {
		var words []string
		same := slices.IndexFunc(beside, func(other models.CustomerEmail) bool {
			return other.Body == message.Text && shownCustomerMessage(other) != ""
		})
		if same >= 0 {
			words = []string{engine.CustomerMessageSameText(tenantID, beside[same].CustomerName, message.Text)}
		} else if customerMessageLong {
			words = []string{engine.CustomerMessageLongText(tenantID, message.Text, customerMessageStartEnd), engine.CustomerMessageLongText(tenantID, message.Text, customerMessageStartEndLess)}
		}
		fits := func() bool {
			for _, text := range words {
				shown := message
				shown.Text = text
				readBack := engine.CustomerMessageReadBack(tenantID, shown)
				if text == "" || personalZaloUTF16Len(readBack) > room {
					continue
				}
				row.ReadBack = readBack
				// It is not shown once the one it points at no longer is.
				if same >= 0 && beside[same].ExpiresAt.Before(row.ExpiresAt) {
					row.ExpiresAt = beside[same].ExpiresAt
				}
				return true
			}
			return false
		}
		if fits() {
			return nil, true
		}
		if !customerMessageLong {
			return nil, false
		}
		var shorter []models.CustomerEmail
		for _, other := range beside {
			was, less := shownCustomerMessage(other), engine.CustomerMessageLongText(tenantID, other.Body, customerMessageStartEndLess)
			// What shows whole may be the agent's own words, unless this one
			// has the same from where they are kept.
			if other.ShownAt != nil || was == "" || less == "" || was == other.Body && other.Body != message.Text || personalZaloUTF16Len(less) >= personalZaloUTF16Len(was) {
				continue
			}
			other.ReadBack = strings.Replace(other.ReadBack, was, less, 1)
			room += personalZaloUTF16Len(was) - personalZaloUTF16Len(less)
			shorter = append(shorter, other)
		}
		return shorter, fits()
	}
}

// pointingAt finds the drafts not shown yet whose words show under before,
// which is taken away: nobody would read what they say.
func (c internalNoticeCaller) pointingAt(tx *gorm.DB, before models.CustomerEmail) ([]models.CustomerEmail, error) {
	if before.ShownAt != nil || shownCustomerMessage(before) == "" {
		return nil, nil
	}
	var rows []models.CustomerEmail
	err := c.drafts(tx).Where("kind = ? AND status = ? AND shown_at IS NULL AND id <> ?", before.Kind, models.WorkNoticeDraft, before.ID).Order("created_at, id").Find(&rows).Error
	words := engine.CustomerMessageSameText(before.TenantID, before.CustomerName, before.Body)
	return slices.DeleteFunc(rows, func(row models.CustomerEmail) bool {
		return row.Body != before.Body || !strings.Contains(row.ReadBack, words) || shownCustomerMessage(row) != ""
	}), err
}

// A receipt or approval may have arrived since pointingAt read this draft.
func dropUnshownDependentDraft(rows *gorm.DB, id string) (bool, error) {
	gone := rows.Where("id = ? AND status = ? AND shown_at IS NULL", id, models.WorkNoticeDraft).Delete(&models.CustomerEmail{})
	return gone.RowsAffected == 1, gone.Error
}

// sameCustomerMessage reports whether two drafts are one wish, as two cards of
// the in-app chat are (appChatTools.supersede): on the same thing, for the same
// time and in place of the same message.
func sameCustomerMessage(a, b models.CustomerEmail) bool {
	one, _, _ := readAppPageStored(json.RawMessage(a.Args))
	two, _, _ := readAppPageStored(json.RawMessage(b.Args))
	if one.Action != two.Action || one.ID != two.ID {
		return false
	}
	return one.Fields["send_at"] == two.Fields["send_at"] && one.Fields["replaces"] == two.Fields["replaces"]
}

// customerMessageOf reads off a card what the person agrees to.
func customerMessageOf(draft appChatDraft, old scheduledMessage) engine.CustomerMessage {
	of := func(key string) string {
		at := slices.IndexFunc(draft.Card.Fields, func(field appChatField) bool { return field.Key == key })
		if at < 0 {
			return ""
		}
		return draft.Card.Fields[at].Value
	}
	from := func(channel, account string) string {
		channel = cmp.Or(engine.UntrustedText(channel), "kênh của hội thoại")
		if whose := customerMessageAccounts[account]; whose != "" {
			channel += " (" + whose + ")"
		}
		return channel
	}
	if draft.Card.Action == "message_cancel" {
		return engine.CustomerMessage{Cancels: true, To: cmp.Or(engine.UntrustedText(old.CustomerName), "khách"), From: from(old.ChannelName, ""), At: old.When, Text: old.Text}
	}
	m := engine.CustomerMessage{To: cmp.Or(draft.Card.Subject, "khách"), From: from(of("channel"), of("account")), At: of("send_at"), Text: of("text"),
		Others: of("also_scheduled"), MayBeRefused: of("schedule_note") == "window"}
	if m.At == "now" {
		m.At = customerMessageNow
	}
	if old.ID != "" {
		m.Replaces = old.Title
	}
	return m
}

const customerMessageNow = "ngay khi anh/chị đồng ý"

// customerMessageAccounts name whose Zalo a message goes out from.
var customerMessageAccounts = map[string]string{inbox.AccountCompany: "Zalo công ty", inbox.AccountMine: "Zalo riêng của anh/chị"}

func customerMessageWhat(m engine.CustomerMessage) string {
	switch {
	case m.Cancels:
		return "hủy tin hẹn lúc " + m.At
	case m.At == customerMessageNow:
		return "gửi ngay khi đồng ý"
	}
	return "hẹn gửi lúc " + m.At
}

func customerMessageLine(row models.CustomerEmail) string {
	return engine.UntrustedText(row.CustomerName) + ", " + row.Subject + ": " + dongNghiepShort(engine.UntrustedText(row.Body), 120)
}

// sendDraftedCustomerMessage presses the button for the draft the person agreed
// to in a later message.
func sendDraftedCustomerMessage(ctx context.Context, caller customerMessageCaller, id string) (gin.H, error) {
	now := dongNghiepClock().UTC().Truncate(time.Millisecond)
	found, err := caller.agreed(caller.messages(db.DB.WithContext(ctx)), id, now)
	switch {
	case err != nil:
		return nil, err
	case found.done != nil:
		return customerMessageOutcome(*found.done, now), nil
	case found.row == nil:
		return nothingToMessage(found, now), nil
	}
	row := *found.row
	if taken, err := caller.claimDraft(ctx, row.ID, now); err != nil {
		return nil, err
	} else if taken != nil {
		return customerMessageOutcome(*taken, now), nil
	}
	// From here on it is done once or not at all, also when the turn ends.
	run, cancel := context.WithTimeout(context.WithoutCancel(ctx), customerMessageRunTime)
	defer cancel()
	outcome := caller.pages.runAppPageAction(run, caller.person, models.AppChatAction{ID: row.ID, TenantID: row.TenantID, UserID: row.ActorUserID, Tool: agents.ToolAppDo, Arguments: json.RawMessage(row.Args)})
	row = caller.closeDraft(ctx, row, now, outcome, customerMessageWords)
	if outcome.Again {
		return nil, notDone("ứng dụng đang bận. Bản nháp vẫn còn, gọi lại action=send với draft_id này sau ít phút hoặc khi họ nhắn lại.")
	}
	return customerMessageOutcome(row, now), nil
}

// customerMessageRunTime is how long the button may take; a draft still
// "sending" after customerEmailSendingFor lost its process.
const customerMessageRunTime = 30 * time.Second

// discardCustomerMessage drops a draft the person does not want.
func discardCustomerMessage(ctx context.Context, caller customerMessageCaller, id string) (gin.H, error) {
	mine := func() *gorm.DB {
		return caller.messages(db.DB.WithContext(ctx)).Where("id = ? AND status = ?", id, models.WorkNoticeDraft)
	}
	var drafts []models.CustomerEmail
	if err := mine().Find(&drafts).Error; err != nil {
		return nil, err
	}
	gone := mine().Delete(&models.CustomerEmail{})
	if gone.Error != nil {
		return nil, gone.Error
	}
	if gone.RowsAffected == 0 || len(drafts) == 0 {
		return nil, notDone("không có bản nháp %s đang chờ. Gọi action=send không kèm draft_id để xem các bản đang chờ và các tin đã duyệt. Hủy tin đã hẹn thì dùng action=cancel.", id)
	}
	answer := gin.H{"status": "discarded", "draft_id": id, "next": "Đã bỏ bản nháp. Tin đã hẹn từ trước, nếu có, vẫn giữ nguyên."}
	lost, err := caller.pointingAt(db.DB.WithContext(ctx), drafts[0])
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, other := range lost {
		removed, err := dropUnshownDependentDraft(caller.messages(db.DB.WithContext(ctx)), other.ID)
		if err != nil {
			return nil, err
		}
		if removed {
			lines = append(lines, customerMessageLine(other))
		}
	}
	if len(lines) > 0 {
		answer["dropped_not_sent"] = lines
		answer["next"] = "Đã bỏ bản nháp. Các bản trong dropped_not_sent chỉ dẫn lại nội dung của bản này nên cũng bị bỏ theo và chưa gửi: họ còn muốn gửi thì soạn lại ngay."
	}
	return answer, nil
}

// nothingToMessage is the answer when this call names no draft that may be
// carried out, with what the chat did lately.
func nothingToMessage(found agreedDraft, now time.Time) gin.H {
	answer := gin.H{"status": "nothing_sent"}
	next := "Lần gọi này không gửi, không hẹn và không hủy gì."
	switch {
	case len(found.waiting) > 0:
		var waiting []gin.H
		for _, row := range found.waiting {
			waiting = append(waiting, customerMessageSummary(row))
		}
		answer["waiting"] = waiting
		next += " waiting là các bản nháp đang chờ. Nhân viên đã được xem từng bản. Họ vừa đồng ý đúng bản nào thì gọi lại action=send với draft_id của nó. Chưa rõ bản nào thì nêu người nhận và giờ gửi rồi hỏi lại."
	case found.unseen:
		next += " Nhân viên chưa kịp đọc bản đang chờ. Bản nào chưa hiện thì hệ thống hiện ngay dưới câu trả lời này: mời họ đọc rồi đồng ý ở tin nhắn sau, không nói là đã gửi hay đã hẹn."
	case found.expired:
		next += " Bản nháp đã quá hạn 30 phút hoặc đã qua giờ gửi, soạn lại rồi hỏi lại."
	default:
		next += " Không có bản nháp nào đang chờ."
	}
	if len(found.sent) > 0 {
		var sent []gin.H
		for _, row := range found.sent {
			sent = append(sent, customerMessageOutcome(row, now))
		}
		answer["already_confirmed"] = sent
		next += " already_confirmed là các bản họ đã đồng ý trước đó và kết quả từng bản."
	}
	answer["next"] = next
	return answer
}

func customerMessageSummary(row models.CustomerEmail) gin.H {
	return gin.H{"draft_id": row.ID, "to": engine.UntrustedText(row.CustomerName), "from": row.Recipients, "what": row.Subject, "text": row.Body}
}

// customerMessageOutcome is what became of a draft that was agreed to. None
// invites doing the same again.
func customerMessageOutcome(row models.CustomerEmail, now time.Time) gin.H {
	if row.Status == models.WorkNoticeSending && (row.AttemptedAt == nil || now.Sub(*row.AttemptedAt) >= customerEmailSendingFor) {
		row.Status = models.WorkNoticeUnconfirmed
	}
	answer := customerMessageSummary(row)
	answer["status"] = row.Status
	if row.AttemptedAt != nil {
		answer["confirmed_at"] = dongNghiepToolTime(row.AttemptedAt, row.TenantID)
	}
	switch row.Status {
	case models.WorkNoticeSent:
		answer["result"], answer["next"] = row.Reason, "Báo nhân viên đúng như result."
	case models.WorkNoticeFailed:
		answer["reason"], answer["next"] = row.Reason, "Chắc chắn chưa làm. Nói rõ lý do; muốn làm lại thì soạn lại sau khi đã xử lý lý do đó."
	case models.WorkNoticeSending:
		answer["next"] = "Đang thực hiện, chưa có kết quả. Không làm lại."
	default:
		answer["reason"], answer["next"] = row.Reason, "Chưa rõ đã xong hay chưa. Nhờ nhân viên xem hội thoại ở trang Tin nhắn, không tự làm lại."
	}
	return answer
}
