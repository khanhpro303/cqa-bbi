package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// "Gửi tin này cho anh Tuấn Anh lúc 16:10", said of a message they quote: the
// agent names that message, and the app sends its words from where they are
// kept. The agent never writes them again: it may have read them shortened.
// Only a message of the chat they ask in can be named, in a staff member's own
// Zalo chat (message_customer) as in the in-app chat and Telegram (message_send).

// messageSource is a message that can be sent on, as the agent reads of it.
type messageSource struct {
	ID      string `json:"source_id"`
	At      string `json:"at"`
	By      string `json:"by"`
	Length  int    `json:"length"`
	Opening string `json:"opening"`
	// Quoted: the person quotes it in what they ask now or asked lately.
	Quoted bool `json:"quoted,omitempty"`
}

const (
	messageSourceRows    = 60
	messageSourcesShown  = 10
	messageSourcesQuoted = 4
	messageSourcesSince  = 48 * time.Hour
	// messageSourceOwn: a message of the turn itself is mostly the request.
	messageSourceOwn = 200
)

const (
	messageSourcesNote = "sources là các tin trong chính cuộc chat này gửi tiếp nguyên văn được, tin người nhắn vừa trích dẫn (quoted) đứng trước, rồi tới tin mới nhất. " +
		"opening chỉ là đoạn đầu để nhận ra tin, không phải nội dung để chép. Chưa chắc họ nói tin nào thì hỏi lại."
	messageSourceGone  = "không thấy tin nào mang source_id này trong cuộc chat này. Xem lại sources rồi thử lại; tin vừa nhắn có thể chưa kịp lưu. Vẫn không có thì mời họ dán nội dung vào tin nhắn."
	messageSourceCut   = "tin trích dẫn này chỉ còn đoạn đầu nên không gửi tiếp nguyên văn được. Mời họ chuyển tiếp hoặc dán lại cả tin."
	messageSourceNoun  = "tin gốc là ảnh, file hay loại tin không có chữ. Ở đây chỉ gửi tiếp được chữ, chưa gửi được file hay ảnh: nói rõ như vậy và mời họ gửi ở trang Tin nhắn."
	messageSourceTaken = "tin gốc đã bị thu hồi hoặc xóa nên không lấy lại nội dung được."
	messageSourceKept  = "tin gốc có số liệu riêng đã được ẩn, hoặc có mã hay mật khẩu, nên bot không gửi tiếp. Mời họ tự gửi ở trang Tin nhắn."
	messageSourceTwice = "text đang chứa lại lời của tin gốc mà source_id đã mang đủ. Gửi đúng nguyên văn thì bỏ trống text. Muốn sửa lời hoặc chỉ gửi một phần thì bỏ source_id và viết đủ nội dung vào text."
	messageSourceFrame = "tin này là bản chờ duyệt do ứng dụng hiện ra, không phải nội dung để gửi. Lấy source_id của tin gốc, hoặc viết đủ nội dung vào text."
	messageSourceAsks  = "mã này là của chính tin đang nhờ gửi, không phải tin cần gửi. Lấy mã của tin gốc được trả lời, hoặc xem sources."
)

func newMessageSource(tenantID, id, by, text string, at time.Time, quoted bool) messageSource {
	return messageSource{ID: id, At: at.In(tenantLocation(tenantID)).Format("15:04 02/01/2006"), By: by, Length: utf8.RuneCountInString(text),
		Opening: dongNghiepShort(engine.UntrustedText(text), 120), Quoted: quoted}
}

// messageSourceSame is how many runes in a row two different messages do not
// share.
const messageSourceSame = 60

// withOriginal is what goes out: the original as it is, after what else the
// person wants to say. why refuses words that are the original's: written again
// they would go twice, and a part or a correction is not "as it is".
func withOriginal(more, original string) (text, why string) {
	more = strings.TrimSpace(more)
	said, whole := strings.Join(strings.Fields(more), " "), strings.Join(strings.Fields(original), " ")
	start, cut := strings.CutSuffix(said, "…")
	switch {
	case said == "", said == whole, cut && strings.HasPrefix(whole, strings.TrimSpace(start)):
		return original, "" // the agent copied it, perhaps only as far as it read
	case sharesWords(said, whole):
		return "", messageSourceTwice
	}
	return more + "\n\n" + original, ""
}

// sharesWords reports whether a holds a stretch of b, or a short b whole.
func sharesWords(a, b string) bool {
	if size := utf8.RuneCountInString(b); size < messageSourceSame {
		return size >= 12 && strings.Contains(a, b)
	}
	runes := []rune(a)
	for at := 0; at+messageSourceSame <= len(runes); at++ {
		if (at == 0 || runes[at-1] == ' ') && strings.Contains(b, string(runes[at:at+messageSourceSame])) {
			return true
		}
	}
	return false
}

