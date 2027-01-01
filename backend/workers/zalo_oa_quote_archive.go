package workers

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func archiveZaloOAOutboundLine(ctx context.Context, encryptionKey string, payload ZaloWebhookPayload, oaID, threadType, id string, at time.Time, staff bool) error {
	if !chatmemory.Enabled() || db.DB == nil || !engine.ValidZaloReplyID(id) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var candidates []models.Channel
	query := db.DB.WithContext(ctx).Where("channel_type = ? AND is_active = ?", "zalo_oa", true)
	if threadType == "group" {
		query = query.Where("id IN (?)", db.DB.Model(&models.CRMGroup{}).Select("channel_id").Where("zalo_group_id = ?", payload.Recipient.ID))
	} else {
		// Keep the direct transcript retention choice. Staff sends can only
		// enrich a peer with an existing archived conversation.
		query = query.Where("id IN (?)", db.DB.Model(&models.Conversation{}).Select("channel_id").
			Where("external_conversation_id = ?", payload.Recipient.ID))
	}
	if err := query.Find(&candidates).Error; err != nil {
		return err
	}
	var matched models.Channel
	for _, channel := range candidates {
		ciphertext, err := pkg.Decrypt(channel.CredentialsEncrypted, encryptionKey)
		if err != nil {
			continue
		}
		var credentials channels.ZaloOACredentials
		if json.Unmarshal(ciphertext, &credentials) != nil || credentials.AppID != payload.AppID ||
			firstNonBlank(credentials.OAId, channel.ExternalID) != oaID {
			continue
		}
		if matched.ID != "" {
			// An ambiguous OA must not be archived into either tenant.
			return nil
		}
		matched = channel
	}
	if matched.ID == "" {
		return nil
	}
	name := "OA"
	if staff {
		name = "Nhân viên qua OA Manager"
	}
	line := chatmemory.GroupLine{
		TenantID: matched.TenantID, ChannelID: matched.ID, SenderID: oaID, SenderName: name,
		Staff: staff, Outbound: true, Inbound: zaloOAArchivedInbound(payload, id, at, true),
	}
	if threadType == "group" {
		line.ZaloGroupID = payload.Recipient.ID
	} else {
		line.ZaloUserID = payload.Recipient.ID
	}
	return chatmemory.RecordZaloOALine(ctx, line)
}

func archiveZaloOADirectInboundLine(ctx context.Context, channel models.Channel, credentials channels.ZaloOACredentials, payload ZaloWebhookPayload, senderName string) {
	oaID := firstNonBlank(credentials.OAId, channel.ExternalID)
	id := firstNonBlank(payload.Message.MsgID, payload.Message.AlternateID)
	at, timeOK := strictZaloWebhookTime(payload.Timestamp)
	if !payload.SignatureVerified || !validZaloOAReplyScope(credentials, oaID, "", payload) || !engine.ValidZaloReplyID(id) || !timeOK {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := chatmemory.RecordZaloOALine(ctx, chatmemory.GroupLine{
		TenantID: channel.TenantID, ChannelID: channel.ID, SenderID: payload.Sender.ID, SenderName: senderName,
		Inbound: zaloOAArchivedInbound(payload, id, at, payload.WholeQuotes),
	}); err != nil {
		log.Printf("[chat-memory] archive direct OA quote source channel=%s: %v", channel.ID, err)
	}
}

// zaloOAArchivedInbound is a message as it is stored. ours: the company or its
// staff wrote it, and may have it sent on as it was, lines and all.
func zaloOAArchivedInbound(payload ZaloWebhookPayload, id string, at time.Time, ours bool) chatmemory.Inbound {
	text := strings.TrimSpace(engine.RedactPersonalZaloSecrets(payload.Message.Text))
	if !ours {
		text = engine.UntrustedText(text)
	}
	media := make([]channels.Attachment, 0, len(payload.Message.Attachments))
	for _, item := range payload.Message.Attachments {
		url := strings.TrimSpace(item.Payload.URL)
		switch item.Type {
		case "image":
			if !allowedImageURL(url) {
				url = strings.TrimSpace(item.Payload.Thumbnail)
			}
			if allowedImageURL(url) {
				media = append(media, channels.Attachment{Type: "image", URL: url})
			}
		case "file":
			if !channels.AllowedPersonalZaloAttachmentURL(url) {
				url = ""
			}
			if url != "" || item.Payload.Name != "" {
				media = append(media, channels.Attachment{Type: "file", URL: url, Name: item.Payload.Name})
			}
		case "video":
			if channels.AllowedZaloVideoURL(url) {
				media = append(media, channels.Attachment{Type: "video", URL: url, Name: "video"})
			}
		}
	}
	line := chatmemory.Inbound{
		MessageID: id, ReplyMessageID: strings.TrimSpace(payload.Message.QuoteMsgID), SentAt: at, ContentType: "text",
		Text: text,
	}
	if len(media) > 0 {
		line.ContentType, line.Attachments = media[0].Type, media
	}
	return line
}
