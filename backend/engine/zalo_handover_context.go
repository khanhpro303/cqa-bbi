package engine

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

const PromptZaloHandoverContext = "zalo_live_handover_context"

type ZaloHandoverContext struct {
	Topic       string `json:"topic"`
	StaffAction string `json:"staff_action"`
}

// DescribeZaloHandover prepares a topic for the customer and an internal
// next step. Actual delivery status is determined by the channel adapter.
func DescribeZaloHandover(ctx context.Context, tenantID, text, history string) ZaloHandoverContext {
	text = zaloHandoverPhrase(text, 1500)
	if text == "" {
		return ZaloHandoverContext{}
	}
	provider, err := ResolveTaskClient(tenantID, PromptZaloHandoverContext)
	if err != nil {
		return ZaloHandoverContext{}
	}
	modelCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	input := "Lượt khách: " + text + "\nHội thoại liên quan: " + zaloHandoverPhrase(history, 2200)
	response, err := provider.Client.AnalyzeChat(modelCtx, TaskPromptText(tenantID, PromptZaloHandoverContext), input)
	RecordAITask(ctx, tenantID, PromptZaloHandoverContext, provider, response, err)
	if err != nil {
		return ZaloHandoverContext{}
	}
	return parseZaloHandoverContext(response.Content)
}

func parseZaloHandoverContext(raw string) ZaloHandoverContext {
	var result ZaloHandoverContext
	raw = strings.TrimSpace(raw)
	raw = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(raw, "```json"), "```"))
	if json.Unmarshal([]byte(raw), &result) != nil {
		return ZaloHandoverContext{}
	}
	result.Topic = strings.TrimRight(zaloHandoverPhrase(result.Topic, 100), ".?!;:")
	result.StaffAction = zaloHandoverPhrase(result.StaffAction, 240)
	return result
}

func zaloHandoverPhrase(text string, maxRunes int) string {
	text = UntrustedText(RedactPersonalZaloSecrets(text))
	if len(text) > maxRunes {
		if runes := []rune(text); len(runes) > maxRunes {
			text = string(runes[:maxRunes])
		}
	}
	return strings.TrimSpace(strings.ReplaceAll(text, HumanReviewMarker, ""))
}

// ConfirmedReply is used only after the staff alert is confirmed sent.
func (c ZaloHandoverContext) ConfirmedReply(fallback string) string {
	if c.Topic == "" {
		return fallback
	}
	return "Dạ, em đã chuyển nhân viên kiểm tra " + c.Topic + " giúp mình ạ."
}
