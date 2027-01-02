package handlers

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/inbox"
	"github.com/vietbui/chat-quality-agent/mcp"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/servicequality"
	"github.com/vietbui/chat-quality-agent/zaloimage"
)

// The Messages page as an inbox: what is unread or waits for an answer, and
// answering from the app (package inbox). A channel that can be answered on has
// a route in NewInbox and nothing else here.

// inboxSender sends for every request of this process; nil until SetInbox.
var inboxSender *inbox.Service

// NewInbox is the inbox with the channels it can answer on.
func NewInbox(cfg *config.Config) *inbox.Service {
	service := inbox.New(db.DB, map[string]inbox.Route{
		"personal_zalo_import": inbox.PersonalZalo{GatewayURL: cfg.PersonalZaloGatewayBaseURL},
		"zalo_oa":              inbox.ZaloOA{EncryptionKey: cfg.EncryptionKey},
		"facebook":             inbox.Pancake{EncryptionKey: cfg.EncryptionKey},
		"instagram":            inbox.Pancake{EncryptionKey: cfg.EncryptionKey},
		"shopee":               inbox.Pancake{EncryptionKey: cfg.EncryptionKey},
	})
	service.Tell = tellScheduledMessage
	return service
}

// SetInbox has the routes send with service.
func SetInbox(service *inbox.Service) { inboxSender = service }

const (
	inboxRecent    = db.RecentConversations
	inboxMaxUnread = 99
	inboxPreview   = 160
	inboxMaxUpload = 12 << 20 // what the web server in front lets through
	inboxTime      = "2006-01-02T15:04:05+07:00"
)

// inboxView narrows a list of conversations to a view of the page.
type inboxView struct {
	userID string
	// since is when they first opened the inbox, or inboxRecent ago: what is
	// older is read.
	since time.Time
}

func openInbox(ctx context.Context, tenantID, userID string) (inboxView, error) {
	view := inboxView{userID: userID}
	conn := db.DB.WithContext(ctx)
	first := models.InboxRead{TenantID: tenantID, UserID: userID, ReadAt: time.Now().UTC()}
	var known models.InboxRead
	err := conn.Where("tenant_id = ? AND user_id = ? AND conversation_id = ''", tenantID, userID).Take(&known).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		known, err = first, conn.Clauses(clause.OnConflict{DoNothing: true}).Create(&first).Error
	}
	view.since = later(known.ReadAt, time.Now().UTC().Add(-inboxRecent))
	return view, err
}

func (v inboxView) narrow(query *gorm.DB, name string) *gorm.DB {
	switch name {
	case "unread":
		// Most conversations are told read by the time of their last message.
		const readTo = `GREATEST(COALESCE((SELECT r.read_at FROM inbox_reads r WHERE r.tenant_id = conversations.tenant_id AND r.user_id = ? AND r.conversation_id = conversations.id), ?), ?)`
		return query.Where("conversations.last_message_at > ?", v.since).
			Where("conversations.last_message_at > "+readTo, v.userID, v.since, v.since).
			Where("(SELECT m.sent_at FROM messages m WHERE m.conversation_id = conversations.id AND m.sender_type = 'customer'"+db.NewestMessage+") > "+readTo, v.userID, v.since, v.since)
	case "waiting":
		return db.WaitingConversations(query)
	}
	return query
}

