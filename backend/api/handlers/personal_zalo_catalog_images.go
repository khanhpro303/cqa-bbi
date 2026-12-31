package handlers

import (
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/catalogimage"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/chatmemory"
)

func catalogImageMessages(req personalZaloChatbotRequest) []catalogimage.Message {
	var messages []catalogimage.Message
	sender := "khách"
	if req.fromStaff() {
		sender = chatmemory.SenderLabel(true)
	}
	add := func(id, sender string, sentAt time.Time, photos []personalZaloPhoto, current bool) {
		if id == "" || sentAt.IsZero() || sentAt.After(req.SentAt) || sentAt.Before(req.SentAt.Add(-catalogimage.ImageLifetime)) {
			return
		}
		var urls []string
		for _, photo := range photos {
			if url := strings.TrimSpace(photo.URL); channels.AllowedPersonalZaloAttachmentURL(url) {
				urls = append(urls, url)
			}
		}
		if len(urls) > 0 || !current {
			messages = append(messages, catalogimage.Message{ID: id, Sender: sender, SentAt: sentAt, URLs: urls})
		}
	}
	add(req.MessageID, sender, req.SentAt, req.ImageAttachments, true)
	for i := len(req.InternbotTurnMessages) - 1; i >= 0; i-- {
		message := req.InternbotTurnMessages[i]
		add(message.MessageID, sender, message.SentAt, message.ImageAttachments, true)
	}
	for i := len(req.RecentMessages) - 1; i >= 0; i-- {
		message := req.RecentMessages[i]
		if message.MessageID == req.MessageID {
			continue
		}
		photos := message.CatalogImageAttachments
		if len(photos) == 0 {
			photos = message.ImageAttachments
		}
		if message.FromAccount || (message.SenderID != "" && message.SenderID == req.AccountExternalID) {
			add(message.MessageID, "nhân viên của tài khoản Zalo", message.SentAt, photos, false)
		} else if req.SenderID != "" && message.SenderID == req.SenderID {
			add(message.MessageID, sender, message.SentAt, photos, false)
		}
	}
	return messages
}
