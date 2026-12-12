package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	dongNghiepDeliveryRole = "dong_nghiep"
	dongNghiepDraftMinutes = 30
)

var (
	errDongNghiepStale = errors.New("dong nghiep turn is stale")
	dongNghiepWorkRef  = regexp.MustCompile(`(?i)\bT\d{12}\b`)
	dongNghiepPromoRef = regexp.MustCompile(`(?i)\bKM[0-9]{3,8}\b`)
)

type dongNghiepScope struct {
	channel models.Channel
	agent   agents.Agent
	binding string
}

type dongNghiepDraft struct {
	StartedAt              time.Time                                `json:"started_at,omitempty"`
	Question               string                                   `json:"question,omitempty"`
	NoDue                  bool                                     `json:"no_due,omitempty"`
	Title                  string                                   `json:"title"`
	Detail                 string                                   `json:"detail"`
	AssigneeWhitelistIDs   []string                                 `json:"assignee_whitelist_ids"`
	ExpectedWhitelistUsers map[string]string                        `json:"expected_whitelist_users"`
	AssigneeNames          []string                                 `json:"assignee_names"`
	Attachments            []models.WorkAttachmentSource            `json:"attachments"`
	DueAt                  *time.Time                               `json:"due_at,omitempty"`
	RemindAt               *time.Time                               `json:"remind_at,omitempty"`
	GroupRequested         string                                   `json:"group_requested,omitempty"`
	DeliveryGroupID        string                                   `json:"delivery_group_id,omitempty"`
	DeliveryGroupZaloID    string                                   `json:"delivery_group_zalo_id,omitempty"`
	DeliveryGroupOAID      string                                   `json:"delivery_group_oa_id,omitempty"`
	DeliveryGroupAssignees map[string]casework.ManagedGroupAssignee `json:"delivery_group_assignees,omitempty"`
	// RemindExplicit is a reminder time the manager typed ("nhắc lúc 14:00").
	RemindExplicit       *time.Time `json:"remind_explicit,omitempty"`
	RemindBeforeMinutes  int        `json:"remind_before_minutes,omitempty"`
	ReminderEveryMinutes int        `json:"reminder_every_minutes,omitempty"`
	NoFiles              bool       `json:"no_files,omitempty"`
	FilesTrimmed         bool       `json:"files_trimmed,omitempty"`
	NoReminder           bool       `json:"no_reminder,omitempty"`
}

func loadDongNghiepScope(ctx context.Context, req personalZaloChatbotRequest) (dongNghiepScope, bool, error) {
	channel, err := loadDongNghiepChannel(db.DB.WithContext(ctx), req, "personal_zalo_import")
	if err != nil || channel.ID == "" {
		return dongNghiepScope{}, false, err
	}
	return dongNghiepScopeForChannel(ctx, channel)
}

func loadDongNghiepChannel(database *gorm.DB, req personalZaloChatbotRequest, channelType string) (models.Channel, error) {
	var channel models.Channel
	err := database.Where("id = ? AND tenant_id = ? AND channel_type = ? AND is_active = ? AND external_id = ?",
		req.ChannelID, req.TenantID, channelType, true, req.AccountExternalID).Take(&channel).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return models.Channel{}, nil
	}
	if err != nil || !dongNghiepChannelEnabled(channel) {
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
	active, err := dongNghiepMasterEnabled(db.DB.WithContext(ctx), channel.TenantID)
	if err != nil || !active {
		return scope, false, err
	}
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

func dongNghiepMasterEnabled(database *gorm.DB, tenantID string) (bool, error) {
	var setting models.AppSetting
	err := database.Select("value_plain").Where("tenant_id = ? AND setting_key = ?", tenantID, "chatbot_active").Take(&setting).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return true, nil
	}
	return err == nil && setting.ValuePlain == "true", err
}

func dongNghiepSessionID(req personalZaloChatbotRequest) string {
	return personalZaloIdentityDigest(strings.Join([]string{
		"dong_nghiep", req.TenantID, req.ChannelID, req.AccountExternalID, req.SenderID,
	}, "\x00"))
}

// dongNghiepStaffUser resolves a current tenant member through an active,
// channel-bound staff whitelist or a verified identity link. Ambiguity fails closed.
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
		if err != nil || len(targetIDs) == 0 {
			return "", err
		}
		err = lockRows(personalZaloStaffOptions(database, channel)).Select("zalo_whitelist.id", "zalo_whitelist.user_id").
			Where("zalo_whitelist.id IN ?", targetIDs).Find(&staff).Error
		if err != nil {
			return "", err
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

type dongNghiepTurnResult struct {
	handled bool
	userID  string
	reply   string
	preview bool
}

func handlePersonalZaloDongNghiep(c *gin.Context, ctx context.Context, cfg *config.Config,
	req personalZaloChatbotRequest, text string, now time.Time) bool {
	scope, enabled, err := loadDongNghiepScope(ctx, req)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return true
	}
	if !enabled {
		return false
	}
	result, err := handleDongNghiepTurn(ctx, req, scope, text, now, func() (bool, error) {
		return personalZaloThreadApproved(ctx, req)
	})
	switch {
	case err != nil:
		c.Status(http.StatusServiceUnavailable)
	case !result.handled:
		return false
	case result.reply == "":
		c.Status(http.StatusNoContent)
	default:
		writeDongNghiepReply(c, cfg.EncryptionKey, req, scope.binding, result.userID, result.reply)
	}
	return true
}