// inboxAnswered lists those of the waiting conversations in which nobody waits
// for the company: what the customer wrote last asks for no answer, or, with
// `colleagues`, it is a chat among staff.
func inboxAnswered(ctx context.Context, tenantID string, waiting *gorm.DB, colleagues bool) ([]string, error) {
	var ids []string
	if err := waiting.Pluck("conversations.id", &ids).Error; err != nil || len(ids) == 0 {
		return nil, err
	}
	settled, err := servicequality.Settled(db.DB.WithContext(ctx), tenantID, ids)
	if err != nil {
		return nil, err
	}
	internal := map[string]bool{}
	if colleagues {
		if internal, err = mcp.InternalConversations(ctx, tenantID, ids); err != nil {
			return nil, err
		}
	}
	return slices.DeleteFunc(ids, func(id string) bool { return !settled[id] && !internal[id] }), nil
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// inboxCursor names the last conversation of a page.
func inboxCursor(last models.Conversation) string {
	at := ""
	if last.LastMessageAt != nil {
		at = strconv.FormatInt(last.LastMessageAt.UnixMilli(), 10)
	}
	return base64.RawURLEncoding.EncodeToString([]byte(at + "|" + last.ID))
}

func afterInboxCursor(query *gorm.DB, cursor string) (*gorm.DB, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	at, id, ok := strings.Cut(string(raw), "|")
	if err != nil || !ok {
		return nil, false
	}
	if at == "" {
		return query.Where("conversations.last_message_at IS NULL AND conversations.id < ?", id), true
	}
	ms, err := strconv.ParseInt(at, 10, 64)
	if err != nil {
		return nil, false
	}
	when := time.UnixMilli(ms).UTC()
	return query.Where("(conversations.last_message_at < ? OR (conversations.last_message_at = ? AND conversations.id < ?) OR conversations.last_message_at IS NULL)", when, when, id), true
}

type inboxLast struct {
	SenderType  string `json:"sender_type"`
	SenderName  string `json:"sender_name"`
	Text        string `json:"text"`
	ContentType string `json:"content_type"`
	// Words is what the page shows in place of Text where Zalo's own object says
	// more, as a reminder does. Agents read Text (app_chat_page_modules.go): what
	// they are told does not change with the page.
	Words string `json:"words,omitempty"`
}

type inboxThreads struct {
	Total   int `json:"total"`
	Working int `json:"working"`
	Waiting int `json:"waiting"`
}

// inboxRow is what the inbox adds to a conversation of the list.
type inboxRow struct {
	Last    *inboxLast   `json:"last_message"`
	Unread  int          `json:"unread_count"`
	Threads inboxThreads `json:"threads"`
}

func (v inboxView) rows(ctx context.Context, tenantID string, conversations []models.Conversation) (map[string]inboxRow, error) {
	rows := map[string]inboxRow{}
	if len(conversations) == 0 {
		return rows, nil
	}
	ids := make([]string, len(conversations))
	for i, conversation := range conversations {
		ids[i] = conversation.ID
	}
	conn := db.DB.WithContext(ctx)
	var lastIDs []string
	if err := conn.Model(&models.Conversation{}).Where("conversations.tenant_id = ? AND conversations.id IN ?", tenantID, ids).
		Pluck("COALESCE((SELECT m.id"+db.LastMessage+"), '')", &lastIDs).Error; err != nil {
		return nil, err
	}
	var last []models.Message
	if err := conn.Select("conversation_id", "sender_type", "sender_name", inboxContent, "content_type").
		Where("id IN ?", lastIDs).Find(&last).Error; err != nil {
		return nil, err
	}
	for _, m := range last {
		last := &inboxLast{SenderType: m.SenderType, SenderName: m.SenderName, Text: inboxText(m), ContentType: m.ContentType}
		if words := inboxWords(m); words != last.Text {
			last.Words = words
		}
		rows[m.ConversationID] = inboxRow{Last: last}
	}
	unread, err := v.unread(conn, tenantID, conversations)
	if err != nil {
		return nil, err
	}
	for id, n := range unread {
		row := rows[id]
		row.Unread = min(n, inboxMaxUnread)
		rows[id] = row
	}
	threads, err := appchat.Store{DB: db.DB}.Beside(ctx, tenantID, v.userID, ids)
	for _, thread := range threads {
		row := rows[thread.ConversationID]
		row.Threads.Total++
		switch thread.State {
		case appchat.ThreadWaiting:
			row.Threads.Waiting++
		case appchat.ThreadWorking, appchat.ThreadAnswering:
			row.Threads.Working++
		}
		rows[thread.ConversationID] = row
	}
	return rows, err
}

// unread counts what the member has not read of each conversation: customers'
// messages later than they read it to.
func (v inboxView) unread(conn *gorm.DB, tenantID string, conversations []models.Conversation) (map[string]int, error) {
	ids, readTo := make([]string, len(conversations)), map[string]time.Time{}
	for i, conversation := range conversations {
		ids[i] = conversation.ID
	}
	var marks []models.InboxRead
	if err := conn.Where("tenant_id = ? AND user_id = ? AND conversation_id IN ?", tenantID, v.userID, ids).Find(&marks).Error; err != nil {
		return nil, err
	}
	for _, mark := range marks {
		readTo[mark.ConversationID] = mark.ReadAt
	}
	// One range of idx_msg_conv_time per conversation: only what is unread is read.
	var ranges []string
	var from []any
	for _, conversation := range conversations {
		since := later(v.since, readTo[conversation.ID])
		if conversation.LastMessageAt != nil && conversation.LastMessageAt.After(since) {
			ranges, from = append(ranges, "(conversation_id = ? AND sent_at > ?)"), append(from, conversation.ID, since)
		}
	}
	counts := map[string]int{}
	if len(ranges) == 0 {
		return counts, nil
	}
	var found []struct {
		ConversationID string
		N              int
	}
	err := conn.Model(&models.Message{}).Select("conversation_id, COUNT(*) AS n").Where("sender_type = 'customer'").
		Where("("+strings.Join(ranges, " OR ")+")", from...).Group("conversation_id").Scan(&found).Error
	for _, row := range found {
		counts[row.ConversationID] = row.N
	}
	return counts, err
}

// inboxContent is as much of a message as inboxText needs.
const inboxContent = "LEFT(content, IF(content_type = 'text', 400, 8000)) AS content"

// inboxText is a message in one line. Personal Zalo keeps a picture or file as
// Zalo's own object, of which only the caption is for people.
func inboxText(m models.Message) string {
	text := m.Content
	if m.ContentType != "text" && strings.HasPrefix(strings.TrimSpace(text), "{") {
		if text = zaloimage.Caption(text); strings.HasPrefix(text, "{") {
			text = ""
		}
	}
	return inboxClip(text)
}

// inboxWords is a message in one line as people read it: of Zalo's own object
// its title and what stands below it, where inboxText has only one of them.
func inboxWords(m models.Message) string {
	if !slices.Contains([]string{"text", "image", "file", "video", "link"}, m.ContentType) && strings.HasPrefix(strings.TrimSpace(m.Content), "{") {
		if words := zaloimage.Words(m.Content); len(words) > 0 {
			return inboxClip(strings.Join(words, " · "))
		}
	}
	return inboxText(m)
}

func inboxClip(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) > inboxPreview {
		text = string([]rune(text)[:inboxPreview-1]) + "…"
	}
	return text
}

