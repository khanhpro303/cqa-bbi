package handlers

import (
	"context"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/workers"
)

// HandleZaloOADongNghiep runs for a signed, account-bound OA inbox message
// from a whitelisted staff member before the agent answers it. It keeps the
// message's files and tags for the internal_work tools and reports whether
// Đồng nghiệp serves the sender on this OA, so the worker hands the message
// to the agent whatever a classifier would call it. It never replies: the
// agent reads the message and decides what to do.
func HandleZaloOADongNghiep(ctx context.Context, turn workers.ZaloOAInboxTurn) (bool, error) {
	req := personalZaloChatbotRequest{
		TenantID: turn.TenantID, ChannelID: turn.ChannelID, AccountExternalID: turn.AccountExternalID,
		SenderID: turn.SenderID, ThreadType: personalZaloThreadUser, ThreadID: turn.SenderID,
		MessageID: turn.MessageID, Text: turn.Text, SentAt: turn.SentAt, SourceAttachments: turn.Attachments, Mentions: turn.Mentions,
	}
	channel, err := loadDongNghiepChannel(db.DB.WithContext(ctx), req, "zalo_oa", dongNghiepChannelEnabled)
	if err != nil || channel.ID == "" {
		return false, err
	}
	scope, enabled, err := dongNghiepScopeForChannel(ctx, channel)
	if err != nil || !enabled {
		return false, err
	}
	return recordDongNghiepInbox(ctx, scope, req.SenderID, req.SentAt, normalizeDongNghiepAttachments(req), req.Mentions, time.Now())
}
