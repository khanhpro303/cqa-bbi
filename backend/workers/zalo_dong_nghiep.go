package workers

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

type ZaloOAInboxTurn struct {
	TenantID, ChannelID, AccountExternalID string
	SenderID, MessageID, Text              string
	SentAt                                 time.Time
	Attachments                            []models.WorkAttachmentSource
	Mentions                               []engine.InternalWorkMention
}

// ZaloOAInboxAction runs before the agent on a verified staff inbox message.
// It reports whether Đồng nghiệp serves the sender: their message then goes
// to the agent as is, without the intent classifier's canned replies.
type ZaloOAInboxAction func(context.Context, ZaloOAInboxTurn) (bool, error)

var (
	zaloOAInboxID      = regexp.MustCompile(`^[0-9]{1,64}$`)
	zaloOAInboxMessage = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
)

func verifiedZaloOAInboxTurn(payload ZaloWebhookPayload, channel models.Channel, credentials channels.ZaloOACredentials) (time.Time, string, bool) {
	messageID := strings.TrimSpace(payload.Message.MsgID)
	if messageID == "" {
		messageID = strings.TrimSpace(payload.Message.AlternateID)
	}
	sentAt, timeOK := strictZaloWebhookTime(payload.Timestamp)
	oaID := strings.TrimSpace(channel.ExternalID)
	return sentAt, messageID, payload.SignatureVerified && !payload.CollectedTurn && timeOK &&
		channel.ChannelType == "zalo_oa" && channel.IsActive && oaID != "" &&
		(credentials.OAId == "" || credentials.OAId == oaID) &&
		validZaloOAReplyScope(credentials, oaID, "", payload) &&
		zaloOAInboxID.MatchString(payload.Sender.ID) && payload.Sender.ID != oaID && payload.Sender.ID != payload.Sender.AdminID &&
		zaloOAInboxMessage.MatchString(messageID)
}

// verifiedCollectedZaloOAInbox is verifiedZaloOAInboxTurn for a turn the
// collector merged. Only eligible signed messages of the sender's own session
// enter its queue, so the original checks hold on the merged copy.
func verifiedCollectedZaloOAInbox(payload ZaloWebhookPayload, channel models.Channel, credentials channels.ZaloOACredentials, activeSessionID string) bool {
	if !payload.CollectedTurn || activeSessionID == "" || activeSessionID != payload.CollectedSessionID || len(payload.CollectedMsgIDs) == 0 {
		return false
	}
	payload.CollectedTurn = false
	_, _, ok := verifiedZaloOAInboxTurn(payload, channel, credentials)
	return ok
}

func zaloOAInboxMentions(text string) []engine.InternalWorkMention {
	matches := zaloOAMentionMarker.FindAllStringSubmatch(text, -1)
	mentions := make([]engine.InternalWorkMention, 0, len(matches))
	seen := map[string]bool{}
	for _, match := range matches {
		if len(match) != 2 || seen[match[1]] {
			continue
		}
		seen[match[1]] = true
		mentions = append(mentions, engine.InternalWorkMention{UserID: match[1], DisplayName: "[@" + match[1] + "]"})
	}
	return mentions
}
