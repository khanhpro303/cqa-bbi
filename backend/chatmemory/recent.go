package chatmemory

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// Limits for the recent-turns excerpt handed to the intent classifier. A few
// turns are enough to tell "đúng rồi" answering the bot's question from small
// talk; more only adds cost and latency to every message.
const (
	recentTurnsDefault  = 6
	recentTurnChars     = 400
	recentTurnsMaxChars = 2000
	recentTurnsTimeout  = 2 * time.Second
	// The conversation a model answering the chat reads (ConversationTurns):
	// enough for a product or order thread a few exchanges deep.
	conversationTurns         = 20
	conversationTurnChars     = 1200
	conversationTurnsMaxChars = 10000
	// recentClockSlack widens the sent_at range below the session start:
	// customer rows carry Zalo's clock, bot rows ours.
	recentClockSlack = 5 * time.Minute
)

// RecentTurn is one message of the running session, labelled by speaker.
type RecentTurn struct {
	Speaker string // SenderLabel, "Bot" or "Nhân viên" (staff writing from our side)
	Text    string
}

// SenderLabel is what a transcript calls the person who writes to the bot. Staff
// in their own chat are not called "Nhân viên" alone: that is who answers from
// our side, and a model is given those lines as its own (agents/native).
func SenderLabel(staff bool) string {
	if staff {
		return "Người nhắn (nhân viên)"
	}
	return "Khách"
}

// MediaLine is what a transcript shows for a photo or clip ("Ảnh", "Video")
// that the person who writes to the bot sent: what was read from it, and
// whether staff or a customer sent it.
func MediaLine(kind string, staff bool, description string) string {
	who := "khách"
	if staff {
		who = "nhân viên"
	}
	return "[" + kind + " " + who + " gửi: " + description + "]"
}

// recentRow is the projection RecentTurns reads: no raw webhook payloads.
type recentRow struct {
	ExternalMessageID string
	SenderType        string
	Content           string
	Source            string
	// StaffAsker: staff wrote this in a group, and the excerpt is for them.
	StaffAsker bool
}

// RecentTurns returns the last messages of the session before the message
// being handled now, oldest first. Only messages recorded live under this
// session id are read, so a previous session of the same chat never leaks in.
//
// "Before" is decided by created_at, the server clock at which each row was
// written, not by sent_at: the customer's sent_at is Zalo's clock and the
// bot's is ours, so comparing them could hide the bot question a quick
// "đúng rồi" answers. The current message (stored by RecordInbound before
// classification) is the cursor when its Zalo id is known (rows written in the
// same millisecond are kept), so a retried task does not see what was written
// after it; without an id the cursor is now and
// the current message is dropped by its text. It returns nil when chat memory
// is off or nothing is found; callers then classify without context.
//
// staff: the 1:1 chat is of staff with the bot (SenderLabel).
func RecentTurns(ctx context.Context, sessionID, currentMsgID, currentText string, staff bool, limit int) []RecentTurn {
	return recentTurns(ctx, sessionID, currentMsgID, currentText, "", SenderLabel(staff), classifierLimits(limit))
}

// ConversationTurns is RecentTurns sized for a model that answers the chat
// itself (the native agent runtime keeps no memory of its own): more and
// longer turns than the classifier excerpt. A non-empty senderID limits a
// shared group session as RecentTurnsForSender does.
func ConversationTurns(ctx context.Context, sessionID, currentMsgID, currentText, senderID string, staff bool) []RecentTurn {
	return recentTurns(ctx, sessionID, currentMsgID, currentText, senderID, SenderLabel(staff),
		turnLimits{count: conversationTurns, perTurn: conversationTurnChars, total: conversationTurnsMaxChars})
}

// turnLimits bound an excerpt: turns, characters per turn, characters in all.
type turnLimits struct {
	count, perTurn, total int
}

// classifierLimits are the classifier excerpt's limits with limit turns
// (0 = default).
func classifierLimits(limit int) turnLimits {
	if limit <= 0 {
		limit = recentTurnsDefault
	}
	return turnLimits{count: limit, perTurn: recentTurnChars, total: recentTurnsMaxChars}
}

// RecentTurnsForSender limits a shared group session to this sender's messages
// and bot replies explicitly associated with them. Staff who called the bot in
// the group are labelled as the staff who are asking (SenderLabel).
func RecentTurnsForSender(ctx context.Context, sessionID, currentMsgID, currentText, senderID string, limit int) []RecentTurn {
	if senderID == "" {
		return nil
	}
	return recentTurns(ctx, sessionID, currentMsgID, currentText, senderID, SenderLabel(false), classifierLimits(limit))
}