func handleDongNghiepTurn(ctx context.Context, req personalZaloChatbotRequest, scope dongNghiepScope,
	text string, now time.Time, approve func() (bool, error)) (dongNghiepTurnResult, error) {
	silent := dongNghiepTurnResult{handled: true}
	database := db.DB.WithContext(ctx)
	var row models.DongNghiepSession
	err := database.Where("id = ?", dongNghiepSessionID(req)).Take(&row).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return silent, err
	}
	sameBinding := row.Binding == scope.binding
	notExpired := now.Before(row.ExpiresAt)
	active := sameBinding && row.Draft != "" && notExpired
	replay := row.LastMessageID != "" && req.MessageID == row.LastMessageID
	lookup := looksLikeDongNghiepLookup(text)
	assignment := dongNghiepLooksLikeAssignment(req, text)
	if lookup && assignment {
		// "Hạn 15:00 hôm nay. Hai bạn đã báo khách chưa?" assigns work. A
		// question without a deadline or an explicit command checks progress.
		if dongNghiepExplicitAssignment(text) || parseDongNghiepSchedule(text, dongNghiepLocation(req.TenantID), now, nil).Due != nil {
			lookup = false
		} else {
			assignment = false
		}
	}
	progress := !assignment && dongNghiepLooksLikeProgress(text)
	bareProgress := !assignment && !progress && !lookup && dongNghiepLooksLikeBareProgress(text)
	if !active && !replay && !lookup && !assignment && !progress && !bareProgress {
		return dongNghiepTurnResult{}, nil
	}
	// A short "xong rồi" may belong to another conversation. It is ours only
	// when the sender has open work, which is checked after verification.
	onlyBareProgress := bareProgress && !active && !replay
	// OA accepts other webhook events on a longer window. Task commands use
	// the same freshness window as a Personal Zalo inbox bubble.
	if scope.channel.ChannelType == "zalo_oa" && !replay &&
		(req.SentAt.Before(now.Add(-2*time.Minute)) || req.SentAt.After(now.Add(30*time.Second))) {
		if onlyBareProgress {
			return dongNghiepTurnResult{}, nil
		}
		return silent, nil
	}
	if approve != nil {
		approved, err := approve()
		if err != nil || !approved {
			if onlyBareProgress && err == nil {
				return dongNghiepTurnResult{}, nil
			}
			return silent, err
		}
	}
	userID, err := dongNghiepStaffUser(database, scope.channel, req.SenderID, false)
	if err != nil {
		return silent, err
	}
	if userID == "" || (row.UserID != "" && row.UserID != userID && active) {
		if onlyBareProgress {
			return dongNghiepTurnResult{}, nil
		}
		return silent, nil
	}
	replyFor := func(reply string) dongNghiepTurnResult {
		return dongNghiepTurnResult{handled: true, userID: userID, reply: reply}
	}
	if replay && (!sameBinding || !notExpired || row.UserID != userID) {
		return silent, nil
	}
	var draft dongNghiepDraft
	if active {
		if err := json.Unmarshal([]byte(row.Draft), &draft); err != nil {
			return silent, err
		}
	}
	if replay {
		result := replyFor(row.LastReply)
		result.preview = active && draft.Question == "" && draft.Title != "" && row.LastReply == dongNghiepPreview(draft)
		return result, nil
	}
	if req.SentAt.Truncate(time.Millisecond).Before(row.LastSentAt) &&
		(!active || text != "" || !dongNghiepCanMergeLateAttachment(req, draft)) {
		return silent, nil
	}
	// Progress and lookups answer without touching an open assignment draft.
	keepDraftReply := func(tx *gorm.DB, reply string) error {
		next := nextDongNghiepSession(row, req, scope, userID, now)
		next.LastReply = reply
		if active {
			next.Draft, next.ExpiresAt, next.OAPreviewDeliveredAt = row.Draft, row.ExpiresAt, row.OAPreviewDeliveredAt
		}
		return saveDongNghiepSession(tx, row.Revision, next)
	}
	var openWork []casework.ManagedWorkView
	if bareProgress {
		openWork, err = openDongNghiepAssignedWork(ctx, req.TenantID, userID)
		if err != nil {
			return silent, err
		}
		if len(openWork) == 0 {
			if !active {
				return dongNghiepTurnResult{}, nil
			}
			bareProgress = false
		}
	}
	if progress || bareProgress {
		reply, persisted, err := updateDongNghiepProgress(ctx, req.TenantID, userID, text, now, openWork, func(tx *gorm.DB, reply string) error {
			if err := confirmDongNghiepStaff(tx, req, scope, userID); err != nil {
				return err
			}
			return keepDraftReply(tx, reply)
		})
		if err != nil {
			return silent, err
		}
		if !persisted {
			if err := keepDraftReply(database, reply); err != nil {
				return silent, err
			}
		}
		return replyFor(reply), nil
	}

	if !active && sameBinding && row.Draft != "" && row.UserID == userID && len(req.SourceAttachments) == 0 &&
		len(req.Mentions) == 0 && dongNghiepCommand(text) == "confirm" {
		// Without this, a late "giao việc" starts an empty draft and asks who
		// to assign, which hides that the summary expired.
		next := nextDongNghiepSession(row, req, scope, userID, now)
		next.LastReply = fmt.Sprintf("Bản tóm tắt giao việc đã hết hạn sau %d phút nên mình chưa tạo việc. Bạn gửi lại nội dung giao việc giúp mình nhé.", dongNghiepDraftMinutes)
		if err := saveDongNghiepSession(database, row.Revision, next); err != nil {
			return silent, err
		}
		return replyFor(next.LastReply), nil
	}

	if lookup {
		reply, found, err := lookupDongNghiepProgress(ctx, req.TenantID, userID, text, now)
		if err != nil {
			return silent, err
		}
		if !found && !active && dongNghiepWorkRef.FindString(text) == "" {
			// A promotion question with no tracked work is for the normal assistant.
			return dongNghiepTurnResult{}, nil
		}
		if err := keepDraftReply(database, reply); err != nil {
			return silent, err
		}
		return replyFor(reply), nil
	}

	if active {
		command := ""
		if len(req.SourceAttachments) == 0 && len(req.Mentions) == 0 {
			command = dongNghiepCommand(text)
		}
		switch command {
		case "cancel":
			next := nextDongNghiepSession(row, req, scope, userID, now)
			next.LastReply = "Đã hủy bản nháp giao việc."
			if err := saveDongNghiepSession(database, row.Revision, next); err != nil {
				return silent, err
			}
			return replyFor(next.LastReply), nil
		case "confirm":
			if draft.Question != "" {
				return persistDongNghiepReply(database, req, scope, row, userID, now, draft, draft.Question)
			}
			if draft.DeliveryGroupID != "" && len(draft.DeliveryGroupAssignees) == 0 {
				updated, reply := continueDongNghiepDraft(ctx, req, scope.channel, userID, "", now, draft)
				return persistDongNghiepReply(database, req, scope, row, userID, now, updated, reply)
			}
			if scope.channel.ChannelType == "zalo_oa" &&
				(row.OAPreviewDeliveredAt == nil || req.SentAt.Before(*row.OAPreviewDeliveredAt)) {
				return persistDongNghiepReply(database, req, scope, row, userID, now, draft, dongNghiepPreview(draft))
			}
			// Time passes between the preview and the confirmation. Check the
			// deadline again and move the reminder instead of failing the batch.
			if draft.DueAt != nil && !draft.DueAt.After(now) {
				draft.Question = "Hạn " + dongNghiepLocal(*draft.DueAt, req.TenantID).Format("15:04 02/01") +
					" đã qua trong lúc chờ xác nhận. Bạn gửi hạn mới giúp mình nhé, ví dụ “17:00 hôm nay”."
				return persistDongNghiepReply(database, req, scope, row, userID, now, draft, draft.Question)
			}
			remindAt, droppedReminder, _ := dongNghiepReminderAt(draft, now)
			every := draft.ReminderEveryMinutes
			if remindAt == nil {
				every = 0
			}
			_, err := casework.CreateManagedBatch(ctx, casework.ManagedCreateInput{
				TenantID: req.TenantID, CreatorUserID: userID, SourceChannelID: req.ChannelID,
				SourceThreadType: req.ThreadType, SourceThreadID: req.ThreadID, SourceMessageID: row.LastMessageID,
				IdempotencyKey: row.ID + ":" + strconv.FormatUint(row.Revision, 10),
				Title:          draft.Title, Detail: draft.Detail, Evidence: draft.Detail,
				DueAt: draft.DueAt, RemindAt: remindAt, ReminderEveryMinutes: every,
				AssigneeWhitelistIDs: draft.AssigneeWhitelistIDs, ExpectedWhitelistUsers: draft.ExpectedWhitelistUsers,
				Attachments: draft.Attachments, At: now, DeliveryGroupID: draft.DeliveryGroupID,
				ExpectedDeliveryGroupZaloID: draft.DeliveryGroupZaloID, ExpectedDeliveryGroupOAID: draft.DeliveryGroupOAID,
				ExpectedDeliveryGroupAssignees: draft.DeliveryGroupAssignees,
				Confirm: func(tx *gorm.DB, created casework.ManagedBatchResult) error {
					if err := confirmDongNghiepStaff(tx, req, scope, userID); err != nil {
						return err
					}
					next := nextDongNghiepSession(row, req, scope, userID, now)
					next.LastReply = dongNghiepCreatedReply(created, remindAt, every, droppedReminder, req.TenantID)
					return saveDongNghiepSession(tx, row.Revision, next)
				},
			})
			if err != nil {
				question := dongNghiepCreateProblem(err)
				if question == "" {
					return silent, err
				}
				draft.Question = question
				return persistDongNghiepReply(database, req, scope, row, userID, now, draft, draft.Question)
			}
			var saved models.DongNghiepSession
			if err := database.Where("id = ? AND last_message_id = ?", row.ID, req.MessageID).Take(&saved).Error; err != nil {
				return silent, err
			}
			return replyFor(saved.LastReply), nil
		default:
			updated, reply := continueDongNghiepDraft(ctx, req, scope.channel, userID, text, now, draft)
			return persistDongNghiepReply(database, req, scope, row, userID, now, updated, reply)
		}
	}

	draft, reply := continueDongNghiepDraft(ctx, req, scope.channel, userID, text, now, dongNghiepDraft{})
	return persistDongNghiepReply(database, req, scope, row, userID, now, draft, reply)
}

