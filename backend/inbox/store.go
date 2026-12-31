package inbox

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/realtime"
)

// Service queues and sends messages. One per process.
type Service struct {
	DB     *gorm.DB
	Routes map[string]Route // by channel type
	// FilesRoot is where conversations keep their files.
	FilesRoot string
	// Tell has a member know that a message they scheduled did not go out, or
	// may not have. claim, in the transaction that tells them, is true once.
	// An error asks for it again.
	Tell func(ctx context.Context, row models.InboxOutgoing, claim func(tx *gorm.DB) (bool, error)) error

	kick chan struct{}
}

// New returns the service; Run starts sending.
func New(conn *gorm.DB, routes map[string]Route) *Service {
	return &Service{DB: conn, Routes: routes, FilesRoot: "/var/lib/cqa/files", kick: make(chan struct{}, 1)}
}

// NewFile is a file to send.
type NewFile struct {
	Name string
	Data []byte
}

// Request is one press of send.
type Request struct {
	TenantID, UserID, SenderName string
	ConversationID, ClientID     string
	Text, ThreadID               string
	Files                        []NewFile
	// SendAt schedules the text, for the member can take it back until then;
	// zero for at once.
	SendAt time.Time
	// Replaces is a message the member scheduled in this conversation: it is
	// taken back and this one takes its place, or neither happens.
	Replaces string
}

// Ability is what the member can send into the conversation.
func (s *Service) Ability(ctx context.Context, userID string, conversation models.Conversation) (Ability, error) {
	var channel models.Channel
	err := s.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", conversation.ChannelID, conversation.TenantID).Take(&channel).Error
	if err != nil {
		return Ability{}, err
	}
	return s.ability(ctx, s.DB, userID, channel, conversation)
}

// ZaloAccount is whose Zalo a channel's account is, for one member.
type ZaloAccount struct {
	Kind    string // AccountMine, AccountStaff, AccountCompany, "" for a channel that is no Zalo
	OwnerID string // the member a staff account belongs to
}

// AccountsFor says whose Zalo the channels of a workspace are for the member,
// by channel: the one answer for what they may send and the label they see.
func AccountsFor(conn *gorm.DB, userID string, channels ...models.Channel) (map[string]ZaloAccount, error) {
	owners, err := db.StaffZaloOwners(conn, channels...)
	if err != nil {
		return nil, err
	}
	accounts := make(map[string]ZaloAccount, len(channels))
	for _, channel := range channels {
		switch owner := owners[channel.ID]; {
		case channel.StaffZalo() && owner != "" && owner == userID:
			accounts[channel.ID] = ZaloAccount{Kind: AccountMine, OwnerID: owner}
		case channel.StaffZalo():
			accounts[channel.ID] = ZaloAccount{Kind: AccountStaff, OwnerID: owner}
		case channel.ChannelType == "personal_zalo_import", channel.ChannelType == "zalo_oa":
			accounts[channel.ID] = ZaloAccount{Kind: AccountCompany}
		}
	}
	return accounts, nil
}

// refuses is why the member may not write with an account, "" when they may.
// Their own Zalo is theirs alone: no role writes with a colleague's.
func refuses(ctx context.Context, tenantID, userID, account string) (string, error) {
	if account == AccountStaff {
		return ReasonStaffAccount, nil
	}
	may, err := agents.MemberRights(ctx, tenantID, userID)
	switch {
	case err != nil:
		return "", err
	case !may(models.PermMessages, "w"):
		return ReasonNoPermission, nil
	case account == AccountCompany && !may(models.PermCompanyZalo, "w"):
		return ReasonCompanyAccount, nil
	}
	return "", nil
}

// ability is asked when a message is written and again when its turn comes: in
// between, the member, the account or the channel can have changed.
func (s *Service) ability(ctx context.Context, conn *gorm.DB, userID string, channel models.Channel, conversation models.Conversation) (Ability, error) {
	accounts, err := AccountsFor(conn.WithContext(ctx), userID, channel)
	if err != nil {
		return Ability{}, err
	}
	account := accounts[channel.ID]
	refused, err := refuses(ctx, channel.TenantID, userID, account.Kind)
	if err != nil {
		return Ability{}, err
	}
	able, err := s.takes(ctx, conn, channel, conversation)
	able.Account, able.OwnerID = account.Kind, account.OwnerID
	if refused != "" {
		able.Allowed, able.Reason = false, refused
	}
	return able, err
}

