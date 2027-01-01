package handlers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/inbox"
)

// A message to a customer from the in-app chat goes out when the member
// confirms its card, or at the time they named. Both are the Messages page's
// own: the card presses its routes, and package inbox sends.

// loadAppPageMessage adds to a conversation whose Zalo it is on, and what is
// scheduled to go out there, by anyone. What takes the place of a scheduled
// message keeps, of its words and its time, what the member did not change: the
// model has read them shortened, so it does not write them again. Nor does it
// those of a message of the chat that the member wants sent on
// (message_source.go): the card keeps the text itself from here on.
func loadAppPageMessage(ctx context.Context, call appPageCall) error {
	if id := call.text("source_id"); id != "" {
		original, why, err := appChatSourceText(ctx, call.Person, call.ChatID, id)
		if err != nil {
			return err
		}
		if why == "" {
			original, why = withOriginal(call.text("text"), original)
		}
		if why != "" {
			return appChatRefusal{"not_possible", "Chưa soạn tin: " + why}
		}
		call.In["text"] = original
		delete(call.In, "source_id")
	}
	if old, ok := call.Refs[call.text("replaces")]; ok {
		if !call.has("text") {
			call.In["text"] = old.text("text")
		}
		if at, err := time.Parse(time.RFC3339, old.text("send_at")); err == nil && !call.has("send_at") && call.In["send_now"] != true {
			call.In["send_at"] = at.UTC().Format(time.RFC3339)
		}
	}
	if err := loadAppPageAccount(ctx, call); err != nil || inboxSender == nil {
		return err
	}
	rows, err := inboxSender.Scheduled(ctx, call.Person.tenantID, "", call.ID)
	if err != nil {
		return err
	}
	zone, scheduled := tenantLocation(call.Person.tenantID), make([]any, len(rows))
	for i, row := range rows {
		scheduled[i] = map[string]any{"id": row.ID, "text": row.Text, "by": row.SenderName, "at": row.SendAt.UTC().Format(time.RFC3339), "when": row.SendAt.In(zone).Format(inboxWhen)}
	}
	call.Row["scheduled"] = scheduled
	return nil
}

// sendAt is when the member asked for it to be sent; zero for at once.
func (c appPageCall) sendAt() time.Time {
	at, _ := time.Parse(time.RFC3339, c.text("send_at"))
	return at
}

// fitsAppPageMessage is asked for the card and once more when it is confirmed:
// one confirmed after its time does not send at once instead.
func fitsAppPageMessage(call appPageCall) string {
	if why := inboxAccountRefusals[call.Row.text("cannot_send")]; why != "" {
		return why
	}
	if old := call.text("replaces"); old != "" && !slices.ContainsFunc(call.Row.rows("scheduled"), func(row appPageRow) bool { return row.text("id") == old }) {
		return "Tin hẹn cần thay nằm ở hội thoại khác. id của message_send phải là conversation_id của tin hẹn đó."
	}
	at := call.sendAt()
	most, _ := call.Row["max_text"].(int)
	switch size := utf8.RuneCountInString(call.text("text")); {
	case most > 0 && size > most:
		return fmt.Sprintf("Tin dài %d ký tự, hội thoại này chỉ nhận tối đa %d ký tự mỗi tin nên chưa gửi và cũng chưa hẹn. Hỏi họ muốn rút gọn hay chia thành nhiều tin.", size, most)
	case size == 0:
		return "Thiếu trường text: đúng nguyên văn khách sẽ đọc, hoặc source_id khi gửi tiếp một tin đã có trong cuộc chat."
	case call.In["send_now"] == true && !at.IsZero():
		return "Chỉ chọn một: send_at là hẹn giờ, send_now là gửi ngay."
	case at.IsZero():
		return ""
	}
	when := at.In(tenantLocation(call.Person.tenantID)).Format(inboxWhen)
	switch {
	case !at.After(call.Now):
		return "Giờ gửi " + when + " đã qua nên chưa gửi và cũng chưa hẹn tin này. Chọn giờ khác rồi soạn lại."
	case at.After(call.Now.Add(inbox.MaxAhead)):
		return fmt.Sprintf("Chỉ hẹn gửi được trong %d ngày tới, %s xa hơn mức đó. Chọn ngày gần hơn.", int(inbox.MaxAhead/(24*time.Hour)), when)
	}
	for _, row := range call.Row.rows("scheduled") {
		if row.text("id") != call.text("replaces") && row.text("at") == call.text("send_at") && row.text("text") == call.text("text") {
			return "Đúng tin này đã được hẹn gửi lúc " + when + " trong hội thoại này rồi."
		}
	}
	return ""
}