// dongNghiepCreateProblem turns a refused batch into the question the manager
// can act on. An empty result means the error is not the manager's to fix.
func dongNghiepCreateProblem(err error) string {
	switch {
	case errors.Is(err, casework.ErrManagedRecipient):
		return "Chưa thể giao việc. Tài khoản Zalo của người nhận vừa đổi hoặc chưa liên kết whitelist OA. Bạn tag lại người nhận giúp mình nhé."
	case errors.Is(err, casework.ErrManagedGroupDestination):
		return "Chưa thể giao việc. Nhóm nhận việc vừa thay đổi. Bạn nhắn lại “Gửi vào nhóm: <tên nhóm>” hoặc “gửi riêng” nhé."
	case errors.Is(err, casework.ErrManagedForbidden):
		return "Chưa thể giao việc. Bạn chưa có quyền giao cho người nhận này, hoặc cấu hình Đồng nghiệp vừa thay đổi. Kiểm tra Phân quyền giao việc trên trang Người dùng."
	case errors.Is(err, casework.ErrManagedInvalid):
		return "Chưa thể giao việc. Kiểm tra lại người nhận, hạn và giờ nhắc (phải ở tương lai, giờ nhắc trước hạn), rồi gửi thông tin cần sửa giúp mình."
	}
	return ""
}