// takes is what the conversation takes, whoever sends it.
func (s *Service) takes(ctx context.Context, conn *gorm.DB, channel models.Channel, conversation models.Conversation) (Ability, error) {
	route, ok := s.Routes[channel.ChannelType]
	if !ok {
		return Ability{Reason: ReasonUnsupported, Accept: []string{}}, nil
	}
	if !channel.IsActive {
		return Ability{Reason: ReasonChannelOff, Accept: []string{}}, nil
	}
	able, err := route.Ability(ctx, conn, channel, conversation)
	able.Allowed = err == nil && able.Reason == ""
	able.SenderName, able.folder = channel.Name, route.Folder()
	if able.Accept == nil {
		able.Accept = []string{}
	}
	return able, err
}

// Check tells whether Send would take the request now, and what the
// conversation takes. It sends nothing.
func (s *Service) Check(ctx context.Context, in Request) (Ability, error) {
	_, able, rows, err := s.check(ctx, in)
	if err == nil && len(rows) == 0 {
		err = ErrInvalid
	}
	return able, err
}

func (s *Service) check(ctx context.Context, in Request) (conversation models.Conversation, able Ability, rows []models.InboxOutgoing, err error) {
	in.Text = strings.TrimSpace(in.Text)
	if in.ClientID == "" || len(in.ClientID) > 64 || strings.ContainsRune(in.Text, 0) {
		return conversation, able, nil, ErrInvalid
	}
	if err = found(s.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", in.ConversationID, in.TenantID).Take(&conversation).Error); err != nil {
		return conversation, able, nil, err
	}
	if able, err = s.Ability(ctx, in.UserID, conversation); err != nil {
		return conversation, able, nil, err
	}
	if !able.Allowed {
		return conversation, able, nil, CannotSend{able.Reason}
	}
	if err := in.when(time.Now()); err != nil {
		return conversation, able, nil, err
	}
	rows, err = s.rows(in, conversation, able)
	return conversation, able, rows, err
}

// Send queues the messages of a request. The same request again only sends
// those of its messages that failed, or whose fate is unknown.
func (s *Service) Send(ctx context.Context, in Request) ([]models.InboxOutgoing, error) {
	conversation, _, rows, err := s.check(ctx, in)
	if err != nil {
		return nil, err
	}
	var saved []models.InboxOutgoing
	written, created := []string{}, false
	err = db.TransactionRetryingDeadlock(s.DB.WithContext(ctx), func(tx *gorm.DB) error {
		// Keeps a delete of the conversation from passing this by.
		if err := found(tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("id").Where("id = ?", conversation.ID).Take(&models.Conversation{}).Error); err != nil {
			return err
		}
		// Looked for without a lock: one on a request that is not there would
		// hold up the requests of everybody else.
		created = false
		var before []models.InboxOutgoing
		var ids []string
		if err := s.request(tx, in).Model(&models.InboxOutgoing{}).Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) > 0 {
			if err := tx.Where("id IN ?", ids).Order("seq").Clauses(clause.Locking{Strength: "UPDATE"}).Find(&before).Error; err != nil {
				return err
			}
		}
		if len(before) > 0 {
			if before[0].ConversationID != conversation.ID {
				return ErrInvalid
			}
			saved = before
			return again(tx, saved, in.SendAt)
		}
		if len(rows) == 0 {
			return ErrInvalid
		}
		if in.Replaces != "" {
			old := tx.Where("id = ? AND tenant_id = ? AND user_id = ? AND conversation_id = ? AND status = ?", in.Replaces, in.TenantID, in.UserID, conversation.ID, Scheduled).
				Delete(&models.InboxOutgoing{})
			if old.Error != nil {
				return old.Error
			}
			if old.RowsAffected == 0 {
				return ErrTooLate
			}
		}
		for i, row := range rows {
			if row.Kind == Text || slices.Contains(written, row.FilePath) {
				continue
			}
			if err := s.write(row.FilePath, in.Files[i-(len(rows)-len(in.Files))].Data); err != nil {
				return err
			}
			written = append(written, row.FilePath)
		}
		saved, created = rows, true
		return tx.Create(&rows).Error
	})
	if err != nil || !created {
		for _, path := range written {
			s.remove(path)
		}
	}
	if err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) || strings.Contains(err.Error(), "Error 1062") {
			// The same press came twice at once: the other one has it.
			err = s.request(s.DB.WithContext(ctx), in).Order("seq").Find(&saved).Error
		}
		if err != nil {
			return nil, err
		}
	}
	s.Kick()
	changed(in.TenantID)
	return slices.DeleteFunc(saved, func(row models.InboxOutgoing) bool { return row.Status == Sent }), nil
}

