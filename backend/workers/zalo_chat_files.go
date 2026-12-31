package workers

import (
	"context"
	"log"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/chatfiles"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// zaloOATurnFiles lists the files that came with the message being answered.
func zaloOATurnFiles(payload ZaloWebhookPayload, now time.Time) []chatfiles.File {
	var files []chatfiles.File
	for _, attachment := range zaloOAWorkAttachments(payload) {
		if attachment.Type == "file" {
			files = append(files, chatfiles.File{Name: attachment.Name, URL: attachment.URL, SentAt: now, Current: true})
		}
	}
	return files
}

func zaloOATurnHasFile(payload ZaloWebhookPayload) bool {
	return len(zaloOATurnFiles(payload, time.Time{})) > 0
}

// zaloOAChatFiles is what the answering agent is told about the files the
// sender sent, in this turn or earlier in this chat (package chatfiles).
// groupID is "" in a 1:1 chat; groupUpdated is when the group's customer was
// last changed, in milliseconds: earlier files are not carried over. staff: the
// sender is staff.
func zaloOAChatFiles(ctx context.Context, cfg *config.Config, channel models.Channel, groupID string, groupUpdated int64, payload ZaloWebhookPayload, staff bool) string {
	if !payload.SignatureVerified || payload.Sender.ID == "" {
		return ""
	}
	now, ok := strictZaloWebhookTime(payload.Timestamp)
	if !ok {
		now = time.Now()
	}
	var since time.Time
	if groupUpdated > 0 {
		since = time.UnixMilli(groupUpdated)
	}
	files := zaloOATurnFiles(payload, now)
	rows, err := chatfiles.Archived(ctx, chatfiles.Sender{
		TenantID: channel.TenantID, ChannelID: channel.ID,
		ConversationID: firstNonBlank(groupID, payload.Sender.ID), ID: payload.Sender.ID,
	}, since, now, append([]string{payload.Message.MsgID, payload.Message.AlternateID}, payload.CollectedMsgIDs...))
	if err != nil {
		log.Printf("[chat-files] channel %s: list the sender's files: %v", channel.ID, err)
	}
	for _, row := range rows {
		for _, document := range zaloOAArchivedReplyMedia(row).Documents {
			files = append(files, chatfiles.File{Name: document.Name, URL: document.URL, SentAt: row.SentAt})
		}
	}
	return chatfiles.Context(ctx, chatfiles.Chat{Cfg: cfg, TenantID: channel.TenantID, ChannelID: channel.ID, Staff: staff}, files, now)
}

// keepZaloOAGuestFile archives the file an unverified sender sends while their
// guest session is open, as the text turns of that session are: the bot answers
// a guest's text only, and is told of the file when they ask about it. Nothing
// is kept while the channel does not read guests' files.
func keepZaloOAGuestFile(ctx context.Context, channel models.Channel, credentials channels.ZaloOACredentials, meta ChannelMetadata, payload ZaloWebhookPayload) {
	if !meta.GuestFileReadingEnabled || db.RedisClient == nil || !payload.SignatureVerified || payload.CollectedTurn || payload.EventName != "user_send_file" || payload.Sender.ID == "" {
		return
	}
	sessionID, _, err := readZaloOAGuestSession(ctx, zaloOAGuestSessionKey(channel.ID, payload.Sender.ID))
	if err != nil {
		log.Printf("[chat-files] channel %s: %v", channel.ID, err)
	}
	if sessionID != "" {
		archiveZaloOADirectInboundLine(ctx, channel, credentials, payload, "")
	}
}
