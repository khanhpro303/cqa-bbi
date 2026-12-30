package workers

import (
	"context"
	"errors"
	"log"
	"net"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hibiken/asynq"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// zaloOAAssistants lets a staff member run their personal assistants from
// their 1:1 chat with the OA; nil for everyone else, whose turn is then as if
// assistants did not exist. staffUser is the verified sender of a message
// that came alone; one that was collected from several is verified here.
func zaloOAAssistants(ctx context.Context, payload ZaloWebhookPayload, channel models.Channel, credentials channels.ZaloOACredentials,
	activeSessionID, staffUser string) *engine.AssistantsGrant {
	chat, first, last, err := zaloOAOwnChat(ctx, payload, channel, credentials, activeSessionID, staffUser)
	if err != nil {
		log.Printf("[my-assistants] channel %s: verify the sender: %v", channel.ID, err)
		return nil
	}
	grant, err := agents.TurnAssistants(ctx, chat, complaintTurnID(channel.ID, payload), first, last)
	if err != nil {
		log.Printf("[my-assistants] channel %s: read the sender's rights: %v", channel.ID, err)
	}
	if grant != nil && grant.ChatID != "" {
		agents.NoteOwnLinks(ctx, channel.TenantID, chat.UserID, payload.Message.Text)
	}
	return grant
}

// zaloOASecondBrain lets a staff member with the right to train the company's
// vault do so from the same chat; nil for everyone else.
func zaloOASecondBrain(ctx context.Context, payload ZaloWebhookPayload, channel models.Channel, credentials channels.ZaloOACredentials,
	activeSessionID, staffUser string) *engine.SecondBrainGrant {
	chat, first, last, err := zaloOAOwnChat(ctx, payload, channel, credentials, activeSessionID, staffUser)
	if err != nil {
		log.Printf("[second-brain] channel %s: verify the sender: %v", channel.ID, err)
		return nil
	}
	// A turn collected from several messages has each on lines of its own.
	grant, err := agents.TurnSecondBrain(ctx, chat, []string{payload.Message.Text}, first, last)
	if err != nil {
		log.Printf("[second-brain] channel %s: read the sender's rights: %v", channel.ID, err)
	}
	return grant
}

// noteZaloOATold keeps what a person who trains the vault wrote in this turn
// (agents.NoteTold).
func noteZaloOATold(ctx context.Context, payload ZaloWebhookPayload, channel models.Channel, grant *engine.SecondBrainGrant) {
	agents.NoteTold(ctx, agents.PersonalChat{TenantID: channel.TenantID, ChannelID: channel.ID, SenderID: payload.Sender.ID}, grant,
		engine.RedactPersonalZaloSecrets(payload.Message.Text))
}

// savesZaloOANoteNow reports whether the message only agrees to a note draft
// that waits for its sender (agents.SavesNoteNow).
func savesZaloOANoteNow(ctx context.Context, payload ZaloWebhookPayload, channel models.Channel, credentials channels.ZaloOACredentials,
	activeSessionID, staffUser string) bool {
	return agents.SavesNoteNow(ctx, channel.TenantID, payload.Message.Text, func() *engine.SecondBrainGrant {
		return zaloOASecondBrain(ctx, payload, channel, credentials, activeSessionID, staffUser)
	})
}

// noteTurnOver reports whether a person who trains the vault is told now that
// the agent failed with err, in place of another try: they wait with a text in
// hand, and another try after a timeout takes as long again. A short fault is
// tried again as for anyone else, but not for minutes in silence.
func noteTurnOver(ctx context.Context, err error, grant *engine.SecondBrainGrant) bool {
	if grant == nil {
		return false
	}
	var network net.Error
	tries, _ := asynq.GetRetryCount(ctx)
	return grant.Answered || tries >= 2 || errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &network) && network.Timeout())
}