// when checks the time a request is to be sent at.
func (in Request) when(now time.Time) error {
	switch {
	case in.SendAt.IsZero():
		return nil
	case !in.SendAt.After(now) || in.SendAt.After(now.Add(MaxAhead)):
		return ErrWhen
	case len(in.Files) > 0: // words only
		return ErrInvalid
	}
	return nil
}

// timed has a row wait for at, or for its turn when at is zero. A scheduled one
// counts as queued since its time, however late a server comes to it: how long
// it may wait then (waitFor) begins at the time the member was promised.
func timed(row *models.InboxOutgoing, at, now time.Time) {
	row.Status, row.SendAt, row.Told = Queued, nil, false
	row.NextAt, row.QueuedAt, row.UpdatedAt = now, now, now
	if !at.IsZero() {
		at = at.UTC().Truncate(time.Millisecond)
		row.Status, row.SendAt, row.NextAt, row.QueuedAt = Scheduled, &at, at, at
	}
}

func (s *Service) request(tx *gorm.DB, in Request) *gorm.DB {
	return tx.Where("tenant_id = ? AND user_id = ? AND client_id = ?", in.TenantID, in.UserID, in.ClientID)
}

// again puts the messages that did not certainly arrive back in the queue, or
// has them wait for at.
func again(tx *gorm.DB, rows []models.InboxOutgoing, at time.Time) error {
	now := time.Now().UTC()
	for i := range rows {
		row := &rows[i]
		if row.Status != Failed && row.Status != Unknown {
			continue
		}
		row.Error, row.Tried = "", false
		row.Attempt++
		timed(row, at, now)
		if err := tx.Model(row).Select("status", "error", "tried", "attempt", "send_at", "told", "next_at", "queued_at", "updated_at").Updates(row).Error; err != nil {
			return err
		}
	}
	return nil
}

// rows are the messages of a request: its text first, then each file.
func (s *Service) rows(in Request, conversation models.Conversation, able Ability) ([]models.InboxOutgoing, error) {
	if utf8.RuneCountInString(in.Text) > able.MaxText || len(in.Files) > able.MaxFiles {
		return nil, ErrInvalid
	}
	now := time.Now().UTC()
	rows := []models.InboxOutgoing{}
	add := func(row models.InboxOutgoing) {
		row.ID = cmp.Or(row.ID, uuid.NewString())
		row.TenantID, row.UserID, row.ClientID, row.Seq = in.TenantID, in.UserID, in.ClientID, len(rows)
		row.ConversationID, row.ChannelID = conversation.ID, conversation.ChannelID
		row.SenderName, row.ThreadID = in.SenderName, in.ThreadID
		row.Attempt, row.CreatedAt = 1, now
		timed(&row, in.SendAt, now)
		rows = append(rows, row)
	}
	if in.Text != "" {
		add(models.InboxOutgoing{Kind: Text, Text: in.Text})
	}
	total := 0
	for _, file := range in.Files {
		if total += len(file.Data); total > able.MaxTotalMB<<20 {
			return nil, ErrTooLarge
		}
		name, kind, err := checkFile(file, able)
		if err != nil {
			return nil, err
		}
		id := uuid.NewString()
		add(models.InboxOutgoing{ID: id, Kind: kind, FileName: name, FileSize: int64(len(file.Data)),
			FilePath: filepath.ToSlash(filepath.Join(in.TenantID, conversation.ID, able.folder, id+strings.ToLower(filepath.Ext(name))))})
	}
	return rows, nil
}