func dongNghiepCreatedReply(created casework.ManagedBatchResult, remindAt *time.Time, every int, dropped bool, tenantID string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Đã giao %d việc:", len(created.Work))
	for _, item := range created.Work {
		fmt.Fprintf(&b, "\n• %s · %s", item.DisplayRef(), item.AssigneeName)
	}
	b.WriteString("\nMình sẽ báo từng người ngay")
	switch {
	case remindAt != nil && every > 0:
		fmt.Fprintf(&b, " và nhắc người chưa xong từ %s, %s", dongNghiepLocal(*remindAt, tenantID).Format("15:04 02/01"), dongNghiepEveryLabel(every))
	case remindAt != nil:
		fmt.Fprintf(&b, " và nhắc người chưa xong lúc %s", dongNghiepLocal(*remindAt, tenantID).Format("15:04 02/01"))
	case dropped:
		b.WriteString(". Giờ nhắc đã qua nên mình không đặt lịch nhắc")
	}
	b.WriteString(". Hỏi mình “")
	if len(created.Work) > 0 {
		b.WriteString(created.Work[0].DisplayRef())
	}
	b.WriteString(" tới đâu rồi?” hoặc “việc tôi giao còn ai chưa xong?” để xem tiến độ.")
	return b.String()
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

func confirmDongNghiepStaff(tx *gorm.DB, req personalZaloChatbotRequest, scope dongNghiepScope, userID string) error {
	locked := tx.Clauses(clause.Locking{Strength: "SHARE"})
	channel, err := loadDongNghiepChannel(locked.Session(&gorm.Session{}), req, scope.channel.ChannelType)
	if err != nil {
		return err
	}
	if channel.ID == "" {
		return casework.ErrManagedForbidden
	}
	active, err := dongNghiepMasterEnabled(locked.Session(&gorm.Session{}), req.TenantID)
	if err != nil {
		return err
	}
	if !active {
		return casework.ErrManagedForbidden
	}
	if channel.ChannelType == "personal_zalo_import" {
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
	linkedUser, err := dongNghiepStaffUser(tx, channel, req.SenderID, true)
	if err != nil {
		return err
	}
	if linkedUser != userID {
		return casework.ErrManagedForbidden
	}
	return nil
}

func persistDongNghiepReply(database *gorm.DB, req personalZaloChatbotRequest,
	scope dongNghiepScope, row models.DongNghiepSession, userID string, now time.Time, draft dongNghiepDraft, reply string) (dongNghiepTurnResult, error) {
	next := nextDongNghiepSession(row, req, scope, userID, now)
	next.LastReply = reply
	if draft.Title != "" || draft.Question != "" {
		encoded, _ := json.Marshal(draft)
		next.Draft = string(encoded)
	}
	if err := saveDongNghiepSession(database, row.Revision, next); err != nil {
		return dongNghiepTurnResult{handled: true}, err
	}
	preview := draft.Title != "" && draft.Question == "" && reply == dongNghiepPreview(draft)
	return dongNghiepTurnResult{handled: true, userID: userID, reply: reply, preview: preview}, nil
}

func dongNghiepLooksLikeAssignment(req personalZaloChatbotRequest, text string) bool {
	if len(req.Mentions) > 0 || dongNghiepExplicitAssignment(text) {
		return true
	}
	if !dongNghiepHasTypedTag(text) {
		return false
	}
	// A typed tag plus a promotion code, a deadline or a request word reads
	// as an assignment: "Nhờ @Mia gọi khách S062 trước 17h".
	lower := strings.ToLower(text)
	return dongNghiepPromoRef.MatchString(text) ||
		containsAny(lower, "nhờ", "giao", "hạn", "deadline", "nhắc", "phụ trách", "cần xong", "làm xong", "hoàn thành", "báo khách", "thông báo") ||
		dongNghiepHasClock(lower)
}

func dongNghiepExplicitAssignment(text string) bool {
	return containsAny(strings.ToLower(strings.TrimSpace(text)), "giao việc", "giao task", "nhắc việc", "tạo việc")
}

// dongNghiepHasTypedTag reports an "@" that starts a word, so that e-mail
// addresses such as ketoan@bbi.vn are not read as tags.
func dongNghiepHasTypedTag(text string) bool {
	for i, r := range text {
		if r != '@' || !dongNghiepTagPosition(text, i) {
			continue
		}
		next, _ := utf8.DecodeRuneInString(text[i+1:])
		if unicode.IsLetter(next) || unicode.IsDigit(next) {
			return true
		}
	}
	return false
}

func dongNghiepTagPosition(text string, at int) bool {
	if at == 0 {
		return true
	}
	previous, _ := utf8.DecodeLastRuneInString(text[:at])
	return !unicode.IsLetter(previous) && !unicode.IsDigit(previous) && previous != '.' && previous != '_' && previous != '-'
}

func dongNghiepLooksLikeProgress(text string) bool {
	lower := strings.ToLower(strings.TrimSpace(text))
	if strings.Contains(lower, "?") || strings.Contains(lower, "xong chưa") || strings.Contains(lower, "hoàn thành chưa") {
		return false
	}
	if dongNghiepWorkRef.MatchString(text) {
		for _, marker := range []string{"đã xong", "xong rồi", "hoàn thành", "đang làm", "đã nhận", "dự kiến", "eta", "chưa xong", "đang vướng", "làm xong", "đã báo", "đã thông báo"} {
			if strings.Contains(lower, marker) {
				return true
			}
		}
	}
	return false
}

// dongNghiepLooksLikeBareProgress catches a short reply to a reminder without
// the work code, such as "Em xong rồi ạ" or "chưa xong, dự kiến 14:50".
func dongNghiepLooksLikeBareProgress(text string) bool {
	lower := strings.ToLower(strings.TrimSpace(text))
	if lower == "" || utf8.RuneCountInString(lower) > 160 || strings.Contains(lower, "?") || dongNghiepHasTypedTag(text) ||
		dongNghiepWorkRef.MatchString(text) || containsAny(lower, "xong chưa", "hoàn thành chưa", "báo khách chưa", "giao việc") {
		return false
	}
	if containsAny(lower, "xong rồi", "đã xong", "làm xong", "em xong", "mình xong", "đã hoàn thành", "hoàn thành rồi",
		"đã báo khách", "báo khách xong", "đã thông báo", "thông báo xong", "đang làm", "đã nhận việc", "nhận việc rồi", "đang vướng") {
		return true
	}
	return containsAny(lower, "dự kiến", "chưa xong", "khoảng", "tầm") && dongNghiepHasClock(lower)
}

func dongNghiepProgressStatus(lower string) string {
	switch {
	case containsAny(lower, "chưa xong", "chưa hoàn thành", "chưa báo", "đang vướng", "dự kiến"):
		return "in_progress"
	case containsAny(lower, "đã xong", "xong rồi", "làm xong", "em xong", "mình xong", "hoàn thành", "đã báo khách",
		"báo khách xong", "đã thông báo", "thông báo xong"):
		return "resolved"
	case containsAny(lower, "đang làm", "đã nhận"):
		return "in_progress"
	}
	return ""
}

// openDongNghiepAssignedWork lists open tracked work assigned to the sender.
func openDongNghiepAssignedWork(ctx context.Context, tenantID, userID string) ([]casework.ManagedWorkView, error) {
	items, err := casework.SearchManagedWork(ctx, casework.ManagedWorkScope{TenantID: tenantID, UserID: userID},
		casework.ManagedWorkQuery{ActiveOnly: true, AssigneeID: userID, Limit: 10})
	if err != nil {
		return nil, err
	}
	return items, nil
}

func updateDongNghiepProgress(ctx context.Context, tenantID, userID, text string, now time.Time,
	openWork []casework.ManagedWorkView, persist func(*gorm.DB, string) error) (string, bool, error) {
	ref := strings.ToUpper(dongNghiepWorkRef.FindString(text))
	var target casework.ManagedWorkView
	switch {
	case ref != "":
		items, err := casework.FindManagedWork(ctx, casework.ManagedWorkScope{TenantID: tenantID, UserID: userID}, ref)
		if err != nil || len(items) != 1 || items[0].DisplayRef() != ref {
			return "Mình không tìm thấy đúng một việc bạn được phép cập nhật với mã " + ref + ".", false, nil
		}
		target = items[0]
	case len(openWork) == 1:
		target, ref = openWork[0], openWork[0].DisplayRef()
	case len(openWork) > 1:
		var b strings.Builder
		fmt.Fprintf(&b, "Bạn đang có %d việc chưa xong. Bạn báo cho việc nào? Gửi lại kèm mã giúp mình nhé:", len(openWork))
		for _, item := range openWork {
			fmt.Fprintf(&b, "\n• %s · %s", item.DisplayRef(), dongNghiepShort(item.Title, 70))
			if item.DueAt != nil {
				b.WriteString(" · hạn " + dongNghiepLocal(*item.DueAt, tenantID).Format("15:04 02/01"))
			}
		}
		return b.String(), false, nil
	default:
		return "Bạn ghi kèm mã việc dạng Txxxxxxxxxxxx trong tin nhắn giúp mình nhé.", false, nil
	}
	lower := strings.ToLower(text)
	status := dongNghiepProgressStatus(lower)
	eta := parseDongNghiepDue(text, tenantID, now)
	if status == "resolved" {
		// "Xong lúc 14:00" reports completion; there is nothing left to estimate.
		eta = nil
	}
	if eta != nil && !eta.After(now) {
		return "Mốc dự kiến đã qua. Bạn gửi lại một thời gian ở tương lai giúp mình nhé.", false, nil
	}
	if eta != nil && status == "" {
		status = "in_progress"
	}
	label := ref
	if title := dongNghiepShort(target.Title, 70); title != "" {
		label += " (" + title + ")"
	}
	var reply string
	_, err := casework.UpdateManagedProgress(ctx, casework.ManagedProgressInput{
		TenantID: tenantID, UserID: userID, CaseID: target.ID, Version: target.Version,
		Status: status, ETA: eta, Note: strings.TrimSpace(text), At: now,
		Confirm: func(tx *gorm.DB, status string, eta *time.Time) error {
			switch {
			case status == "resolved":
				reply = "Đã ghi nhận " + label + " hoàn thành. Cảm ơn bạn!"
			case eta != nil:
				reply = "Đã cập nhật " + label + " đang làm, dự kiến xong lúc " + dongNghiepLocal(*eta, tenantID).Format("15:04 02/01") + "."
			default:
				reply = "Đã cập nhật " + label + " sang trạng thái đang làm."
			}
			return persist(tx, reply)
		},
	})
	if reply != "" {
		return reply, true, err
	}
	if errors.Is(err, casework.ErrManagedConflict) {
		return "Việc " + ref + " vừa được cập nhật ở nơi khác. Bạn xem trạng thái mới rồi gửi lại giúp mình.", false, nil
	}
	return "Chưa thể cập nhật việc " + ref + ". Bạn kiểm tra quyền và nội dung rồi thử lại giúp mình.", false, nil
}

// looksLikeDongNghiepLookup only claims progress questions that name a work
// or promotion code. Free-form questions ("Mia xong chưa?") go to the
// Đồng nghiệp agent, which reads the board with internal_work_find.
func looksLikeDongNghiepLookup(text string) bool {
	if !dongNghiepWorkRef.MatchString(text) && !dongNghiepPromoRef.MatchString(text) {
		return false
	}
	lower := strings.ToLower(text)
	return containsAny(lower, "tới đâu", "đến đâu", "tiến độ", "xong chưa", "xong hết chưa", "hoàn thành chưa",
		"đã báo khách", "báo khách chưa", "sao rồi", "tình hình", "ai chưa", "còn ai", "trạng thái")
}

func lookupDongNghiepProgress(ctx context.Context, tenantID, userID, text string, now time.Time) (string, bool, error) {
	query := strings.ToUpper(dongNghiepWorkRef.FindString(text))
	if query == "" {
		query = strings.ToUpper(dongNghiepPromoRef.FindString(text))
	}
	if query == "" {
		return "Bạn gửi mã việc hoặc mã chương trình cần tra tiến độ nhé.", false, nil
	}
	items, err := casework.FindManagedWork(ctx, casework.ManagedWorkScope{TenantID: tenantID, UserID: userID}, query)
	if err != nil {
		return "", false, err
	}
	if len(items) == 0 {
		return "Mình chưa thấy việc bạn được xem với mã " + query + ".", false, nil
	}
	// A promotion code can appear in many rounds of work. Show the newest one.
	latest := items[0]
	for _, item := range items[1:] {
		if item.CreatedAt.After(latest.CreatedAt) {
			latest = item
		}
	}
	var shown []casework.ManagedWorkView
	for _, item := range items {
		if item.BatchID == latest.BatchID && (latest.BatchID != "" || item.ID == latest.ID) {
			shown = append(shown, item)
		}
	}
	sort.SliceStable(shown, func(i, j int) bool { return shown[i].AssigneeName < shown[j].AssigneeName })
	problems, err := casework.LatestManagedDeliveryProblems(ctx, tenantID, managedWorkIDs(shown))
	if err != nil {
		return "", false, err
	}
	return dongNghiepProgressSummary(shown, problems, tenantID, now), true, nil
}

func managedWorkIDs(items []casework.ManagedWorkView) []string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	return ids
}

var dongNghiepStatusLabels = map[string]string{"open": "Cần làm", "in_progress": "Đang làm", "resolved": "Đã xong", "cancelled": "Đã hủy"}

func dongNghiepProgressSummary(items []casework.ManagedWorkView, problems map[string]string, tenantID string, now time.Time) string {
	var b strings.Builder
	first := items[0]
	b.WriteString(dongNghiepShort(first.Title, 120))
	if first.DueAt != nil {
		b.WriteString(" · hạn " + dongNghiepLocal(*first.DueAt, tenantID).Format("15:04 02/01"))
	}
	done := 0
	for _, item := range items {
		if item.Status == "resolved" {
			done++
		}
		fmt.Fprintf(&b, "\n• %s · %s · %s", item.DisplayRef(), item.AssigneeName, dongNghiepStatusLabels[item.Status])
		if item.ETA != nil && item.Status == "in_progress" {
			b.WriteString(" · dự kiến " + dongNghiepLocal(*item.ETA, tenantID).Format("15:04 02/01"))
		}
		if item.DueAt != nil && (item.Status == "open" || item.Status == "in_progress") && item.DueAt.Before(now) {
			b.WriteString(" · quá hạn")
		}
		if problem := problems[item.ID]; problem != "" && item.Status != "resolved" && item.Status != "cancelled" {
			b.WriteString(" · " + problem)
		}
	}
	if len(items) > 1 {
		fmt.Fprintf(&b, "\nĐã xong %d/%d.", done, len(items))
	}
	return b.String()
}

func dongNghiepShort(text string, limit int) string {
	clean := strings.Join(strings.Fields(text), " ")
	runes := []rune(clean)
	if len(runes) <= limit {
		return clean
	}
	return strings.TrimSpace(string(runes[:limit-1])) + "…"
}

func dongNghiepCommand(text string) string {
	value := strings.ToLower(strings.Join(strings.Fields(text), " "))
	value = strings.TrimFunc(value, func(r rune) bool { return unicode.IsPunct(r) || unicode.IsSpace(r) || unicode.IsSymbol(r) })
	for _, particle := range []string{" nhé", " nha", " ạ", " đi", " luôn", " giúp mình", " giúp em"} {
		value = strings.TrimSuffix(value, particle)
	}
	value = strings.TrimFunc(value, func(r rune) bool { return unicode.IsPunct(r) || unicode.IsSpace(r) })
	switch value {
	// Only an explicit "giao việc" creates cards and messages staff. A generic
	// "ok" or "đồng ý" gets the preview again.
	case "giao việc", "xác nhận giao việc", "tạo việc", "ok giao việc", "đồng ý giao việc", "chốt giao việc", "ok tạo việc":
		return "confirm"
	case "hủy", "huỷ", "bỏ", "hủy bỏ", "huỷ bỏ", "thôi", "không giao nữa", "hủy giao việc", "huỷ giao việc", "cancel":
		return "cancel"
	}
	return ""
}

func continueDongNghiepDraft(ctx context.Context, req personalZaloChatbotRequest, channel models.Channel, actorUserID, text string, now time.Time, draft dongNghiepDraft) (dongNghiepDraft, string) {
	ask := func(question string) (dongNghiepDraft, string) {
		draft.Question = question
		return draft, question
	}
	if draft.StartedAt.IsZero() {
		draft.StartedAt = req.SentAt
	}
	text = strings.TrimSpace(text)
	text, draft.GroupRequested = dongNghiepGroupInstruction(text, draft.GroupRequested)
	draft.DeliveryGroupID, draft.DeliveryGroupZaloID, draft.DeliveryGroupOAID, draft.DeliveryGroupAssignees = "", "", "", nil
	assignees, expectedUsers, names, contentful, err := resolveDongNghiepAssignees(ctx, req, channel, actorUserID, text, len(draft.AssigneeWhitelistIDs) == 0)
	if err != nil {
		return ask(err.Error())
	}
	if draft.Title == "" && contentful {
		draft.Title, draft.Detail = summarizeDongNghiepTitle(text), text
	}
	if len(assignees) > 0 {
		draft.AssigneeWhitelistIDs, draft.ExpectedWhitelistUsers, draft.AssigneeNames = assignees, expectedUsers, names
	}
	attachments := casework.NormalizeAttachments(append(draft.Attachments, normalizeDongNghiepAttachments(req)...))
	if len(attachments) > casework.ManagedMaxAttachments {
		attachments, draft.FilesTrimmed = attachments[:casework.ManagedMaxAttachments], true
	}
	draft.Attachments = attachments
	lower := strings.ToLower(text)
	if containsAny(lower, "không cần file", "không gửi file", "không kèm file", "không có file", "bỏ qua file", "không cần pdf", "không có pdf") {
		draft.NoFiles = true
	}
	if containsAny(lower, "không có hạn", "không cần hạn") {
		draft.NoDue, draft.DueAt = true, nil
	} else {
		spec := parseDongNghiepSchedule(text, dongNghiepLocation(req.TenantID), now, draft.DueAt)
		if spec.Due != nil {
			draft.NoDue, draft.DueAt = false, spec.Due
		}
		if spec.Remind != nil {
			draft.RemindExplicit, draft.RemindBeforeMinutes = spec.Remind, 0
		}
		if spec.RemindBefore > 0 {
			draft.RemindExplicit, draft.RemindBeforeMinutes = nil, int(spec.RemindBefore/time.Minute)
		}
		if spec.EveryMinutes > 0 {
			draft.ReminderEveryMinutes = spec.EveryMinutes
		}
	}
	if containsAny(lower, "không cần nhắc", "không nhắc", "khỏi nhắc") {
		draft.RemindExplicit, draft.RemindBeforeMinutes, draft.ReminderEveryMinutes = nil, 0, 0
		draft.NoReminder = true
	}
	if len(draft.AssigneeWhitelistIDs) == 0 {
		return ask("Bạn giao việc cho ai? Hãy tag hoặc ghi tên nhân viên đã liên kết whitelist, ví dụ “@Mia và @Châu”.")
	}
	if draft.GroupRequested != "" {
		group, groupAssignees, question := selectDongNghiepGroup(ctx, req.TenantID, actorUserID, draft)
		if question != "" {
			return ask(question)
		}
		draft.DeliveryGroupID, draft.DeliveryGroupZaloID, draft.DeliveryGroupOAID = group.CRMGroupID, group.ZaloGroupID, group.Channel.ID
		draft.DeliveryGroupAssignees = groupAssignees
	}
	if draft.Title == "" {
		return ask("Bạn muốn giao việc gì? Ghi nội dung cần hoàn thành giúp mình nhé.")
	}
	if strings.Contains(strings.ToLower(draft.Detail), "pdf") && len(draft.Attachments) == 0 && !draft.NoFiles {
		return ask("Bạn gửi các file PDF cần đính kèm vào cuộc chat này nhé. Nếu không cần gửi file, trả lời “không cần file”.")
	}
	if draft.DueAt == nil && !draft.NoDue {
		return ask("Hạn hoàn thành là khi nào? Bạn có thể trả lời “15h hôm nay”, “17:00 20/12” hoặc “không có hạn”.")
	}
	if draft.DueAt != nil && !draft.DueAt.After(now) {
		return ask("Mốc hạn đã qua. Bạn gửi lại thời gian ở tương lai giúp mình nhé.")
	}
	remind, dropped, problem := dongNghiepReminderAt(draft, now)
	if problem != "" {
		return ask(problem)
	}
	if dropped {
		draft.RemindExplicit, draft.RemindBeforeMinutes = nil, 0
		return ask("Giờ nhắc bạn chọn đã qua. Bạn gửi giờ nhắc khác, ví dụ “nhắc lúc 16:00”, hoặc “không cần nhắc” nhé.")
	}
	draft.RemindAt = remind
	draft.Question = ""
	return draft, dongNghiepPreview(draft)
}

func resolveDongNghiepAssignees(ctx context.Context, req personalZaloChatbotRequest, channel models.Channel, actorUserID, text string,
	awaitingAssignees bool) ([]string, map[string]string, []string, bool, error) {
	database := db.DB.WithContext(ctx)
	eligible, err := casework.ListAssignableManagedStaff(ctx, req.TenantID, actorUserID)
	if err != nil {
		return nil, nil, nil, false, err
	}
	if len(eligible) == 0 {
		// Otherwise "Bạn giao việc cho ai?" repeats for someone who may not
		// assign anyone.
		return nil, nil, nil, false, errors.New("Bạn chưa được phân quyền giao việc cho nhân viên nào. Nhờ quản trị viên cấu hình trong Người dùng → Phân quyền giao việc, hoặc nhắn “hủy” để bỏ bản nháp.")
	}
	eligibleUsers := make(map[string]casework.ManagedEmployee, len(eligible))
	for _, employee := range eligible {
		eligibleUsers[employee.UserID] = employee
	}
	type target struct{ whitelistID, userID, name string }
	targets := map[string]target{}
	add := func(userID, displayName string) error {
		employee, ok := eligibleUsers[userID]
		if !ok {
			return fmt.Errorf("Bạn chưa có quyền giao việc cho %q.", strings.TrimSpace(displayName))
		}
		name := strings.TrimSpace(employee.Name)
		if current, exists := targets[userID]; exists && current.name != name {
			return fmt.Errorf("Tên người nhận chưa xác định duy nhất. Bạn tag đúng tài khoản giúp mình nhé.")
		}
		targets[userID] = target{employee.WhitelistID, userID, name}
		return nil
	}
	contentful := dongNghiepHasContent(text, nil)
	if len(req.Mentions) > 0 {
		for _, mention := range req.Mentions {
			userID, err := dongNghiepStaffUser(database, channel, mention.UserID, false)
			if err != nil {
				return nil, nil, nil, false, err
			}
			if userID == "" {
				return nil, nil, nil, false, fmt.Errorf("Tag %q chưa liên kết duy nhất với một nhân viên whitelist.", mention.DisplayName)
			}
			if err := add(userID, mention.DisplayName); err != nil {
				return nil, nil, nil, false, err
			}
		}
	} else {
		var rows []models.ZaloWhitelist
		if err := database.Model(&models.ZaloWhitelist{}).Select("zalo_whitelist.*").
			Joins("JOIN channels ON channels.id = zalo_whitelist.channel_id AND channels.tenant_id = zalo_whitelist.tenant_id").
			Where("zalo_whitelist.tenant_id = ? AND zalo_whitelist.status = ? AND zalo_whitelist.user_id <> ''", req.TenantID, "active").
			Where("channels.channel_type = ? AND channels.is_active = ?", "zalo_oa", true).
			Order("zalo_whitelist.name, zalo_whitelist.id").Find(&rows).Error; err != nil {
			return nil, nil, nil, false, err
		}
		directory := dongNghiepNameDirectory{exact: map[string]map[string]struct{}{}}
		for _, row := range rows {
			directory.addExact(row.Name, row.UserID)
		}
		for _, employee := range eligible {
			directory.addAliases(employee.Name, employee.UserID)
		}
		tags, spans, err := matchDongNghiepTags(text, directory, awaitingAssignees)
		if err != nil {
			return nil, nil, nil, false, err
		}
		contentful = dongNghiepHasContent(text, spans)
		for _, tag := range tags {
			if len(tag.users) != 1 {
				return nil, nil, nil, false, fmt.Errorf("Tên %q có nhiều tài khoản. Bạn tag đầy đủ tên người nhận giúp mình nhé.", tag.name)
			}
			for userID := range tag.users {
				if err := add(userID, tag.name); err != nil {
					return nil, nil, nil, false, err
				}
			}
		}
	}
	ordered := make([]target, 0, len(targets))
	for _, item := range targets {
		ordered = append(ordered, item)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].name < ordered[j].name })
	ids, names := make([]string, 0, len(ordered)), make([]string, 0, len(ordered))
	expectedUsers := make(map[string]string, len(ordered))
	for _, item := range ordered {
		ids, names = append(ids, item.whitelistID), append(names, item.name)
		expectedUsers[item.whitelistID] = item.userID
	}
	return ids, expectedUsers, names, contentful, nil
}