func recentTurns(ctx context.Context, sessionID, currentMsgID, currentText, senderID, sender string, lim turnLimits) []RecentTurn {
	if !Enabled() || db.DB == nil || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, recentTurnsTimeout)
	defer cancel()

	var sess models.ChatSession
	if err := db.DB.WithContext(ctx).
		Select("id, tenant_id, conversation_id, started_at").
		Where("id = ?", sessionID).Take(&sess).Error; err != nil || sess.ConversationID == "" {
		// A session is recorded on its first message, so a miss is rare.
		if err != nil {
			log.Printf("[chat-memory] recent turns: session %s: %v", sessionID, err)
		}
		return nil
	}
	// sent_at bounds the scan to the session's span on idx_msg_conv_time
	// (both clocks are within a minute or two of each other); the cut and the
	// order use created_at.
	q := db.DB.WithContext(ctx).Model(&models.Message{}).
		Where("tenant_id = ? AND conversation_id = ? AND sent_at >= ?",
			sess.TenantID, sess.ConversationID, sess.StartedAt.Add(-recentClockSlack)).
		Where("JSON_UNQUOTE(JSON_EXTRACT(raw_data, '$.cqa_session_id')) = ?", sessionID)
	if senderID != "" {
		q = q.Where("("+db.MessageWrittenBy+` OR
			(sender_type = 'agent' AND JSON_UNQUOTE(JSON_EXTRACT(raw_data, '$.cqa_reply_to_user')) = ?))`, senderID, senderID)
	}
	var current models.Message
	if currentMsgID != "" && db.DB.WithContext(ctx).Select("id, created_at").
		Where("tenant_id = ? AND conversation_id = ? AND external_message_id = ?", sess.TenantID, sess.ConversationID, currentMsgID).
		Take(&current).Error == nil {
		// Inclusive: a bot question written in the same millisecond is kept;
		// the current message itself is dropped by its id below.
		q = q.Where("created_at <= ?", current.CreatedAt)
	} else {
		q = q.Where("created_at <= ?", time.Now())
	}
	var rows []recentRow
	err := q.Select("external_message_id, sender_type, content, "+
		"COALESCE(JSON_UNQUOTE(JSON_EXTRACT(raw_data, '$.cqa_source')), '') AS source, "+
		"(? <> '' AND sender_type = 'agent' AND "+db.MessageWrittenBy+") AS staff_asker", senderID, senderID).
		Order("created_at DESC, sent_at DESC").Limit(lim.count + 1).Scan(&rows).Error
	if err != nil {
		log.Printf("[chat-memory] recent turns: session %s: %v", sessionID, err)
		return nil
	}
	return turnsFrom(rows, currentMsgID, currentText, sender, lim)
}

// recentTurnsFrom turns newest-first rows into an oldest-first classifier
// excerpt, without the message being classified and within the size limits.
func recentTurnsFrom(newestFirst []recentRow, currentMsgID, currentText string, limit int) []RecentTurn {
	return turnsFrom(newestFirst, currentMsgID, currentText, SenderLabel(false), classifierLimits(limit))
}

func turnsFrom(newestFirst []recentRow, currentMsgID, currentText, sender string, lim turnLimits) []RecentTurn {
	limit := lim.count
	rows := make([]recentRow, 0, len(newestFirst))
	droppedCurrent := false
	for _, r := range newestFirst {
		if currentMsgID != "" && r.ExternalMessageID == currentMsgID {
			continue
		}
		// Without a Zalo id, drop the asker's newest message with the same
		// text: that is the message RecordInbound just stored.
		if currentMsgID == "" && !droppedCurrent && (r.SenderType == "customer" || r.StaffAsker) &&
			strings.TrimSpace(r.Content) == strings.TrimSpace(currentText) {
			droppedCurrent = true
			continue
		}
		rows = append(rows, r)
	}
	if len(rows) > limit {
		rows = rows[:limit]
	}
	turns := make([]RecentTurn, 0, len(rows))
	total := 0
	for _, r := range rows {
		text := strings.Join(strings.Fields(r.Content), " ")
		if text == "" {
			continue
		}
		text = truncate(text, lim.perTurn)
		if total+len(text) > lim.total {
			break
		}
		total += len(text)
		speaker := sender
		switch {
		case r.SenderType == "customer":
		case r.StaffAsker:
			speaker = SenderLabel(true)
		case r.Source == "chatbot":
			speaker = "Bot"
		default:
			speaker = "Nhân viên"
		}
		turns = append(turns, RecentTurn{Speaker: speaker, Text: text})
	}
	for i, j := 0, len(turns)-1; i < j; i, j = i+1, j-1 {
		turns[i], turns[j] = turns[j], turns[i]
	}
	return turns
}