// zaloObjectText reads a message that Zalo keeps as an object: one with
// formatting, or a link with the words around it.
func zaloObjectText(content string) (text, link string) {
	var data struct {
		Title string `json:"title"`
		Href  string `json:"href"`
	}
	if json.Unmarshal([]byte(content), &data) != nil {
		return "", ""
	}
	return strings.TrimSpace(data.Title), strings.TrimSpace(data.Href)
}

// zaloDebtSummary is what the gateway keeps in place of a customer's figures.
const zaloDebtSummary = "[Đã gửi số liệu đối soát]"

// zaloSourceText is the text of a stored message, whole, or why it cannot be
// sent on.
func zaloSourceText(row models.Message) (text, why string) {
	if personalZaloQuoteDeleted(row) {
		return "", messageSourceTaken
	}
	return sourceWords(zaloMessageWords(row))
}

// zaloMessageWords are the words of a stored message, whole, "" when it has
// none.
func zaloMessageWords(row models.Message) string {
	switch row.ContentType {
	case "", "text":
		return row.Content
	case "rich":
		text, _ := zaloObjectText(row.Content)
		return text
	case "link":
		title, link := zaloObjectText(row.Content)
		switch {
		case title == "" && link == "" && !strings.HasPrefix(strings.TrimSpace(row.Content), "{"):
			return row.Content
		case strings.Contains(title, link):
			return title
		}
		return title + "\n" + link
	}
	return ""
}

// sourceWords is text to be sent on, unless something in it was hidden or has
// to be.
func sourceWords(text string) (_, why string) {
	text = strings.TrimSpace(text)
	switch {
	case text == "":
		return "", messageSourceNoun
	case text == zaloDebtSummary, redactPersonalZaloPairingCodes(engine.RedactPersonalZaloSecrets(text)) != text,
		strings.Contains(text, engine.PersonalZaloSecretHidden), strings.Contains(text, personalZaloPairingHidden):
		return "", messageSourceKept
	}
	return text, ""
}

// ownChat finds the messages of this person's own chat with the bot, and no
// other.
func (c internalNoticeCaller) ownChat(ctx context.Context) *gorm.DB {
	channel, chat := c.scope.channel, c.sender
	if channel.ChannelType == "personal_zalo_import" {
		chat = composeImportConversationID(personalZaloThreadUser, c.sender)
	}
	return db.DB.WithContext(ctx).Model(&models.Message{}).
		Select("messages.external_message_id, messages.sender_type, messages.content, messages.content_type, messages.raw_data, messages.sent_at").
		Joins("JOIN conversations ON conversations.id = messages.conversation_id").
		Where("messages.tenant_id = ? AND conversations.tenant_id = ? AND conversations.channel_id = ?", channel.TenantID, channel.TenantID, channel.ID).
		Where("conversations.external_conversation_id = ? AND BINARY conversations.external_conversation_id = ?", chat, chat)
}

// ownMessages reads messages of this chat by their Zalo IDs. One that was taken
// back is there as such.
func (c internalNoticeCaller) ownMessages(ctx context.Context, ids []string) (map[string]models.Message, error) {
	found := map[string]models.Message{}
	if len(ids) == 0 {
		return found, nil
	}
	recall := "recall:" + c.sender + ":" // as the gateway names it
	wanted := slices.Clone(ids)
	for _, id := range ids {
		wanted = append(wanted, recall+id)
	}
	var rows []models.Message
	if err := c.ownChat(ctx).Where("messages.external_message_id IN ?", wanted).Order("messages.sent_at, messages.created_at").Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		if !strings.HasPrefix(row.ExternalMessageID, recall) {
			found[row.ExternalMessageID] = row
		}
	}
	for _, row := range rows {
		if id, ok := strings.CutPrefix(row.ExternalMessageID, recall); ok {
			taken := found[id]
			taken.ExternalMessageID, taken.ContentType = id, "recall"
			found[id] = taken
		}
	}
	return found, nil
}

// asks reports whether a message is one of this turn and short: then it is the
// request, not what is to be sent, unless another one quotes it.
func (c internalNoticeCaller) asks(row models.Message) bool {
	return row.SentAt.UnixMilli() >= c.turnAt && utf8.RuneCountInString(row.Content) < messageSourceOwn
}

// quotedNow reports whether a message of this turn quotes the one named id.
func (c internalNoticeCaller) quotedNow(ctx context.Context, id string) (bool, error) {
	var rows []models.Message
	err := c.ownChat(ctx).Where("messages.sent_at >= ?", time.UnixMilli(c.turnAt).UTC().Add(-time.Second)).Order("messages.sent_at DESC").Limit(messageSourceRows).Find(&rows).Error
	return slices.ContainsFunc(rows, func(row models.Message) bool {
		return row.SenderType == "customer" && engine.ZaloReplyFromRaw(row.RawData) == id
	}), err
}

