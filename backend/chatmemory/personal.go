package chatmemory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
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
	Name          string
	CustomerCode  string
	CustomerCodes []string
	AgentType     string
	At            time.Time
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

// GroupMemoryScope turns the mã KH a group chat's CRM group serves into the
// scope its memory is kept and read under, on the Zalo OA and personal Zalo
// alike. The scope belongs to the group, never to whoever speaks in it:
// one code gives (code, nil), and a group with no memory of its own may then
// start from earlier groups of that code; several codes give ("", codes),
// the exact set, which reads only the group's own memory and never seeds or
// inherits by code; no code gives ("", nil).
func GroupMemoryScope(codes []string) (string, []string) {
	clean := make([]string, 0, len(codes))
	for _, code := range codes {
		if code = strings.TrimSpace(code); code != "" {
			clean = append(clean, code)
		}
	}
	slices.Sort(clean)
	clean = slices.Compact(clean)
	switch len(clean) {
	case 0:
		return "", nil
	case 1:
		return clean[0], nil
	}
	return "", clean
}

// PersonalGroupCustomerCode returns the active CRM group's single customer
// code. A shared group can mention multiple customers' private details.
func PersonalGroupCustomerCode(ctx context.Context, tenantID, channelID, groupID string) (string, error) {
	codes, err := PersonalGroupCustomerCodes(ctx, tenantID, channelID, groupID)
	if err != nil || len(codes) == 0 {
		return "", err
	}
	if len(codes) > 1 {
		return "", errAmbiguousPersonalGroupCustomer
	}
	return codes[0], nil
}

// PersonalGroupCustomerCodes returns the codes linked to one active CRM group.
// Read the group and its code links together so a relink cannot mix states.
func PersonalGroupCustomerCodes(ctx context.Context, tenantID, channelID, groupID string) ([]string, error) {
	if db.DB == nil {
		return nil, errors.New("personal Zalo customer scope unavailable")
	}
	var links []struct {
		ID, CustomerCode, LinkedCode string
	}
	if err := db.DB.WithContext(ctx).Model(&models.CRMGroup{}).
		Select("crm_groups.id, crm_groups.customer_code, COALESCE(codes.customer_code, '') AS linked_code").
		Joins("LEFT JOIN crm_group_customer_codes AS codes ON codes.tenant_id = crm_groups.tenant_id AND codes.group_id = crm_groups.id").
		Where("crm_groups.tenant_id = ? AND crm_groups.channel_id = ? AND crm_groups.zalo_group_id = ?", tenantID, channelID, groupID).
		Find(&links).Error; err != nil || len(links) == 0 {
		return nil, err
	}
	codes := make([]string, 0, len(links))
	for _, link := range links {
		if link.ID != links[0].ID {
			return nil, errAmbiguousPersonalGroupCustomer
		}
		if code := strings.TrimSpace(link.LinkedCode); code != "" {
			codes = append(codes, code)
		}
	}
	slices.Sort(codes)
	codes = slices.Compact(codes)
	legacy := strings.TrimSpace(links[0].CustomerCode)
	if len(codes) == 0 {
		if legacy != "" {
			return []string{legacy}, nil
		}
		return nil, nil
	}
	if len(codes) == 1 && legacy != "" && legacy != codes[0] {
		return nil, errAmbiguousPersonalGroupCustomer
	}
	return codes, nil
}

// personalCustomerScope limits prompt and profile reuse to the exact set of
// codes in the same group. A shared summary can contain details from any code.
func personalCustomerScope(tx *gorm.DB, code string, sharedCodes []string) *gorm.DB {
	if len(sharedCodes) == 0 {
		return tx.Where("customer_codes IS NULL AND BINARY COALESCE(customer_code, '') = BINARY ?", code)
	}
	encoded, _ := json.Marshal(sharedCodes)
	return tx.Where("JSON_LENGTH(customer_codes) = ? AND JSON_CONTAINS(customer_codes, ?)", len(sharedCodes), string(encoded))
}

