package handlers

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
	"github.com/vietbui/chat-quality-agent/zaloimage"
)

// What an agent reads of a personal Zalo chat before the turn, where the shared
// history is on (intake.HistorySetting): the limits and rules are those of
// chatmemory.History. The gateway sends the newest messages, the start of each;
// what CQA has stored of the chat gives them whole, and the earlier ones.
type personalZaloHistory struct {
	// Lines are for an agent that reads the chat in its prompt: a group, whose
	// people have to be told apart, and an Internbot draft.
	Lines []string
	// Turns are a 1:1 chat as the conversation of a native agent. Nil where
	// what CQA stored of the chat cannot be read: the agent then goes on from
	// its own record of the session, beside Lines.
	Turns []chatmemory.RecentTurn
	// Since is when the oldest line of a 1:1 chat was written.
	Since time.Time
}

// readPersonalZaloHistory is empty where the shared history is off.
func readPersonalZaloHistory(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest, identity personalZaloERPIdentity) personalZaloHistory {
	var history personalZaloHistory
	if !req.sharedHistory {
		return history
	}
	group := req.ThreadType == personalZaloThreadGroup
	window, messages := internbotRecentWindow, req.RecentMessages
	span, known := chatmemory.Span{}, false
	if !group {
		turn, err := personalZaloMemoryTurn(ctx, channel, req, identity, models.ChatSessionSourcePersonalZalo)
		if err == nil {
			span, known = chatmemory.PersonalHistorySpan(ctx, turn, req.SentAt.Add(-chatmemory.HistoryWindow))
		}
		if known {
			window = chatmemory.HistoryWindow
		}
	}
	stored, taken, complete := storedPersonalZaloMessages(ctx, req, known, req.SentAt.Add(-window))
	sent := personalzaloalerts.SaidByCQA(ctx, req.zaloChat())
	said := func(text string) bool { return strings.TrimSpace(text) == zaloDebtSummary || sent(text) }
	var merged []personalZaloRecentMessage
	for _, message := range messages {
		if taken[message.MessageID] {
			continue
		}
		if whole, ok := stored[message.MessageID]; ok {
			if whole.Text != "" && whole.fromText {
				message.Text = whole.Text
			}
			delete(stored, message.MessageID)
		}
		merged = append(merged, message)
	}
	for _, message := range stored {
		if known && message.Text != "" {
			merged = append(merged, message.personalZaloRecentMessage)
		}
	}
	if known {
		merged = slices.DeleteFunc(merged, func(m personalZaloRecentMessage) bool { return !span.Has(m.SentAt) })
	}
	slices.SortStableFunc(merged, func(a, b personalZaloRecentMessage) int { return a.SentAt.Compare(b.SentAt) })

	lines := personalZaloChatLines(ctx, channel, req, merged, req.SentAt.Add(-window), chatmemory.HistoryText, said)
	// What the person wrote after the turn is a turn of its own. Turns have no
	// times to show that it came later.
	turnEnd := req.SentAt
	for _, message := range req.InternbotTurnMessages {
		if message.SentAt.After(turnEnd) {
			turnEnd = message.SentAt
		}
	}
	shown, turns := make([]chatmemory.Line, 0, len(lines)), make([]chatmemory.Line, 0, len(lines))
	for _, line := range lines {
		shown = append(shown, chatmemory.Line{Text: line.String(), At: line.At})
		if line.FromAccount || !line.At.After(turnEnd) {
			turns = append(turns, chatmemory.Line{Speaker: line.Speaker, Text: line.Said, At: line.At})
		}
	}
	whole, since := chatmemory.History(shown)
	history.Lines = make([]string, 0, len(whole))
	for _, line := range whole {
		history.Lines = append(history.Lines, line.Text)
	}
	if known && complete {
		history.Since = since
		if history.Turns, _ = chatmemory.History(turns); history.Turns == nil {
			history.Turns = []chatmemory.RecentTurn{}
		}
	}
	return history
}

// personalZaloStoredMessage is a message as CQA keeps it. fromText: its words
// are a person's, not a label for a photo or a file.
type personalZaloStoredMessage struct {
	personalZaloRecentMessage
	fromText bool
}

