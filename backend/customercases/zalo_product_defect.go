package customercases

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

const (
	zaloProductDefectTask = "zalo_product_defect"
	zaloProductDefectType = "product_defect"
)

// IsZaloProductDefectInContext separates product complaints from general
// staff requests before the channel chooses which kind of record to save. It
// reads the recent chat and what was read from its photos, so "this one" or
// a caption written under another member's photo is understood. The decision is still about
// the sender's own text: a turn without text is never a defect report here.
// An error means the saved-turn check could not be read: the caller retries
// the turn rather than let the classifier decide a replay afresh.
func IsZaloProductDefectInContext(ctx context.Context, tenantID, turnID, text, chatContext string) (bool, error) {
	// A replay must stay in the complaint flow even if the model is now
	// unavailable or returns a different classification.
	if db.DB != nil && tenantID != "" && turnID != "" {
		var count int64
		err := db.DB.WithContext(ctx).Model(&models.CustomerCaseEvent{}).
			Joins("JOIN customer_cases ON customer_cases.id = customer_case_events.case_id").
			Where("customer_case_events.tenant_id = ? AND customer_case_events.turn_id = ? AND customer_case_events.actor = ?", tenantID, turnID, SourceBot).
			Where("customer_cases.case_kind = ? AND customer_cases.type = ?", CaseKindComplaint, zaloProductDefectType).
			Count(&count).Error
		if err != nil {
			return false, fmt.Errorf("read the turn's saved defect: %w", err)
		}
		if count > 0 {
			return true, nil
		}
	}
	text = strings.TrimSpace(engine.RedactPersonalZaloSecrets(text))
	if tenantID == "" || text == "" {
		return false, nil
	}
	provider, err := engine.ResolveTaskClient(tenantID, engine.PromptIntentClassifier)
	if err != nil {
		return false, nil
	}
	input := "Tin của khách: " + engine.UntrustedText(truncate(text, 4000))
	if chatContext = strings.TrimSpace(engine.RedactPersonalZaloSecrets(chatContext)); chatContext != "" {
		// The newest lines matter most: keep the end of the chat.
		input = "Đoạn chat gần đây (chỉ để hiểu ngữ cảnh):\n" + keepTail(chatContext, 4000) + "\n\n" + input
	}
	callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	result, err := provider.Client.AnalyzeChat(callCtx, engine.TaskPromptText(tenantID, engine.PromptZaloProductDefect), input)
	engine.RecordAITask(ctx, tenantID, zaloProductDefectTask, provider, result, err)
	return err == nil && strings.TrimSpace(result.Content) == engine.ZaloProductDefectLabel, nil
}

// RecordZaloProductDefect records a defect on an already authorized Zalo turn.
// The channel's complaint switch still controls the complaint tool and its
// alerts. This server-side path also keeps defects filed as complaints when
// that switch is off, without using the general handover recipient.
func RecordZaloProductDefect(ctx context.Context, report Report) (Outcome, error) {
	report.TurnID = strings.TrimSpace(report.TurnID)
	if report.TurnID == "" {
		return Outcome{}, ErrInvalid
	}
	report.Type = zaloProductDefectType
	report.Source = SourceBot
	report.Retry = true
	report.Title = engine.RedactPersonalZaloSecrets(report.Title)
	report.Detail = engine.RedactPersonalZaloSecrets(report.Detail)
	report.Evidence = engine.RedactPersonalZaloSecrets(report.Evidence)
	return Record(ctx, report)
}

// keepTail keeps the last n runes of s.
func keepTail(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return "…" + string(r[len(r)-n:])
}
