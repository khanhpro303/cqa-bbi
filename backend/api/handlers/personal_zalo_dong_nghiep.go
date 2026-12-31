package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Đồng nghiệp: staff assign, follow up and check internal work by chatting
// with the staff agent of a personal Zalo or Zalo OA channel. The agent
// reads every message itself and acts only through the internal_work_* MCP
// tools (dong_nghiep_mcp.go); nothing here reads the text of a message.
// Before the agent runs, the files and Zalo tags of a verified staff message
// are kept for 30 minutes so internal_work_plan can attach and resolve them.

const (
	// dongNghiepDraftMinutes is how long a plan waits for the assigner.
	dongNghiepDraftMinutes = 30
	// dongNghiepInboxMinutes is how long sent files and tags stay usable.
	dongNghiepInboxMinutes = 30
	dongNghiepInboxTags    = 20
)

var errDongNghiepStale = errors.New("dong nghiep session changed concurrently")

type dongNghiepScope struct {
	channel models.Channel
	agent   agents.Agent
	binding string
	// internbot: the channel is an Internbot that answers this staff member
	// itself (internbotWorkMCPScope), not a bot that answers customers.
	internbot bool
}

// serves reports whether channel still answers staff the way the scope says.
func (s dongNghiepScope) serves(channel models.Channel) bool {
	if s.internbot {
		return internbotAnswersStaff(channel)
	}
	return dongNghiepChannelEnabled(channel)
}

func loadDongNghiepScope(ctx context.Context, req personalZaloChatbotRequest) (dongNghiepScope, bool, error) {
	channel, err := loadDongNghiepChannel(db.DB.WithContext(ctx), req, "personal_zalo_import", dongNghiepChannelEnabled)
	if err != nil || channel.ID == "" {
		return dongNghiepScope{}, false, err
	}
	return dongNghiepScopeForChannel(ctx, channel)
}

// loadDongNghiepChannel is the channel of req when it is active and open
// accepts it, else an empty one.
func loadDongNghiepChannel(database *gorm.DB, req personalZaloChatbotRequest, channelType string, open func(models.Channel) bool) (models.Channel, error) {
	var channel models.Channel
	err := database.Where("id = ? AND tenant_id = ? AND channel_type = ? AND is_active = ? AND external_id = ?",
		req.ChannelID, req.TenantID, channelType, true, req.AccountExternalID).Take(&channel).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return models.Channel{}, nil
	}
	if err != nil || !open(channel) {
		return models.Channel{}, err
	}
	if channelType == "personal_zalo_import" && !personalZaloIdentityAccountMatches(channel, req) {
		return models.Channel{}, nil
	}
	if channelType == "zalo_oa" && (req.ThreadType != personalZaloThreadUser || req.ThreadID != req.SenderID ||
		!personalZaloUIDPattern.MatchString(req.SenderID) || req.SenderID == req.AccountExternalID) {
		return models.Channel{}, nil
	}
	return channel, nil
}

func dongNghiepChannelEnabled(channel models.Channel) bool {
	return channel.IsActive && (channel.ChannelType == "personal_zalo_import" && channel.PersonalZaloAutoReplyEnabled ||
		channel.ChannelType == "zalo_oa" && channel.AutoReplyEnabled)
}

func dongNghiepScopeForChannel(ctx context.Context, channel models.Channel) (dongNghiepScope, bool, error) {
	scope := dongNghiepScope{channel: channel}
	plan, err := agents.PlanTurn(ctx, channel.TenantID, channel.ID, agents.TierPrivate)
	if err != nil || plan.Mode != agents.ModeAgent {
		return scope, false, err
	}
	var candidates []agents.Agent
	for _, agent := range plan.Selection.Candidates {
		if agent.Audience == agents.AudienceStaff && agent.HasTool(agents.ToolInternalWorkCommit) {
			candidates = append(candidates, agent)
		}
	}
	if len(candidates) != 1 {
		return scope, false, nil
	}
	scope.agent = candidates[0]
	scope.binding = personalZaloIdentityDigest(strings.Join([]string{
		"dong_nghiep", scope.agent.ID, scope.agent.Key, scope.channel.ID,
	}, "\x00"))
	return scope, true, nil
}

func dongNghiepSessionID(req personalZaloChatbotRequest) string {
	return dongNghiepSessionKey(req.TenantID, req.ChannelID, req.AccountExternalID, req.SenderID)
}

func dongNghiepSessionKey(tenantID, channelID, account, sender string) string {
	return personalZaloIdentityDigest(strings.Join([]string{
		"dong_nghiep", tenantID, channelID, account, sender,
	}, "\x00"))
}

