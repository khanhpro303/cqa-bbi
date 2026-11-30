package chatmemory

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// Personal Zalo chats get the same memory as the Zalo OA bot: sessions,
// summaries, a profile card per chat and the card in the next prompt. Their
// messages are not recorded live; the gateway imports the whole thread
// (customer, staff and the account's own replies) every few minutes into the
// chat's conversation ("user:<id>" or "group:<id>"). The bot only marks
// when it took part, which opens or extends a memory session; the summarizer
// reads the imported transcript once the session is over and imported.
const (
	// personalSessionGap starts a new memory session after this long
	// without a bot turn in the chat.
	personalSessionGap = 30 * time.Minute
	// personalTranscriptTail keeps the replies written after the last bot
	// turn (staff answering the customer) in the session. Shorter than the
	// gap, so two sessions never share a message.
	personalTranscriptTail = personalSessionGap - time.Minute
	// personalImportMargin waits for the gateway import (every 10 minutes
	// by default) before a session is summarized.
	personalImportMargin = 20 * time.Minute
)

// personalImportRetry spaces the checks of a session still waiting for the
// import; personalImportMaxWait gives up on it (a channel whose import is
// off or broken) and summarizes what is there, or skips it.
const (
	personalImportRetry   = 10 * time.Minute
	personalImportMaxWait = 3 * time.Hour
)

// personalSummarizeAfter is how long a personal Zalo session must be idle
// before it is summarized: its tail and the import must both be over.
const personalSummarizeAfter = personalTranscriptTail + personalImportMargin

// PersonalTurn is one bot turn (a reply, or an Internbot draft) in a
// personal Zalo chat.
type PersonalTurn struct {
	TenantID  string
	ChannelID string
	// Source is models.ChatSessionSourcePersonalZalo or
	// models.ChatSessionSourceInternbot.
	Source     string
	ThreadType string // "user" or "group"
	ThreadID   string
	SenderID   string
	// Name is the customer's name (1:1) or the group's name.
	Name         string
	CustomerCode string
	AgentType    string
	At           time.Time
}

func (t PersonalTurn) subject() (subjectType, subjectID string) {
	if t.ThreadType == "group" {
		return "group", t.ThreadID
	}
	return "user", t.ThreadID
}

// PersonalConversationExternalID is the import's conversation key for a
// personal Zalo chat.
func PersonalConversationExternalID(subjectType, subjectID string) string {
	return subjectType + ":" + subjectID
}

var errAmbiguousPersonalGroupCustomer = errors.New("personal Zalo group has more than one customer scope")

// PersonalGroupCustomerCode returns the active CRM group's single customer
// code. A shared group can mention multiple customers' private details.
func PersonalGroupCustomerCode(ctx context.Context, tenantID, channelID, groupID string) (string, error) {
	if db.DB == nil {
		return "", errors.New("personal Zalo customer scope unavailable")
	}
	tx := db.DB.WithContext(ctx)
	var groups []models.CRMGroup
	if err := tx.Select("id", "customer_code").
		Where("tenant_id = ? AND channel_id = ? AND zalo_group_id = ?", tenantID, channelID, groupID).
		Limit(2).Find(&groups).Error; err != nil || len(groups) == 0 {
		return "", err
	}
	if len(groups) > 1 {
		return "", errAmbiguousPersonalGroupCustomer
	}
	var codes []string
	if err := tx.Model(&models.CRMGroupCustomerCode{}).
		Where("tenant_id = ? AND group_id = ? AND TRIM(customer_code) <> ''", tenantID, groups[0].ID).
		Limit(2).Pluck("customer_code", &codes).Error; err != nil {
		return "", err
	}
	legacy := strings.TrimSpace(groups[0].CustomerCode)
	if len(codes) > 1 || (len(codes) == 1 && legacy != "" && legacy != strings.TrimSpace(codes[0])) {
		return "", errAmbiguousPersonalGroupCustomer
	}
	if len(codes) == 1 {
		return strings.TrimSpace(codes[0]), nil
	}
	return legacy, nil
}

