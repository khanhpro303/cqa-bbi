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
	dongNghiepDueToday = regexp.MustCompile(`(?i)\b([01]?\d|2[0-3])[:h]([0-5]\d)\s*(?:hôm\s*nay)?\b`)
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
	progress := !assignment && dongNghiepLooksLikeProgress(text)
	if !active && !replay && !lookup && !assignment && !progress {
		return dongNghiepTurnResult{}, nil
	}
	// OA accepts other webhook events on a longer window. Task commands use
	// the same freshness window as a Personal Zalo inbox bubble.
	if scope.channel.ChannelType == "zalo_oa" && !replay &&
		(req.SentAt.Before(now.Add(-2*time.Minute)) || req.SentAt.After(now.Add(30*time.Second))) {
		return silent, nil
	}
	if approve != nil {
		approved, err := approve()
		if err != nil || !approved {
			return silent, err
		}
	}
	userID, err := dongNghiepStaffUser(database, scope.channel, req.SenderID, false)
	if err != nil {
		return silent, err
	}
	if userID == "" || (row.UserID != "" && row.UserID != userID && active) {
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
	if progress {
		saveProgressReply := func(tx *gorm.DB, reply string) error {
			next := nextDongNghiepSession(row, req, scope, userID, now)
			next.LastReply = reply
			if active {
				next.Draft, next.ExpiresAt, next.OAPreviewDeliveredAt = row.Draft, row.ExpiresAt, row.OAPreviewDeliveredAt
			}
			return saveDongNghiepSession(tx, row.Revision, next)
		}
		reply, persisted, err := updateDongNghiepProgress(ctx, req.TenantID, userID, text, now, func(tx *gorm.DB, reply string) error {
			if err := confirmDongNghiepStaff(tx, req, scope, userID); err != nil {
				return err
			}
			return saveProgressReply(tx, reply)
		})
		if err != nil {
			return silent, err
		}
		if !persisted {
			if err := saveProgressReply(database, reply); err != nil {
				return silent, err
			}
		}
		return replyFor(reply), nil
	}

	if !active && lookup {
		reply, found, err := lookupDongNghiepProgress(ctx, req.TenantID, userID, text)
		if err != nil {
			return silent, err
		}
		if found || !assignment {
			return persistDongNghiepReply(database, req, scope, row, userID, now, dongNghiepDraft{}, reply)
		}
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
			_, err := casework.CreateManagedBatch(ctx, casework.ManagedCreateInput{
				TenantID: req.TenantID, CreatorUserID: userID, SourceChannelID: req.ChannelID,
				SourceThreadType: req.ThreadType, SourceThreadID: req.ThreadID, SourceMessageID: row.LastMessageID,
				IdempotencyKey: row.ID + ":" + strconv.FormatUint(row.Revision, 10),
				Title:          draft.Title, Detail: draft.Detail, Evidence: draft.Detail,
				DueAt: draft.DueAt, RemindAt: draft.RemindAt,
				AssigneeWhitelistIDs: draft.AssigneeWhitelistIDs, ExpectedWhitelistUsers: draft.ExpectedWhitelistUsers,
				Attachments: draft.Attachments, At: now, DeliveryGroupID: draft.DeliveryGroupID,
				ExpectedDeliveryGroupZaloID: draft.DeliveryGroupZaloID, ExpectedDeliveryGroupOAID: draft.DeliveryGroupOAID,
				ExpectedDeliveryGroupAssignees: draft.DeliveryGroupAssignees,
				Confirm: func(tx *gorm.DB, created casework.ManagedBatchResult) error {
					if err := confirmDongNghiepStaff(tx, req, scope, userID); err != nil {
						return err
					}
					next := nextDongNghiepSession(row, req, scope, userID, now)
					next.LastReply = fmt.Sprintf("Đã giao %d việc trong đợt %s. Mình sẽ theo dõi và nhắc theo lịch đã xác nhận.", len(created.Work), created.BatchID)
					return saveDongNghiepSession(tx, row.Revision, next)
				},
			})
			if err != nil {
				if !errors.Is(err, casework.ErrManagedInvalid) && !errors.Is(err, casework.ErrManagedForbidden) &&
					!errors.Is(err, casework.ErrManagedRecipient) && !errors.Is(err, casework.ErrManagedGroupDestination) {
					return silent, err
				}
				draft.Question = "Chưa thể giao việc. Kiểm tra lại người nhận hoặc hạn, rồi gửi thông tin cần sửa giúp mình."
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
	if len(req.Mentions) > 0 || (strings.Contains(text, "@") && dongNghiepPromoRef.MatchString(text)) {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(text))
	for _, marker := range []string{"giao việc", "giao task", "nhắc việc"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func dongNghiepLooksLikeProgress(text string) bool {
	lower := strings.ToLower(strings.TrimSpace(text))
	if strings.Contains(lower, "?") || strings.Contains(lower, "xong chưa") || strings.Contains(lower, "hoàn thành chưa") {
		return false
	}
	if dongNghiepWorkRef.MatchString(text) {
		for _, marker := range []string{"đã xong", "xong rồi", "hoàn thành", "đang làm", "đã nhận", "dự kiến", "eta", "chưa xong", "đang vướng"} {
			if strings.Contains(lower, marker) {
				return true
			}
		}
	}
	return false
}

func updateDongNghiepProgress(ctx context.Context, tenantID, userID, text string, now time.Time, persist func(*gorm.DB, string) error) (string, bool, error) {
	ref := strings.ToUpper(dongNghiepWorkRef.FindString(text))
	if ref == "" {
		return "Bạn ghi kèm mã việc dạng Txxxxxxxxxxxx trong tin nhắn giúp mình nhé.", false, nil
	}
	items, err := casework.FindManagedWork(ctx, casework.ManagedWorkScope{TenantID: tenantID, UserID: userID}, ref)
	if err != nil || len(items) != 1 || items[0].DisplayRef() != ref {
		return "Mình không tìm thấy đúng một việc bạn được phép cập nhật với mã " + ref + ".", false, nil
	}
	lower := strings.ToLower(text)
	status := ""
	switch {
	case strings.Contains(lower, "chưa xong"), strings.Contains(lower, "chưa hoàn thành"), strings.Contains(lower, "đang vướng"), strings.Contains(lower, "dự kiến"):
		status = "in_progress"
	case strings.Contains(lower, "đã xong"), strings.Contains(lower, "xong rồi"), strings.Contains(lower, "hoàn thành"):
		status = "resolved"
	case strings.Contains(lower, "đang làm"), strings.Contains(lower, "đã nhận"):
		status = "in_progress"
	}
	eta := parseDongNghiepDue(text, tenantID, now)
	if eta != nil && !eta.After(now) {
		return "Mốc dự kiến đã qua. Bạn gửi lại một thời gian ở tương lai giúp mình nhé.", false, nil
	}
	if eta != nil && status == "" {
		status = "in_progress"
	}
	var reply string
	_, err = casework.UpdateManagedProgress(ctx, casework.ManagedProgressInput{
		TenantID: tenantID, UserID: userID, CaseID: items[0].ID, Version: items[0].Version,
		Status: status, ETA: eta, Note: strings.TrimSpace(text), At: now,
		Confirm: func(tx *gorm.DB, status string, eta *time.Time) error {
			switch {
			case status == "resolved":
				reply = "Đã ghi nhận " + ref + " hoàn thành."
			case eta != nil:
				reply = "Đã cập nhật " + ref + " đang làm, dự kiến xong lúc " + dongNghiepLocal(*eta, tenantID).Format("15:04 02/01") + "."
			default:
				reply = "Đã cập nhật " + ref + " sang trạng thái đang làm."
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

func looksLikeDongNghiepLookup(text string) bool {
	lower := strings.ToLower(text)
	return strings.Contains(lower, "tới đâu") || strings.Contains(lower, "tiến độ") ||
		strings.Contains(lower, "xong chưa") || strings.Contains(lower, "đã báo khách")
}

func lookupDongNghiepProgress(ctx context.Context, tenantID, userID, text string) (string, bool, error) {
	query := dongNghiepWorkRef.FindString(text)
	if query == "" {
		query = dongNghiepPromoRef.FindString(text)
	}
	if query == "" {
		return "Bạn gửi mã việc hoặc mã chương trình cần tra tiến độ nhé.", false, nil
	}
	items, err := casework.FindManagedWork(ctx, casework.ManagedWorkScope{TenantID: tenantID, UserID: userID}, query)
	if err != nil || len(items) == 0 {
		return "Mình chưa thấy việc bạn được xem với mã " + query + ".", false, err
	}
	var lines []string
	for _, item := range items {
		states := map[string]string{"open": "Cần làm", "in_progress": "Đang làm", "resolved": "Đã xong", "cancelled": "Đã hủy"}
		line := fmt.Sprintf("%s · %s · %s", item.DisplayRef(), item.AssigneeName, states[item.Status])
		if item.ETA != nil && item.Status == "in_progress" {
			line += " · dự kiến " + dongNghiepLocal(*item.ETA, tenantID).Format("15:04 02/01")
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), true, nil
}

func dongNghiepCommand(text string) string {
	value := strings.ToLower(strings.TrimSpace(text))
	switch value {
	case "giao việc", "xác nhận giao việc", "tạo việc":
		return "confirm"
	case "hủy", "huỷ", "bỏ":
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
	if draft.Title == "" {
		draft.Title = summarizeDongNghiepTitle(text)
		draft.Detail = text
	}
	assignees, expectedUsers, names, err := resolveDongNghiepAssignees(ctx, req, channel, actorUserID, text)
	if err != nil {
		return ask(err.Error())
	}
	if len(assignees) > 0 {
		draft.AssigneeWhitelistIDs, draft.ExpectedWhitelistUsers, draft.AssigneeNames = assignees, expectedUsers, names
	}
	draft.Attachments = casework.NormalizeAttachments(append(draft.Attachments, normalizeDongNghiepAttachments(req)...))
	lower := strings.ToLower(text)
	if strings.Contains(lower, "không có hạn") || strings.Contains(lower, "không cần hạn") {
		draft.NoDue, draft.DueAt, draft.RemindAt = true, nil, nil
	} else if due := parseDongNghiepDue(text, req.TenantID, now); due != nil {
		draft.NoDue, draft.DueAt = false, due
	}
	if len(draft.AssigneeWhitelistIDs) == 0 {
		return ask("Bạn giao việc cho ai? Hãy tag hoặc ghi đúng tên nhân viên đã liên kết whitelist.")
	}
	if draft.GroupRequested != "" {
		group, groupAssignees, question := selectDongNghiepGroup(ctx, req.TenantID, actorUserID, draft)
		if question != "" {
			return ask(question)
		}
		draft.DeliveryGroupID, draft.DeliveryGroupZaloID, draft.DeliveryGroupOAID = group.CRMGroupID, group.ZaloGroupID, group.Channel.ID
		draft.DeliveryGroupAssignees = groupAssignees
	}
	if draft.Title == "" || strings.EqualFold(draft.Title, "giao việc") {
		if text == "" || strings.EqualFold(text, "giao việc") || len(req.Mentions) > 0 {
			return ask("Bạn muốn giao việc gì? Ghi nội dung cần hoàn thành giúp mình nhé.")
		}
		draft.Title, draft.Detail = summarizeDongNghiepTitle(text), text
	}
	if strings.Contains(strings.ToLower(draft.Detail), "pdf") && len(draft.Attachments) == 0 {
		return ask("Bạn gửi các file PDF cần đính kèm vào cuộc chat này nhé.")
	}
	if draft.DueAt == nil && !draft.NoDue {
		return ask("Hạn hoàn thành là khi nào? Bạn có thể trả lời “15:00 hôm nay” hoặc “không có hạn”.")
	}
	if draft.DueAt != nil {
		if !draft.DueAt.After(now) {
			return ask("Mốc hạn đã qua. Bạn gửi lại thời gian ở tương lai giúp mình nhé.")
		}
		remind := draft.DueAt.Add(-30 * time.Minute)
		draft.RemindAt = nil
		if remind.After(now) {
			draft.RemindAt = &remind
		}
	}
	draft.Question = ""
	return draft, dongNghiepPreview(draft)
}

func resolveDongNghiepAssignees(ctx context.Context, req personalZaloChatbotRequest, channel models.Channel, actorUserID, text string) ([]string, map[string]string, []string, error) {
	database := db.DB.WithContext(ctx)
	eligible, err := casework.ListAssignableManagedStaff(ctx, req.TenantID, actorUserID)
	if err != nil {
		return nil, nil, nil, err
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
	if len(req.Mentions) > 0 {
		for _, mention := range req.Mentions {
			userID, err := dongNghiepStaffUser(database, channel, mention.UserID, false)
			if err != nil {
				return nil, nil, nil, err
			}
			if userID == "" {
				return nil, nil, nil, fmt.Errorf("Tag %q chưa liên kết duy nhất với một nhân viên whitelist.", mention.DisplayName)
			}
			if err := add(userID, mention.DisplayName); err != nil {
				return nil, nil, nil, err
			}
		}
	} else {
		var rows []models.ZaloWhitelist
		if err := database.Model(&models.ZaloWhitelist{}).Select("zalo_whitelist.*").
			Joins("JOIN channels ON channels.id = zalo_whitelist.channel_id AND channels.tenant_id = zalo_whitelist.tenant_id").
			Where("zalo_whitelist.tenant_id = ? AND zalo_whitelist.status = ? AND zalo_whitelist.user_id <> ''", req.TenantID, "active").
			Where("channels.channel_type = ? AND channels.is_active = ?", "zalo_oa", true).
			Order("zalo_whitelist.name, zalo_whitelist.id").Find(&rows).Error; err != nil {
			return nil, nil, nil, err
		}
		usersByName := make(map[string]map[string]struct{}, len(rows))
		for _, row := range rows {
			name := normalizeDongNghiepName(row.Name)
			if name == "" {
				continue
			}
			if usersByName[name] == nil {
				usersByName[name] = map[string]struct{}{}
			}
			usersByName[name][row.UserID] = struct{}{}
		}
		typedNames, err := exactDongNghiepTypedNames(text, usersByName)
		if err != nil {
			return nil, nil, nil, err
		}
		for _, name := range typedNames {
			users := usersByName[name]
			if len(users) != 1 {
				return nil, nil, nil, fmt.Errorf("Tên %q có nhiều tài khoản. Bạn tag đúng người giúp mình nhé.", name)
			}
			for userID := range users {
				if err := add(userID, name); err != nil {
					return nil, nil, nil, err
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
	return ids, expectedUsers, names, nil
}

func normalizeDongNghiepName(value string) string {
	return strings.ToLower(strings.Join(strings.Fields(value), " "))
}

func exactDongNghiepTypedNames(text string, usersByName map[string]map[string]struct{}) ([]string, error) {
	normalized := normalizeDongNghiepName(text)
	if normalized == "" {
		return nil, nil
	}
	if !strings.Contains(normalized, "@") {
		if _, ok := usersByName[normalized]; ok {
			return []string{normalized}, nil
		}
		return nil, nil
	}
	seen := map[string]bool{}
	var names []string
	for offset := 0; offset < len(normalized); {
		marker := strings.IndexByte(normalized[offset:], '@')
		if marker < 0 {
			break
		}
		start := offset + marker + 1
		var matched []string
		for name := range usersByName {
			if strings.HasPrefix(normalized[start:], name) && dongNghiepNameBoundary(normalized[start+len(name):]) {
				matched = append(matched, name)
			}
		}
		if len(matched) > 1 {
			return nil, errors.New("Tên người nhận bị trùng hoặc chồng lấn. Bạn tag đúng tài khoản giúp mình nhé.")
		}
		if len(matched) == 0 {
			return nil, errors.New("Có tên sau @ chưa khớp whitelist. Bạn ghi đầy đủ tên và ngăn cách bằng dấu phẩy hoặc “và” nhé.")
		}
		if len(matched) == 1 && !seen[matched[0]] {
			seen[matched[0]] = true
			names = append(names, matched[0])
		}
		offset = start
	}
	return names, nil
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

func parseDongNghiepDue(text, tenantID string, now time.Time) *time.Time {
	match := dongNghiepDueToday.FindStringSubmatch(text)
	if len(match) != 3 {
		return nil
	}
	hour, _ := strconv.Atoi(match[1])
	minute, _ := strconv.Atoi(match[2])
	local := dongNghiepLocal(now, tenantID)
	if strings.Contains(strings.ToLower(text), "ngày mai") {
		local = local.AddDate(0, 0, 1)
	}
	due := time.Date(local.Year(), local.Month(), local.Day(), hour, minute, 0, 0, local.Location())
	return &due
}

func dongNghiepLocal(at time.Time, tenantID string) time.Time {
	location, err := time.LoadLocation(engine.TenantTimezone(tenantID))
	if err != nil {
		location = time.FixedZone("Asia/Ho_Chi_Minh", 7*60*60)
	}
	return at.In(location)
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
	}
	reminder := "chỉ gửi thông báo giao việc"
	if draft.RemindAt != nil {
		reminder = "nhắc lúc " + draft.RemindAt.Format("15:04 02/01")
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