func (s *Service) write(path string, data []byte) error {
	full := filepath.Join(s.FilesRoot, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	return os.WriteFile(full, data, 0o644)
}

func (s *Service) remove(path string) {
	if path == "" {
		return
	}
	if err := os.Remove(filepath.Join(s.FilesRoot, filepath.FromSlash(path))); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("[inbox] remove file: %v", err)
	}
}

// Waiting are the messages of a conversation that are not in it yet.
func (s *Service) Waiting(ctx context.Context, tenantID, conversationID string) ([]models.InboxOutgoing, error) {
	rows := []models.InboxOutgoing{}
	err := s.DB.WithContext(ctx).Where("tenant_id = ? AND conversation_id = ? AND status <> ?", tenantID, conversationID, Sent).
		Order("created_at, seq").Limit(100).Find(&rows).Error
	return rows, err
}

// Scheduled are the messages that wait for their time, the next one first: of a
// member, of a conversation, or of a member in one.
func (s *Service) Scheduled(ctx context.Context, tenantID, userID, conversationID string) ([]models.InboxOutgoing, error) {
	query := s.DB.WithContext(ctx).Where("tenant_id = ? AND status = ?", tenantID, Scheduled)
	if userID != "" {
		query = query.Where("user_id = ?", userID)
	}
	if conversationID != "" {
		query = query.Where("conversation_id = ?", conversationID)
	}
	rows := []models.InboxOutgoing{}
	err := query.Order("send_at, created_at, id").Limit(200).Find(&rows).Error
	return rows, err
}

// Expected counts the messages a member scheduled of which it is not known yet
// that they went out, or told them that they did not.
func (s *Service) Expected(ctx context.Context, tenantID, userID string) (n int64, err error) {
	err = s.DB.WithContext(ctx).Model(&models.InboxOutgoing{}).
		Where("tenant_id = ? AND user_id = ? AND send_at IS NOT NULL AND told = ? AND status <> ?", tenantID, userID, false, Sent).Count(&n).Error
	return n, err
}

// Discard removes a message of the member that is not being sent, and returns
// it. ErrTooLate: a scheduled one is on its way or was sent.
func (s *Service) Discard(ctx context.Context, tenantID, userID, conversationID, id string) (models.InboxOutgoing, error) {
	var row models.InboxOutgoing
	mine := s.DB.WithContext(ctx).Where("id = ? AND tenant_id = ? AND user_id = ? AND conversation_id = ?", id, tenantID, userID, conversationID)
	if err := found(mine.Take(&row).Error); err != nil {
		return row, err
	}
	// Who takes a scheduled message back is told that the customer will not get
	// it, which nobody knows of one that was handed to the channel.
	gone := s.DB.WithContext(ctx).Where("id = ? AND status IN ?", row.ID, []string{Scheduled, Queued, Failed, Unknown}).
		Where("NOT (status = ? AND tried AND send_at IS NOT NULL)", Queued).Delete(&models.InboxOutgoing{})
	if gone.Error != nil {
		return row, gone.Error
	}
	if gone.RowsAffected == 0 {
		if row.SendAt != nil {
			return row, ErrTooLate
		}
		return row, ErrNotFound
	}
	s.remove(row.FilePath)
	changed(tenantID)
	return row, nil
}