func showAppPageMessage(_ context.Context, call appPageCall, card *appChatCard) {
	at := call.sendAt()
	card.Fields = slices.DeleteFunc(card.Fields, func(field appChatField) bool { return field.Key == "send_now" }) // said by the time
	if at.IsZero() {                                                                                               // where the time would be: first, and never left unsaid
		card.Fields = slices.Insert(card.Fields, 0, appChatField{Key: "send_at", Value: "now", Coded: true})
	} else {
		card.Title = "message_schedule"
	}
	card.add("channel", call.Row.text("channel_name"))
	card.code("account", call.Row.text("account"))
	var others []string
	for _, row := range call.Row.rows("scheduled") {
		if row.text("id") != call.text("replaces") {
			others = append(others, fmt.Sprintf("%s (%s): %s", row.text("when"), row.text("by"), dongNghiepShort(strings.Join(strings.Fields(row.text("text")), " "), 160)))
		}
	}
	card.add("also_scheduled", strings.Join(others, "\n"))
	if !at.IsZero() {
		// Only a personal Zalo may write to a customer who has long been silent.
		card.code("schedule_note", map[bool]string{true: "kept", false: "window"}[call.Row.text("channel_type") == "personal_zalo_import"])
	}
}

func appPageMessageBody(call appPageCall) (any, error) {
	body := gin.H{"text": call.In["text"]}
	if at := call.sendAt(); !at.IsZero() {
		body["send_at"] = at
		body["thread_id"] = call.ChatID // is told there when it does not go out
	}
	if old := call.text("replaces"); old != "" {
		body["replaces"] = old
	}
	return body, nil
}

// appMessageUnsentHere: tellScheduledMessage writes in the chat it was scheduled
// in; customerMessageWords says where else.
const appMessageUnsentHere = "Không gửi được thì ứng dụng báo lại ở đây."

func appPageMessageDone(answer appPageRow) string {
	rows := answer.rows("outgoing")
	if len(rows) > 0 {
		if at, err := time.Parse(time.RFC3339, rows[0].text("send_at")); err == nil {
			return "Đã hẹn gửi lúc " + at.Format(inboxWhen) + ". Đổi giờ hoặc hủy trước giờ đó: nhắn ở đây, hoặc bấm Hủy ở hội thoại trên trang Tin nhắn. " + appMessageUnsentHere
		}
	}
	return "Đã đưa vào hàng gửi, tin đi trong ít giây. Trạng thái gửi hiện ở hội thoại trên trang Tin nhắn."
}

// gone words what became of what the action is about, when it is not there any
// more.
func (a appPageAction) gone(call appPageCall) string {
	if a.Gone == nil {
		return appPageChanged
	}
	return cmp.Or(a.Gone(call), appPageChanged)
}

const appPageMessageGone = "Tin hẹn này không còn chờ gửi: đã gửi, đang gửi hoặc đã được hủy trước đó, nên không đổi hay hủy được nữa. Mở hội thoại ở trang Tin nhắn để xem."

// appChatMessageTitle is a message_send in the history the model reads.
func appChatMessageTitle(card appChatCard) string {
	of := func(key string) string {
		at := slices.IndexFunc(card.Fields, func(field appChatField) bool { return field.Key == key })
		if at < 0 {
			return ""
		}
		return card.Fields[at].Value
	}
	when := "hẹn gửi lúc " + of("send_at")
	if of("send_at") == "now" || of("send_at") == "" {
		when = "gửi ngay khi xác nhận"
	}
	// Whole and as it is: "đổi sang 10h" of a card not yet confirmed is a new
	// card with the same words.
	var text strings.Builder
	words := json.NewEncoder(&text)
	words.SetEscapeHTML(false)
	_ = words.Encode(truncateRunes(of("text"), 2000))
	return fmt.Sprintf("message_send: gửi tin cho khách %s, %s, text=%s", appChatShort(card.Subject), when, strings.TrimSpace(text.String()))
}