func normalizeDongNghiepName(value string) string {
	return strings.ToLower(strings.Join(strings.Fields(value), " "))
}

// dongNghiepNameDirectory resolves typed tags. exact holds the full
// whitelist names of every active OA staff member; aliases holds word runs
// ("mia", "mỹ anh", "châu") of the staff the sender may assign work to.
type dongNghiepNameDirectory struct {
	exact   map[string]map[string]struct{}
	aliases map[string]map[string]struct{}
}

type dongNghiepTag struct {
	name  string
	users map[string]struct{}
}

var dongNghiepNameListSeparator = regexp.MustCompile(`\s*(?:,|;|&|\+|\n|\svà\s|\sand\s)\s*`)

var dongNghiepAliasStopwords = map[string]bool{
	"anh": true, "chị": true, "em": true, "bạn": true, "cô": true, "chú": true, "bác": true, "mình": true,
	"team": true, "nhóm": true, "và": true, "and": true, "bbi": true, "nv": true, "sale": true, "sales": true, "cskh": true,
}

func (d *dongNghiepNameDirectory) addExact(name, userID string) {
	addDongNghiepName(d.exact, normalizeDongNghiepName(name), userID)
}

func (d *dongNghiepNameDirectory) addAliases(name, userID string) {
	if d.aliases == nil {
		d.aliases = map[string]map[string]struct{}{}
	}
	words := strings.Fields(normalizeDongNghiepName(name))
	hasLetter := func(word string) bool { return strings.IndexFunc(word, unicode.IsLetter) >= 0 }
	for i := range words {
		for j := i + 1; j <= len(words); j++ {
			if !hasLetter(words[i]) || !hasLetter(words[j-1]) || (j == i+1 && dongNghiepAliasStopwords[words[i]]) {
				continue
			}
			alias := strings.Join(words[i:j], " ")
			if utf8.RuneCountInString(alias) < 2 {
				continue
			}
			addDongNghiepName(d.aliases, alias, userID)
		}
	}
}