// dongNghiepTurnID is stable for one personal Zalo gateway message, also
// when the gateway retries it.
func dongNghiepTurnID(req personalZaloChatbotRequest) string {
	return "pz-" + personalZaloIdentityDigest(strings.Join([]string{"dong_nghiep_turn",
		req.TenantID, req.ChannelID, req.AccountExternalID, req.ThreadType, req.ThreadID, req.SenderID, req.MessageID,
	}, "\x00"))
}

// personalZaloTurnStart is when the first message of a turn was sent, in Unix
// milliseconds; 0 when a time is missing.
func personalZaloTurnStart(req personalZaloChatbotRequest) int64 {
	first := req.SentAt
	for _, message := range req.TurnMessages {
		if message.SentAt.Before(first) {
			first = message.SentAt
		}
	}
	return max(first.UnixMilli(), 0)
}

// dongNghiepStaffName is the whitelist name of a verified staff identity.
func dongNghiepStaffName(ctx context.Context, tenantID, whitelistID string) string {
	var row models.ZaloWhitelist
	if whitelistID == "" || db.DB.WithContext(ctx).Select("name").
		Where("tenant_id = ? AND id = ?", tenantID, whitelistID).Take(&row).Error != nil {
		return ""
	}
	return row.Name
}

// dongNghiepInbox is DongNghiepSession.Inbox: what the sender recently sent
// besides text, for the agent's tools.
type dongNghiepInbox struct {
	Files    []dongNghiepInboxFile    `json:"files,omitempty"`
	Mentions []dongNghiepInboxMention `json:"mentions,omitempty"`
}

type dongNghiepInboxFile struct {
	ID     string                      `json:"id"`
	SentAt time.Time                   `json:"sent_at"`
	Source models.WorkAttachmentSource `json:"source"`
}

// dongNghiepInboxMention is a Zalo tag from the sender's message, resolved
// to the CQA user linked to that Zalo account on this channel (UserID empty:
// the tagged account is not linked to one staff member).
type dongNghiepInboxMention struct {
	SentAt      time.Time `json:"sent_at"`
	DisplayName string    `json:"display_name"`
	ZaloUserID  string    `json:"zalo_user_id"`
	UserID      string    `json:"user_id,omitempty"`
}

func decodeDongNghiepInbox(raw string, now time.Time) dongNghiepInbox {
	var inbox dongNghiepInbox
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &inbox)
	}
	cutoff := now.Add(-dongNghiepInboxMinutes * time.Minute)
	files := inbox.Files[:0]
	for _, file := range inbox.Files {
		if !file.SentAt.Before(cutoff) {
			files = append(files, file)
		}
	}
	mentions := inbox.Mentions[:0]
	for _, mention := range inbox.Mentions {
		if !mention.SentAt.Before(cutoff) {
			mentions = append(mentions, mention)
		}
	}
	inbox.Files, inbox.Mentions = files, mentions
	return inbox
}

func dongNghiepFileID(source models.WorkAttachmentSource) string {
	sum := sha256.Sum256([]byte(source.MessageID + "\x00" + source.URL))
	return "f" + hex.EncodeToString(sum[:])[:8]
}

// notePersonalZaloDongNghiep keeps the files and tags of a verified staff
// message on a Đồng nghiệp channel before the agent answers it.
func notePersonalZaloDongNghiep(ctx context.Context, req personalZaloChatbotRequest, now time.Time) error {
	if len(req.SourceAttachments) == 0 && len(req.Mentions) == 0 {
		return nil
	}
	scope, enabled, err := loadDongNghiepScope(ctx, req)
	if err != nil || !enabled {
		return err
	}
	approved, err := personalZaloThreadApproved(ctx, req)
	if err != nil || !approved {
		return err
	}
	_, err = recordDongNghiepInbox(ctx, scope, req.SenderID, req.SentAt, normalizeDongNghiepAttachments(req), req.Mentions, now)
	return err
}

