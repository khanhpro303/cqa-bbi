package handlers

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

const (
	internalNoticeOpenFor  = 30 * time.Minute
	internalNoticeSendTime = 20 * time.Second
	// The bot still has to write its answer after the draft is stored, and the
	// person to read it: what they typed sooner than this is not their yes.
	internalNoticeReadTime = 5 * time.Second
	// A notice still "sending" after this lost its process: Zalo may have it.
	internalNoticeSendingFor = time.Minute
	// How long the agent is reminded of what the person already sent.
	internalNoticeRecentFor = 30 * time.Minute
)

// internalNoticeCaller is a verified staff member's turn.
type internalNoticeCaller struct {
	dongNghiepCaller
	turnAt int64 // when the turn's first message was sent, in Unix milliseconds
}

// notices are the ones this person asked for in this chat.
func (c internalNoticeCaller) notices(ctx context.Context) *gorm.DB {
	return c.noticesTx(db.DB.WithContext(ctx))
}

func (c internalNoticeCaller) noticesTx(tx *gorm.DB) *gorm.DB {
	return tx.Model(&models.InternalWorkNotice{}).
		Where("tenant_id = ? AND source_channel_id = ? AND sender_zalo_id = ? AND actor_user_id = ?",
			c.scope.channel.TenantID, c.scope.channel.ID, c.sender, c.userID)
}

// recentInternalNotices are the notices in query that the person agreed to
// lately, newest first.
func recentInternalNotices(query *gorm.DB, now time.Time) ([]models.InternalWorkNotice, error) {
	var rows []models.InternalWorkNotice
	err := query.Where("attempted_at >= ?", now.Add(-internalNoticeRecentFor)).Order("attempted_at DESC, id").Limit(20).Find(&rows).Error
	return rows, err
}

// draftInternalNotice prepares the exact message for one internal group and
// keeps it for the sender's yes. One message may ask for several groups, a
// draft each. What an earlier message left waiting is dropped, so a later yes
// can only mean what the person was asked last; the agent is told of it.
func draftInternalNotice(ctx context.Context, caller internalNoticeCaller, groupName, body string) (gin.H, error) {
	now := dongNghiepClock()
	var earlier []models.InternalWorkNotice
	if err := caller.notices(ctx).Where("status = ? AND draft_turn_id <> ?", models.WorkNoticeDraft, caller.turnID).
		Order("created_at, id").Find(&earlier).Error; err != nil {
		return nil, err
	}
	var dropped []gin.H
	for _, row := range earlier {
		gone := caller.notices(ctx).Where("id = ? AND status = ?", row.ID, models.WorkNoticeDraft).Delete(&models.InternalWorkNotice{})
		if gone.Error != nil {
			return nil, gone.Error
		}
		// Not when a send took it meanwhile, nor an old draft the person let go.
		if gone.RowsAffected == 1 && now.Before(row.ExpiresAt) {
			dropped = append(dropped, gin.H{"group": engine.UntrustedText(row.GroupName), "text": row.Text})
		}
	}
	answer, err := draftInternalGroupNotice(ctx, caller, groupName, body)
	if err != nil || len(dropped) == 0 {
		return answer, err
	}
	answer["dropped_not_sent"] = dropped
	answer["dropped_note"] = "Các bản soạn trước này đã bỏ và chưa gửi. Bản cũ của tin đang sửa thì bỏ qua; người nhắn vẫn muốn gửi bản khác thì soạn lại bản đó."
	return answer, nil
}