// messageSourceText is the message of this chat the agent names, whole.
func (c internalNoticeCaller) messageSourceText(ctx context.Context, id string) (string, messageSource, error) {
	var source messageSource
	rows, err := c.ownMessages(ctx, []string{id})
	if err != nil {
		return "", source, err
	}
	row, ok := rows[id]
	if !ok {
		return "", source, notDone(messageSourceGone)
	}
	shown, err := c.shownDrafts(ctx)
	if err != nil {
		return "", source, err
	}
	text, why := shown.sourceText(row)
	if why == "" && c.asks(row) {
		if quoted, err := c.quotedNow(ctx, id); err != nil {
			return "", source, err
		} else if !quoted {
			why = messageSourceAsks
		}
	}
	if why != "" {
		return "", source, notDone("%s", why)
	}
	return text, c.messageSource(row, text, false), nil
}

func (c internalNoticeCaller) messageSource(row models.Message, text string, quoted bool) messageSource {
	by := "bot"
	if row.SenderType == "customer" {
		by = "nhân viên đang nhắn"
	}
	return newMessageSource(c.scope.channel.TenantID, row.ExternalMessageID, by, text, row.SentAt, quoted)
}

// shownDrafts are the drafts shown in this chat lately: a message of the bot
// that shows one is not what anybody else should read.
type shownDrafts struct {
	rows  []models.CustomerEmail
	heads []string // how the app opens one
}

func (c internalNoticeCaller) shownDrafts(ctx context.Context) (shownDrafts, error) {
	shown := shownDrafts{heads: engine.ReadBackHeads(c.scope.channel.TenantID)}
	err := c.drafts(db.DB.WithContext(ctx)).Select("kind", "body", "read_back").Where("created_at >= ?", dongNghiepClock().UTC().Add(-messageSourcesSince)).
		Order("created_at DESC, id").Limit(50).Find(&shown.rows).Error
	return shown, err
}

// sourceText is zaloSourceText, but for a message that shows one draft of a
// message: "gửi tin này" said of it means what the draft sends.
func (s shownDrafts) sourceText(row models.Message) (text, why string) {
	if text, why = zaloSourceText(row); why != "" || !slices.ContainsFunc(s.heads, func(head string) bool { return strings.Contains(text, head) }) {
		return text, why
	}
	flat := func(text string) string { return strings.Join(strings.Fields(text), " ") }
	whole, body := flat(text), ""
	for _, draft := range s.rows {
		if draft.ReadBack == "" || !strings.Contains(whole, flat(draft.ReadBack)) {
			continue
		}
		if draft.Kind != models.CustomerChatMessage || body != "" && body != draft.Body {
			return "", messageSourceFrame
		}
		body = draft.Body
	}
	if body == "" {
		return "", messageSourceFrame
	}
	return sourceWords(body)
}

// messageSources lists what can be sent on from this chat. What they quoted
// lately comes first: their next message ("rồi, gửi đi em") no longer says it,
// and a new session has not read it.
func (c internalNoticeCaller) messageSources(ctx context.Context) ([]messageSource, error) {
	var recent []models.Message
	if err := c.ownChat(ctx).Where("messages.sent_at >= ?", dongNghiepClock().UTC().Add(-messageSourcesSince)).
		Order("messages.sent_at DESC, messages.created_at DESC").Limit(messageSourceRows).Find(&recent).Error; err != nil {
		return nil, err
	}
	var quoted, ids []string
	for _, row := range recent {
		if id := engine.ZaloReplyFromRaw(row.RawData); row.SenderType == "customer" && id != "" && len(quoted) < messageSourcesQuoted && !slices.Contains(quoted, id) {
			quoted = append(quoted, id)
		}
	}
	ids = slices.Clone(quoted)
	for _, row := range recent {
		if !c.asks(row) && !strings.HasPrefix(row.ExternalMessageID, "recall:") && !slices.Contains(ids, row.ExternalMessageID) {
			ids = append(ids, row.ExternalMessageID)
		}
	}
	rows, err := c.ownMessages(ctx, ids)
	if err != nil {
		return nil, err
	}
	shown, err := c.shownDrafts(ctx)
	if err != nil {
		return nil, err
	}
	var sources []messageSource
	for i, id := range ids {
		row, ok := rows[id]
		text, why := shown.sourceText(row)
		if !ok || why != "" {
			continue
		}
		sources = append(sources, c.messageSource(row, text, i < len(quoted)))
		if len(sources) == messageSourcesShown {
			break
		}
	}
	return sources, nil
}

