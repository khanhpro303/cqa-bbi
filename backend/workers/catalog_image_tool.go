package workers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/catalogimage"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

const catalogImageHistoryLimit = 8

func recordOAOutboundCatalogImage(ctx context.Context, key, id string, staff bool, at time.Time, urls []string) error {
	if len(urls) == 0 {
		return nil
	}
	sender := "OA"
	if staff {
		sender = "nhân viên"
	}
	message := catalogimage.Message{ID: id, Sender: sender, SentAt: at, URLs: urls[:min(len(urls), 4)]}
	body, err := json.Marshal(message)
	if err != nil {
		return err
	}
	key += ":catalog_images"
	seenKey := fmt.Sprintf("%s:seen:%x", key, sha256.Sum256([]byte(id)))
	return storeZaloOAOutbound.Run(ctx, db.RedisClient, []string{key, seenKey},
		at.UnixMilli(), string(body), catalogImageHistoryLimit, int(catalogimage.ImageLifetime/time.Second)).Err()
}

func recentOAOutboundCatalogImages(ctx context.Context, payload ZaloWebhookPayload, creds channels.ZaloOACredentials, oaID, groupID string) []catalogimage.Message {
	if db.RedisClient == nil || !payload.SignatureVerified || creds.AppID == "" || creds.AppID != payload.AppID {
		return nil
	}
	oaID = firstNonBlank(creds.OAId, oaID)
	threadType, recipient := "direct", payload.Sender.ID
	if groupID != "" {
		threadType, recipient = "group", groupID
	}
	if oaID == "" || recipient == "" || (groupID != "" && (payload.OAID != oaID || payload.Recipient.ID != groupID)) ||
		(groupID == "" && (payload.Recipient.ID != oaID || (payload.OAID != "" && payload.OAID != oaID))) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	through := webhookTime(payload.Timestamp)
	key := zaloOAOutboundKey(creds.AppID, oaID, threadType, recipient) + ":catalog_images"
	rows, err := db.RedisClient.ZRevRangeByScore(ctx, key, &redis.ZRangeBy{
		Min: strconv.FormatInt(through.Add(-catalogimage.ImageLifetime).UnixMilli(), 10),
		Max: strconv.FormatInt(through.UnixMilli(), 10), Count: catalogImageHistoryLimit,
	}).Result()
	if err != nil {
		return nil
	}
	messages := make([]catalogimage.Message, 0, len(rows))
	for _, raw := range rows {
		var message catalogimage.Message
		if json.Unmarshal([]byte(raw), &message) == nil {
			messages = append(messages, message)
		}
	}
	return messages
}

// recentCatalogImageToolMessages reads only image messages recorded from a
// signed Zalo webhook in this exact OA conversation. Group conversations may
// include both customer and staff photos because either may be the product
// image the customer refers to later. staffSender: senderID is staff in their
// own chat, whose photos are stored as a customer's. In a group what staff
// wrote is stored as theirs.
func recentCatalogImageToolMessages(ctx context.Context, tenantID, channelID, conversationExtID, senderID string, through time.Time, staffSender bool) []catalogimage.Message {
	if db.DB == nil || tenantID == "" || channelID == "" || conversationExtID == "" || senderID == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var conversation models.Conversation
	if err := db.DB.WithContext(ctx).Select("id").
		Where("tenant_id = ? AND channel_id = ? AND external_conversation_id = ?", tenantID, channelID, conversationExtID).
		Take(&conversation).Error; err != nil {
		return nil
	}
	var rows []struct {
		models.Message
		StaffAsker bool
	}
	if err := db.DB.WithContext(ctx).Model(&models.Message{}).
		Select("external_message_id, sender_type, attachments, sent_at, (sender_type = 'agent' AND "+db.MessageWrittenBy+") AS staff_asker", senderID).
		Where("tenant_id = ? AND conversation_id = ? AND content_type = 'image' AND sent_at BETWEEN ? AND ?",
			tenantID, conversation.ID, through.Add(-catalogimage.ImageLifetime), through).
		Where("JSON_UNQUOTE(JSON_EXTRACT(raw_data, '$.webhook.cqa_signature_verified')) = 'true'").
		Where("sender_type = 'agent' OR (sender_type = 'customer' AND sender_external_id = ?)", senderID).
		Order("sent_at DESC, id DESC").Limit(catalogImageHistoryLimit).Find(&rows).Error; err != nil {
		return nil
	}
	messages := make([]catalogimage.Message, 0, len(rows))
	for _, row := range rows {
		var attachments []customercases.ImageAttachment
		if json.Unmarshal([]byte(row.Attachments), &attachments) != nil {
			continue
		}
		urls := make([]string, 0, len(attachments))
		for _, attachment := range attachments {
			if attachment.Type == "image" && customercases.AllowedImageURL(attachment.URL) {
				urls = append(urls, attachment.URL)
			}
		}
		if len(urls) == 0 {
			// Messages recorded outside a chatbot session use the original
			// webhook attachment format rather than the archive's flat URLs.
			var webhookAttachments []ZaloWebhookAttachment
			if json.Unmarshal([]byte(row.Attachments), &webhookAttachments) == nil {
				urls = imageURLs(webhookAttachments)
			}
		}
		if len(urls) == 0 {
			continue
		}
		messageID := strings.TrimSpace(row.ExternalMessageID)
		if messageID == "" {
			digest := sha256.Sum256([]byte(strings.Join(urls, "\x00") + "\x00" + row.SentAt.UTC().Format(time.RFC3339Nano)))
			messageID = "oa-image-" + hex.EncodeToString(digest[:8])
		}
		sender := "khách"
		switch {
		case row.StaffAsker || (staffSender && row.SenderType != "agent"):
			sender = chatmemory.SenderLabel(true)
		case row.SenderType == "agent":
			sender = "nhân viên"
		}
		messages = append(messages, catalogimage.Message{ID: messageID, Sender: sender, SentAt: row.SentAt, URLs: urls})
	}
	return messages
}

// catalogImageToolMessages returns trusted image references for the current
// customer and conversation. The current signed webhook is kept even when
// chat memory is disabled; recent references come only from messages that
// recentCatalogImageToolMessages verified were recorded from signed webhooks.
func catalogImageToolMessages(payload ZaloWebhookPayload, recent []catalogimage.Message) []catalogimage.Message {
	currentURLs := imageURLs(payload.Message.Attachments)

	messages := make([]catalogimage.Message, 0, len(recent)+1)
	currentMessageID := strings.TrimSpace(payload.Message.MsgID)
	if len(currentURLs) > 0 {
		if currentMessageID == "" {
			currentMessageID = "oa-turn-" + complaintTurnID("catalog-image", payload)
		}
		messages = append(messages, catalogimage.Message{
			ID: currentMessageID, Sender: "người gửi", SentAt: webhookTime(payload.Timestamp), URLs: currentURLs,
		})
	}
	for _, message := range recent {
		if message.ID != currentMessageID {
			messages = append(messages, message)
		}
	}
	return messages
}