func draftInternalGroupNotice(ctx context.Context, caller internalNoticeCaller, groupName, body string) (gin.H, error) {
	now := dongNghiepClock().UTC().Truncate(time.Millisecond)
	tenantID := caller.scope.channel.TenantID
	refuse := func(code string, fields ...any) (gin.H, error) {
		return gin.H{"ready": false, "problems": []gin.H{dongNghiepProblem(code, fields...)}}, nil
	}
	if groupName == "" || body == "" {
		return refuse("group_and_text_required")
	}
	groups, err := casework.ListInternalGroups(ctx, tenantID, caller.userID)
	if err != nil {
		return nil, err
	}
	matches := slices.DeleteFunc(slices.Clone(groups), func(group casework.InternalGroup) bool { return group.ID != groupName })
	if len(matches) == 0 {
		matches = matchDongNghiepNames(groups, groupName, func(group casework.InternalGroup) string { return group.Name })
	}
	switch {
	case len(matches) == 0:
		return refuse("group_not_found", "groups", internalGroupChoices(groups))
	case len(matches) > 1:
		return refuse("group_ambiguous", "groups", internalGroupChoices(matches))
	}
	group := matches[0]
	notReady := func(problem string) (gin.H, error) {
		return refuse("group_not_ready", "group", engine.UntrustedText(group.Name), "reason", internalGroupProblemText(problem))
	}
	if group.Problem != "" {
		return notReady(group.Problem)
	}
	destination, err := casework.InternalNoticeDestination(ctx, tenantID, group.ID, caller.userID)
	if errors.Is(err, casework.ErrManagedGroupDestination) || errors.Is(err, casework.ErrManagedRecipient) {
		return notReady(casework.InternalGroupOther)
	}
	if err != nil {
		return nil, err
	}
	text, err := internalNoticeText(ctx, caller.userID, body)
	if err != nil {
		return nil, err
	}
	if length := utf8.RuneCountInString(text); length > channels.MaxZaloInternalWorkTextRunes {
		return refuse("text_too_long", "length", length, "max", channels.MaxZaloInternalWorkTextRunes)
	}
	// Asked for in any chat with the bot.
	recent, err := recentInternalNotices(db.DB.WithContext(ctx).
		Where("tenant_id = ? AND actor_user_id = ? AND crm_group_id = ?", tenantID, caller.userID, group.ID), now)
	if err != nil {
		return nil, err
	}
	for _, row := range recent {
		// The message that confirmed it is processed again.
		if row.ConfirmTurnID == caller.turnID && row.Text == text {
			return internalNoticeOutcome(row, now), nil
		}
	}
	recent = slices.DeleteFunc(recent, func(row models.InternalWorkNotice) bool { return row.Status == models.WorkNoticeFailed })
	row := models.InternalWorkNotice{
		ID: pkg.NewUUID(), TenantID: tenantID, ActorUserID: caller.userID, SourceChannelID: caller.scope.channel.ID,
		SenderZaloID: caller.sender, DraftTurnID: caller.turnID, CRMGroupID: group.ID, GroupName: group.Name,
		ChannelID: destination.Channel.ID, ChannelName: destination.Channel.Name, ZaloGroupID: destination.ZaloGroupID,
		Text: text, Status: models.WorkNoticeDraft, ExpiresAt: now.Add(internalNoticeOpenFor), CreatedAt: now, UpdatedAt: now,
	}
	err = db.TransactionRetryingDeadlock(db.DB.WithContext(ctx), func(tx *gorm.DB) error {
		if err := caller.noticesTx(tx).Where("status = ? AND crm_group_id = ?", models.WorkNoticeDraft, group.ID).
			Delete(&models.InternalWorkNotice{}).Error; err != nil {
			return err
		}
		return tx.Create(&row).Error
	})
	if err != nil {
		return nil, err
	}
	answer := internalNoticeSummary(row)
	answer["ready"], answer["employees_in_crm"] = true, len(destination.ExpectedMembers)
	answer["next"] = "Chưa gửi. Đọc lại nguyên văn text và tên nhóm cho người nhắn (thêm tên kênh khi có nhóm trùng tên), rồi hỏi \"gửi luôn nhé?\". Họ đồng ý ở tin nhắn sau thì gọi internal_work_notice_send."
	if len(recent) > 0 {
		answer["recent_notice_to_this_group"] = internalNoticeOutcome(recent[0], now)
		answer["next"] = "Nhóm này vừa có tin trong recent_notice_to_this_group: nói rõ điều đó trước. " + answer["next"].(string)
	}
	return answer, nil
}

func internalGroupChoices(groups []casework.InternalGroup) []gin.H {
	choices := make([]gin.H, 0, min(len(groups), internalGroupsMax))
	for _, group := range groups[:min(len(groups), internalGroupsMax)] {
		choices = append(choices, gin.H{"id": group.ID, "name": engine.UntrustedText(group.Name), "channel": engine.UntrustedText(group.Channel)})
	}
	return choices
}

