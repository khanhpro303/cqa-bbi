package handlers

import (
	"context"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// handlePersonalZaloGroupWork is answerGroupWork for a turn on personal Zalo.
// It reports whether it wrote the response.
func handlePersonalZaloGroupWork(c *gin.Context, ctx context.Context, cfg *config.Config, channel models.Channel,
	req personalZaloChatbotRequest, session personalZaloSessionConfig) bool {
	access := req.groupAccess
	if req.ThreadType != personalZaloThreadGroup || access == nil || !access.Internal || !access.Staff || personalZaloReplyIsOperational(req, session) {
		return false
	}
	called := personalZaloGroupMessageAddressed(req, session)
	if !called && !personalZaloHasQuotedWorkCandidate(req) {
		return false
	}
	// Reading what the turn quotes costs lookups that no other group needs.
	group, err := casework.OpenWorkGroup(db.DB.WithContext(ctx), channel.TenantID, channel.ID, req.ThreadID, false)
	if err != nil {
		log.Printf("[dong-nghiep] read group %s on personal Zalo %s: %v", access.CRMGroupID, channel.ID, err)
		personalZaloRetryTurn(c, "internal_work_unavailable")
		return true
	}
	if group == nil {
		return false
	}
	turn := groupWorkTurn{
		channel: channel, access: *access, groupID: req.ThreadID, senderID: req.SenderID, senderName: req.SenderName,
		turnID: dongNghiepTurnID(req), text: req.Text, called: called,
		// The gateway sends a message again when it got no answer in time.
		retry: true, lastTry: true,
		messages: personalZaloGroupWorkMessages(ctx, req),
	}
	if deadline, ok := ctx.Deadline(); ok {
		turn.deadline = deadline.Add(-personalZaloNoteReserve)
	}
	if personalZaloHasQuotedWorkCandidate(req) {
		turn.quotes = personalZaloQuotedContext(req)
	}
	reply, handled, err := answerGroupWork(ctx, cfg, turn)
	if err != nil {
		log.Printf("[dong-nghiep] group work on personal Zalo %s: %v", channel.ID, err)
		personalZaloRetryTurn(c, "internal_work_unavailable")
		return true
	}
	if !handled {
		return false
	}
	rememberPersonalZaloRecordedLines(ctx, session, req, req, true)
	if reply == "" {
		c.Status(http.StatusNoContent)
		return true
	}
	writePersonalZaloGroupReply(c, ctx, cfg.EncryptionKey, req, gin.H{"reply": reply}, personalZaloERPIdentity{}, personalZaloDirectGrant{})
	return true
}

// personalZaloGroupWorkMessages are the messages of the turn, each with what it
// quotes.
func personalZaloGroupWorkMessages(ctx context.Context, req personalZaloChatbotRequest) []groupWorkMessage {
	archive := personalZaloQuoteArchive(ctx, req)
	var messages []groupWorkMessage
	quoting := map[string]bool{}
	for _, quoted := range personalZaloQuotedTurns(req) {
		message := groupWorkMessage{AlertReply: personalZaloWorkReply(req, quoted), quotedText: quoted.req.ZaloReply.Text}
		if row, found := archive(quoted.original); found {
			message.quotedText, message.quotedBot = row.Content, row.SenderType == "agent"
			if personalZaloQuoteDeleted(row) {
				message.quotedText = ""
			}
		}
		messages = append(messages, message)
		quoting[quoted.req.MessageID] = true
	}
	// The other messages of the turn can name a work too.
	plain := func(message personalZaloChatbotRequest) {
		if !quoting[message.MessageID] {
			message.InternbotTurnMessages, message.TurnMessages = nil, nil
			messages = append(messages, groupWorkMessage{AlertReply: personalZaloWorkReply(message, personalZaloQuotedTurn{req: message})})
		}
	}
	if len(req.InternbotTurnMessages) == 0 {
		plain(req)
	}
	for _, member := range req.InternbotTurnMessages {
		message := req
		message.MessageID, message.Text, message.SentAt = member.MessageID, member.Text, member.SentAt
		message.ImageAttachments, message.SourceAttachments = member.ImageAttachments, member.SourceAttachments
		plain(message)
	}
	return messages
}