// inboxWindow is a part of a conversation, oldest message first.
type inboxWindow struct {
	messages            []models.Message
	hasBefore, hasAfter bool
	latest              bool // no message was named: the end of the conversation
	// workIDs are the messages the work asked for is about, in the whole
	// conversation.
	workIDs []string
}

// readInboxWindow reads the part the page asks for; ok is false when it names
// a message that is not in the conversation.
func readInboxWindow(c *gin.Context, conversation models.Conversation, limit int) (w inboxWindow, ok bool, err error) {
	conn := db.DB.WithContext(c.Request.Context()).Where("tenant_id = ? AND conversation_id = ?", conversation.TenantID, conversation.ID).Session(&gorm.Session{})
	byWork, mark := false, cmp.Or(c.Query("before"), c.Query("after"), c.Query("around"))
	older := func(at models.Message, with bool, n int) (rows []models.Message, more bool, err error) {
		query := conn
		if at.ID != "" {
			last := "id < ?"
			if with {
				last = "id <= ?"
			}
			query = query.Where("(sent_at < ? OR (sent_at = ? AND (created_at < ? OR (created_at = ? AND "+last+"))))", at.SentAt, at.SentAt, at.CreatedAt, at.CreatedAt, at.ID)
		}
		err = query.Order("sent_at DESC, created_at DESC, id DESC").Limit(n + 1).Find(&rows).Error
		if more = len(rows) > n; more {
			rows = rows[:n]
		}
		slices.Reverse(rows)
		return rows, more, err
	}
	newer := func(at models.Message, n int) (rows []models.Message, more bool, err error) {
		err = conn.Where("(sent_at > ? OR (sent_at = ? AND (created_at > ? OR (created_at = ? AND id > ?))))", at.SentAt, at.SentAt, at.CreatedAt, at.CreatedAt, at.ID).
			Order("sent_at, created_at, id").Limit(n + 1).Find(&rows).Error
		if more = len(rows) > n; more {
			rows = rows[:n]
		}
		return rows, more, err
	}
	if workID := strings.TrimSpace(c.Query("work_id")); workID != "" {
		// Which messages a work is about can only be told from all of them.
		var all []models.Message
		if err := conn.Select("id", "external_message_id", "sender_type", "sender_external_id", "raw_data").Order("sent_at, created_at, id").Find(&all).Error; err != nil {
			return w, true, err
		}
		if w.workIDs, err = loadConversationWorkMessageIDs(c, db.DB.WithContext(c.Request.Context()), conversation, workID, all); err != nil {
			log.Printf("[messages] work sources lookup failed: tenant=%s conversation=%s err=%v", conversation.TenantID, conversation.ID, err)
		}
		if n := len(w.workIDs); n > 0 && mark == "" {
			mark, byWork = w.workIDs[n-1], true
		}
	}
	if mark == "" {
		w.latest = true
		w.messages, w.hasBefore, err = older(models.Message{}, false, limit)
		return w, true, err
	}
	var at models.Message
	if err := conn.Select("id", "sent_at", "created_at").Where("id = ?", mark).Take(&at).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return w, false, nil
		}
		return w, true, err
	}
	switch {
	case !byWork && c.Query("before") != "":
		w.hasAfter = true
		w.messages, w.hasBefore, err = older(at, false, limit)
	case !byWork && c.Query("after") != "":
		w.hasBefore = true
		w.messages, w.hasAfter, err = newer(at, limit)
	default:
		w.messages, w.hasBefore, err = older(at, true, max(limit/2, 1))
		if err == nil {
			var rest []models.Message
			rest, w.hasAfter, err = newer(at, limit-len(w.messages))
			w.messages = append(w.messages, rest...)
		}
	}
	return w, true, err
}

