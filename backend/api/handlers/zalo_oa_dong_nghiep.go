package handlers

import (
	"context"
	"errors"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/workers"
	"gorm.io/gorm"
)

// HandleZaloOADongNghiep is called only for a signed, account-bound OA inbox
// turn from the worker. It shares the draft and confirmation with Personal Zalo.
func HandleZaloOADongNghiep(ctx context.Context, turn workers.ZaloOAInboxTurn, send func(context.Context, string) error) (bool, error) {
	req := personalZaloChatbotRequest{
		TenantID: turn.TenantID, ChannelID: turn.ChannelID, AccountExternalID: turn.AccountExternalID,
		SenderID: turn.SenderID, ThreadType: personalZaloThreadUser, ThreadID: turn.SenderID,
		MessageID: turn.MessageID, Text: turn.Text, SentAt: turn.SentAt, SourceAttachments: turn.Attachments, Mentions: turn.Mentions,
	}
	channel, err := loadDongNghiepChannel(db.DB.WithContext(ctx), req, "zalo_oa")
	if err != nil || channel.ID == "" {
		return false, err
	}
	userID, err := dongNghiepStaffUser(db.DB.WithContext(ctx), channel, req.SenderID, false)
	if err != nil || userID == "" {
		return false, err
	}
	scope, enabled, err := dongNghiepScopeForChannel(ctx, channel)
	if err != nil || !enabled {
		return false, err
	}
	result, err := handleDongNghiepTurn(ctx, req, scope, turn.Text, time.Now(), nil)
	if err != nil || result.reply == "" {
		return result.handled, err
	}
	// The same task can be retried after the provider has already received
	// this reply. Claim the persisted reply once before entering the network.
	database := db.DB.WithContext(ctx)
	channel, err = loadDongNghiepChannel(database, req, "zalo_oa")
	if err != nil || channel.ID == "" {
		return true, err
	}
	current, err := dongNghiepStaffUser(database, channel, req.SenderID, false)
	if err != nil || current != result.userID {
		return true, err
	}
	currentScope, enabled, err := dongNghiepScopeForChannel(ctx, channel)
	if err != nil || !enabled || currentScope.binding != scope.binding {
		return true, err
	}
	replyRow := database.Model(&models.DongNghiepSession{}).
		Where("id = ? AND binding = ? AND user_id = ? AND last_message_id = ? AND expires_at > ?",
			dongNghiepSessionID(req), scope.binding, current, req.MessageID, time.Now()).
		Session(&gorm.Session{})
	claimed := replyRow.Where("oa_reply_attempted = ?", false).UpdateColumn("oa_reply_attempted", true)
	if claimed.Error != nil || claimed.RowsAffected != 1 {
		return true, claimed.Error
	}
	err = send(ctx, result.reply)
	if result.preview && err == nil {
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return true, replyRow.WithContext(saveCtx).UpdateColumn("oa_preview_delivered_at", time.Now().UTC().Truncate(time.Millisecond)).Error
	}
	if errors.Is(err, channels.ErrInternalWorkUnavailable) {
		// The provider explicitly refused the send or we failed before the
		// request. Only that outcome allows another worker to send this reply.
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if reset := replyRow.WithContext(saveCtx).UpdateColumn("oa_reply_attempted", false).Error; reset != nil {
			return true, errors.Join(err, reset)
		}
	}
	return true, err
}
