package engine

import (
	"context"
	"strings"

	"github.com/vietbui/chat-quality-agent/ai"
)

// ResolveLangflowPricing fills incomplete provider/model metadata of a flow
// run from the flow that ran. Response model snapshots take precedence over
// the configured model.
func ResolveLangflowPricing(res LangflowResult, flowProvider, flowModel string) (provider, model string) {
	provider, model = ai.NormalizeProvider(res.Provider), strings.TrimSpace(res.Model)
	flowProvider = ai.NormalizeProvider(flowProvider)
	if model == "" && (provider == "" || provider == flowProvider) {
		model = flowModel
	}
	if provider == "" {
		provider = ai.ProviderForModel(model)
		if model != "" && (model == flowModel || strings.HasPrefix(model, flowModel+"-20")) && flowProvider != "" {
			provider = flowProvider
		}
	}
	return provider, model
}

type langflowUsageKey struct{}

type langflowUsageLog struct {
	tenantID string
	scope    AIUsageScope
}

// WithLangflowUsageLog makes every Langflow run made under ctx log its spend
// in the cost logs as a bot reply turn of scope. The personal Zalo chatbot
// sets it; the Zalo OA worker logs its turns itself and leaves it unset.
func WithLangflowUsageLog(ctx context.Context, tenantID string, scope AIUsageScope) context.Context {
	return context.WithValue(ctx, langflowUsageKey{}, langflowUsageLog{tenantID: tenantID, scope: scope})
}

// recordFlowUsage logs a successful flow run when ctx asks for it (see
// WithLangflowUsageLog), off the reply path. Without usage in the response
// the tokens are estimated from the text sent and received, a lower bound.
func (l *LangflowClient) recordFlowUsage(ctx context.Context, apiURL, apiKey, flowID, sent string, res LangflowResult) {
	sink, ok := ctx.Value(langflowUsageKey{}).(langflowUsageLog)
	if !ok || sink.tenantID == "" {
		return
	}
	go func() {
		var flowProvider, flowModel string
		if res.Provider == "" || res.Model == "" {
			flowProvider, flowModel = l.FlowModelForUsage(context.Background(), apiURL, apiKey, flowID)
		}
		provider, model := ResolveLangflowPricing(res, flowProvider, flowModel)
		in, out := res.InputTokens, res.OutputTokens
		if !res.HasUsage {
			in, out = ai.EstimateTokens(sent), ai.EstimateTokens(res.Text)
		}
		LogAITaskUsage(sink.tenantID, "", sink.scope, provider, model,
			ai.AIResponse{InputTokens: in, OutputTokens: out, ReportedCostUSD: res.ReportedCostUSD})
	}()
}

// RecordTurnUsage logs a bot turn answered without Langflow (a native
// agent) where WithLangflowUsageLog asked for flow runs to be logged, with
// agentKey as the answering agent; it logs nothing when ctx did not ask.
// Without usage in the result the tokens are estimated from the text sent
// and received.
func RecordTurnUsage(ctx context.Context, agentKey, sent string, res LangflowResult) {
	sink, ok := ctx.Value(langflowUsageKey{}).(langflowUsageLog)
	if !ok || sink.tenantID == "" {
		return
	}
	scope := sink.scope
	if agentKey != "" {
		scope.AgentKey = agentKey
	}
	in, out := res.InputTokens, res.OutputTokens
	if !res.HasUsage {
		in, out = ai.EstimateTokens(sent), ai.EstimateTokens(res.Text)
	}
	go LogAITaskUsage(sink.tenantID, "", scope, ai.NormalizeProvider(res.Provider), strings.TrimSpace(res.Model),
		ai.AIResponse{InputTokens: in, OutputTokens: out, ReportedCostUSD: res.ReportedCostUSD})
}

// WithUsageAgentKey bills the AI calls and flow runs made under ctx to
// agentKey: the answering agent can change after the turn's scope was set
// (the coordinator routed the turn, or a sales mission took it). "" keeps
// the scope as it is.
func WithUsageAgentKey(ctx context.Context, agentKey string) context.Context {
	if agentKey == "" {
		return ctx
	}
	if scope, ok := AIUsageScopeFrom(ctx); ok && scope.AgentKey != agentKey {
		scope.AgentKey = agentKey
		ctx = WithAIUsageScope(ctx, scope)
	}
	if sink, ok := ctx.Value(langflowUsageKey{}).(langflowUsageLog); ok && sink.scope.AgentKey != agentKey {
		sink.scope.AgentKey = agentKey
		ctx = context.WithValue(ctx, langflowUsageKey{}, sink)
	}
	return ctx
}