type inboxQuote struct {
	ID         string `json:"id"`
	SenderName string `json:"sender_name"`
	Text       string `json:"text"`
	// File is what that message carried, to show small beside its words.
	File *inboxQuoteFile `json:"file,omitempty"`
}

type inboxQuoteFile struct {
	Kind    string `json:"kind"` // image, video or file
	Name    string `json:"name,omitempty"`
	Preview string `json:"preview,omitempty"` // the address of a picture of it
}

// inboxFile reads the first attachment of a message, or what its content says
// when an older import kept only Zalo's own object; nil for words alone.
func inboxFile(m models.Message) *inboxQuoteFile {
	var files []channels.Attachment
	_ = json.Unmarshal([]byte(m.Attachments), &files)
	var first channels.Attachment
	if len(files) > 0 {
		first = files[0]
	}
	kind := strings.ToLower(cmp.Or(first.Type, m.ContentType))
	var object struct {
		Thumb string `json:"thumb"`
	}
	_ = json.Unmarshal([]byte(m.Content), &object)
	https := func(addresses ...string) string {
		for _, address := range addresses {
			if strings.HasPrefix(address, "https://") {
				return address
			}
		}
		return ""
	}
	switch {
	case strings.HasPrefix(kind, "image") || kind == "photo" || kind == "gif" || kind == "sticker":
		if first.LocalPath != "" {
			return &inboxQuoteFile{Kind: "image", Preview: "/api/v1/files/" + first.LocalPath}
		}
		return &inboxQuoteFile{Kind: "image", Preview: https(first.URL, zaloimage.PersonalPhotoPreviewURL(m.Content), object.Thumb)}
	case strings.HasPrefix(kind, "video") || !strings.HasPrefix(kind, "audio") && kind != "voice" && (inboxVideoName.MatchString(first.Name) || inboxVideoName.MatchString(first.LocalPath)):
		return &inboxQuoteFile{Kind: "video", Name: first.Name, Preview: https(object.Thumb)}
	case kind == "file" || len(files) > 0:
		return &inboxQuoteFile{Kind: "file", Name: first.Name}
	}
	return nil
}

