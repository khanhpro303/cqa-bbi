package engine

import (
	"context"
	"strings"

	"github.com/vietbui/chat-quality-agent/casework"
)

// RecordInternalWorkReply records a native reply against its existing case before
// the bot classifies the turn or sends a staff alert. A match with a closed case
// is still handled so a late reply cannot reopen it or start a second handoff.
func RecordInternalWorkReply(ctx context.Context, turn InternalWorkTurn, originalMessageID, originalTurnID string) (bool, error) {
	if !ValidZaloReplyID(originalMessageID) || originalMessageID == turn.TurnID ||
		(originalTurnID != "" && originalTurnID == turn.TurnID) {
		return false, nil
	}
	result, err := casework.RecordReply(ctx, casework.ReplyInput{
		TenantID: turn.TenantID, ChannelID: turn.ChannelID, ThreadType: turn.ThreadType, ThreadID: turn.ThreadID,
		SenderID: turn.SenderID, TurnID: turn.TurnID, Source: turn.Source,
		Text:              strings.TrimSpace(RedactPersonalZaloSecrets(turn.Text)),
		OriginalMessageID: originalMessageID, OriginalTurnID: originalTurnID, MessageIDs: turn.MessageIDs,
		Attachments: turn.Attachments, At: turn.At,
	})
	return result.Matched, err
}