// internalNoticeText is the message as the group reads it: signed with the name
// of the person who asked, and unable to tag anyone.
func internalNoticeText(ctx context.Context, userID, body string) (string, error) {
	var user models.User
	if err := db.DB.WithContext(ctx).Select("id", "name").Where("id = ?", userID).Take(&user).Error; err != nil {
		return "", err
	}
	from := "Thông báo nội bộ"
	if name := engine.UntrustedText(user.Name); name != "" && !strings.Contains(name, "@") {
		from = "Thông báo từ " + name
	}
	body = strings.ReplaceAll(strings.ToValidUTF8(body, ""), "\x00", "")
	return strings.ReplaceAll(from+": "+strings.TrimSpace(channels.ZaloPlainText(body)), "[@", "(@"), nil
}

// sendInternalNotice posts the draft the person agreed to in a later message.
func sendInternalNotice(ctx context.Context, caller internalNoticeCaller, noticeID string) (gin.H, error) {
	now := dongNghiepClock().UTC().Truncate(time.Millisecond)
	tenantID := caller.scope.channel.TenantID
	if caller.turnID == "" || caller.turnAt <= 0 {
		return nil, dongNghiepToolError{code: "confirmation_unavailable"}
	}
	var drafts []models.InternalWorkNotice
	if err := caller.notices(ctx).Where("status = ?", models.WorkNoticeDraft).Order("created_at, id").Find(&drafts).Error; err != nil {
		return nil, err
	}
	var row models.InternalWorkNotice
	var waiting []gin.H // drafts the person has seen and may be agreeing to
	expired, unseen := false, false
	for _, draft := range drafts {
		switch {
		case !now.Before(draft.ExpiresAt):
			expired = true
		case caller.turnID == draft.DraftTurnID || caller.turnAt < draft.CreatedAt.Add(internalNoticeReadTime).UnixMilli():
			unseen = true
		default:
			waiting = append(waiting, internalNoticeSummary(draft))
			if draft.ID == noticeID {
				row = draft
			}
		}
	}
	if row.ID == "" {
		if noticeID != "" {
			var named []models.InternalWorkNotice
			if err := caller.notices(ctx).Where("id = ? AND status <> ?", noticeID, models.WorkNoticeDraft).Find(&named).Error; err != nil {
				return nil, err
			}
			if len(named) == 1 {
				return internalNoticeOutcome(named[0], now), nil
			}
		}
		return nil, noNoticeToSend(ctx, caller, now, waiting, unseen, expired)
	}
	resolve := func(ctx context.Context) (casework.ManagedWorkGroupDeliveryDestination, error) {
		return casework.InternalNoticeDestination(ctx, tenantID, row.CRMGroupID, caller.userID)
	}
	destination, err := resolve(ctx)
	if errors.Is(err, casework.ErrManagedGroupDestination) || errors.Is(err, casework.ErrManagedRecipient) ||
		err == nil && (destination.Channel.ID != row.ChannelID || destination.ZaloGroupID != row.ZaloGroupID) {
		return nil, dongNghiepToolError{code: "group_changed_draft_again"}
	}
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	claimed := caller.notices(ctx).Where("id = ? AND status = ?", row.ID, models.WorkNoticeDraft).
		Updates(map[string]any{"status": models.WorkNoticeSending, "confirm_turn_id": caller.turnID, "attempted_at": now, "updated_at": now})
	if claimed.Error != nil {
		return nil, claimed.Error
	}
	if claimed.RowsAffected != 1 {
		// Another call took it, or a newer draft replaced it.
		var taken []models.InternalWorkNotice
		if err := caller.notices(ctx).Where("id = ?", row.ID).Find(&taken).Error; err != nil {
			return nil, err
		}
		if len(taken) == 0 {
			return nil, dongNghiepToolError{code: "notice_not_found"}
		}
		return internalNoticeOutcome(taken[0], now), nil
	}
	// From here the outcome must be known and kept, also when the turn is
	// cancelled meanwhile.
	kept := context.WithoutCancel(ctx)
	sendCtx, cancel := context.WithTimeout(kept, internalNoticeSendTime)
	defer cancel()
	status, messageID, sendErr := engine.SendInternalGroupNotice(sendCtx, cfg, destination, row.ID, row.Text, resolve)
	row.Status, row.Reason, row.ProviderMessageID = status, dongNghiepShort(engine.UntrustedText(engine.InternalNoticeReason(sendErr)), 900), messageID
	if err := caller.notices(kept).Where("id = ?", row.ID).Updates(map[string]any{"status": row.Status, "reason": row.Reason,
		"provider_message_id": row.ProviderMessageID, "updated_at": dongNghiepClock().UTC()}).Error; err != nil {
		// The row stays "sending", so it is never sent again.
		log.Printf("[internal-notice] %s is %s but was not saved: %v", row.ID, status, err)
	}
	logInternalNotice(kept, row)
	return internalNoticeOutcome(row, now), nil
}

