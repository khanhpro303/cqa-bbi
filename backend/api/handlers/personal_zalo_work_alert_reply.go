package handlers

import (
	"context"
	"log"
	"slices"
	"strings"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/salesmissions"
)

// readPersonalZaloQuotedWorks keeps on req the works that messages of a 1:1
// staff turn reply to, for the Đồng nghiệp agent that serves the sender. It
// keeps none where no such agent does: those replies are noted instead
// (answerPersonalZaloWorkAlert).
func readPersonalZaloQuotedWorks(ctx context.Context, req *personalZaloChatbotRequest) error {
	turns := personalZaloQuotedTurns(*req)
	if len(turns) == 0 {
		return nil
	}
	scope, enabled, err := loadDongNghiepScope(ctx, *req)
	if err != nil || !enabled {
		return err
	}
	userID, err := dongNghiepStaffUser(db.DB.WithContext(ctx), scope.channel, req.SenderID, false)
	if err != nil || userID == "" {
		return err
	}
	for _, quoted := range turns {
		work, err := engine.ReadQuotedWork(ctx, personalZaloWorkReply(*req, quoted), userID)
		if err != nil {
			return err
		}
		if work != nil {
			req.quotedWorks = append(req.quotedWorks, *work)
			req.quotedWorkMessages = append(req.quotedWorkMessages, quoted.req.MessageID)
		}
	}
	return nil
}

// onlyQuotesWorks reports whether every message of the turn replies about a work.
func (req personalZaloChatbotRequest) onlyQuotesWorks() bool {
	return len(req.quotedWorks) > 0 && len(req.quotedWorkMessages) >= len(req.InternbotTurnMessages)
}

// personalZaloSettlesSomethingElse reports whether the last message of a merged
// turn answers an order draft, or the turn a sales mission's question. Those are
// settled without the agent, so works quoted beside them are noted, not left to
// it.
func personalZaloSettlesSomethingElse(ctx context.Context, req personalZaloChatbotRequest, staffUserID, currentText string) (bool, error) {
	quotes := personalZaloQuotedTurns(req)
	if len(req.InternbotTurnMessages) <= len(quotes) {
		return false, nil
	}
	last := func(quoted personalZaloQuotedTurn) bool { return quoted.req.MessageID == req.MessageID }
	if orderactions.ParseShortReply(currentText) != orderactions.ReplyNone && !slices.ContainsFunc(quotes, last) {
		return true, nil
	}
	if len(quotes) == 0 || staffUserID == "" {
		return false, nil
	}
	return salesmissions.ExpectsReply(ctx, req.TenantID, staffUserID)
}

// notePersonalZaloQuotedWorks notes on their works the replies that no agent
// with the internal work tools gets to read, and tells the sender apart from
// the turn's answer.
func notePersonalZaloQuotedWorks(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest) {
	req.quotedWorkMessages = nil
	reply, _, err := answerPersonalZaloWorkAlert(ctx, &req, true)
	if err != nil {
		log.Printf("[internal-work-alert] reply on personal Zalo %s not noted: %v", channel.ID, err)
	} else if reply != "" {
		sendPersonalZaloWorkAlertAck(ctx, channel, req, reply)
	}
}

// personalZaloWorkReply is one message of the turn as a reply to what the bot
// sent about a work.
func personalZaloWorkReply(req personalZaloChatbotRequest, quoted personalZaloQuotedTurn) casework.AlertReply {
	return casework.AlertReply{
		TenantID: req.TenantID, ChannelID: req.ChannelID, SenderID: req.SenderID,
		QuotedID: quoted.original, TurnID: quoted.req.MessageID,
		Text: redactPersonalZaloPairingCodes(quoted.req.Text), Attachments: personalZaloWorkAttachments(quoted.req), At: quoted.req.SentAt,
	}
}

// answerPersonalZaloWorkAlert notes every message of a 1:1 staff turn that
// quotes a work alert and returns what to answer, except the messages that
// Đồng nghiệp answers. whole reports that nothing else is left in the turn;
// otherwise the noted messages are taken out of req and the rest is an ordinary
// message to the bot.
func answerPersonalZaloWorkAlert(ctx context.Context, req *personalZaloChatbotRequest, botListening bool) (reply string, whole bool, err error) {
	noted := map[string]bool{}
	var replies []string
	for _, quoted := range personalZaloQuotedTurns(*req) {
		if slices.Contains(req.quotedWorkMessages, quoted.req.MessageID) {
			continue
		}
		answer, handled, err := engine.AnswerInternalWorkAlert(ctx, personalZaloWorkReply(*req, quoted), botListening)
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