func addDongNghiepName(names map[string]map[string]struct{}, name, userID string) {
	if name == "" || userID == "" {
		return
	}
	if names[name] == nil {
		names[name] = map[string]struct{}{}
	}
	names[name][userID] = struct{}{}
}

// exactDongNghiepTypedNames returns the whole whitelist names typed after
// "@", or a whole message that is exactly one name.
func exactDongNghiepTypedNames(text string, usersByName map[string]map[string]struct{}) ([]string, error) {
	tags, _, err := matchDongNghiepTags(text, dongNghiepNameDirectory{exact: usersByName}, false)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(tags))
	for _, tag := range tags {
		names = append(names, tag.name)
	}
	return names, nil
}

// matchDongNghiepTags reads "@Name" tags. Full whitelist names win, then the
// longest unique part of an assignable staff name ("@Mia"). Without "@",
// a message that only lists names ("Mia và Châu") is read when bare is set,
// as the answer to "Bạn giao việc cho ai?". spans are byte ranges of the
// normalized text that the tags used.
func matchDongNghiepTags(text string, directory dongNghiepNameDirectory, bare bool) ([]dongNghiepTag, [][2]int, error) {
	normalized := normalizeDongNghiepName(text)
	if normalized == "" {
		return nil, nil, nil
	}
	if !dongNghiepHasTypedTag(normalized) {
		if users, ok := directory.exact[normalized]; ok {
			return []dongNghiepTag{{name: normalized, users: users}}, [][2]int{{0, len(normalized)}}, nil
		}
		if !bare {
			return nil, nil, nil
		}
		return matchDongNghiepNameList(normalized, directory)
	}
	tags, spans, err := matchDongNghiepTagsIn(normalized, directory)
	if err == nil {
		return tags, spans, nil
	}
	// People often type names without Vietnamese marks ("@Chau").
	folded, offsets := foldDongNghiepNameIndex(normalized)
	if folded != normalized {
		if tags, spans, foldedErr := matchDongNghiepTagsIn(folded, directory.folded()); foldedErr == nil {
			for i := range spans {
				spans[i] = [2]int{offsets[spans[i][0]], offsets[spans[i][1]]}
			}
			return tags, spans, nil
		}
	}
	return nil, nil, err
}