// answersZaloOANoteDraft reports whether the message answers a note draft that
// waits for its sender (agents.AnswersNoteDraft).
func answersZaloOANoteDraft(ctx context.Context, payload ZaloWebhookPayload, channel models.Channel, credentials channels.ZaloOACredentials,
	activeSessionID, staffUser string) bool {
	return agents.AnswersNoteDraft(ctx, channel.TenantID, payload.Message.Text, func() *engine.SecondBrainGrant {
		return zaloOASecondBrain(ctx, payload, channel, credentials, activeSessionID, staffUser)
	})
}

// zaloOATextRunes is where the OA adapter starts to split a message.
const zaloOATextRunes = 1800

// withZaloOANoteDraft puts the note draft of a turn under its reply, or into a
// message of its own after it: split by the adapter, neither would be whole. A
// reply without a draft stays as it is.
func withZaloOANoteDraft(reply, draft string) (first, second string) {
	if draft == "" {
		return reply, ""
	}
	whole := strings.TrimSpace(strings.TrimSpace(reply) + "\n\n" + draft)
	if strings.TrimSpace(reply) != "" && utf8.RuneCountInString(whole) > zaloOATextRunes {
		return reply, draft
	}
	return whole, ""
}

// sendZaloOANoteDraft shows the note draft of a turn that the ERP answered
// itself, with a menu or an order to confirm: those are answered by a number or
// XÁC NHẬN, the draft by LƯU and its code. It is sent once. Whoever asks for
// the draft again gets it from there.
func sendZaloOANoteDraft(ctx context.Context, adapter *channels.ZaloOAAdapter, channel models.Channel, senderID string, grant *engine.SecondBrainGrant, draft string) {
	if draft == "" {
		return
	}
	may, err := zaloOATrainerStill(ctx, channel, senderID, grant)
	if err == nil && may {
		may, err = agents.Enabled(ctx, channel.TenantID)
	}
	if err == nil && may {
		err = adapter.SendTextMessage(ctx, senderID, draft)
	}
	if err != nil {
		log.Printf("[second-brain] channel %s: send the draft after a menu: %v", channel.ID, err)
	}
}

// zaloOAOwnChat is the chat a message came from, whose user is "" unless they
// are proven, and when the first and last message of the turn were sent.
// staffUser is as for zaloOAAssistants.
func zaloOAOwnChat(ctx context.Context, payload ZaloWebhookPayload, channel models.Channel, credentials channels.ZaloOACredentials,
	activeSessionID, staffUser string) (chat agents.PersonalChat, first, last time.Time, err error) {
	if staffUser == "" && verifiedCollectedZaloOAInbox(payload, channel, credentials, activeSessionID) {
		if staffUser, err = exactZaloOAStaffUser(ctx, channel, payload.Sender.ID); err != nil {
			return chat, first, last, err
		}
	}
	last, _ = strictZaloWebhookTime(payload.Timestamp)
	first = last
	if payload.CollectedSinceMS > 0 {
		first = time.UnixMilli(payload.CollectedSinceMS)
	}
	return agents.PersonalChat{TenantID: channel.TenantID, ChannelID: channel.ID, SenderID: payload.Sender.ID, UserID: staffUser}, first, last, nil
}

// zaloOAAssistantsStill reports whether a reply made under grant may still go
// to senderID (agents.PersonalChat.StillGranted).
func zaloOAAssistantsStill(ctx context.Context, channel models.Channel, senderID string, grant *engine.AssistantsGrant) (bool, error) {
	if grant == nil {
		return true, nil
	}
	userID, err := exactZaloOAStaffUser(ctx, channel, senderID)
	if err != nil {
		return false, err
	}
	return agents.PersonalChat{TenantID: channel.TenantID, ChannelID: channel.ID, SenderID: senderID, UserID: userID}.StillGranted(ctx, grant)
}

// zaloOATrainerStill reports whether a reply made under grant, which may show a
// note draft and its code, may still go to senderID: they are who it is for.
func zaloOATrainerStill(ctx context.Context, channel models.Channel, senderID string, grant *engine.SecondBrainGrant) (bool, error) {
	if grant == nil {
		return true, nil
	}
	userID, err := exactZaloOAStaffUser(ctx, channel, senderID)
	return userID == grant.UserID, err
}
