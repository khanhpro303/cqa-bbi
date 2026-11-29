package engine

import (
	"context"
	"log"
	"time"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// AIUsageScope says whom the AI task calls of one piece of work are billed
// to in the cost logs: the chat turn they served, or a background job. Set it
// once with WithAIUsageScope; RecordAITask reads it from the context.
type AIUsageScope struct {
	Source           string // "chatbot" (default) or "job"
	ChannelID        string
	SenderExternalID string
	SenderName       string
	AgentType        string // "public" | "private" | ""
	GroupID          string // CRM group of a group chat
	AgentKey         string // specialist agent answering the turn
}

type aiUsageScopeKey struct{}

// WithAIUsageScope attaches the billing scope for the AI task calls made
// under ctx.
func WithAIUsageScope(ctx context.Context, scope AIUsageScope) context.Context {
	return context.WithValue(ctx, aiUsageScopeKey{}, scope)
}

// AIUsageScopeFrom returns the scope set with WithAIUsageScope.
func AIUsageScopeFrom(ctx context.Context) (AIUsageScope, bool) {
	if ctx == nil {
		return AIUsageScope{}, false
	}
	scope, ok := ctx.Value(aiUsageScopeKey{}).(AIUsageScope)
	return scope, ok
}

// WithAIUsageChannel bills the AI task calls under ctx to channelID, keeping
// the rest of the scope already set. An empty channelID changes nothing.
func WithAIUsageChannel(ctx context.Context, channelID string) context.Context {
	if channelID == "" {
		return ctx
	}
	scope, _ := AIUsageScopeFrom(ctx)
	if scope.ChannelID != channelID {
		// A scope set for another channel describes another chat.
		scope = AIUsageScope{Source: scope.Source, ChannelID: channelID}
	}
	return WithAIUsageScope(ctx, scope)
}

// RecordAITask is where every AI task call (classifiers, router, matching,
// summaries...) reports once it has finished: it logs the spend of a call
// that answered in ai_usage_logs under the task key, and hands a failed call
// to ReportAIFailure (log line, and a staff alert when it keeps failing). resolved names the model the call was sent to;
// the provider's own answer wins when it names one.
func RecordAITask(ctx context.Context, tenantID, task string, resolved TenantAIProvider, resp ai.AIResponse, err error) {
	scope, _ := AIUsageScopeFrom(ctx)
	if err != nil {
		// Side tasks fall back on their own; staff hear about it when it
		// keeps happening or the key/model is refused.
		ReportAIFailure(ctx, AIFailure{
			TenantID: tenantID, ChannelID: scope.ChannelID, Task: task, Provider: resolved.Provider, Model: resolved.Model,
			Err: err, Urgent: IsPermanentAIError(err),
		})
		return
	}
	LogAITaskUsage(tenantID, task, scope, resolved.Provider, resolved.Model, resp)
}

// LogAITaskUsage writes one ai_usage_logs row for an AI task call. A call
// that reported no usage at all is skipped. It never fails the caller.
func LogAITaskUsage(tenantID, task string, scope AIUsageScope, provider, model string, resp ai.AIResponse) {
	if db.DB == nil || tenantID == "" {
		return
	}
	if resp.InputTokens == 0 && resp.OutputTokens == 0 && resp.ReportedCostUSD == nil {
		return
	}
	if resp.Provider != "" {
		provider = resp.Provider
	}
	if resp.Model != "" {
		model = resp.Model
	}
	resp.Provider, resp.Model = provider, model
	source := scope.Source
	if source == "" {
		source = "chatbot"
	}
	row := models.AIUsageLog{
		ID: pkg.NewUUID(), TenantID: tenantID, Source: source, Task: task,
		ChannelID: scope.ChannelID, SenderExternalID: scope.SenderExternalID, SenderName: scope.SenderName,
		AgentType: scope.AgentType, GroupID: scope.GroupID, AgentKey: scope.AgentKey,
		Provider: provider, Model: model, InputTokens: resp.InputTokens, OutputTokens: resp.OutputTokens,
		CostUSD: resp.UsageCostUSD(), CreatedAt: time.Now(),
	}
	// Detached from the caller: a turn that just ended must still be billed.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.DB.WithContext(ctx).Create(&row).Error; err != nil {
		log.Printf("[ai-task] tenant=%s task=%s usage log failed: %v", tenantID, task, err)
	}
}