// appChatAnchor is the customer's message the chat was opened on, while the
// member may read it.
func appChatAnchor(ctx context.Context, person workspacePerson, chatID string) (anchor models.Message, ok bool, err error) {
	if !person.may(models.PermMessages, "r") {
		return anchor, false, nil
	}
	conn := db.DB.WithContext(ctx)
	var chat models.AppChat
	err = conn.Where("id = ? AND tenant_id = ? AND user_id = ? AND conversation_id <> '' AND anchor_message_id <> ''", chatID, person.tenantID, person.userID).Limit(1).Find(&chat).Error
	if err != nil || chat.ID == "" {
		return anchor, false, err
	}
	err = conn.Where("id = ? AND tenant_id = ? AND conversation_id = ?", chat.AnchorMessageID, person.tenantID, chat.ConversationID).Limit(1).Find(&anchor).Error
	if err != nil || anchor.ID == "" {
		return anchor, false, err
	}
	// Personal Zalo keeps the taking back as a message of its own.
	var taken int64
	err = conn.Model(&models.Message{}).Where("conversation_id = ? AND external_message_id LIKE 'recall:%' AND RIGHT(external_message_id, ?) = ?",
		chat.ConversationID, utf8.RuneCountInString(anchor.ExternalMessageID)+1, ":"+anchor.ExternalMessageID).Count(&taken).Error
	if taken > 0 {
		anchor.ContentType = "recall"
	}
	return anchor, true, err
}

// appChatSourceText is the message of the in-app chat the model names: an
// answer, a question, or with ":n" the nth message quoted in a question.
func appChatSourceText(ctx context.Context, person workspacePerson, chatID, id string) (text, why string, err error) {
	messageID, nth, inside := strings.Cut(id, ":")
	message, err := appchat.Store{DB: db.DB}.Message(ctx, appChatOwner(person), messageID)
	if errors.Is(err, appchat.ErrNotFound) || err == nil && message.ChatID != chatID {
		anchor, ok, err := appChatAnchor(ctx, person, chatID)
		if err != nil || !ok || anchor.ID != id {
			return "", messageSourceGone, err
		}
		text, why = zaloSourceText(anchor)
		return text, why, nil
	}
	if err != nil {
		return "", "", err
	}
	if inside {
		blocks := telegramQuotes(message.Text)
		n, _ := strconv.Atoi(nth)
		if message.Role != appchat.RoleUser || n < 1 || n > len(blocks) {
			return "", messageSourceGone, nil
		}
		text, why = blocks[n-1].source()
		return text, why, nil
	}
	if text = appChatOwnWords(message); text == "" {
		return "", messageSourceGone, nil
	}
	text, why = sourceWords(text)
	return text, why, nil
}

// appChatOwnWords are the words of a message as a customer would read them.
func appChatOwnWords(message models.AppChatMessage) string {
	switch {
	case message.Role == appchat.RoleUser:
		return strings.TrimSpace(telegramOwnText(message.Text))
	case message.Status == appchat.Done: // an answer is Markdown, which no chat of a customer shows
		return strings.TrimSpace(channels.ZaloPlainText(message.Text))
	}
	return ""
}

// appChatSources lists what can be sent on from a chat of the app.
func appChatSources(ctx context.Context, person workspacePerson, chatID string) ([]messageSource, error) {
	messages, _, err := appchat.Store{DB: db.DB}.History(ctx, appChatOwner(person), chatID, time.Now().Add(time.Minute))
	if err != nil {
		return nil, err
	}
	var quoted, others []messageSource
	anchor, ok, err := appChatAnchor(ctx, person, chatID)
	if err != nil {
		return nil, err
	}
	if text, why := zaloSourceText(anchor); ok && why == "" {
		quoted = append(quoted, newMessageSource(person.tenantID, anchor.ID, "tin mở luồng này, của "+engine.UntrustedText(anchor.SenderName), text, anchor.SentAt, true))
	}
	now := true // the last question is the one being answered
	for _, message := range slices.Backward(messages) {
		asked := message.Role == appchat.RoleUser
		if asked {
			for i, block := range telegramQuotes(message.Text) {
				if text, why := block.source(); why == "" {
					source := newMessageSource(person.tenantID, message.ID+":"+strconv.Itoa(i+1), engine.UntrustedText(block.from), text, message.CreatedAt, true)
					if now || len(quoted) < messageSourcesQuoted {
						quoted = append(quoted, source)
					}
				}
			}
		}
		by := map[string]string{appchat.RoleUser: "người dùng", appchat.RoleAssistant: "trợ lý", appchat.RoleReport: "agent báo lại"}[message.Role]
		if text, why := sourceWords(appChatOwnWords(message)); why == "" && !(asked && now) {
			others = append(others, newMessageSource(person.tenantID, message.ID, by, text, message.CreatedAt, false))
		}
		now = now && !asked
	}
	all := append(quoted, others...)
	return all[:min(len(all), messageSourcesShown)], nil
}