// recordDongNghiepInbox stores the files and tags of one staff message. It
// reports whether the sender is a staff member Đồng nghiệp serves.
func recordDongNghiepInbox(ctx context.Context, scope dongNghiepScope, sender string, sentAt time.Time,
	files []models.WorkAttachmentSource, mentions []engine.InternalWorkMention, now time.Time) (bool, error) {
	database := db.DB.WithContext(ctx)
	userID, err := dongNghiepStaffUser(database, scope.channel, sender, false)
	if err != nil || userID == "" {
		return false, err
	}
	files = casework.StaffAttachments(files)
	if len(files) == 0 && len(mentions) == 0 {
		return true, nil
	}
	tags := make([]dongNghiepInboxMention, 0, len(mentions))
	for _, mention := range mentions {
		if strings.TrimSpace(mention.UserID) == "" {
			continue
		}
		linked, err := dongNghiepStaffUser(database, scope.channel, mention.UserID, false)
		if err != nil {
			return true, err
		}
		tags = append(tags, dongNghiepInboxMention{SentAt: sentAt, DisplayName: strings.TrimSpace(mention.DisplayName),
			ZaloUserID: mention.UserID, UserID: linked})
	}
	return true, updateDongNghiepSession(ctx, scope, sender, userID, now, func(row *models.DongNghiepSession) error {
		inbox := decodeDongNghiepInbox(row.Inbox, now)
		seen := make(map[string]bool, len(inbox.Files))
		for _, file := range inbox.Files {
			seen[file.ID] = true
		}
		for _, file := range files {
			id := dongNghiepFileID(file)
			if !seen[id] {
				seen[id] = true
				inbox.Files = append(inbox.Files, dongNghiepInboxFile{ID: id, SentAt: sentAt, Source: file})
			}
		}
		if extra := len(inbox.Files) - casework.ManagedMaxAttachments; extra > 0 {
			inbox.Files = inbox.Files[extra:]
		}
		inbox.Mentions = append(inbox.Mentions, tags...)
		if extra := len(inbox.Mentions) - dongNghiepInboxTags; extra > 0 {
			inbox.Mentions = inbox.Mentions[extra:]
		}
		encoded, err := json.Marshal(inbox)
		if err != nil {
			return err
		}
		row.Inbox = string(encoded)
		if sentAt.After(row.LastSentAt) {
			row.LastSentAt = sentAt.UTC().Truncate(time.Millisecond)
		}
		return nil
	})
}

// updateDongNghiepSession applies change to the sender's session row with
// optimistic locking. Another agent, channel binding or linked user starts
// from an empty row.
func updateDongNghiepSession(ctx context.Context, scope dongNghiepScope, sender, userID string, now time.Time,
	change func(*models.DongNghiepSession) error) error {
	database := db.DB.WithContext(ctx)
	key := dongNghiepSessionKey(scope.channel.TenantID, scope.channel.ID, scope.channel.ExternalID, sender)
	for attempt := 0; attempt < 4; attempt++ {
		var row models.DongNghiepSession
		err := database.Where("id = ?", key).Take(&row).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		previous := row.Revision
		if err != nil || row.Binding != scope.binding || row.UserID != userID {
			row = models.DongNghiepSession{ID: key, ExpiresAt: now.UTC(), LastSentAt: now.UTC().Truncate(time.Millisecond)}
		}
		row.TenantID, row.ChannelID = scope.channel.TenantID, scope.channel.ID
		row.AgentID, row.Binding, row.UserID = scope.agent.ID, scope.binding, userID
		if err := change(&row); err != nil {
			return err
		}
		row.Revision = previous + 1
		err = saveDongNghiepSession(database, previous, row)
		if !errors.Is(err, errDongNghiepStale) {
			return err
		}
	}
	return errDongNghiepStale
}

func saveDongNghiepSession(database *gorm.DB, previous uint64, row models.DongNghiepSession) error {
	var saved *gorm.DB
	if previous == 0 {
		saved = database.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
	} else {
		saved = database.Model(&models.DongNghiepSession{}).Where("id = ? AND revision = ?", row.ID, previous).
			Select("tenant_id", "channel_id", "agent_id", "binding", "user_id", "revision", "expires_at",
				"last_message_id", "last_sent_at", "draft", "inbox").
			Updates(&row)
	}
	if saved.Error != nil {
		return saved.Error
	}
	if saved.RowsAffected != 1 {
		return errDongNghiepStale
	}
	return nil
}

var dongNghiepStatusLabels = map[string]string{"open": "Cần làm", "in_progress": "Đang làm", "resolved": "Đã xong", "cancelled": "Đã hủy"}

