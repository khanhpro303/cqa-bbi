package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestFallbackProviderJSONQuotaAndPriority(t *testing.T) {
	var primaryCalls, backupCalls atomic.Int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryCalls.Add(1)
		if got := r.Header.Get("Authorization"); got != "Bearer nine-key" {
			t.Errorf("primary authorization = %q", got)
		}
		http.Error(w, `{"error":{"message":"quota exhausted"}}`, http.StatusForbidden)
	}))
	defer primary.Close()
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backupCalls.Add(1)
		if got := r.Header.Get("Authorization"); got != "Bearer openrouter-key" {
			t.Errorf("backup authorization = %q", got)
		}
		var request struct {
			Model          string            `json:"model"`
			ResponseFormat map[string]string `json:"response_format"`
			Messages       []struct{ Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode backup request: %v", err)
		} else if request.Model != "vendor/backup" || request.ResponseFormat["type"] != "json_object" ||
			len(request.Messages) != 2 || request.Messages[1].Content != "conversation" {
			t.Errorf("unexpected backup request: %+v", request)
		}
		fmt.Fprint(w, `{"model":"vendor/actual","choices":[{"message":{"content":"{\"summary\":\"ok\"}"}}],"usage":{"prompt_tokens":12,"completion_tokens":3}}`)
	}))
	defer backup.Close()
	nine, err := newNineRouterProvider("nine-key", "primary-model", primary.URL+"/v1")
	if err != nil {
		t.Fatal(err)
	}
	client := NewFallbackProvider([]ProviderCandidate{
		{Client: nine, Provider: "9router", Model: "primary-model"},
		{Client: NewOpenRouterProvider("openrouter-key", "vendor/backup", backup.URL), Provider: "openrouter", Model: "vendor/backup"},
		{Client: fallbackTestClient{call: func(context.Context) (AIResponse, error) {
			t.Error("provider after successful backup called")
			return AIResponse{}, errors.New("unexpected call")
		}}},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	resp, err := client.(JSONProvider).AnalyzeJSON(ctx, "return JSON", "conversation")
	if err != nil || resp.Content != `{"summary":"ok"}` || resp.Provider != "openrouter" || resp.Model != "vendor/actual" || resp.InputTokens != 12 {
		t.Fatalf("response = %+v, error = %v", resp, err)
	}
	if primaryCalls.Load() != 1 || backupCalls.Load() != 1 {
		t.Fatalf("calls = %d primary, %d backup", primaryCalls.Load(), backupCalls.Load())
	}
}

func TestFallbackProviderStopsOrAdvances(t *testing.T) {
	for _, tc := range []struct {
		name        string
		primary     func(context.Context) (AIResponse, error)
		wantBackup  bool
		wantFailure bool
	}{
		{name: "primary succeeds", primary: func(context.Context) (AIResponse, error) { return AIResponse{Content: "ok"}, nil }},
		{name: "invalid input", primary: failWithStatus(http.StatusBadRequest), wantFailure: true},
		{name: "claude account without credit", primary: failWithBody(http.StatusBadRequest,
			`{"type":"error","error":{"type":"invalid_request_error","message":"Your credit balance is too low to access the Anthropic API."}}`), wantBackup: true},
		{name: "gemini wrong key", primary: failWithBody(http.StatusBadRequest,
			`{"error":{"message":"API key not valid. Please pass a valid API key.","status":"INVALID_ARGUMENT"}}`), wantBackup: true},
		{name: "payment required", primary: failWithStatus(http.StatusPaymentRequired), wantBackup: true},
		{name: "rate limit", primary: failWithStatus(http.StatusTooManyRequests), wantBackup: true},
		{name: "gateway unavailable", primary: failWithStatus(http.StatusServiceUnavailable), wantBackup: true},
		{name: "timeout reserves time", primary: func(ctx context.Context) (AIResponse, error) {
			<-ctx.Done()
			return AIResponse{}, ctx.Err()
		}, wantBackup: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backupCalls := 0
			client := NewFallbackProvider([]ProviderCandidate{
				{Client: fallbackTestClient{call: tc.primary}, Provider: "first", Model: "first-model"},
				{Client: fallbackTestClient{call: func(ctx context.Context) (AIResponse, error) {
					backupCalls++
					return AIResponse{Content: "backup"}, ctx.Err()
				}}, Provider: "second", Model: "second-model"},
			})
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			resp, err := client.AnalyzeChatBatch(ctx, "", nil)
			if (err != nil) != tc.wantFailure || (backupCalls == 1) != tc.wantBackup {
				t.Fatalf("response = %+v, error = %v, backup calls = %d", resp, err, backupCalls)
			}
			if tc.wantBackup && (resp.Provider != "second" || resp.Model != "second-model") {
				t.Fatalf("missing backup provider/model metadata: %+v", resp)
			}
		})
	}
}