// scheduledUnsent say why a scheduled message did not go out, where replyCodes
// speak to an agent.
var scheduledUnsent = map[string]string{
	inbox.CodeExpired:          "đã quá giờ hẹn hơn 10 phút (ứng dụng tạm ngừng hoặc kênh đang bận) nên không gửi trễ",
	inbox.CodeNoPermission:     "tài khoản của bạn không còn quyền nhắn bằng Zalo hoặc kênh này",
	inbox.CodeChannelOff:       "kênh đang tắt hoặc không còn gửi được vào hội thoại này",
	inbox.CodeConversationGone: "hội thoại đã bị xóa",
}

// tellScheduledMessage is inbox.Service.Tell: the member is told where they
// scheduled the message, as an agent's work is reported there: in the chat, by
// the bell, and on Telegram when they use the chat there.
func tellScheduledMessage(ctx context.Context, row models.InboxOutgoing, claim func(tx *gorm.DB) (bool, error)) error {
	owner := appchat.Owner{TenantID: row.TenantID, UserID: row.UserID}
	person, err := agentTaskPerson(ctx, row.TenantID, row.UserID)
	if err != nil {
		return err
	}
	report := appchat.Report{Kind: appchat.ReportUnsent}
	customer := ""
	if person.may("messages", "r") && row.Error != inbox.CodeConversationGone {
		var conversation models.Conversation
		if err := db.DB.WithContext(ctx).Select("id", "customer_name").Where("id = ? AND tenant_id = ?", row.ConversationID, row.TenantID).Limit(1).Find(&conversation).Error; err != nil {
			return err
		}
		customer, report.ConversationID = conversation.CustomerName, conversation.ID
	}
	report.Title = "Tin hẹn gửi " + cmp.Or(dongNghiepShort(strings.Join(strings.Fields(customer), " "), 80), "khách") + " lúc " + row.SendAt.In(tenantLocation(row.TenantID)).Format(inboxWhen)
	text := "Tin chưa gửi cho khách: " + cmp.Or(scheduledUnsent[row.Error], replyCodes[row.Error], "kênh báo lỗi") + "."
	if row.Status == inbox.Unknown {
		report.Kind = appchat.ReportUnsure
		text = "Chưa rõ tin đã tới khách hay chưa vì đường gửi bị ngắt giữa chừng. Mở hội thoại xem trước khi gửi lại, để khách không nhận hai lần."
		if row.Error == inbox.CodeConversationGone {
			text = "Chưa rõ tin đã tới khách hay chưa, và hội thoại đã bị xóa khỏi ứng dụng. Xem trong ứng dụng của kênh trước khi gửi lại."
		}
	}
	text += "\n\nNội dung tin:\n\n> " + strings.ReplaceAll(row.Text, "\n", "\n> ")
	chatID, err := appchat.Store{DB: db.DB}.AddNotice(ctx, owner, appchat.Notice{ID: fmt.Sprintf("%s\x00%d", row.ID, row.Attempt), ChatID: row.ThreadID, Claim: claim,
		Moved: func(tx *gorm.DB, chatID string) error { // the others of that chat are told in the same new one
			return tx.Model(&models.InboxOutgoing{}).Where("tenant_id = ? AND user_id = ? AND thread_id = ? AND send_at IS NOT NULL AND told = ?", row.TenantID, row.UserID, row.ThreadID, false).
				UpdateColumn("thread_id", chatID).Error
		}}, report, text)
	switch {
	case errors.Is(err, appchat.ErrBusy):
		return nil // an answer is being written there: it is asked again soon
	case errors.Is(err, appchat.ErrNotFound): // the member left
		_, err = claim(db.DB.WithContext(ctx))
	case err == nil && chatID != "":
		appChatBesideChangedBy(ctx, row.TenantID, chatID)
	}
	return err
}