var inboxVideoName = regexp.MustCompile(`(?i)\.(mp4|mov|webm)$`)

type inboxSentBy struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// inboxMessage is what the inbox adds to a message.
type inboxMessage struct {
	Quote    *inboxQuote  `json:"quote"`
	SentBy   *inboxSentBy `json:"sent_by"`
	ClientID string       `json:"client_id,omitempty"`
}

func inboxMessages(ctx context.Context, conversation models.Conversation, messages []models.Message) (map[string]inboxMessage, error) {
	out := map[string]inboxMessage{}
	quotes := map[string][]string{} // by the quoted message
	for _, m := range messages {
		var raw struct {
			SentBy   *inboxSentBy `json:"cqa_sent_by"`
			ClientID string       `json:"cqa_client_id"`
		}
		_ = json.Unmarshal([]byte(m.RawData), &raw)
		view := inboxMessage{SentBy: raw.SentBy, ClientID: raw.ClientID}
		if original := engine.ZaloReplyFromRaw(m.RawData); original != "" && original != m.ExternalMessageID {
			view.Quote = &inboxQuote{}
			quotes[original] = append(quotes[original], m.ID)
		}
		out[m.ID] = view
	}
	if len(quotes) == 0 {
		return out, nil
	}
	ids := make([]string, 0, len(quotes))
	for id := range quotes {
		ids = append(ids, id)
	}
	for part := range slices.Chunk(ids, 500) {
		var originals []models.Message
		if err := db.DB.WithContext(ctx).Select("id", "external_message_id", "sender_name", inboxContent, "content_type", "attachments").
			Where("tenant_id = ? AND conversation_id = ? AND external_message_id IN ?", conversation.TenantID, conversation.ID, part).Find(&originals).Error; err != nil {
			return out, err
		}
		for _, original := range originals {
			text := inboxWords(original)
			if text == "" && original.ContentType != "text" {
				text = "[" + original.ContentType + "]"
			}
			for _, id := range quotes[original.ExternalMessageID] {
				*out[id].Quote = inboxQuote{ID: original.ID, SenderName: original.SenderName, Text: text, File: inboxFile(original)}
			}
		}
	}
	return out, nil
}

type inboxOutgoing struct {
	ID          string      `json:"id"`
	ClientID    string      `json:"client_id"`
	Text        string      `json:"text"`
	ContentType string      `json:"content_type"`
	Attachments []gin.H     `json:"attachments"`
	Status      string      `json:"status"`
	Error       string      `json:"error"`
	CreatedAt   string      `json:"created_at"`
	SentBy      inboxSentBy `json:"sent_by"`
	// SendAt is the time the member chose, on the company's clock.
	SendAt string `json:"send_at,omitempty"`
}

func inboxOutgoingViews(rows []models.InboxOutgoing) []inboxOutgoing {
	views := make([]inboxOutgoing, len(rows))
	var zone *time.Location // read once, and only for a time to show
	for i, row := range rows {
		views[i] = inboxOutgoing{ID: row.ID, ClientID: row.ClientID, Text: row.Text, ContentType: row.Kind, Attachments: []gin.H{},
			Status: row.Status, Error: row.Error, CreatedAt: pkg.ToVN(row.CreatedAt).Format(inboxTime), SentBy: inboxSentBy{row.UserID, row.SenderName}}
		if row.Kind != inbox.Text {
			views[i].Attachments = append(views[i].Attachments, gin.H{"type": row.Kind, "name": row.FileName, "size": row.FileSize})
		}
		if row.SendAt != nil {
			if zone == nil {
				zone = tenantLocation(row.TenantID)
			}
			views[i].SendAt = row.SendAt.In(zone).Format(time.RFC3339)
		}
	}
	return views
}