// record puts a delivered message into its conversation. The channel's own copy
// of it may have come first, or comes later: either way there is one message.
func (s *Service) record(ctx context.Context, raw map[string]any, row models.InboxOutgoing, messageID string, began, at time.Time) error {
	raw["cqa_source"] = "staff"
	raw["cqa_sent_by"] = map[string]string{"id": row.UserID, "name": row.SenderName}
	raw["cqa_client_id"] = row.ClientID
	if mode, awaits := raw[engine.AwaitsCopy]; awaits {
		raw[engine.AwaitsCopy] = began.UnixMilli()
		if messageID != "" && mode == engine.CopyUnlessNamed {
			delete(raw, engine.AwaitsCopy)
		}
	}
	content, attachments := row.Text, []channels.Attachment{}
	if row.Kind != Text {
		attachments = append(attachments, channels.Attachment{Type: row.Kind, Name: row.FileName, LocalPath: row.FilePath})
		if row.Kind == File {
			content = row.FileName
		}
	}
	rawJSON, err := json.Marshal(raw)
	if err != nil {
		return err
	}
	attachmentsJSON, err := json.Marshal(attachments)
	if err != nil {
		return err
	}
	if messageID == "" {
		messageID = "cqa:" + row.ID
	}
	return db.TransactionRetryingDeadlock(s.DB.WithContext(ctx), func(tx *gorm.DB) error {
		var conversation models.Conversation
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id = ?", row.ConversationID).Take(&conversation).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return tx.Where("id = ?", row.ID).Delete(&models.InboxOutgoing{}).Error // deleted meanwhile
		}
		if err != nil {
			return err
		}
		if raw[engine.AwaitsCopy] != nil {
			early, err := earlyCopy(tx, row, messageID, content, began, at)
			if err != nil {
				return err
			}
			if early != "" {
				messageID = early
				delete(raw, engine.AwaitsCopy)
				if rawJSON, err = json.Marshal(raw); err != nil {
					return err
				}
			} else if raw[engine.AwaitsCopy] != nil {
				// The same words sent twice: the copy of this one settled with the
				// other, whose own copy is left for this one.
				var taken int64
				if err := tx.Model(&models.Message{}).Where("tenant_id = ? AND conversation_id = ? AND external_message_id = ?", row.TenantID, row.ConversationID, messageID).Count(&taken).Error; err != nil {
					return err
				}
				if taken > 0 {
					messageID = "cqa:" + row.ID
				}
			}
		}
		message := models.Message{ID: uuid.NewString(), TenantID: row.TenantID, ConversationID: row.ConversationID, ExternalMessageID: messageID,
			SenderType: "agent", SenderName: row.SenderName, Content: content, ContentType: row.Kind, Attachments: string(attachmentsJSON),
			SentAt: at, RawData: string(rawJSON), CreatedAt: time.Now()}
		update := clause.Set{
			{Column: clause.Column{Name: "sender_name"}, Value: row.SenderName},
			{Column: clause.Column{Name: "raw_data"}, Value: gorm.Expr("JSON_MERGE_PATCH(IF(JSON_TYPE(raw_data) = 'OBJECT', raw_data, '{}'), CAST(? AS JSON))", string(rawJSON))},
		}
		if row.Kind != Text {
			update = append(update, clause.Assignment{Column: clause.Column{Name: "attachments"}, Value: gorm.Expr("CAST(? AS JSON)", string(attachmentsJSON))})
		}
		done := tx.Clauses(clause.OnConflict{DoUpdates: update}).Create(&message)
		if done.Error != nil {
			return done.Error
		}
		if done.RowsAffected == 1 { // 2 when the message was there
			if err := tx.Model(&models.Conversation{}).Where("id = ?", row.ConversationID).UpdateColumns(map[string]any{
				"message_count":   gorm.Expr("message_count + 1"),
				"last_message_at": gorm.Expr("GREATEST(COALESCE(last_message_at, ?), ?)", at, at),
			}).Error; err != nil {
				return err
			}
		}
		return tx.Model(&models.InboxOutgoing{}).Where("id = ?", row.ID).Updates(map[string]any{
			"status": Sent, "error": "", "text": "", "file_name": "", "file_path": "", "updated_at": time.Now().UTC(),
		}).Error
	})
}