// TouchPersonalSession opens or extends the memory session of a personal
// Zalo chat for a bot turn. Errors are logged: memory must not affect the
// chat.
func TouchPersonalSession(ctx context.Context, t PersonalTurn) {
	if !Enabled() || db.DB == nil || t.TenantID == "" || t.ChannelID == "" || t.ThreadID == "" {
		return
	}
	if t.Source != models.ChatSessionSourcePersonalZalo && t.Source != models.ChatSessionSourceInternbot {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
	defer cancel()
	if err := touchPersonalSession(ctx, t); err != nil {
		log.Printf("[chat-memory] personal Zalo session for channel %s: %v", t.ChannelID, err)
	}
}

func touchPersonalSession(ctx context.Context, t PersonalTurn) error {
	if t.At.IsZero() || t.At.After(time.Now().Add(time.Minute)) {
		t.At = time.Now()
	}
	// Match MySQL's datetime(3) precision before comparing a stored turn.
	t.At = t.At.Round(time.Millisecond)
	subjectType, subjectID := t.subject()
	lock, _ := convLocks.LoadOrStore("personal|"+t.TenantID+"|"+t.ChannelID+"|"+subjectType+"|"+subjectID, make(chan struct{}, 1))
	ch := lock.(chan struct{})
	select {
	case ch <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-ch }()

	tx := db.DB.WithContext(ctx)
	var latest models.ChatSession
	err := tx.Where("tenant_id = ? AND channel_id = ? AND subject_type = ? AND subject_id = ? AND source IN ?",
		t.TenantID, t.ChannelID, subjectType, subjectID, []string{models.ChatSessionSourcePersonalZalo, models.ChatSessionSourceInternbot}).
		Order("started_at DESC, created_at DESC").First(&latest).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if err == nil && t.At.Before(latest.LastActivityAt) {
		return nil
	}
	now := time.Now()
	if err == nil && latest.Status == "open" && latest.Source == t.Source && latest.AgentType == t.AgentType &&
		latest.CustomerCode == t.CustomerCode && t.At.Sub(latest.LastActivityAt) < personalSessionGap {
		updates := map[string]interface{}{
			"last_activity_at": gorm.Expr("GREATEST(last_activity_at, ?)", t.At),
			"inbound_count":    gorm.Expr("inbound_count + 1"),
			"updated_at":       now,
		}
		if latest.CustomerName == "" && t.Name != "" {
			updates["customer_name"] = t.Name
		}
		if latest.ConversationID == "" {
			if convID := personalConversationID(tx, t.TenantID, t.ChannelID, subjectType, subjectID); convID != "" {
				updates["conversation_id"] = convID
			}
		}
		return tx.Model(&models.ChatSession{}).Where("id = ? AND status = 'open'", latest.ID).Updates(updates).Error
	}
	sess := models.ChatSession{
		ID:             "pz:" + pkg.NewUUID(),
		TenantID:       t.TenantID,
		ChannelID:      t.ChannelID,
		ConversationID: personalConversationID(tx, t.TenantID, t.ChannelID, subjectType, subjectID),
		SubjectType:    subjectType,
		SubjectID:      subjectID,
		CustomerName:   t.Name,
		CustomerCode:   t.CustomerCode,
		AgentType:      t.AgentType,
		Source:         t.Source,
		StartedAt:      t.At,
		LastActivityAt: t.At,
		InboundCount:   1,
		Status:         "open",
		Intents:        "[]",
		Products:       "[]",
		Issues:         "[]",
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if subjectType == "group" {
		sess.ZaloGroupID = subjectID
	} else {
		sess.ZaloUserID = subjectID
	}
	return tx.Create(&sess).Error
}

// personalConversationID is the imported conversation of a personal Zalo
// chat, or "" when the import has not brought it in yet.
func personalConversationID(tx *gorm.DB, tenantID, channelID, subjectType, subjectID string) string {
	var conv models.Conversation
	if tx.Select("id").Where("tenant_id = ? AND channel_id = ? AND external_conversation_id = ?",
		tenantID, channelID, PersonalConversationExternalID(subjectType, subjectID)).First(&conv).Error != nil {
		return ""
	}
	return conv.ID
}

// IsPersonal reports whether sess is a personal Zalo session.
func IsPersonal(sess models.ChatSession) bool {
	return sess.Source == models.ChatSessionSourcePersonalZalo || sess.Source == models.ChatSessionSourceInternbot
}

// personalTranscriptWindow resolves a personal session's conversation (the
// import may have created it after the session opened) and the time range of
// its transcript, stopping before the next session even if the chat was
// reassigned or switched modes before this session's tail ended.
func personalTranscriptWindow(ctx context.Context, sess *models.ChatSession) (time.Time, time.Time, error) {
	tx := db.DB.WithContext(ctx)
	if sess.ConversationID == "" {
		if convID := personalConversationID(tx, sess.TenantID, sess.ChannelID, sess.SubjectType, sess.SubjectID); convID != "" {
			sess.ConversationID = convID
			tx.Model(&models.ChatSession{}).Where("id = ?", sess.ID).Update("conversation_id", convID)
		}
	}
	end := sess.LastActivityAt.Add(personalTranscriptTail)
	var next models.ChatSession
	err := tx.Select("started_at").Where("tenant_id = ? AND channel_id = ? AND subject_type = ? AND subject_id = ? AND source IN ?",
		sess.TenantID, sess.ChannelID, sess.SubjectType, sess.SubjectID, []string{models.ChatSessionSourcePersonalZalo, models.ChatSessionSourceInternbot}).
		Where("started_at > ? OR (started_at = ? AND created_at > ?)", sess.StartedAt, sess.StartedAt, sess.CreatedAt).
		Order("started_at ASC, created_at ASC").First(&next).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return time.Time{}, time.Time{}, err
	}
	if err == nil && !next.StartedAt.After(end) {
		end = next.StartedAt.Add(-time.Millisecond)
	}
	return sess.StartedAt, end, nil
}

// errWaitingForImport keeps a personal session open while the bot saw more
// customer messages than the import has brought in so far.
var errWaitingForImport = errors.New("waiting for the personal Zalo import of this chat")

// personalWaitsForImport reports whether a personal session should be tried
// again later until the gateway has imported the last customer turn the bot saw.
func personalWaitsForImport(sess models.ChatSession, msgs []models.Message) bool {
	if !IsPersonal(sess) {
		return false
	}
	for _, msg := range msgs {
		if msg.SenderType == "customer" && !msg.SentAt.Before(sess.LastActivityAt) {
			return false
		}
	}
	return true
}

// personalSpeaker labels a personal Zalo message: the account's own messages
// are staff on an Internbot channel (the bot only drafts there) and either
// staff or the bot on a chatbot channel, which the import cannot tell apart.
func personalSpeaker(sess models.ChatSession, m models.Message) string {
	if m.SenderType == "customer" {
		label := "Khách"
		if sess.SubjectType == "group" && strings.TrimSpace(m.SenderName) != "" {
			label += " (" + m.SenderName + ")"
		}
		return label
	}
	if sess.Source == models.ChatSessionSourceInternbot {
		return "Nhân viên"
	}
	return "Nhân viên/Bot"
}