// inboxAbility is what person may send into the conversation.
func inboxAbility(ctx context.Context, person workspacePerson, conversation models.Conversation) inbox.Ability {
	able := inbox.Ability{Reason: inbox.ReasonNotConfigured, Accept: []string{}}
	if inboxSender != nil {
		var err error
		if able, err = inboxSender.Ability(ctx, person.userID, conversation); err != nil {
			log.Printf("[inbox] what can be sent to %s: %v", conversation.ID, err)
			able.Allowed, able.Reason, able.Accept = false, inbox.ReasonNotConfigured, []string{}
		}
	}
	if able.Account == inbox.AccountStaff && able.OwnerID != "" {
		able.OwnerName = loadAgentTaskUserNames(ctx, []string{able.OwnerID})[able.OwnerID]
	}
	return able
}

func inboxFail(c *gin.Context, err error) {
	var closed inbox.CannotSend
	switch {
	case errors.As(err, &closed):
		c.JSON(http.StatusConflict, gin.H{"error": "cannot_send", "reason": closed.Reason})
	case errors.Is(err, inbox.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
	case errors.Is(err, inbox.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_message"})
	case errors.Is(err, inbox.ErrWhen):
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_send_at"})
	case errors.Is(err, inbox.ErrTooLate):
		c.JSON(http.StatusConflict, gin.H{"error": "too_late"})
	case errors.Is(err, inbox.ErrFile):
		c.JSON(http.StatusBadRequest, gin.H{"error": "file_unsupported"})
	case errors.Is(err, inbox.ErrTooLarge), errors.As(err, new(*http.MaxBytesError)):
		c.JSON(http.StatusBadRequest, gin.H{"error": "file_too_large"})
	default:
		log.Printf("[inbox] %s: %v", c.FullPath(), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "inbox_failed"})
	}
}

// inboxWhen is how a time is said, as on the cards of the chat.
const inboxWhen = "15:04 02/01/2006"

// SendConversationMessage answers the customer in the member's name, at once or
// at send_at.
func SendConversationMessage(c *gin.Context) {
	if inboxSender == nil {
		inboxFail(c, inbox.CannotSend{Reason: inbox.ReasonNotConfigured})
		return
	}
	var in struct {
		ClientID string `json:"client_id"`
		Text     string `json:"text"`
		ThreadID string `json:"thread_id"`
		// SendAt schedules the text. Replaces is a scheduled message of the
		// member that this one takes the place of.
		SendAt   *time.Time `json:"send_at"`
		Replaces string     `json:"replaces"`
	}
	var files []inbox.NewFile
	var err error
	if c.ContentType() == gin.MIMEMultipartPOSTForm {
		files, err = readInboxFiles(c, &in)
	} else {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
		err = c.ShouldBindJSON(&in)
	}
	if err != nil {
		if !errors.As(err, new(*http.MaxBytesError)) {
			err = inbox.ErrInvalid
		}
		inboxFail(c, err)
		return
	}
	ctx, person := c.Request.Context(), requestPerson(c)
	if in.ThreadID != "" {
		var own int64
		if err := db.DB.WithContext(ctx).Model(&models.AppChat{}).Where("id = ? AND tenant_id = ? AND user_id = ?",
			in.ThreadID, person.tenantID, person.userID).Count(&own).Error; err != nil || own == 0 {
			inboxFail(c, cmp.Or(err, inbox.ErrInvalid))
			return
		}
	}
	var sendAt time.Time
	if in.SendAt != nil {
		if sendAt = *in.SendAt; sendAt.IsZero() { // not "at once"
			inboxFail(c, inbox.ErrWhen)
			return
		}
	}
	rows, err := inboxSender.Send(ctx, inbox.Request{TenantID: person.tenantID, UserID: person.userID,
		SenderName:     cmp.Or(loadAgentTaskUserNames(ctx, []string{person.userID})[person.userID], "Nhân viên"),
		ConversationID: c.Param("conversationId"), ClientID: cmp.Or(in.ClientID, uuid.NewString()), Text: in.Text, ThreadID: in.ThreadID, Files: files,
		SendAt: sendAt, Replaces: in.Replaces})
	if err != nil {
		inboxFail(c, err)
		return
	}
	// What was written stays out of the log that managers read.
	detail := "Trả lời khách từ trang Tin nhắn"
	if in.SendAt != nil {
		detail = "Hẹn gửi tin cho khách lúc " + sendAt.In(tenantLocation(person.tenantID)).Format(inboxWhen)
	}
	person.log("conversation.reply", "conversation", c.Param("conversationId"), detail)
	c.JSON(http.StatusAccepted, gin.H{"outgoing": inboxOutgoingViews(rows)})
}

func readInboxFiles(c *gin.Context, into any) ([]inbox.NewFile, error) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, inboxMaxUpload)
	form, err := c.MultipartForm()
	if err != nil {
		return nil, err
	}
	defer func() { _ = form.RemoveAll() }()
	if err := json.Unmarshal([]byte(c.PostForm("message")), into); err != nil {
		return nil, err
	}
	var files []inbox.NewFile
	for _, header := range form.File["files"] {
		opened, err := header.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(opened)
		_ = opened.Close()
		if err != nil {
			return nil, err
		}
		files = append(files, inbox.NewFile{Name: header.Filename, Data: data})
	}
	return files, nil
}

