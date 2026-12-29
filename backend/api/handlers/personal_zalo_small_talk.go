package handlers

import (
	"context"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/workers"
)

// personalZaloSmallTalkReserve is the part of the turn's time kept for the
// main bot when the small-talk call does not settle the turn.
const personalZaloSmallTalkReserve = 30 * time.Second

// personalZaloDirectSmallTalk runs the OA's 1:1 small-talk check (the
// editable 1:1 classifier, then the channel's small-talk budget) on a
// personal Zalo 1:1 text turn, for the Chatbot reply and the Internbot draft
// alike. Turns with photos, files, a quoted message or a pending bot question
// go to the main bot, as the OA's fast paths send them.
func personalZaloDirectSmallTalk(ctx context.Context, channel models.Channel, session personalZaloSessionConfig, req personalZaloChatbotRequest, identity personalZaloERPIdentity, senderRule string) workers.DirectSmallTalkResult {
	text := strings.TrimSpace(req.Text)
	if req.ThreadType != personalZaloThreadUser || text == "" || personalZaloTurnHasPhoto(req) ||
		len(personalZaloWorkAttachments(req)) > 0 || len(req.ResolvedQuoteSources) > 0 ||
		(identity.SecondBrain != nil && identity.SecondBrain.Answered) || // LƯU and a code is for the agent
		!personalZaloWorkReplyHasNoPendingInteraction(ctx, req) ||
		// A bare "ok" may be the yes an email to a customer waits for.
		(identity.AgentType == agents.TierPrivate && personalZaloCustomerEmails(req).Asked(ctx)) {
		return workers.DirectSmallTalkResult{}
	}
	timeout := session.SessionTimeoutMinutes
	if timeout <= 0 {
		timeout = 30
	}
	result := workers.AnswerDirectSmallTalk(ctx, workers.DirectSmallTalk{
		TenantID: req.TenantID, ChannelMetadata: channel.Metadata,
		WorkKey: engine.BuildSessionKey(req.ChannelID, req.SenderID, ""), TurnID: req.MessageID, SenderID: req.SenderID,
		TimeoutMinutes: timeout, Recent: personalZaloRecentTurns(internbotConversationLines(ctx, channel, req)),
		Message: text, Context: personalZaloQuotedContext(req), Staff: identity.AgentType == agents.TierPrivate,
		SenderRule: senderRule,
		Deadline:   workers.DirectSmallTalkDeadline(ctx, time.Now(), personalZaloSmallTalkReserve),
	})
	if result.Called {
		engine.RecordTurnUsage(ctx, "", result.Prompt, result.Usage)
	}
	return result
}

// personalZaloRecentTurns turns the recent chat lines ("15:04 Khách An: …")
// into the classifier's speaker/text turns.
func personalZaloRecentTurns(lines []string) []chatmemory.RecentTurn {
	turns := make([]chatmemory.RecentTurn, 0, len(lines))
	for _, line := range lines {
		speaker, text, ok := strings.Cut(line, ": ")
		if !ok {
			speaker, text = "", line
		}
		turns = append(turns, chatmemory.RecentTurn{Speaker: speaker, Text: text})
	}
	return turns
}