// noNoticeToSend is the answer when this call names no draft that may be sent.
// It always tells what the person's chat sent lately, so that the agent
// neither reports a notice that did not go out nor sends one again.
func noNoticeToSend(ctx context.Context, caller internalNoticeCaller, now time.Time, waiting []gin.H, unseen, expired bool) error {
	recent, err := recentInternalNotices(caller.notices(ctx), now)
	if err != nil {
		return err
	}
	refusal := dongNghiepToolError{code: "notice_not_found", details: gin.H{}}
	next := "Lần gọi này không gửi gì."
	switch {
	case len(waiting) > 0:
		refusal.code = "choose_a_waiting_notice"
		refusal.details["waiting"] = waiting
		next += " waiting là các tin đang chờ. Bạn đã đọc lại nguyên văn tin nào cho người nhắn và họ vừa đồng ý gửi tin đó thì gọi lại internal_work_notice_send với notice_id của tin đó. Không thì đọc lại và hỏi."
	case unseen:
		refusal.code = "confirm_in_a_later_message"
		next += " Tin vừa soạn phải được đọc lại cho người nhắn, họ đồng ý ở tin nhắn sau thì mới gửi."
	case expired:
		refusal.code = "notice_expired"
		next += " Bản soạn đã quá hạn, soạn lại rồi hỏi lại."
	}
	if len(recent) > 0 {
		sent := make([]gin.H, 0, len(recent))
		for _, row := range recent {
			sent = append(sent, internalNoticeOutcome(row, now))
		}
		refusal.details["already_confirmed"] = sent
		next += " already_confirmed là các tin họ đã đồng ý trước đó và kết quả của từng tin."
	}
	refusal.details["next"] = next
	return refusal
}

func logInternalNotice(ctx context.Context, row models.InternalWorkNotice) {
	var user models.User
	_ = db.DB.WithContext(ctx).Select("id", "email").Where("id = ?", row.ActorUserID).Take(&user).Error
	db.LogActivity(row.TenantID, row.ActorUserID, user.Email, "internal_work.group_notice", "crm_group", row.CRMGroupID,
		"Nhờ chatbot gửi tin vào nhóm "+row.GroupName+": "+row.Text, row.Reason, "")
}

func internalNoticeSummary(row models.InternalWorkNotice) gin.H {
	return gin.H{"notice_id": row.ID, "group": engine.UntrustedText(row.GroupName), "channel": engine.UntrustedText(row.ChannelName), "text": row.Text}
}

// internalNoticeOutcome is what became of a confirmed notice, for the agent to
// tell the person. No outcome invites sending the same notice again.
func internalNoticeOutcome(row models.InternalWorkNotice, now time.Time) gin.H {
	answer := internalNoticeSummary(row)
	if row.Status == models.WorkNoticeSending && (row.AttemptedAt == nil || now.Sub(*row.AttemptedAt) >= internalNoticeSendingFor) {
		row.Status = models.WorkNoticeUnconfirmed
	}
	answer["status"] = row.Status
	if row.AttemptedAt != nil {
		answer["confirmed_at"] = dongNghiepToolTime(row.AttemptedAt, row.TenantID)
	}
	if row.Reason != "" {
		answer["reason"] = row.Reason
	}
	switch row.Status {
	case models.WorkNoticeSent:
		answer["next"] = "Báo người nhắn là tin đã vào nhóm."
	case models.WorkNoticeFailed:
		answer["next"] = "Tin chắc chắn chưa vào nhóm. Nói rõ lý do; muốn gửi lại thì soạn lại sau khi đã xử lý lý do đó."
	case models.WorkNoticeSending:
		answer["next"] = "Tin đang được gửi, chưa có kết quả. Không gửi lại."
	default:
		answer["next"] = "Chưa rõ tin đã vào nhóm hay chưa. Nhờ người nhắn mở nhóm để xem trước, không tự gửi lại."
	}
	return answer
}
