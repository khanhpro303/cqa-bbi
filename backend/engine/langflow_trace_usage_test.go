package engine

import (
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/vietbui/chat-quality-agent/config"
)

func TestResolveRunUsageUsesMatchingTraceAndKeepsProviderAmount(t *testing.T) {
	const (
		runID       = "b0b12871-01ee-4ace-aee1-a2943a6862b4"
		actualModel = "gpt-5.4-2026-03-05"
		wantCost    = 0.012970
	)
	for _, tc := range []struct {
		name      string
		traceFlow string
		runModel  string
		runInput  int
		reported  *float64
		wantModel string
		wantCost  float64
	}{
		{name: "snapshot and cached pricing", traceFlow: "public", runModel: "gpt-5.4", runInput: 23794, wantModel: actualModel, wantCost: wantCost},
		{name: "rejected wrong flow", traceFlow: "other-flow", runInput: 23794, wantModel: "gpt-5.4", wantCost: 0.061930},
		{name: "rejected partial trace", traceFlow: "public", runInput: 23800, wantModel: "gpt-5.4", wantCost: 0.061945},
		{name: "different response model takes precedence", traceFlow: "public", runModel: "gpt-5.4-mini", runInput: 23794, wantModel: "gpt-5.4-mini", wantCost: 0.018579},
		{name: "reported zero takes precedence", traceFlow: "public", runInput: 23794, reported: new(float64), wantModel: actualModel, wantCost: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var traceRequests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.Header.Get("x-api-key") != "test-langflow-key" || req.Method != http.MethodGet {
					t.Errorf("unexpected request metadata: %s %s", req.Method, req.URL.Path)
				}
				switch req.URL.Path {
				case "/api/v1/monitor/traces/" + runID:
					if traceRequests.Add(1) == 1 {
						w.WriteHeader(http.StatusNotFound)
						return
					}
					fmt.Fprintf(w, `{"id":%q,"flowId":%q,"totalTokens":23957,"spans":[{"type":"chain","children":[{"type":"agent","outputs":{"logs":[
						{"message":"A tool event"},
						{"message":{"inputs":{"response_metadata":{"model_provider":"openai","model_name":%q,"token_usage":{"prompt_tokens":11408,"completion_tokens":41,"prompt_tokens_details":{"cached_tokens":10880}}}}}},
						{"message":{"inputs":{"agent_scratchpad":{"response_metadata":{"model_provider":"openai","model_name":%q,"token_usage":{"prompt_tokens":11408,"completion_tokens":41}}}}}},
						{"message":{"inputs":{"response_metadata":{"model_provider":"openai","model_name":%q,"token_usage":{"prompt_tokens":12386,"completion_tokens":122,"prompt_tokens_details":{"cached_tokens":10880}}}}}}
					]}}]}]}`, runID, tc.traceFlow, actualModel, actualModel, actualModel)
				case "/api/v1/flows/public":
					fmt.Fprint(w, `{"data":{"nodes":[{"id":"ToolCallingAgent-test","data":{"node":{"template":{"system_prompt":{},"model":{"value":[{"name":"gpt-5.4","provider":"OpenAI"}]}}}}}]}}`)
				default:
					t.Errorf("unexpected Langflow request: %s", req.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(server.Close)

			body := fmt.Sprintf(`{"outputs":[{"outputs":[{"results":{"message":{"text":"answer","run_id":%q,"properties":{"usage":{"input_tokens":%d,"output_tokens":163,"model_name":%q}}}}}]}]}`, runID, tc.runInput, tc.runModel)
			result, err := parseLangflowResult([]byte(body))
			if err != nil {
				t.Fatal(err)
			}
			result.ReportedCostUSD = tc.reported
			client := NewLangflowClient(&config.Config{})
			result = client.ResolveRunUsage(t.Context(), server.URL, "test-langflow-key", "public", result)
			cost := result.UsageResponse(result.InputTokens, result.OutputTokens).UsageCostUSD()
			if result.Provider != "openai" || result.Model != tc.wantModel || !result.HasUsage ||
				result.InputTokens != tc.runInput || result.OutputTokens != 163 || math.Abs(cost-tc.wantCost) > 0.000000001 {
				t.Fatalf("usage = %s/%s %d/%d $%.9f, want openai/%s %d/163 $%.9f",
					result.Provider, result.Model, result.InputTokens, result.OutputTokens, cost, tc.wantModel, tc.runInput, tc.wantCost)
			}
			if got := traceRequests.Load(); got != 2 {
				t.Fatalf("trace requests = %d, want 2", got)
			}
		})
	}
}