// earlyCopy is the ID of the channel's own copy of a message just delivered,
// when a sync brought it before the message was recorded.
func earlyCopy(tx *gorm.DB, row models.InboxOutgoing, messageID, content string, began, at time.Time) (string, error) {
	var copies []models.Message
	if err := tx.Select("external_message_id", "content", "content_type", "attachments", "sent_at").
		Where("tenant_id = ? AND conversation_id = ? AND sender_type = 'agent'", row.TenantID, row.ConversationID).
		Where("sent_at BETWEEN ? AND ?", began.Add(-engine.CopyMargin), at.Add(engine.CopyMargin)).
		Where("NOT JSON_CONTAINS_PATH(COALESCE(raw_data, '{}'), 'one', '$.cqa_client_id')").Find(&copies).Error; err != nil {
		return "", err
	}
	for _, m := range copies {
		if m.ExternalMessageID == messageID {
			return messageID, nil
		}
	}
	mine := engine.NearestSent(copies, func(m models.Message) bool {
		found := channels.SyncedMessage{Content: m.Content, ContentType: m.ContentType}
		_ = json.Unmarshal([]byte(m.Attachments), &found.Attachments)
		return engine.SameSentMessage(row.Kind, content, found)
	}, at)
	if mine == nil {
		return "", nil
	}
	return mine.ExternalMessageID, nil
}

// DeleteConversations removes what the inbox keeps of conversations being
// deleted, in tx. Their files go with the conversation's folder. A message that
// was to go out by itself stays until its member was told that it will not, or
// may have; one being sent in this moment ends as any other.
func DeleteConversations(tx *gorm.DB, tenantID string, ids []string) error {
	for part := range slices.Chunk(ids, 500) {
		theirs := tx.Where("tenant_id = ? AND conversation_id IN ?", tenantID, part).Session(&gorm.Session{})
		gone := gorm.Expr("CASE WHEN status = ? OR (status = ? AND tried) THEN ? ELSE ? END", Unknown, Queued, Unknown, Failed)
		if err := theirs.Model(&models.InboxOutgoing{}).Where("send_at IS NOT NULL AND told = ? AND status NOT IN ?", false, []string{Sending, Sent}).
			Updates(map[string]any{"status": gone, "error": CodeConversationGone, "updated_at": time.Now().UTC()}).Error; err != nil {
			return err
		}
		if err := errors.Join(theirs.Where("NOT (send_at IS NOT NULL AND told = ? AND (error = ? OR status = ?))", false, CodeConversationGone, Sending).Delete(&models.InboxOutgoing{}).Error,
			theirs.Delete(&models.InboxRead{}).Error); err != nil {
			return err
		}
		if err := tx.Model(&models.AppChat{}).Where("tenant_id = ? AND conversation_id IN ?", tenantID, part).
			UpdateColumns(map[string]any{"conversation_id": "", "anchor_message_id": ""}).Error; err != nil {
			return err
		}
	}
	return nil
}

// DeleteMember removes what a member who leaves had read, and what they had
// not sent yet; its files are removed by RemoveFiles once tx is through. What
// they sent stays in the conversations.
func DeleteMember(tx *gorm.DB, tenantID, userID string) (files []string, err error) {
	// One being sent right now becomes a message of its conversation.
	unsent := tx.Where("tenant_id = ? AND user_id = ? AND status <> ?", tenantID, userID, Sending).Session(&gorm.Session{})
	if err := unsent.Clauses(clause.Locking{Strength: "UPDATE"}).Model(&models.InboxOutgoing{}).Where("file_path <> ''").Pluck("file_path", &files).Error; err != nil {
		return nil, err
	}
	return files, errors.Join(unsent.Delete(&models.InboxOutgoing{}).Error,
		tx.Where("tenant_id = ? AND user_id = ?", tenantID, userID).Delete(&models.InboxRead{}).Error)
}

// RemoveFiles removes files that no message has.
func (s *Service) RemoveFiles(paths []string) {
	for _, path := range paths {
		s.remove(path)
	}
}

func changed(tenantID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	realtime.Publish(ctx, tenantID, realtime.EventInboxUpdated)
}

func found(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	return err
}
