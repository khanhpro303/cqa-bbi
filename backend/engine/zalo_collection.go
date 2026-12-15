package engine

import (
	"context"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/conversationturn"
)

// ZaloCollectionWait selects the initial wait for an eligible inbound turn.
// conversation contains the channel's bounded, escaped transcript.
// ZaloGroupCollectionContext marks a group chat for the collection prompt,
// which waits for a caption after an uncaptioned photo in a group (another
// member may write it). Every Zalo surface prefixes it the same way.
const ZaloGroupCollectionContext = "Loại cuộc trò chuyện: nhóm Zalo nhiều người.\n"

func ZaloCollectionWait(ctx context.Context, tenantID, conversation, text string, hasAttachment bool) time.Duration {
	// Keep the task key used by existing Internbot model and prompt overrides.
	const task = PromptPZInternbotCollection
	resolved, err := ResolveTaskClient(tenantID, task)
	if err != nil {
		return conversationturn.ShortWait
	}
	current := UntrustedText(RedactPersonalZaloSecrets(text))
	if hasAttachment {
		current += "\n[Khách có đính kèm ảnh, video hoặc tệp trong tin này. Chưa đọc nội dung đính kèm.]"
	}
	input := conversation + "\n\nTin mới nhất của khách:\n" + current
	modelCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	response, err := resolved.Client.AnalyzeChat(modelCtx, TaskPromptText(tenantID, task), input)
	RecordAITask(ctx, tenantID, task, resolved, response, err)
	if err == nil && strings.EqualFold(strings.TrimSpace(response.Content), "WAIT") {
		return conversationturn.ContinuationWait
	}
	return conversationturn.ShortWait
}
