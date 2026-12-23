package handlers

import (
	"context"
	"errors"
	"log"
	"net/http"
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
// answered.
func capturePersonalZaloSePayReply(c *gin.Context, ctx context.Context, cfg *config.Config, req personalZaloChatbotRequest, currentText string) bool {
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
	add(req.MessageID, currentText, req.SentAt, req.ZaloReply)
	if len(replies) == 0 {
		return false
	}

	channel, _, err := personalZaloInternbotChannel(ctx, req)
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && channel.ExternalID != req.AccountExternalID) {
		return false
	}
	var answers []*sepay.ReplyAnswer
	captured := false
	for _, reply := range replies {
		if err != nil {
			break
		}
		reply.Channel = channel
		var answer *sepay.ReplyAnswer
		var handled bool
		answer, handled, err = sepay.CaptureStaffReply(ctx, db.DB, cfg, reply)
		captured = captured || handled
		answers = append(answers, answer)
	}
	if err != nil {
		log.Printf("[sepay] personal Zalo channel %s: read reply to a transfer notice: %v", req.ChannelID, err)
	}
	if !captured {
		if err != nil {
			personalZaloRetryTurn(c, "sepay_reply_unavailable")
			return true
		}
		return false
	}
	c.Status(http.StatusNoContent)
	// The gateway sends the answers; let it finish this request first.
	go func() {
		for _, answer := range answers {
			answer.Send(context.WithoutCancel(ctx), db.DB)
		}
	}()
	return true
}
