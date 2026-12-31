package handlers

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// The photos of who wrote the messages of one conversation. They come from the
// same place as those of the conversation list (channelPeerPhotos), so a person
// is asked about once however many lists and groups they are in.

// messageSenderUID reads of a message's raw payload only who sent it, as
// conversationMessageSenderID looks for it.
const messageSenderUID = "JSON_OBJECT('sender_uid', JSON_UNQUOTE(JSON_EXTRACT(raw_data, '$.sender_uid'))) AS raw_data"

// conversationSenders tells who wrote each message, leaving out those whose
// channel gives no photo: the Page or OA itself, and channels CQA cannot ask.
func conversationSenders(channel models.Channel, conversation models.Conversation, messages []models.Message) map[string]string {
	personalZalo, direct := channel.ChannelType == "personal_zalo_import", ""
	switch channel.ChannelType {
	case "personal_zalo_import":
		account := parseConversationMetadata(conversation.Metadata).AccountExternalID
		if account != "" && account != channel.ExternalID {
			return nil // read by the account the channel had before
		}
		if id, ok := strings.CutPrefix(conversation.ExternalConversationID, personalZaloThreadUser+":"); ok {
			direct = id
		}
	case "zalo_oa":
		if conversation.ExternalConversationID == conversation.ExternalUserID {
			direct = conversation.ExternalUserID
		}
	case "facebook":
		direct = conversation.ExternalUserID
	default:
		return nil
	}
	// In a group, staff write under their own ID; what the OA itself sent has the OA's.
	oaGroup := channel.ChannelType == "zalo_oa" && direct == ""
	senders := make(map[string]string, len(messages))
	for _, message := range messages {
		if message.SenderType == "system" || (!personalZalo && !oaGroup && message.SenderType != "customer") {
			continue
		}
		var id string
		if channel.ChannelType != "facebook" { // a Page's chat has one customer
			id = conversationMessageSenderID(message, personalZalo, "")
		}
		if message.SenderType == "customer" {
			id = cmp.Or(id, direct)
		}
		if personalZaloUIDPattern.MatchString(id) && (personalZalo || id != channel.ExternalID) {
			senders[message.ID] = id
		}
	}
	return senders
}

// conversationSenderKey tells the senders of a conversation apart without
// saying who they are on their channel.
func conversationSenderKey(conversationID, senderID string) string {
	sum := sha256.Sum256([]byte(conversationID + "|" + senderID))
	return hex.EncodeToString(sum[:8])
}

func senderPhotoKey(channel models.Channel, senderID string) peerPhotoKey {
	return peerPhotoKey{channel.ID, channel.ExternalID, personalZaloThreadUser, senderID}
}

// keptSenders is who wrote the messages, and the photos that are at hand: the
// page asks GetConversationSenderAvatars for the others.
func keptSenders(ctx context.Context, conversation models.Conversation, messages []models.Message) (senders, photos map[string]string) {
	var channel models.Channel
	if err := db.DB.WithContext(ctx).Select("id", "tenant_id", "channel_type", "external_id").
		Where("id = ? AND tenant_id = ?", conversation.ChannelID, conversation.TenantID).Take(&channel).Error; err != nil {
		log.Printf("[messages] channel of senders: tenant=%s conversation=%s err=%v", conversation.TenantID, conversation.ID, err)
		return nil, nil
	}
	senders, photos = conversationSenders(channel, conversation, messages), map[string]string{}
	for messageID, senderID := range senders {
		if url, _ := peerPhotos.get(senderPhotoKey(channel, senderID)); url != "" {
			photos[messageID] = url
		}
	}
	return senders, photos
}

// GetConversationSenderAvatars answers {message id: photo URL} for who wrote the
// given messages of a conversation, leaving out those without a photo. The page
// asks after it has the messages, so a slow provider never holds them back.
func GetConversationSenderAvatars(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		ids := avatarIDs(c.Query("message_ids"))
		if len(ids) == 0 || len(ids) > conversationAvatarMax {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_message_ids"})
			return
		}
		tenantID := middleware.GetTenantID(c)
		ctx, cancel := context.WithTimeout(c.Request.Context(), conversationAvatarBudget)
		defer cancel()
		database := db.DB.WithContext(ctx)

		var conversation models.Conversation
		if err := database.Where("id = ? AND tenant_id = ?", c.Param("conversationId"), tenantID).First(&conversation).Error; err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "conversation_not_found"})
			return
		}
		var channel models.Channel
		if err := database.Where("id = ? AND tenant_id = ?", conversation.ChannelID, tenantID).First(&channel).Error; err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "channel_not_found"})
			return
		}
		var messages []models.Message
		if err := database.Select("id, sender_type, sender_external_id, "+messageSenderUID).
			Where("tenant_id = ? AND conversation_id = ? AND id IN ?", tenantID, conversation.ID, ids).Find(&messages).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "messages_query_failed"})
			return
		}

		// Staff wear the photo CQA has of them, as in the messages themselves.
		data, err := conversationMessageStaffAvatars(database, conversation, messages)
		if err != nil {
			log.Printf("[messages] staff avatar lookup failed: tenant=%s conversation=%s err=%v", tenantID, conversation.ID, err)
		}
		if data == nil {
			data = map[string]string{}
		}
		senders := conversationSenders(channel, conversation, messages)
		var peers []conversationPeer
		asked := map[string]bool{}
		for messageID, senderID := range senders {
			if data[messageID] == "" && !asked[senderID] {
				asked[senderID] = true
				peers = append(peers, conversationPeer{threadType: personalZaloThreadUser, id: senderID})
			}
		}
		photos := peerPhotosOf(ctx, cfg, channel, peers)
		for messageID, senderID := range senders {
			if url := photos[senderPhotoKey(channel, senderID)]; url != "" && data[messageID] == "" {
				data[messageID] = url
			}
		}
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusOK, gin.H{"data": data})
	}
}