func matchDongNghiepTagsIn(normalized string, directory dongNghiepNameDirectory) ([]dongNghiepTag, [][2]int, error) {
	seen := map[string]bool{}
	var tags []dongNghiepTag
	var spans [][2]int
	for offset := 0; offset < len(normalized); {
		marker := strings.IndexByte(normalized[offset:], '@')
		if marker < 0 {
			break
		}
		at := offset + marker
		start := at + 1
		offset = start
		if !dongNghiepTagPosition(normalized, at) {
			continue
		}
		rest := normalized[start:]
		name, users, err := matchDongNghiepTagAt(rest, directory)
		if err != nil {
			return nil, nil, err
		}
		spans = append(spans, [2]int{at, start + len(name)})
		if !seen[name] {
			seen[name] = true
			tags = append(tags, dongNghiepTag{name: name, users: users})
		}
		offset = start + len(name)
	}
	return tags, spans, nil
}

func matchDongNghiepTagAt(rest string, directory dongNghiepNameDirectory) (string, map[string]struct{}, error) {
	var strict []string
	for name := range directory.exact {
		if strings.HasPrefix(rest, name) && dongNghiepNameBoundary(rest[len(name):]) {
			strict = append(strict, name)
		}
	}
	if len(strict) > 1 {
		return "", nil, errors.New("Tên người nhận bị trùng hoặc chồng lấn. Bạn tag đúng tài khoản giúp mình nhé.")
	}
	if len(strict) == 1 {
		return strict[0], directory.exact[strict[0]], nil
	}
	if name := longestDongNghiepWordPrefix(rest, directory.exact); name != "" {
		return name, directory.exact[name], nil
	}
	if name := longestDongNghiepWordPrefix(rest, directory.aliases); name != "" {
		if len(directory.aliases[name]) > 1 {
			return "", nil, fmt.Errorf("Tên %q trùng với nhiều nhân viên. Bạn tag đầy đủ tên người nhận giúp mình nhé.", name)
		}
		return name, directory.aliases[name], nil
	}
	return "", nil, errors.New("Có tên sau @ chưa khớp nhân viên bạn được giao việc. Bạn ghi đầy đủ tên và ngăn cách bằng dấu phẩy hoặc “và” nhé.")
}

func longestDongNghiepWordPrefix(rest string, names map[string]map[string]struct{}) string {
	best := ""
	for name := range names {
		if len(name) <= len(best) || !strings.HasPrefix(rest, name) {
			continue
		}
		if tail := rest[len(name):]; tail != "" {
			r, _ := utf8.DecodeRuneInString(tail)
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				continue
			}
		}
		best = name
	}
	return best
}

func matchDongNghiepNameList(normalized string, directory dongNghiepNameDirectory) ([]dongNghiepTag, [][2]int, error) {
	if utf8.RuneCountInString(normalized) > 120 {
		return nil, nil, nil
	}
	parts := dongNghiepNameListSeparator.Split(normalized, -1)
	var tags []dongNghiepTag
	for _, part := range parts {
		part = strings.TrimFunc(part, func(r rune) bool { return unicode.IsPunct(r) || unicode.IsSpace(r) })
		if part == "" {
			continue
		}
		users, ok := directory.exact[part]
		if !ok {
			users, ok = directory.aliases[part]
		}
		if !ok {
			folded := directory.folded()
			if users, ok = folded.exact[foldDongNghiepName(part)]; !ok {
				users, ok = folded.aliases[foldDongNghiepName(part)]
			}
		}
		if !ok {
			return nil, nil, nil
		}
		tags = append(tags, dongNghiepTag{name: part, users: users})
	}
	return tags, [][2]int{{0, len(normalized)}}, nil
}

func (d dongNghiepNameDirectory) folded() dongNghiepNameDirectory {
	fold := func(source map[string]map[string]struct{}) map[string]map[string]struct{} {
		out := make(map[string]map[string]struct{}, len(source))
		for name, users := range source {
			key := foldDongNghiepName(name)
			for user := range users {
				addDongNghiepName(out, key, user)
			}
		}
		return out
	}
	return dongNghiepNameDirectory{exact: fold(d.exact), aliases: fold(d.aliases)}
}

// foldDongNghiepName removes Vietnamese marks rune by rune.
func foldDongNghiepName(value string) string {
	folded, _ := foldDongNghiepNameIndex(value)
	return folded
}

// foldDongNghiepNameIndex also maps every byte offset of the folded text
// (and its end) back to the offset in value.
func foldDongNghiepNameIndex(value string) (string, []int) {
	var b strings.Builder
	offsets := make([]int, 0, len(value)+1)
	for i, r := range value {
		if folded, ok := dongNghiepFold[r]; ok {
			r = folded
		}
		for range utf8.RuneLen(r) {
			offsets = append(offsets, i)
		}
		b.WriteRune(r)
	}
	offsets = append(offsets, len(value))
	return b.String(), offsets
}

var dongNghiepFold = func() map[rune]rune {
	groups := map[rune]string{
		'a': "àáảãạăằắẳẵặâầấẩẫậ", 'e': "èéẻẽẹêềếểễệ", 'i': "ìíỉĩị", 'o': "òóỏõọôồốổỗộơờớởỡợ",
		'u': "ùúủũụưừứửữự", 'y': "ỳýỷỹỵ", 'd': "đ",
	}
	out := map[rune]rune{}
	for base, marked := range groups {
		for _, r := range marked {
			out[r] = base
		}
	}
	return out
}()

