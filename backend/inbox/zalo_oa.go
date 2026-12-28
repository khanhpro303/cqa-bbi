package inbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/channels/zalotoken"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/workers"
)

// ZaloOA sends as the company's Zalo Official Account.
type ZaloOA struct{ EncryptionKey string }

// oaGroup returns the Zalo group of the conversation, "" when it is with one
// person.
func oaGroup(ctx context.Context, conn *gorm.DB, conversation models.Conversation) (string, error) {
	id := conversation.ExternalConversationID
	if id == "" || id == conversation.ExternalUserID {
		return "", nil
	}
	var metadata struct {
		Group string `json:"zalo_group_id"`
	}
	_ = json.Unmarshal([]byte(conversation.Metadata), &metadata)
	if metadata.Group == id {
		return id, nil
	}
	// The sync writes over what the bot noted in the metadata.
	var groups int64
	err := conn.WithContext(ctx).Model(&models.CRMGroup{}).
		Where("tenant_id = ? AND channel_id = ? AND zalo_group_id = ?", conversation.TenantID, conversation.ChannelID, id).Count(&groups).Error
	if groups > 0 {
		return id, err
	}
	return "", err
}

func (r ZaloOA) Ability(ctx context.Context, conn *gorm.DB, channel models.Channel, conversation models.Conversation) (Ability, error) {
	// Zalo takes pictures up to 1 MB, larger ones are made smaller. Of files
	// it takes few kinds, and none in a way that says whether it arrived.
	able := Ability{MaxText: channels.MaxZaloInternalWorkTextRunes, MaxFiles: 10, MaxFileMB: 5, MaxTotalMB: 11, Accept: pictures()}
	if len(channel.CredentialsEncrypted) == 0 {
		able.Reason = ReasonNotConfigured
		return able, nil
	}
	group, err := oaGroup(ctx, conn, conversation)
	if group == "" && (conversation.ExternalUserID == "" || conversation.ExternalUserID != conversation.ExternalConversationID) {
		able.Reason = ReasonUnsupported
	}
	return able, err
}

// Once: Zalo sends again what it is given again.
func (ZaloOA) Once() bool { return false }

// Folder: the OA's files are in the conversation's own folder.
func (ZaloOA) Folder() string { return "" }

// Raw marks it as recorded when it happened, outside any session of the bot:
// the copy Zalo's sync brings later is the same message.
func (ZaloOA) Raw(models.Channel, models.Conversation) map[string]any {
	return map[string]any{"cqa_live": true, "cqa_no_session": true}
}

func (r ZaloOA) Send(ctx context.Context, channel models.Channel, conversation models.Conversation, out Outgoing) (string, error) {
	group, err := oaGroup(ctx, db.DB, conversation)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	var credentials channels.ZaloOACredentials
	raw, err := pkg.Decrypt(channel.CredentialsEncrypted, r.EncryptionKey)
	if err == nil {
		err = json.Unmarshal(raw, &credentials)
	}
	if err != nil {
		log.Printf("[inbox] OA channel %s: %v", channel.ID, err)
		return "", CannotSend{ReasonNotConfigured}
	}
	adapter := zalotoken.NewAdapter(channel.ID, credentials, r.EncryptionKey)
	// The bot's history is told below, that a person wrote this.
	messageID := ""
	adapter.SetSentObserver(func(_ context.Context, sent channels.SentMessage) { messageID = sent.MessageID })

	recipient := conversation.ExternalUserID
	if group != "" {
		recipient = group
	}
	if out.Kind == Text {
		if group != "" {
			_, err = adapter.SendTrackedGroupTextMessage(ctx, group, out.Text)
		} else {
			err = adapter.SendTextMessage(ctx, recipient, out.Text)
		}
	} else {
		picture, invalid := channels.PrepareZaloImage(out.Data)
		if invalid != nil {
			return "", Refused{CodeFile}
		}
		attachment, failed := adapter.UploadGroupImage(ctx, picture.Data, picture.FileName)
		if failed != nil {
			// Nothing reached the customer yet.
			var refused *channels.ZaloUploadError
			if errors.As(failed, &refused) && refused.Rejection.Code != -216 { // -216: the access token
				return "", oaRefusal(&refused.Rejection)
			}
			return "", fmt.Errorf("%w: %v", ErrUnavailable, failed)
		}
		if group != "" {
			_, err = adapter.SendTrackedGroupImage(ctx, group, attachment)
		} else {
			err = adapter.SendDirectImage(ctx, recipient, attachment)
		}
	}
	if err != nil {
		if refused := oaRefusal(err); refused != nil && !errors.Is(err, channels.ErrPartiallySent) {
			return "", refused
		}
		return "", err
	}
	r.tellBot(ctx, channel, credentials, out, recipient, group != "", messageID)
	return messageID, nil
}

// oaRefusal is Zalo's own answer that it did not take the message, or nil.
func oaRefusal(err error) error {
	var refused *channels.ZaloAPIError
	switch {
	case !errors.As(err, &refused):
		return nil
	case channels.IsZaloQuotaError(err):
		return Refused{CodeQuota}
	case refused.Code == -230 || refused.Code == -232 || strings.Contains(strings.ToLower(refused.Message), "not interacted"):
		// The customer wrote too long ago for the OA to answer.
		return Refused{CodeWindowClosed}
	}
	log.Printf("[inbox] Zalo OA refused a message: %v", err)
	return Refused{CodeRejected}
}

// tellBot makes the message what Zalo reports of one typed in OA Manager, so
// the bot knows that a person answered. Zalo's own report of this one names no
// person.
func (r ZaloOA) tellBot(ctx context.Context, channel models.Channel, credentials channels.ZaloOACredentials, out Outgoing, recipient string, group bool, messageID string) {
	event := workers.ZaloWebhookPayload{AppID: credentials.AppID, Timestamp: strconv.FormatInt(time.Now().UnixMilli(), 10), SignatureVerified: true}
	oa := credentials.OAId
	if strings.TrimSpace(oa) == "" {
		oa = channel.ExternalID
	}
	kind := "text"
	if out.Kind == Image {
		kind = "image"
	}
	event.EventName = "oa_send_" + kind
	event.OAID, event.Sender.ID, event.Sender.AdminID = oa, oa, "cqa"
	if group {
		event.EventName = "oa_send_group_" + kind
	}
	event.Recipient.ID, event.Message.Text, event.Message.MsgID = recipient, out.Text, messageID
	if messageID == "" {
		event.Message.MsgID = "cqa:" + out.DeliveryID
	}
	if err := workers.RecordZaloOAOutboundContext(context.WithoutCancel(ctx), event); err != nil {
		log.Printf("[inbox] tell the OA bot of a staff reply: %v", err)
	}
}
