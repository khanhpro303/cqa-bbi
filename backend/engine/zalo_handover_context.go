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
	return assessZaloHandover(ctx, tenantID, text, history, "").ZaloHandoverContext
}

func assessZaloHandover(ctx context.Context, tenantID, text, history, candidates string) zaloHandoverAssessment {
	text = zaloHandoverPhrase(text, 1500)
	if text == "" {
		return zaloHandoverAssessment{}
	}
	provider, err := ResolveTaskClient(tenantID, PromptZaloHandoverContext)
	if err != nil {
		return zaloHandoverAssessment{}
	}
	modelCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	input := "Lượt khách: " + text + "\nHội thoại liên quan: " + zaloHandoverPhrase(history, 3000) + "\nViệc đang theo dõi:\n" + candidates
	response, err := provider.Client.AnalyzeChat(modelCtx, TaskPromptText(tenantID, PromptZaloHandoverContext), input)
	RecordAITask(ctx, tenantID, PromptZaloHandoverContext, provider, response, err)
	if err != nil {
		return zaloHandoverAssessment{}
	}
	return parseZaloHandoverAssessment(response.Content)
}

func parseZaloHandoverContext(raw string) ZaloHandoverContext {
	return parseZaloHandoverAssessment(raw).ZaloHandoverContext
}

type zaloHandoverAssessment struct {
	ZaloHandoverContext
	WorkRef         string `json:"work_ref"`
	Evidence        string `json:"evidence"`
	CurrentEvidence string `json:"current_evidence"`
	Brief           string `json:"updated_brief"`
}

func parseZaloHandoverAssessment(raw string) zaloHandoverAssessment {
	var result zaloHandoverAssessment
	raw = strings.TrimSpace(raw)
	raw = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(raw, "```json"), "```"))
	if json.Unmarshal([]byte(raw), &result) != nil {
		return zaloHandoverAssessment{}
	}
	result.Topic = strings.TrimRight(zaloHandoverPhrase(result.Topic, 100), ".?!;:")
	result.StaffAction = zaloHandoverPhrase(result.StaffAction, 240)
	result.WorkRef = strings.TrimSpace(result.WorkRef)
	result.Evidence = zaloHandoverPhrase(result.Evidence, 250)
	result.CurrentEvidence = zaloHandoverPhrase(result.CurrentEvidence, 250)
	result.Brief = zaloHandoverPhrase(result.Brief, 600)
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