func personalSessionGroupScopeMatches(ctx context.Context, sess models.ChatSession) (bool, error) {
	if len(sess.CustomerCodes) == 0 {
		code, err := PersonalGroupCustomerCode(ctx, sess.TenantID, sess.ChannelID, sess.SubjectID)
		return code == sess.CustomerCode, err
	}
	codes, err := PersonalGroupCustomerCodes(ctx, sess.TenantID, sess.ChannelID, sess.SubjectID)
	return slices.Equal(codes, sess.CustomerCodes), err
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
	var removed models.ChatSessionDeletion
	removedErr := tx.Select("started_at, last_activity_at, session_created_at").
		Where("subject_key = ?", chatSubjectKey(t.TenantID, t.ChannelID, subjectType, subjectID)).
		Order("started_at DESC, session_created_at DESC").Take(&removed).Error
	if removedErr != nil && !errors.Is(removedErr, gorm.ErrRecordNotFound) {
		return removedErr
	}
	removedIsLatest := removedErr == nil && (err != nil || removed.StartedAt.After(latest.StartedAt) ||
		(removed.StartedAt.Equal(latest.StartedAt) && removed.SessionCreatedAt.After(latest.CreatedAt)))
	if removedIsLatest && !t.At.After(*removed.LastActivityAt) {
		return nil
	}
	now := time.Now()
	if err == nil && !removedIsLatest && latest.Status == "open" && latest.Source == t.Source && latest.AgentType == t.AgentType &&
		latest.CustomerCode == t.CustomerCode && slices.Equal(latest.CustomerCodes, t.CustomerCodes) &&
		t.At.Sub(latest.LastActivityAt) < personalSessionGap {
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
		CustomerCodes:  t.CustomerCodes,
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
	var boundary models.ChatSessionDeletion
	err = tx.Select("started_at").
		Where("subject_key = ? AND started_at <= ?", chatSubjectKey(sess.TenantID, sess.ChannelID, sess.SubjectType, sess.SubjectID), end).
		Where("started_at > ? OR (started_at = ? AND session_created_at > ?)", sess.StartedAt, sess.StartedAt, sess.CreatedAt).
		Order("started_at ASC").Take(&boundary).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return time.Time{}, time.Time{}, err
	}
	if err == nil {
		end = boundary.StartedAt.Add(-time.Millisecond)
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

// personalGroupStaff is the sender type that withPersonalGroupStaff gives what
// staff wrote in a group, in memory only.
const personalGroupStaff = "staff"

// withPersonalGroupStaff returns msgs with what staff wrote in a personal Zalo
// group told apart from the customers. The import stores everybody but the
// account itself as customers, and stays that way: who is staff is asked now,
// as the bot does for a live message (engine.IsCompanyZaloSender).
func withPersonalGroupStaff(ctx context.Context, sess models.ChatSession, msgs []models.Message) ([]models.Message, error) {
	if !IsPersonal(sess) || sess.SubjectType != "group" || len(msgs) == 0 {
		return msgs, nil
	}
	var ch models.Channel
	if err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", sess.ChannelID, sess.TenantID).Take(&ch).Error; err != nil {
		return nil, fmt.Errorf("read the channel of a personal Zalo group session: %w", err)
	}
	staff := map[string]bool{}
	out := slices.Clone(msgs)
	for i, m := range msgs {
		sender := db.MessageSender(m)
		if m.SenderType != "customer" || sender == "" {
			continue
		}
		ours, known := staff[sender]
		if !known {
			var err error
			if ours, err = engine.IsCompanyZaloSender(ctx, ch, sender); err != nil {
				return nil, fmt.Errorf("recognise who wrote in a personal Zalo group: %w", err)
			}
			staff[sender] = ours
		}
		if ours {
			out[i].SenderType = personalGroupStaff
		}
	}
	return out, nil
}

// personalSpeaker labels a personal Zalo message: the account's own messages
// are staff on an Internbot channel (the bot only drafts there) and either
// staff or the bot on a chatbot channel, which the import cannot tell apart.
func personalSpeaker(sess models.ChatSession, m models.Message) string {
	if m.SenderType == personalGroupStaff {
		if name := strings.TrimSpace(m.SenderName); name != "" {
			return "Nhân viên (" + name + ")"
		}
		return "Nhân viên"
	}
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
