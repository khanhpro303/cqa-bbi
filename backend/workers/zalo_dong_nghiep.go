package workers

import (
	"context"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"

	"github.com/hibiken/asynq"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/chatmemory"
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

// ZaloOAGroupWorkTurn is a staff member's verified message in an internal
// group, with the message it quotes.
type ZaloOAGroupWorkTurn struct {
	Channel                       models.Channel
	Access                        engine.ZaloGroupAccess
	GroupID, SenderID, SenderName string
	TurnID, MessageID             string
	Text                          string // without the tag that calls the bot
	Called                        bool   // the message calls the bot
	QuotedID, QuotedText          string
	QuotedBot                     bool   // the bot wrote the quoted message
	Quotes                        string // the quoted messages, for the agent
	Attachments                   []models.WorkAttachmentSource
	SentAt                        time.Time
	Retry, LastTry                bool // the queue runs the message again, for the last time
}

// ZaloOAGroupWorkAction answers a message about the work of an internal group
// that takes work updates. handled is false for any other message, which then
// goes where it always went; an empty reply says nothing in the group.
type ZaloOAGroupWorkAction func(context.Context, ZaloOAGroupWorkTurn) (reply string, handled bool, err error)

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

// zaloOAGroupWorkTurn is the turn of a signed group message, with the message it
// quotes as attachZaloOAReplyContext found it.
func zaloOAGroupWorkTurn(ctx context.Context, channel models.Channel, access engine.ZaloGroupAccess, payload ZaloWebhookPayload,
	attachments []models.WorkAttachmentSource) ZaloOAGroupWorkTurn {
	retried, _ := asynq.GetRetryCount(ctx)
	turn := ZaloOAGroupWorkTurn{
		Channel: channel, Access: access, GroupID: payload.Recipient.ID, SenderID: payload.Sender.ID,
		MessageID: firstNonBlank(payload.Message.MsgID, payload.Message.AlternateID), QuotedID: strings.TrimSpace(payload.Message.QuoteMsgID),
		Attachments: attachments, SentAt: webhookTime(payload.Timestamp), Retry: retried > 0, LastTry: isLastAttempt(ctx),
	}
	if len(payload.ResolvedReplies) > 0 {
		quoted := payload.ResolvedReplies[0]
		turn.QuotedText, turn.QuotedBot = quoted.Text, zaloOABotLine(quoted.SenderName)
	}
	return turn
}

// zaloOABotLine reports whether the sender that a quoted message is shown with
// is the OA itself, by the names its lines are kept under.
func zaloOABotLine(senderName string) bool {
	return senderName == chatmemory.BotSenderName || senderName == "OA"
}

// sendZaloOAGroupWorkReply answers in the group while the bot still serves it
// and the sender is still its staff. What was written stays written: a reply
// that Zalo refuses is not a reason to run the message again.
func sendZaloOAGroupWorkReply(ctx context.Context, adapter *channels.ZaloOAAdapter, channel models.Channel, access engine.ZaloGroupAccess,
	turn ZaloOAGroupWorkTurn, reply string) error {
	if strings.TrimSpace(reply) == "" {
		return nil
	}
	allowed, err := currentOAGroupReplyAllowed(ctx, channel, access, &engine.GroupPermissionContext{ZaloGroupID: turn.GroupID, ZaloUserID: turn.SenderID})
	if err != nil {
		return fmt.Errorf("recheck the group before answering about its work: %w", err)
	}
	if !allowed {
		return nil
	}
	engine.DeliverOAInternalWorkAlertAnswer(ctx, channel, turn.GroupID, turn.MessageID, func() error {
		if err := adapter.SendGroupMessage(ctx, turn.GroupID, reply); err != nil {
			log.Printf("[dong-nghiep] reply to group %s not confirmed: %v", turn.GroupID, err)
			return err
		}
		return nil
	})
	return nil
}