func TestFallbackProviderPreservesCapabilities(t *testing.T) {
	failed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	defer failed.Close()
	first := NewOpenRouterProvider("key", "first", failed.URL)
	schema := map[string]interface{}{"type": "object"}
	second := fallbackTestClient{chat: func(system string) (AIResponse, error) {
		if !strings.Contains(system, `{"type":"object"}`) {
			t.Errorf("schema missing from backup prompt: %q", system)
		}
		return AIResponse{Content: `{"result":"ok"}`}, nil
	}}
	chain := NewFallbackProvider([]ProviderCandidate{{Client: first}, {Client: second}})
	resp, err := chain.(JSONSchemaProvider).AnalyzeJSONSchema(context.Background(), "return JSON", "test", schema)
	if err != nil || resp.Content != `{"result":"ok"}` {
		t.Fatalf("response = %+v, error = %v", resp, err)
	}
	if _, ok := NewFallbackProvider([]ProviderCandidate{{Client: second}, {Client: first}}).(JSONSchemaProvider); ok {
		t.Fatal("structured batching should follow the primary provider capability")
	}
	vision := visionFallbackTestClient{fallbackTestClient{}}
	chain = NewFallbackProvider([]ProviderCandidate{{Client: first}, {Client: vision, Provider: "backup"}})
	image := ImageInput{MediaType: "image/png", Data: []byte("image")}
	resp, err = chain.(VisionProvider).AnalyzeImages(context.Background(), "", "", []ImageInput{image})
	if err != nil || resp.Content != "image" || resp.Provider != "backup" {
		t.Fatalf("vision response = %+v, error = %v", resp, err)
	}
}

func failWithStatus(code int) func(context.Context) (AIResponse, error) {
	return failWithBody(code, "failed")
}

func failWithBody(code int, body string) func(context.Context) (AIResponse, error) {
	return func(context.Context) (AIResponse, error) {
		return AIResponse{}, &providerHTTPError{status: code, body: body}
	}
}

type fallbackTestClient struct {
	call func(context.Context) (AIResponse, error)
	chat func(string) (AIResponse, error)
}

func (p fallbackTestClient) AnalyzeChat(ctx context.Context, system, _ string) (AIResponse, error) {
	if p.chat != nil {
		return p.chat(system)
	}
	return p.call(ctx)
}

func (p fallbackTestClient) AnalyzeChatBatch(ctx context.Context, _ string, _ []BatchItem) (AIResponse, error) {
	return p.call(ctx)
}

type visionFallbackTestClient struct{ fallbackTestClient }

func (p visionFallbackTestClient) AnalyzeImages(_ context.Context, _, _ string, images []ImageInput) (AIResponse, error) {
	return AIResponse{Content: string(images[0].Data)}, nil
}

type toolStub struct {
	AIProvider
	calls int
	err   error
}

func (s *toolStub) ChatWithTools(_ context.Context, req ToolChatRequest) (ToolChatResponse, error) {
	s.calls++
	if s.err != nil {
		return ToolChatResponse{}, s.err
	}
	return ToolChatResponse{ToolCalls: []ToolCall{{ID: "1", Name: req.Tools[0].Name}}}, nil
}

func TestFallbackProviderCallsToolsOnTheBackup(t *testing.T) {
	down := &toolStub{err: &providerHTTPError{status: http.StatusTooManyRequests}}
	backup := &toolStub{}
	client := NewFallbackProvider([]ProviderCandidate{
		{Client: down, Provider: "gemini", Model: "a"}, {Client: backup, Provider: "claude", Model: "b"},
	})
	resp, err := client.(ToolCaller).ChatWithTools(t.Context(), ToolChatRequest{Tools: []ToolSpec{{Name: "record"}}})
	if err != nil || len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "record" || resp.Provider != "claude" || resp.Model != "b" {
		t.Fatalf("backup answer: %+v %v", resp, err)
	}
	backup.err = &providerHTTPError{status: http.StatusBadRequest}
	if _, err := client.(ToolCaller).ChatWithTools(t.Context(), ToolChatRequest{}); err == nil || down.calls != 2 || backup.calls != 2 {
		t.Fatalf("both failing: %v (%d, %d)", err, down.calls, backup.calls)
	}
}
