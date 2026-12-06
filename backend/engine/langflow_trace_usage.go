package engine

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/ai"
)

type langflowTrace struct {
	ID          string              `json:"id"`
	FlowID      string              `json:"flowId"`
	Spans       []langflowTraceSpan `json:"spans"`
	TotalTokens int                 `json:"totalTokens"`
}

type langflowTraceSpan struct {
	Type     string              `json:"type"`
	Children []langflowTraceSpan `json:"children"`
	Outputs  json.RawMessage     `json:"outputs"`
}

type langflowCallMetadata struct {
	Provider string `json:"model_provider"`
	Model    string `json:"model_name"`
	Usage    struct {
		Input        *int `json:"prompt_tokens"`
		Output       *int `json:"completion_tokens"`
		InputDetails struct {
			Cached *int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"token_usage"`
}

// ResolveRunUsage fills usage metadata off the chatbot reply path. Langflow
// may return aggregate counters but omit the provider's snapshot and cache
// usage. The corresponding trace holds those values for each model call.
func (l *LangflowClient) ResolveRunUsage(ctx context.Context, apiURL, apiKey, flowID string, res LangflowResult) LangflowResult {
	res.Provider, res.Model = ai.NormalizeProvider(res.Provider), strings.TrimSpace(res.Model)
	if (res.Provider == "" || res.Model == "" || res.ReportedCostUSD == nil) && apiURL != "" && apiKey != "" {
		l.enrichUsageFromTrace(ctx, apiURL, apiKey, flowID, &res)
	}
	if res.Provider == "" || res.Model == "" {
		flowProvider, flowModel := l.FlowModelForUsage(ctx, apiURL, apiKey, flowID)
		res.Provider, res.Model = ResolveLangflowPricing(res, flowProvider, flowModel)
	}
	return res
}

// UsageResponse supplies the provider amount when available, then the estimate
// built from trace calls. Otherwise the existing token rates price the turn.
func (r LangflowResult) UsageResponse(inputTokens, outputTokens int) ai.AIResponse {
	cost := r.ReportedCostUSD
	if cost == nil || *cost < 0 {
		cost = r.traceCostUSD
	}
	return ai.AIResponse{
		Provider: r.Provider, Model: r.Model, InputTokens: inputTokens,
		OutputTokens: outputTokens, ReportedCostUSD: cost,
	}
}

func (l *LangflowClient) enrichUsageFromTrace(ctx context.Context, apiURL, apiKey, flowID string, res *LangflowResult) {
	runID, err := uuid.Parse(res.runID)
	if err != nil || runID == uuid.Nil {
		return
	}
	trace := l.readRunTrace(ctx, apiURL, apiKey, runID.String())
	if trace.ID != runID.String() || (trace.FlowID != flowID && trace.FlowID != canonicalTraceFlowID(flowID)) {
		return
	}
	calls := appendLangflowTraceCalls(nil, trace.Spans)
	if len(calls) == 0 {
		return
	}
	provider, model := calls[0].Provider, calls[0].Model
	if res.Provider != "" && res.Provider != provider {
		return
	}
	// An alias from the run response can be refined to the actual snapshot.
	if res.Model != "" && !sameLangflowModel(res.Model, model) && !sameLangflowModel(model, res.Model) {
		return
	}
	var input, output int
	var cost float64
	priced := true
	for _, call := range calls {
		if call.Provider != provider || call.Model != model {
			return
		}
		in, out := *call.Usage.Input, *call.Usage.Output
		callCost, ok := ai.CalculateLangflowCallCostUSD(provider, model, in, out, call.Usage.InputDetails.Cached)
		priced = priced && ok
		input, output, cost = input+in, output+out, cost+callCost
	}
	// This also detects incomplete traces or an aggregate that represents
	// other calls. Never apply a partial trace's cost to the full turn.
	if (input == 0 && output == 0) ||
		(res.HasUsage && (input != res.InputTokens || output != res.OutputTokens)) ||
		(!res.HasUsage && trace.TotalTokens > 0 && input+output != trace.TotalTokens) {
		return
	}
	res.Provider = provider
	if res.Model == "" || sameLangflowModel(res.Model, model) {
		res.Model = model
	}
	res.InputTokens, res.OutputTokens, res.HasUsage = input, output, true
	if priced {
		res.traceCostUSD = &cost
	}
}

func canonicalTraceFlowID(flowID string) string {
	id, err := uuid.Parse(flowID)
	if err != nil {
		return flowID
	}
	return id.String()
}

func sameLangflowModel(alias, model string) bool {
	if alias == model {
		return true
	}
	suffix, ok := strings.CutPrefix(model, alias+"-")
	if !ok {
		return false
	}
	_, err := time.Parse(time.DateOnly, suffix)
	return err == nil
}

func appendLangflowTraceCalls(calls []langflowCallMetadata, spans []langflowTraceSpan) []langflowCallMetadata {
	for _, span := range spans {
		if span.Type == "agent" {
			var outputs struct {
				Logs []json.RawMessage `json:"logs"`
			}
			// Agent model completion events have response_metadata at this
			// exact path. Tool results and scratchpad copies can also contain
			// the same metadata and must not be counted as separate calls.
			if json.Unmarshal(span.Outputs, &outputs) == nil {
				for _, raw := range outputs.Logs {
					var event struct {
						Message struct {
							Inputs struct {
								Metadata *langflowCallMetadata `json:"response_metadata"`
							} `json:"inputs"`
						} `json:"message"`
					}
					if json.Unmarshal(raw, &event) != nil {
						continue
					}
					meta := event.Message.Inputs.Metadata
					if meta == nil || meta.Usage.Input == nil || meta.Usage.Output == nil ||
						*meta.Usage.Input < 0 || *meta.Usage.Output < 0 {
						continue
					}
					meta.Provider = ai.NormalizeProvider(meta.Provider)
					meta.Model = strings.TrimSpace(meta.Model)
					if meta.Provider != "" && meta.Model != "" {
						calls = append(calls, *meta)
					}
				}
			}
		}
		calls = appendLangflowTraceCalls(calls, span.Children)
	}
	return calls
}

func (l *LangflowClient) readRunTrace(ctx context.Context, apiURL, apiKey, runID string) langflowTrace {
	ctx, cancel := context.WithTimeout(ctx, flowModelLookupTimeout)
	defer cancel()
	for _, delay := range []time.Duration{0, 150 * time.Millisecond, 500 * time.Millisecond} {
		if delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return langflowTrace{}
			case <-timer.C:
			}
		}
		trace, pending := l.fetchRunTrace(ctx, apiURL, apiKey, runID)
		if !pending {
			return trace
		}
	}
	return langflowTrace{}
}

func (l *LangflowClient) fetchRunTrace(ctx context.Context, apiURL, apiKey, runID string) (trace langflowTrace, pending bool) {
	url := strings.TrimRight(apiURL, "/") + "/api/v1/monitor/traces/" + runID
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return langflowTrace{}, false
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("x-api-key", apiKey)

	// The trace has the same origin and credential as the run. Do not
	// forward the Langflow API key through redirects.
	client := *l.client
	client.CheckRedirect = langflowFlowHTTPClient.CheckRedirect
	resp, err := client.Do(req)
	if err != nil {
		return langflowTrace{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return langflowTrace{}, resp.StatusCode == http.StatusNotFound
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxLangflowFlowDefinitionSize+1))
	if err != nil || len(body) > maxLangflowFlowDefinitionSize || json.Unmarshal(body, &trace) != nil {
		return langflowTrace{}, false
	}
	return trace, false
}
