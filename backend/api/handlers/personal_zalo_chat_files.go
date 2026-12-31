package handlers

import (
	"context"
	"log"
	"slices"
	"time"

	"github.com/vietbui/chat-quality-agent/chatfiles"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func personalZaloFileAttachment(attachment models.WorkAttachmentSource) bool {
	return attachment.Type == "file"
}

// personalZaloChatFiles is what the answering agent is told about the files the
// sender sent, in this turn or earlier in this chat (package chatfiles).
func personalZaloChatFiles(ctx context.Context, cfg *config.Config, req personalZaloChatbotRequest) string {
	now := req.SentAt
	if now.IsZero() {
		now = time.Now()
	}
	return chatfiles.Context(ctx, chatfiles.Chat{Cfg: cfg, TenantID: req.TenantID, ChannelID: req.ChannelID, Staff: req.fromStaff()},
		personalZaloSentFiles(ctx, req, now), now)
}

// personalZaloSentFiles lists the sender's own files: other members' files in a
// group are theirs to ask about. The recent chat comes with the turn but only
// goes a few messages back; the archive has the rest, once it was synced.
func personalZaloSentFiles(ctx context.Context, req personalZaloChatbotRequest, now time.Time) []chatfiles.File {
	var files []chatfiles.File
	seen := []string{req.MessageID}
	for _, attachment := range personalZaloWorkAttachments(req) {
		seen = append(seen, attachment.MessageID)
		if personalZaloFileAttachment(attachment) {
			files = append(files, chatfiles.File{Name: attachment.Name, URL: attachment.URL, SentAt: now, Current: true})
		}
	}
	archived := personalZaloQuoteArchive(ctx, req)
	for _, message := range slices.Backward(req.RecentMessages) {
		if message.FromAccount || message.SenderID != req.SenderID || message.MessageID == "" || slices.Contains(seen, message.MessageID) ||
			message.SentAt.Before(now.Add(-chatfiles.Window)) || !slices.ContainsFunc(message.SourceAttachments, personalZaloFileAttachment) {
			continue
		}
		seen = append(seen, message.MessageID)
		if row, ok := archived(message.MessageID); ok && personalZaloQuoteDeleted(row) {
			continue
		}
		for _, attachment := range message.SourceAttachments {
			if personalZaloFileAttachment(attachment) {
				files = append(files, chatfiles.File{Name: attachment.Name, URL: attachment.URL, SentAt: message.SentAt})
			}
		}
	}
	// As for the recent chat, a group's files are not carried over to the
	// customer it was changed to (bindPersonalGroupHistory).
	var since time.Time
	if req.groupAccess != nil && req.groupAccess.GroupUpdatedMillis > 0 {
		since = time.UnixMilli(req.groupAccess.GroupUpdatedMillis)
	}
	rows, err := chatfiles.Archived(ctx, chatfiles.Sender{
		TenantID: req.TenantID, ChannelID: req.ChannelID,
		ConversationID: composeImportConversationID(req.ThreadType, req.ThreadID), ID: req.SenderID,
	}, since, now, seen)
	if err != nil {
		log.Printf("[chat-files] channel %s: list the sender's files: %v", req.ChannelID, err)
	}
	for _, row := range rows {
		_, _, _, documents := personalZaloArchivedQuoteMedia(row)
		for _, document := range documents {
			files = append(files, chatfiles.File{Name: document.Name, URL: document.URL, SentAt: row.SentAt})
		}
	}
	return files
}