// DiscardConversationMessage drops a message of the member that was not sent.
func DiscardConversationMessage(c *gin.Context) {
	if inboxSender == nil {
		inboxFail(c, inbox.ErrNotFound)
		return
	}
	person := requestPerson(c)
	gone, err := inboxSender.Discard(c.Request.Context(), person.tenantID, person.userID, c.Param("conversationId"), c.Param("outgoingId"))
	if err != nil {
		inboxFail(c, err)
		return
	}
	if gone.SendAt != nil && gone.Status == inbox.Scheduled {
		person.log("conversation.unschedule", "conversation", gone.ConversationID, "Hủy tin hẹn gửi cho khách lúc "+gone.SendAt.In(tenantLocation(person.tenantID)).Format(inboxWhen))
	}
	c.Status(http.StatusNoContent)
}

// scheduledMessage is a message that waits for its time, for the chat's tools.
type scheduledMessage struct {
	ID             string `json:"id"`
	ConversationID string `json:"conversation_id"`
	CustomerName   string `json:"customer_name"`
	ChannelName    string `json:"channel_name"`
	ChannelType    string `json:"channel_type"`
	Text           string `json:"text"`
	SendAt         string `json:"send_at"`
	// When is SendAt as a member says it, Title that with whom it is for.
	When  string `json:"when"`
	Title string `json:"title"`
}

// ListScheduledMessages lists what the member scheduled for customers and has
// not gone out, the next one first.
func ListScheduledMessages(c *gin.Context) {
	messages, err := scheduledMessages(c.Request.Context(), requestPerson(c), "")
	if err != nil {
		inboxFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"messages": messages})
}

func scheduledMessages(ctx context.Context, person workspacePerson, conversationID string) ([]scheduledMessage, error) {
	views := []scheduledMessage{}
	if inboxSender == nil {
		return views, nil
	}
	rows, err := inboxSender.Scheduled(ctx, person.tenantID, person.userID, conversationID)
	if err != nil || len(rows) == 0 {
		return views, err
	}
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.ConversationID
	}
	var about []struct{ ID, CustomerName, Name, ChannelType string }
	if err := db.DB.WithContext(ctx).Table("conversations AS v").Select("v.id, v.customer_name, c.name, c.channel_type").
		Joins("LEFT JOIN channels c ON c.id = v.channel_id").Where("v.tenant_id = ? AND v.id IN ?", person.tenantID, ids).Scan(&about).Error; err != nil {
		return nil, err
	}
	zone := tenantLocation(person.tenantID)
	for _, row := range rows {
		at := row.SendAt.In(zone)
		view := scheduledMessage{ID: row.ID, ConversationID: row.ConversationID, Text: row.Text, SendAt: at.Format(time.RFC3339), When: at.Format(inboxWhen)}
		for _, conversation := range about {
			if conversation.ID == row.ConversationID {
				view.CustomerName, view.ChannelName, view.ChannelType = conversation.CustomerName, conversation.Name, conversation.ChannelType
			}
		}
		view.Title = view.When + ", " + cmp.Or(view.CustomerName, "khách") + ": " + dongNghiepShort(strings.Join(strings.Fields(row.Text), " "), 80)
		views = append(views, view)
	}
	return views, nil
}

