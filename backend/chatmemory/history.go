package chatmemory

import (
	"context"
	"log"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// What an agent reads of a chat before the message it answers. One size and
// one set of rules for every channel: the in-app chat, Telegram, Zalo OA and
// personal Zalo. Closing a chat ends the bot's listening, not its memory: the
// history goes on across the sessions of the same person in the same role.
const (
	HistoryMessages = 20
	// HistoryRunes bounds the whole history, HistoryMessageRunes one message
	// of it: a longer one is asked for again rather than paid for every turn.
	HistoryRunes        = 24_000
	HistoryMessageRunes = 4_000
	HistoryWindow       = 24 * time.Hour
	// historyAside are messages that CQA did not write as the bot or see a
	// person write, such as an alert or an offer from the OA: the last few are
	// read beside the others, and never take their place.
	historyAside = 5
	historyRows  = 4 * HistoryMessages
)

// Line is one message of a chat, as the agent is to read it.
type Line struct {
	Speaker string // see RecentTurn
	Text    string
	At      time.Time
	// Aside: see historyAside.
	Aside bool
}

// HistoryText is a message cut to what one of the history may take. Its lines
// stay: a price list is unreadable without them.
func HistoryText(text string) string {
	return truncate(strings.TrimSpace(text), HistoryMessageRunes)
}

// History is lines, oldest first, within the limits: the newest stay. since is
// when the oldest of them was written, zero when there is none.
func History(lines []Line) (turns []RecentTurn, since time.Time) {
	left, count, aside := HistoryRunes, 0, 0
	for i := len(lines) - 1; i >= 0 && left > 0 && count < HistoryMessages; i-- {
		line := lines[i]
		if line.Text == "" {
			continue
		}
		if line.Aside {
			if aside == historyAside {
				continue
			}
			aside++
		} else {
			count++
		}
		if left -= utf8.RuneCountInString(line.Text); left < 0 && len(turns) > 0 {
			break
		}
		turns, since = append(turns, RecentTurn{Speaker: line.Speaker, Text: line.Text}), line.At
	}
	slices.Reverse(turns)
	return turns, since
}

// OAChat is a Zalo OA chat at the turn that is being answered. In a group it is
// the exchange that the turn's sender has with the bot.
type OAChat struct {
	// Turn is the session, and who the person is now.
	Turn
	// MessageIDs are the messages of the turn, the newest last. They are not
	// history.
	MessageIDs []string
	Guest      bool // the sender is not verified
	// Since is when the group got the customer it has now, if it has changed.
	Since time.Time
}

// OAHistory is what was said in the chat before the turn, and since when.
//
// It reads on into earlier sessions of the same person, and stops where they
// were in another role or the chat was for another customer, also within a
// session: what was said there is not for this turn. What was deleted in the
// app is not read. In a 1:1 chat it also has what staff wrote from the OA, and
// what the person wrote while the bot was not listening. Nil when chat memory
// is off or cannot be read.
func OAHistory(ctx context.Context, chat OAChat) ([]RecentTurn, time.Time) {
	if !Enabled() || db.DB == nil || strings.TrimSpace(chat.SessionID) == "" {
		return nil, time.Time{}
	}
	ctx, cancel := context.WithTimeout(ctx, recentTurnsTimeout)
	defer cancel()
	tx := db.DB.WithContext(ctx)
	fail := func(what string, err error) ([]RecentTurn, time.Time) {
		log.Printf("[chat-memory] history: session %s: %s: %v", chat.SessionID, what, err)
		return nil, time.Time{}
	}
	var current models.ChatSession
	if err := tx.Where("id = ?", chat.SessionID).Take(&current).Error; err != nil || current.ConversationID == "" {
		if err != nil {
			return fail("read the session", err)
		}
		return nil, time.Time{}
	}
	now, group := time.Now(), chat.ZaloGroupID != ""
	since := now.Add(-HistoryWindow)
	if chat.Since.After(since) {
		since = chat.Since
	}
	// Whether the session has been with the person as they are now all along.
	scope := scopeKey(chat.AgentType, chat.CustomerCode, chat.CustomerCodes)
	changed := sessionScope(current) != scope
	guestOnly := false
	if chat.Guest {
		had, err := hadOAAccess(ctx, current.TenantID, current.ChannelID, current.SubjectID)
		guestOnly = err != nil || had
	}
	sessions := []string{current.ID}
	if !guestOnly && !changed {
		earlier, err := earlierSessions(ctx, current, []string{""}, since)
		if err != nil {
			return fail("read the earlier sessions", err)
		}
		sessions = append(sessions, earlier.same...)
		if earlier.from.After(since) {
			since = earlier.from
		}
	}
	span := Span{From: since, tail: time.Minute} // as in sessionMessages
	if err := span.readDeleted(ctx, current.TenantID, current.ChannelID, current.SubjectType, current.SubjectID); err != nil {
		return fail("read what was deleted", err)
	}

	q := tx.Model(&models.Message{}).
		Where("tenant_id = ? AND conversation_id = ? AND sent_at >= ?", current.TenantID, current.ConversationID, since)
	if group || guestOnly {
		q = q.Where("JSON_UNQUOTE(JSON_EXTRACT(raw_data, '$.cqa_session_id')) IN ?", sessions)
	}
	asker := ""
	if group {
		asker = chat.ZaloUserID
		q = q.Where("("+db.MessageWrittenBy+` OR
			(sender_type = 'agent' AND JSON_UNQUOTE(JSON_EXTRACT(raw_data, '$.cqa_reply_to_user')) = ?))`, asker, asker)
	}
	// Before is by created_at, as in RecentTurns.
	until := now
	if n := len(chat.MessageIDs); n > 0 && chat.MessageIDs[n-1] != "" {
		var turn models.Message
		if tx.Select("id, created_at").Where("tenant_id = ? AND conversation_id = ? AND external_message_id = ?",
			current.TenantID, current.ConversationID, chat.MessageIDs[n-1]).Take(&turn).Error == nil {
			until = turn.CreatedAt
		}
	}
	var rows []struct {
		ExternalMessageID, SenderType, Content, Source, SessionID, Scope string
		StaffAsker                                                       bool
		SentAt                                                           time.Time
	}
	if err := q.Where("created_at <= ?", until).
		Select("external_message_id, sender_type, content, sent_at, "+
			"COALESCE(JSON_UNQUOTE(JSON_EXTRACT(raw_data, '$.cqa_source')), '') AS source, "+
			"COALESCE(JSON_UNQUOTE(JSON_EXTRACT(raw_data, '$.cqa_session_id')), '') AS session_id, "+
			"COALESCE(JSON_UNQUOTE(JSON_EXTRACT(raw_data, '$.cqa_scope')), '') AS scope, "+
			"(? <> '' AND sender_type = 'agent' AND "+db.MessageWrittenBy+") AS staff_asker", asker, asker).
		Order("created_at DESC, sent_at DESC").Limit(historyRows).Scan(&rows).Error; err != nil {
		return fail("read the messages", err)
	}
	if changed {
		// The chat has been with them as they are now since the first message
		// that was written so.
		first := -1
		for i, row := range rows {
			if row.SessionID != "" && row.Scope == scope {
				first = i
			}
		}
		rows = rows[:first+1]
	}
	lines := make([]Line, 0, len(rows))
	for _, row := range rows {
		inSession := row.SessionID != ""
		switch {
		case row.Source == "", // written by the OA import: a second copy, perhaps of the bot's own words
			slices.Contains(chat.MessageIDs, row.ExternalMessageID),
			inSession && !slices.Contains(sessions, row.SessionID),
			inSession && row.Scope != scope && (changed || row.Scope != ""), // not written down before this version
			!inSession && !span.Has(row.SentAt):
			continue
		}
		line := Line{Speaker: "Nhân viên", Text: HistoryText(row.Content), At: row.SentAt}
		switch {
		case line.Text == "":
			continue
		case row.SenderType == "customer":
			line.Speaker = SenderLabel(chat.AgentType == "private")
		case row.StaffAsker:
			line.Speaker = SenderLabel(true)
		case row.Source == "chatbot":
			line.Speaker = "Bot"
		case row.Source != staffSource:
			line.Speaker, line.Text, line.Aside = "Bot", "[Tin OA đã gửi, không rõ tự động hay do nhân viên] "+line.Text, true
		}
		lines = append(lines, line)
	}
	slices.Reverse(lines)
	turns, from := History(lines)
	if turns == nil {
		turns = []RecentTurn{}
	}
	return turns, from
}

// roleRun is the run of sessions, back from one of them, that a person had in
// the same role and for the same customer.
type roleRun struct {
	same []string  // the IDs of those not older than the history, newest first
	from time.Time // when the run began, if another role came before it
}

// earlierSessions reads the run that current belongs to. Another role counts
// however long ago it was: what came after it outside of a session is its too.
func earlierSessions(ctx context.Context, current models.ChatSession, sources []string, since time.Time) (roleRun, error) {
	run := roleRun{}
	var earlier []models.ChatSession
	if err := db.DB.WithContext(ctx).
		Select("id, agent_type, customer_code, customer_codes, started_at, last_activity_at").
		Where("tenant_id = ? AND channel_id = ? AND subject_type = ? AND subject_id = ? AND source IN ? AND id <> ?",
			current.TenantID, current.ChannelID, current.SubjectType, current.SubjectID, sources, current.ID).
		Order("last_activity_at DESC, created_at DESC").Limit(historyRows).Find(&earlier).Error; err != nil {
		return run, err
	}
	began, scope := current.StartedAt, sessionScope(current)
	for _, s := range earlier {
		if sessionScope(s) != scope {
			run.from = began
			break
		}
		if !s.LastActivityAt.Before(since) {
			run.same = append(run.same, s.ID)
		}
		if s.StartedAt.Before(began) {
			began = s.StartedAt
		}
	}
	return run, nil
}

// scopeKey names who a chat is with: the role of the person, and the customer
// whose data it may hold. Each message is kept with it, because both can change
// while a session is open.
func scopeKey(agentType, code string, codes []string) string {
	return deletionKey(append([]string{agentType, code}, codes...)...)[:16]
}

func sessionScope(s models.ChatSession) string {
	return scopeKey(s.AgentType, s.CustomerCode, s.CustomerCodes)
}

// Span says which messages of a chat belong to the person as they are now:
// those since From, except what fell in a session that was deleted in the app.
type Span struct {
	From    time.Time
	deleted []models.ChatSessionDeletion
	tail    time.Duration // how far past its last activity a session reaches
}

// Has reports whether a message written at belongs to the span.
func (s Span) Has(at time.Time) bool {
	if at.Before(s.From) {
		return false
	}
	for _, d := range s.deleted {
		if d.StartedAt != nil && d.LastActivityAt != nil && !at.Before(*d.StartedAt) && !at.After(d.LastActivityAt.Add(s.tail)) {
			return false
		}
	}
	return true
}

func (s *Span) readDeleted(ctx context.Context, tenantID, channelID, subjectType, subjectID string) error {
	return db.DB.WithContext(ctx).Select("started_at, last_activity_at").
		Where("subject_key = ? AND last_activity_at >= ?", chatSubjectKey(tenantID, channelID, subjectType, subjectID), s.From.Add(-s.tail)).
		Find(&s.deleted).Error
}

// PersonalHistorySpan is the span of t's chat, back to since. ok is false when
// chat memory does not know who the chat was with: nothing older than what the
// gateway sends may be read then.
func PersonalHistorySpan(ctx context.Context, t PersonalTurn, since time.Time) (span Span, ok bool) {
	if !Enabled() || db.DB == nil {
		return span, false
	}
	ctx, cancel := context.WithTimeout(ctx, recentTurnsTimeout)
	defer cancel()
	subjectType := "user"
	if t.ThreadType == "group" {
		subjectType = "group"
	}
	current := models.ChatSession{TenantID: t.TenantID, ChannelID: t.ChannelID, SubjectType: subjectType, SubjectID: t.ThreadID,
		AgentType: t.AgentType, CustomerCode: t.CustomerCode, CustomerCodes: t.CustomerCodes, StartedAt: t.At}
	run, err := earlierSessions(ctx, current, []string{models.ChatSessionSourcePersonalZalo, models.ChatSessionSourceInternbot}, since)
	if err == nil {
		if span = (Span{From: since, tail: personalTranscriptTail}); run.from.After(since) {
			span.From = run.from
		}
		err = span.readDeleted(ctx, t.TenantID, t.ChannelID, subjectType, t.ThreadID)
	}
	if err != nil {
		log.Printf("[chat-memory] history of a personal Zalo chat on channel %s: %v", t.ChannelID, err)
		return Span{}, false
	}
	return span, true
}

type historySinceKey struct{}

// WithHistorySince says that the agent reads this chat word for word since
// then. What the profile would repeat of it, the summary of a session that
// began later, is left out (promptContext).
func WithHistorySince(ctx context.Context, since time.Time) context.Context {
	if since.IsZero() {
		return ctx
	}
	return context.WithValue(ctx, historySinceKey{}, since)
}

// readsSession reports whether the whole of a session is in what the agent
// reads word for word.
func readsSession(ctx context.Context, started time.Time) bool {
	since, ok := ctx.Value(historySinceKey{}).(time.Time)
	return ok && !started.Before(since)
}
