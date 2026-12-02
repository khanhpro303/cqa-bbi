package handlers

import (
	"context"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/conversationturn"
	"github.com/vietbui/chat-quality-agent/engine"
)

func internbotCollectionWait(ctx context.Context, req personalZaloChatbotRequest, lines []string) time.Duration {
	resolved, err := engine.ResolveTaskClient(req.TenantID, engine.PromptPZInternbotCollection)
	if err != nil {
		return conversationturn.ShortWait
	}
	current := engine.UntrustedText(req.Text)
	if personalZaloTurnHasPhoto(req) {
		current += "\n[Khách đính kèm ảnh trong tin này. Chưa đọc nội dung ảnh.]"
	}
	input := personalZaloReplyConversation(req, false, personalZaloGroupClassifierHistory(lines), nil) +
		"\n\nTin mới nhất của khách:\n" + current
	modelCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	response, err := resolved.Client.AnalyzeChat(modelCtx, engine.TaskPromptText(req.TenantID, engine.PromptPZInternbotCollection), input)
	engine.RecordAITask(ctx, req.TenantID, engine.PromptPZInternbotCollection, resolved, response, err)
	if err == nil && strings.EqualFold(strings.TrimSpace(response.Content), "WAIT") {
		return conversationturn.ContinuationWait
	}
	return conversationturn.ShortWait
}