// ReadConversation notes how far the member has read. It never goes back.
func ReadConversation(c *gin.Context) {
	var in struct {
		Until string `json:"until"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<10)
	if c.ShouldBindJSON(&in) != nil || in.Until == "" {
		inboxFail(c, inbox.ErrInvalid)
		return
	}
	ctx, person := c.Request.Context(), requestPerson(c)
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Holds the conversation: one deleted now takes this row with it.
		var conversation models.Conversation
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("id").Where("id = ? AND tenant_id = ?", c.Param("conversationId"), person.tenantID).Take(&conversation).Error; err != nil {
			return err
		}
		var until models.Message
		if err := tx.Select("sent_at").Where("id = ? AND conversation_id = ?", in.Until, conversation.ID).Take(&until).Error; err != nil {
			return err
		}
		row := models.InboxRead{TenantID: person.tenantID, UserID: person.userID, ConversationID: conversation.ID, ReadAt: until.SentAt}
		return tx.Clauses(clause.OnConflict{DoUpdates: clause.Assignments(map[string]any{"read_at": gorm.Expr("GREATEST(read_at, VALUES(read_at))")})}).Create(&row).Error
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = inbox.ErrNotFound
	}
	if err != nil {
		inboxFail(c, err)
		return
	}
	// Nobody else is told: it changes only this member's own count.
	c.Status(http.StatusNoContent)
}

// ListConversationThreads lists the chats with the assistant beside a
// conversation. Of a colleague's, which is private, it only says that it is
// there and what it is at.
func ListConversationThreads(c *gin.Context) {
	ctx, person, conversationID := c.Request.Context(), requestPerson(c), c.Param("conversationId")
	conn := db.DB.WithContext(ctx)
	if err := conn.Select("id").Where("id = ? AND tenant_id = ?", conversationID, person.tenantID).Take(&models.Conversation{}).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			err = inbox.ErrNotFound
		}
		inboxFail(c, err)
		return
	}
	threads, err := appchat.Store{DB: db.DB}.Beside(ctx, person.tenantID, "", []string{conversationID})
	if err != nil {
		inboxFail(c, err)
		return
	}
	var owners, ids []string
	for _, thread := range threads {
		owners, ids = append(owners, thread.UserID), append(ids, thread.ID)
	}
	var sent []struct {
		ThreadID string
		At       time.Time
	}
	if len(ids) > 0 {
		if err := conn.Model(&models.InboxOutgoing{}).Select("thread_id, MAX(updated_at) AS at").
			Where("tenant_id = ? AND conversation_id = ? AND thread_id IN ? AND status = ?", person.tenantID, conversationID, ids, inbox.Sent).Group("thread_id").Scan(&sent).Error; err != nil {
			inboxFail(c, err)
			return
		}
	}
	names, views := loadAgentTaskUserNames(ctx, owners), make([]gin.H, len(threads))
	for i, thread := range threads {
		view := gin.H{"id": thread.ID, "anchor_message_id": thread.AnchorMessageID, "state": thread.State, "updated_at": thread.UpdatedAt,
			"owner": inboxSentBy{thread.UserID, names[thread.UserID]}, "mine": thread.UserID == person.userID,
			"title": "", "agent_names": []string{}, "last_text": "", "news": false, "sent_at": nil}
		if thread.UserID == person.userID {
			view["title"], view["agent_names"], view["last_text"], view["news"] = thread.Title, thread.Agents, thread.Last, thread.NewsAt != nil
			for _, message := range sent {
				if message.ThreadID == thread.ID {
					view["sent_at"] = message.At
				}
			}
		}
		views[i] = view
	}
	c.JSON(http.StatusOK, gin.H{"threads": views})
}

// forgetInbox removes what the inbox keeps of conversations just deleted in tx.
func forgetInbox(tx *gorm.DB, tenantID string, conversationIDs []string) error {
	if len(conversationIDs) == 0 || !hasHandlerTable(tx, &models.InboxOutgoing{}) {
		return nil
	}
	return inbox.DeleteConversations(tx, tenantID, conversationIDs)
}
