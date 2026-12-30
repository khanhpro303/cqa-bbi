package handlers

import (
	"context"
	"log"
	"strings"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// answerPersonalZaloWorkAlert notes every message of a 1:1 staff turn that
// quotes a work alert and returns what to answer. whole reports that nothing
// else is left in the turn; otherwise the noted messages are taken out of req
// and the rest is an ordinary message to the bot.
func answerPersonalZaloWorkAlert(ctx context.Context, req *personalZaloChatbotRequest, botListening bool) (reply string, whole bool, err error) {
	noted := map[string]bool{}
	var replies []string
	for _, quoted := range personalZaloQuotedTurns(*req) {
		answer, handled, err := engine.AnswerInternalWorkAlert(ctx, casework.AlertReply{
			TenantID: req.TenantID, ChannelID: req.ChannelID, SenderID: req.SenderID,
			QuotedID: quoted.original, TurnID: quoted.req.MessageID,
			Text: redactPersonalZaloPairingCodes(quoted.req.Text), Attachments: personalZaloWorkAttachments(quoted.req), At: quoted.req.SentAt,
		}, botListening)
		if err != nil {
			return "", false, err
		}
		if handled {
			noted[quoted.req.MessageID] = true
			replies = append(replies, answer)
		}
	}
	if len(noted) == 0 {
		return "", false, nil
	}
	reply = strings.Join(replies, "\n")
	if len(noted) >= len(req.InternbotTurnMessages) {
		return reply, true, nil
	}
	dropPersonalZaloTurnMessages(req, noted)
	return reply, false, nil
}

// personalZaloBotListening reports whether the bot has an open conversation
// with the sender of a private message.
func personalZaloBotListening(ctx context.Context, req personalZaloChatbotRequest) bool {
	if db.RedisClient == nil {
		return false
	}
	open, err := db.RedisClient.Exists(ctx, personalZaloSessionKey(req)).Result()
	return err != nil || open > 0
}

// sendPersonalZaloWorkAlertAck answers outside the turn's own reply, which
// belongs to the rest of the turn or does not exist (Internbot). The note is
// already saved, so a failed send is only logged.
func sendPersonalZaloWorkAlertAck(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest, reply string) {
	go func(ctx context.Context) {
		if err := engine.SendInternalWorkAlertAnswer(ctx, channel, req.ThreadID, req.MessageID, reply); err != nil {
			log.Printf("[internal-work-alert] ack on personal Zalo %s not sent: %v", channel.ID, err)
		}
	}(context.WithoutCancel(ctx))
}
