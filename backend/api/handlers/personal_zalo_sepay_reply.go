package handlers

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/sepay"
	"gorm.io/gorm"
)

// capturePersonalZaloSePayReply hands a staff reply to a bank transfer notice
// to the reader Zalo OA uses too (sepay.CaptureStaffReply). It runs before the
// chatbot's group policy: the notice's group may not be a chatbot group, and
// Internbot never answers staff in a group. It reports whether the request is
// answered. Other messages collected in the same turn stay in req, and
// currentText becomes the newest of them.
func capturePersonalZaloSePayReply(c *gin.Context, ctx context.Context, cfg *config.Config, req *personalZaloChatbotRequest, currentText *string) bool {
	if req.ThreadType != personalZaloThreadGroup || req.DeliveryReceipt != "" {
		return false
	}
	// A collected turn holds several messages of the sender, the anchor last.
	var replies []sepay.StaffReply
	add := func(messageID, text string, sentAt time.Time, quote *engine.ZaloReply) {
		if quote != nil {
			replies = append(replies, sepay.StaffReply{
				ThreadID: req.ThreadID, SenderID: req.SenderID, MessageID: messageID, QuotedID: quote.MessageID, Text: text, SentAt: sentAt,
			})
		}
	}
	for _, message := range req.InternbotTurnMessages {
		if message.MessageID != req.MessageID {
			add(message.MessageID, message.Text, message.SentAt, message.ZaloReply)
		}
	}
	add(req.MessageID, *currentText, req.SentAt, req.ZaloReply)
	if len(replies) == 0 {
		return false
	}

	channel, _, err := personalZaloInternbotChannel(ctx, *req)
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && channel.ExternalID != req.AccountExternalID) {
		return false
	}
	var answers []*sepay.ReplyAnswer
	captured := map[string]bool{}
	for _, reply := range replies {
		if err != nil {
			break
		}
		reply.Channel = channel
		var answer *sepay.ReplyAnswer
		var handled bool
		answer, handled, err = sepay.CaptureStaffReply(ctx, db.DB, cfg, reply)
		if handled {
			captured[reply.MessageID] = true
		}
		if answer != nil {
			answers = append(answers, answer)
		}
	}
	if len(answers) > 0 {
		// The gateway sends the answers: it must not wait for them here.
		go func() {
			for _, answer := range answers {
				answer.Send(context.WithoutCancel(ctx), db.DB)
			}
		}()
	}
	if err != nil {
		// A repeated turn skips the replies already read.
		log.Printf("[sepay] personal Zalo channel %s: read reply to a transfer notice: %v", req.ChannelID, err)
		personalZaloRetryTurn(c, "sepay_reply_unavailable")
		return true
	}
	if len(captured) == 0 {
		return false
	}
	if len(captured) >= len(req.InternbotTurnMessages) {
		c.Status(http.StatusNoContent)
		return true
	}
	if len(answers) > 0 {
		// Reading the reply took most of this request's time. The gateway
		// repeats the turn at once, and the other messages get all of it.
		personalZaloRetryTurn(c, "sepay_reply_read")
		return true
	}
	dropPersonalZaloTurnMessages(req, captured)
	// Only the messages left can call the bot: a confirmation may tag it, and
	// one of them may tag a colleague who has the bot's name.
	calls := make(map[string]personalZaloTurnCall, len(req.TurnCalls))
	for _, call := range req.TurnCalls {
		calls[call.MessageID] = call
	}
	req.BotMentioned = false
	wake := make([]string, 0, len(req.InternbotTurnMessages))
	for _, message := range req.InternbotTurnMessages {
		call, text := calls[message.MessageID], message.Text
		if call.WakeText != nil {
			text = *call.WakeText
		}
		req.BotMentioned = req.BotMentioned || call.BotMentioned
		wake = append(wake, text)
	}
	wakeText := strings.Join(wake, "\n")
	req.GroupWakeText = &wakeText
	*currentText = strings.TrimSpace(req.InternbotTurnMessages[len(req.InternbotTurnMessages)-1].Text)
	return false
}