// dongNghiepHasContent reports whether the message says what to do beyond
// naming people, e.g. not just "giao việc cho @Mia và @Châu".
func dongNghiepHasContent(text string, spans [][2]int) bool {
	normalized := normalizeDongNghiepName(text)
	if len(spans) > 0 {
		var b strings.Builder
		last := 0
		for _, span := range spans {
			if span[0] < last || span[1] > len(normalized) {
				continue
			}
			b.WriteString(normalized[last:span[0]])
			b.WriteByte(' ')
			last = span[1]
		}
		b.WriteString(normalized[last:])
		normalized = b.String()
	}
	filler := map[string]bool{"giao": true, "việc": true, "task": true, "nhắc": true, "tạo": true, "cho": true, "và": true,
		"and": true, "nhờ": true, "bạn": true, "em": true, "chị": true, "anh": true, "ơi": true, "nhé": true, "nha": true,
		"ạ": true, "xác": true, "nhận": true, "với": true, "các": true, "hai": true, "giúp": true, "mình": true}
	for _, word := range strings.FieldsFunc(normalized, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '@' }) {
		if strings.HasPrefix(word, "@") || filler[word] {
			continue
		}
		if r, _ := utf8.DecodeRuneInString(word); unicode.IsDigit(r) {
			continue
		}
		return true
	}
	return false
}

func dongNghiepNameBoundary(rest string) bool {
	if strings.HasPrefix(rest, " và ") || strings.HasPrefix(rest, " and ") {
		return true
	}
	rest = strings.TrimLeftFunc(rest, unicode.IsSpace)
	if rest == "" {
		return true
	}
	r, _ := utf8.DecodeRuneInString(rest)
	return strings.ContainsRune(",.!?;:)", r)
}

func dongNghiepCanMergeLateAttachment(req personalZaloChatbotRequest, draft dongNghiepDraft) bool {
	return strings.TrimSpace(req.Text) == "" && len(req.Mentions) == 0 && !draft.StartedAt.IsZero() &&
		req.SentAt.After(draft.StartedAt) && len(casework.NormalizeAttachments(normalizeDongNghiepAttachments(req))) != 0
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

// parseDongNghiepDue reads one deadline or ETA from a chat message.
func parseDongNghiepDue(text, tenantID string, now time.Time) *time.Time {
	return parseDongNghiepSchedule(text, dongNghiepLocation(tenantID), now, nil).Due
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

func summarizeDongNghiepTitle(text string) string {
	clean := strings.Join(strings.Fields(text), " ")
	if len([]rune(clean)) <= 120 {
		return clean
	}
	runes := []rune(clean)
	return strings.TrimSpace(string(runes[:117])) + "..."
}

func dongNghiepPreview(draft dongNghiepDraft) string {
	due := "không có hạn"
	if draft.DueAt != nil {
		due = draft.DueAt.Format("15:04 02/01")
	}
	files := "không có file"
	if len(draft.Attachments) > 0 {
		files = fmt.Sprintf("%d file", len(draft.Attachments))
		if draft.FilesTrimmed {
			files += fmt.Sprintf(" (chỉ giữ %d file đầu)", casework.ManagedMaxAttachments)
		}
	}
	reminder := "chỉ gửi thông báo giao việc"
	if draft.RemindAt != nil {
		reminder = "nhắc người chưa xong lúc " + draft.RemindAt.Format("15:04 02/01")
		if draft.ReminderEveryMinutes > 0 {
			reminder += ", " + dongNghiepEveryLabel(draft.ReminderEveryMinutes)
		}
	}
	destination := "gửi riêng từng người"
	if draft.DeliveryGroupID != "" {
		destination = "gửi vào nhóm nội bộ " + draft.GroupRequested + " và tag người phụ trách"
	}
	return fmt.Sprintf("Việc: %s. Mình sẽ tạo %d thẻ cho %s, hạn %s, kèm %s, %s, %s. Trả lời “giao việc” để xác nhận hoặc “hủy” để bỏ.",
		draft.Title, len(draft.AssigneeWhitelistIDs), strings.Join(draft.AssigneeNames, ", "), due, files, destination, reminder)
}

func nextDongNghiepSession(previous models.DongNghiepSession, req personalZaloChatbotRequest,
	scope dongNghiepScope, userID string, now time.Time) models.DongNghiepSession {
	sentAt := req.SentAt.Truncate(time.Millisecond)
	if sentAt.Before(previous.LastSentAt) {
		sentAt = previous.LastSentAt
	}
	return models.DongNghiepSession{
		ID: dongNghiepSessionID(req), TenantID: req.TenantID, ChannelID: req.ChannelID,
		AgentID: scope.agent.ID, Binding: scope.binding, UserID: userID, Revision: previous.Revision + 1,
		ExpiresAt:     now.Add(dongNghiepDraftMinutes * time.Minute),
		LastMessageID: req.MessageID, LastSentAt: sentAt,
	}
}

func saveDongNghiepSession(database *gorm.DB, previous uint64, row models.DongNghiepSession) error {
	var saved *gorm.DB
	if previous == 0 {
		saved = database.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
	} else {
		saved = database.Model(&models.DongNghiepSession{}).Where("id = ? AND revision = ?", row.ID, previous).
			Select("channel_id", "agent_id", "binding", "user_id", "revision", "expires_at", "last_message_id", "last_sent_at", "draft", "last_reply", "oa_reply_attempted", "oa_preview_delivered_at").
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

func writeDongNghiepReply(c *gin.Context, key string, req personalZaloChatbotRequest, binding, userID, reply string) {
	if reply == "" || key == "" {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	claims := personalZaloDeliveryClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   personalZaloDeliveryBinding(req),
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(15 * time.Minute)),
		},
		Role: dongNghiepDeliveryRole, IdentityID: userID, Permissions: binding,
		TextDigest: personalZaloIdentityDigest(reply),
	}
	token, err := signPersonalZaloDeliveryClaims(key, claims)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	c.JSON(http.StatusOK, gin.H{"reply": reply, "delivery_token": token})
}

func checkPersonalZaloDongNghiepDelivery(c *gin.Context, ctx context.Context, key string, req personalZaloChatbotRequest) bool {
	var claims personalZaloDeliveryClaims
	_, err := jwt.ParseWithClaims(req.DeliveryToken, &claims, func(*jwt.Token) (any, error) {
		return personalZaloDeliveryKey(key), nil
	}, jwt.WithValidMethods([]string{"HS256"}), jwt.WithExpirationRequired(), jwt.WithSubject(personalZaloDeliveryBinding(req)))
	if claims.Role != dongNghiepDeliveryRole {
		return false
	}
	if key == "" || err != nil || req.DeliveryPart != "text" || req.DeliveryDigest != claims.TextDigest {
		c.Status(http.StatusNoContent)
		return true
	}
	scope, enabled, err := loadDongNghiepScope(ctx, req)
	if err != nil || !enabled || scope.binding != claims.Permissions {
		if err != nil {
			c.Status(http.StatusServiceUnavailable)
		} else {
			c.Status(http.StatusNoContent)
		}
		return true
	}
	approved, err := personalZaloThreadApproved(ctx, req)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return true
	}
	if !approved {
		c.Status(http.StatusNoContent)
		return true
	}
	userID, err := dongNghiepStaffUser(db.DB.WithContext(ctx), scope.channel, req.SenderID, false)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return true
	}
	if userID == "" || userID != claims.IdentityID {
		c.Status(http.StatusNoContent)
		return true
	}
	var row models.DongNghiepSession
	err = db.DB.WithContext(ctx).Select("last_reply").Where(
		"id = ? AND binding = ? AND user_id = ? AND last_message_id = ? AND expires_at > ?",
		dongNghiepSessionID(req), scope.binding, userID, req.MessageID, time.Now(),
	).Take(&row).Error
	if err != nil || personalZaloIdentityDigest(row.LastReply) != claims.TextDigest {
		c.Status(http.StatusNoContent)
		return true
	}
	c.JSON(http.StatusOK, gin.H{"allowed": true})
	return true
}