// storedPersonalZaloMessages reads this chat's messages by ID: those the
// gateway sent and, when all is set, the others since then. taken are the ones
// that were taken back. ok is false when they cannot be read.
func storedPersonalZaloMessages(ctx context.Context, req personalZaloChatbotRequest, all bool, since time.Time) (stored map[string]personalZaloStoredMessage, taken map[string]bool, ok bool) {
	stored, taken = map[string]personalZaloStoredMessage{}, map[string]bool{}
	if db.DB == nil {
		return stored, taken, false
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	recall := "recall:" + req.ThreadID + ":" // as the gateway names it
	chat := composeImportConversationID(req.ThreadType, req.ThreadID)
	query := db.DB.WithContext(ctx).Model(&models.Message{}).
		Select("messages.external_message_id, messages.sender_type, messages.sender_name, messages.sender_external_id, messages.content, messages.content_type, messages.raw_data, messages.sent_at").
		Joins("JOIN conversations ON conversations.id = messages.conversation_id").
		Where("messages.tenant_id = ? AND conversations.tenant_id = ? AND conversations.channel_id = ?", req.TenantID, req.TenantID, req.ChannelID).
		Where("conversations.external_conversation_id = ? AND BINARY conversations.external_conversation_id = ?", chat, chat)
	var ids []string
	for _, message := range req.RecentMessages {
		ids = append(ids, message.MessageID, recall+message.MessageID)
	}
	if all {
		query = query.Where("messages.sent_at BETWEEN ? AND ?", since, req.SentAt.Add(time.Minute))
	} else if len(ids) == 0 {
		return stored, taken, true
	} else {
		query = query.Where("messages.external_message_id IN ?", ids)
	}
	var rows []models.Message
	if err := query.Order("messages.sent_at DESC, messages.created_at DESC").Limit(6 * chatmemory.HistoryMessages).Find(&rows).Error; err != nil {
		log.Printf("[personal-zalo] channel %s: read the stored messages of a chat: %v", req.ChannelID, err)
		return stored, taken, false
	}
	for _, row := range rows {
		if id, ok := strings.CutPrefix(row.ExternalMessageID, recall); ok {
			taken[id] = true
			continue
		}
		if personalZaloQuoteDeleted(row) {
			taken[row.ExternalMessageID] = true
			continue
		}
		text, fromText := personalZaloStoredText(row)
		stored[row.ExternalMessageID] = personalZaloStoredMessage{fromText: fromText, personalZaloRecentMessage: personalZaloRecentMessage{
			MessageID: row.ExternalMessageID, SenderID: db.MessageSender(row), SenderName: row.SenderName,
			FromAccount: row.SenderType == "agent", Text: text, SentAt: row.SentAt,
		}}
	}
	for id := range taken {
		delete(stored, id)
	}
	return stored, taken, true
}

// personalZaloMediaLabels name what has no words, as the gateway does.
var personalZaloMediaLabels = map[string]string{
	"image": personalZaloImageLabel, "sticker": "[sticker]", "video": "[video]", "voice": "[tin nhắn thoại]",
	"gif": "[ảnh động]", "file": "[tệp]", "location": "[vị trí]", "contact_card": "[danh thiếp]",
}

const botMediaGap = 30 * time.Second

// personalZaloMediaOnly reports whether text only names what was sent.
func personalZaloMediaOnly(text string) bool {
	for _, label := range personalZaloMediaLabels {
		if text == label {
			return true
		}
	}
	return false
}

// personalZaloStoredText is a stored message as a line of a chat.
func personalZaloStoredText(row models.Message) (text string, fromText bool) {
	if label := personalZaloMediaLabels[row.ContentType]; label != "" {
		if row.ContentType == "image" {
			if caption := strings.TrimSpace(zaloimage.Caption(row.Content)); caption != "" && !strings.HasPrefix(caption, "{") {
				return caption, true
			}
		}
		return label, false
	}
	return strings.TrimSpace(zaloMessageWords(row)), true
}

// personalZaloChatLine is one message of a chat, before the turn.
type personalZaloChatLine struct {
	At time.Time
	// Speaker is who wrote it, as in chatmemory.RecentTurn, and Name their
	// name on Zalo.
	Speaker, Name string
	// FromAccount: the bot or staff wrote it, on the channel's account.
	FromAccount bool
	// Said is the message, after the one it answers.
	Said string
}

func (l personalZaloChatLine) who() string { return strings.TrimSpace(l.Speaker + " " + l.Name) }

// String is the line as a prompt shows it. What a person wrote on a new line
// stays under theirs: it must not read as somebody else's.
func (l personalZaloChatLine) String() string {
	return fmt.Sprintf("%s %s: %s", l.At.In(personalZaloChatZone).Format("15:04"), l.who(), strings.ReplaceAll(l.Said, "\n", "\n      "))
}

var personalZaloChatZone = time.FixedZone("ICT", 7*60*60)

// personalZaloChatLines reads messages, oldest first, as lines of the chat since
// then, without those of the turn. fit cuts one message to size; said tells the
// bot's own words from what a person typed on the same account.
func personalZaloChatLines(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest, messages []personalZaloRecentMessage,
	since time.Time, fit func(string) string, said func(string) bool) []personalZaloChatLine {
	through := req.SentAt.Add(time.Minute)
	if len(req.InternbotTurnMessages) > 0 {
		through = req.SentAt.Add(8 * time.Minute)
		if future := time.Now().Add(30 * time.Second); through.After(future) {
			through = future
		}
	}
	staff := map[string]bool{}
	turnMessages := make(map[string]struct{}, len(req.InternbotTurnMessages))
	for _, message := range req.InternbotTurnMessages {
		turnMessages[message.MessageID] = struct{}{}
	}
	// Photos show what an earlier turn, or this one, read from them.
	imageReads := req.RecentImageReads
	if imageReads == nil {
		imageReads = cachedPersonalZaloImageReads(ctx, req, personalZaloRecentImageMessages(req))
	}
	lines := make([]personalZaloChatLine, 0, len(messages))
	var botSaidAt time.Time
	shown := make(map[string]string, len(messages))
	for _, m := range messages {
		_, inCurrentTurn := turnMessages[m.MessageID]
		if m.MessageID == req.MessageID || inCurrentTurn || m.SentAt.Before(since) || m.SentAt.After(through) {
			continue
		}
		text := personalZaloRecentLineText(fit(redactPersonalZaloInternbotSecrets(m.Text)), imageReads[m.MessageID])
		if text == "" {
			continue
		}
		line := personalZaloChatLine{At: m.SentAt, Name: strings.Join(strings.Fields(redactPersonalZaloInternbotSecrets(m.SenderName)), " "), Said: text}
		switch {
		case m.FromAccount || (m.SenderID != "" && m.SenderID == req.AccountExternalID):
			line.Speaker, line.FromAccount = "Nhân viên", true
			// A picture or a file has no words to know the bot by: one that comes
			// right after what the bot said is a part of its answer.
			switch {
			case said == nil:
			case said(m.Text):
				line.Speaker, line.Name, botSaidAt = "Bot", "", m.SentAt
			case personalZaloMediaOnly(m.Text) && m.SentAt.Sub(botSaidAt) < botMediaGap:
				line.Speaker, line.Name = "Bot", ""
			}
		case req.ThreadType == personalZaloThreadGroup && m.SenderID != "":
			isStaff, seen := staff[m.SenderID]
			if !seen {
				isStaff, _ = isInternbotGroupStaff(ctx, channel, m.SenderID)
				staff[m.SenderID] = isStaff
			}
			line.Speaker = "Khách"
			if isStaff {
				line.Speaker = "Nhân viên"
			}
		default:
			line.Speaker = chatmemory.SenderLabel(req.staffSender)
		}
		// A Zalo reply names the message it answers, so the agent can follow
		// who replied to what (a photo, a staff question) between people.
		if parent, ok := shown[m.ReplyTo]; ok && m.ReplyTo != "" {
			line.Said = "(trả lời tin " + parent + ") " + line.Said
		}
		if line.FromAccount && line.Speaker != "Bot" {
			botSaidAt = time.Time{} // staff took over
		}
		shown[m.MessageID] = m.SentAt.In(personalZaloChatZone).Format("15:04") + " của " + line.who()
		lines = append(lines, line)
	}
	return lines
}

// rememberPersonalZaloSaid keeps that the app itself sends text to a chat of the
// channel's account, so that no agent reads it as what staff typed there.
func rememberPersonalZaloSaid(ctx context.Context, channel models.Channel, threadType, threadID, text string) {
	personalzaloalerts.RememberSaid(ctx, personalzaloalerts.Chat{TenantID: channel.TenantID, ChannelID: channel.ID,
		AccountExternalID: channel.ExternalID, ThreadType: threadType, ThreadID: threadID}, text)
}

func (req personalZaloChatbotRequest) zaloChat() personalzaloalerts.Chat {
	return personalzaloalerts.Chat{TenantID: req.TenantID, ChannelID: req.ChannelID, AccountExternalID: req.AccountExternalID, ThreadType: req.ThreadType, ThreadID: req.ThreadID}
}
