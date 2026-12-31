package engine

import (
	"context"
	"strings"

	"github.com/vietbui/chat-quality-agent/caselink"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
)

// RecordInternalWorkReply preserves the handled flag used by reply callers.
func RecordInternalWorkReply(ctx context.Context, turn InternalWorkTurn, originalMessageID, originalTurnID string) (bool, error) {
	result, err := RecordInternalWorkReplyOutcome(ctx, turn, originalMessageID, originalTurnID)
	return result.Matched, err
}

// RecordInternalWorkReplyOutcome classifies a reply with its durable target. A
// linked reply can contain a separate request, so the link alone never selects an update.
func RecordInternalWorkReplyOutcome(ctx context.Context, turn InternalWorkTurn, originalMessageID, originalTurnID string) (casework.ReplyResult, error) {
	if db.DB == nil || !ValidZaloReplyID(originalMessageID) || originalMessageID == turn.TurnID ||
		(originalTurnID != "" && originalTurnID == turn.TurnID) {
		return casework.ReplyResult{}, nil
	}
	if len(turn.LinkEvidence.Messages) == 0 {
		turn.LinkEvidence.Messages = []caselink.Message{{Text: turn.Text}}
	}
	text := strings.TrimSpace(RedactPersonalZaloSecrets(turn.Text))
	if text == "" && len(turn.Attachments) == 0 {
		return casework.ReplyResult{}, nil
	}
	input := internalWorkReplyInput(turn, originalMessageID, originalTurnID)
	target, err := casework.FindReplyTarget(ctx, input)
	if err != nil || target.ID == "" {
		return casework.ReplyResult{}, err
	}
	if turn.LoadContext != nil {
		// Few quotes are of a work, so the chat around one is only read here.
		turn.History, turn.ReplyContext = turn.LoadContext()
	}
	turn.SuppressAlert = true
	saved, err := trackInternalWorkOutcome(ctx, turn, target, &input, "")
	if err != nil {
		return casework.ReplyResult{}, err
	}
	work := saved.Work
	if work.ID == "" {
		work = target
	}
	return casework.ReplyResult{
		Work: work, Event: saved.Event, Repeated: saved.Repeated, Matched: true,
		Open:    work.Status == "open" || work.Status == "in_progress",
		Updated: saved.Event.Kind == "followup" && !saved.Repeated,
	}, nil
}

func internalWorkReplyInput(turn InternalWorkTurn, originalMessageID, originalTurnID string) casework.ReplyInput {
	return casework.ReplyInput{
		TenantID: turn.TenantID, ChannelID: turn.ChannelID, ThreadType: turn.ThreadType, ThreadID: turn.ThreadID,
		SenderID: turn.SenderID, TurnID: turn.TurnID, Source: turn.Source, Text: strings.TrimSpace(RedactPersonalZaloSecrets(turn.Text)),
		OriginalMessageID: originalMessageID, OriginalTurnID: originalTurnID, MessageIDs: turn.MessageIDs,
		Attachments: turn.Attachments, At: turn.At,
	}
}