// dongNghiepStaffUser resolves a current tenant member through an active,
// channel-bound staff whitelist, a verified identity link or their own Zalo.
// Ambiguity fails closed.
func dongNghiepStaffUser(database *gorm.DB, channel models.Channel, sender string, lock bool) (string, error) {
	lockRows := func(query *gorm.DB) *gorm.DB {
		if lock {
			return query.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		return query
	}
	var staff []models.ZaloWhitelist
	err := lockRows(database.Model(&models.ZaloWhitelist{})).Select("id", "user_id").
		Where("tenant_id = ? AND channel_id = ? AND zalo_user_id = ? AND status = ?",
			channel.TenantID, channel.ID, sender, "active").Find(&staff).Error
	if err != nil {
		return "", err
	}
	if len(staff) == 0 && channel.ChannelType == "personal_zalo_import" {
		var targetIDs []string
		err = lockRows(personalZaloIdentityLinks(database, channel)).
			Where("kind = ? AND sender_id = ? AND verified_at IS NOT NULL", personalZaloStaffIdentity, sender).
			Pluck("target_id", &targetIDs).Error
		if err != nil {
			return "", err
		}
		if len(targetIDs) > 0 {
			err = lockRows(personalZaloStaffOptions(database, channel)).Select("zalo_whitelist.id", "zalo_whitelist.user_id").
				Where("zalo_whitelist.id IN ?", targetIDs).Find(&staff).Error
			if err != nil {
				return "", err
			}
		}
		if len(staff) == 0 {
			if staff, err = ownZaloStaff(database, channel, sender, lock); err != nil {
				return "", err
			}
		}
	}
	userIDs := map[string]struct{}{}
	for _, item := range staff {
		if id := strings.TrimSpace(item.UserID); id != "" {
			userIDs[id] = struct{}{}
		}
	}
	if len(userIDs) != 1 {
		return "", nil
	}
	var userID string
	for id := range userIDs {
		userID = id
	}
	var member models.UserTenant
	err = lockRows(database.Model(&models.UserTenant{})).
		Where("tenant_id = ? AND user_id = ?", channel.TenantID, userID).Take(&member).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	return userID, err
}

func confirmDongNghiepStaff(tx *gorm.DB, req personalZaloChatbotRequest, scope dongNghiepScope, userID string) error {
	locked := tx.Clauses(clause.Locking{Strength: "SHARE"})
	channel, err := loadDongNghiepChannel(locked.Session(&gorm.Session{}), req, scope.channel.ChannelType, scope.serves)
	if err != nil {
		return err
	}
	if channel.ID == "" {
		return casework.ErrManagedForbidden
	}
	if err := confirmDongNghiepChannel(tx, channel, req, scope); err != nil {
		return err
	}
	linkedUser, err := dongNghiepStaffUser(tx, channel, req.SenderID, true)
	if err != nil {
		return err
	}
	if linkedUser != userID {
		return casework.ErrManagedForbidden
	}
	return nil
}

// confirmDongNghiepChannel checks inside a write that the same Đồng nghiệp
// agent still serves the channel, just read as channel, and the chat of req.
// Approving chats is for a bot that answers customers: an Internbot answers
// its staff without it.
func confirmDongNghiepChannel(tx *gorm.DB, channel models.Channel, req personalZaloChatbotRequest, scope dongNghiepScope) error {
	locked := tx.Clauses(clause.Locking{Strength: "SHARE"})
	active, err := agentswitch.Enabled(locked.Session(&gorm.Session{}), req.TenantID)
	if err != nil {
		return err
	}
	if !active {
		return casework.ErrManagedForbidden
	}
	if channel.ChannelType == "personal_zalo_import" && !scope.internbot {
		approved, err := personalZaloThreadApprovedFor(locked.Session(&gorm.Session{}), req)
		if err != nil {
			return err
		}
		if !approved {
			return casework.ErrManagedForbidden
		}
	}
	current, enabled, err := dongNghiepScopeForChannel(tx.Statement.Context, channel)
	if err != nil {
		return err
	}
	if !enabled || current.binding != scope.binding {
		return casework.ErrManagedForbidden
	}
	return nil
}

func normalizeDongNghiepAttachments(req personalZaloChatbotRequest) []models.WorkAttachmentSource {
	seen := map[string]bool{}
	out := make([]models.WorkAttachmentSource, 0, len(req.SourceAttachments))
	for _, item := range req.SourceAttachments {
		if item.MessageID != req.MessageID || item.URL == "" || seen[item.MessageID+"\x00"+item.URL] {
			continue
		}
		seen[item.MessageID+"\x00"+item.URL] = true
		out = append(out, item)
	}
	return out
}

func dongNghiepLocal(at time.Time, tenantID string) time.Time {
	return at.In(dongNghiepLocation(tenantID))
}

func dongNghiepLocation(tenantID string) *time.Location {
	location, err := time.LoadLocation(engine.TenantTimezone(tenantID))
	if err != nil {
		location = time.FixedZone("Asia/Ho_Chi_Minh", 7*60*60)
	}
	return location
}

func dongNghiepShort(text string, limit int) string {
	clean := strings.Join(strings.Fields(text), " ")
	runes := []rune(clean)
	if len(runes) <= limit {
		return clean
	}
	return strings.TrimSpace(string(runes[:limit-1])) + "…"
}

func managedWorkIDs(items []casework.ManagedWorkView) []string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	return ids
}

func dongNghiepEveryLabel(minutes int) string {
	switch minutes {
	case 60:
		return "lặp mỗi giờ tới khi xong"
	case 24 * 60:
		return "lặp mỗi ngày tới khi xong"
	case 7 * 24 * 60:
		return "lặp mỗi tuần tới khi xong"
	}
	return fmt.Sprintf("lặp mỗi %d phút tới khi xong", minutes)
}
