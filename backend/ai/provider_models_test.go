package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestModelDisplayName(t *testing.T) {
	cases := map[string]string{
		"gemini-3.1-lite":                "Gemini 3.1 Lite",
		"gemini-3.1-flash-lite-preview":  "Gemini 3.1 Flash Lite Preview",
		"models/gemini-2.5-flash":        "Gemini 2.5 Flash",
		"gemini-2.0-flash-001":           "Gemini 2.0 Flash 001",
		"gemini-2.5-flash-preview-05-20": "Gemini 2.5 Flash Preview 05-20",
		"gemini-flash-latest":            "Gemini Flash Latest",
		"gemini-exp-1206":                "Gemini Exp 1206",
		"claude-sonnet-4-6":              "Claude Sonnet 4.6",
		"claude-haiku-4-5-20251001":      "Claude Haiku 4.5 (2025-10-01)",
		"claude-opus-4-20250514":         "Claude Opus 4 (2025-05-14)",
		"claude-3-5-sonnet-20241022":     "Claude 3.5 Sonnet (2024-10-22)",
		"gpt-5.4-mini":                   "GPT-5.4 Mini",
		"gpt-5":                          "GPT-5",
		"gpt-4o-mini":                    "GPT-4o Mini",
		"gpt-4o-2024-08-06":              "GPT-4o (2024-08-06)",
		"gpt-5.3-chat-latest":            "GPT-5.3 Chat Latest",
		"gpt-5.3-codex":                  "GPT-5.3 Codex",
		"gpt-4-0613":                     "GPT-4 0613",
		"gpt-oss-120b":                   "GPT-OSS 120B",
		"chatgpt-4o-latest":              "ChatGPT-4o Latest",
		"o3-mini":                        "o3 Mini",
		"o4-mini-2025-04-16":             "o4 Mini (2025-04-16)",
		"ft:gpt-4o-mini:acme::abc":       "ft:gpt-4o-mini:acme::abc",
		"deepseek/deepseek-chat":         "deepseek/DeepSeek Chat",
	}
	for id, want := range cases {
		if got := ModelDisplayName(id); got != want {
			t.Errorf("ModelDisplayName(%q) = %q, want %q", id, got, want)
		}
	}
}

func modelIDs(models []ProviderModel) string {
	ids := make([]string, len(models))
	for i, m := range models {
		ids[i] = m.ID
	}
	return strings.Join(ids, ",")
}

func TestFetchGeminiModelsKeepsChatModelsAndPages(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if r.URL.Path != "/v1beta/models" || r.Header.Get("x-goog-api-key") != "gem-key" || strings.Contains(r.URL.RawQuery, "gem-key") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.URL.Query().Get("pageToken") == "" {
			_, _ = io.WriteString(w, `{"models":[
				{"name":"models/gemini-2.5-flash","supportedGenerationMethods":["generateContent","countTokens"],"inputTokenLimit":1048576},
				{"name":"models/gemini-embedding-001","supportedGenerationMethods":["embedContent"]},
				{"name":"models/gemini-2.5-flash-preview-tts","supportedGenerationMethods":["generateContent"]},
				{"name":"models/gemini-2.5-flash-image","supportedGenerationMethods":["generateContent"]},
				{"name":"models/gemma-3-27b-it","supportedGenerationMethods":["generateContent"]},
				{"name":"models/imagen-4.0-generate-001","supportedGenerationMethods":["predict"]}
			],"nextPageToken":"p2"}`)
			return
		}
		_, _ = io.WriteString(w, `{"models":[
			{"name":"models/gemini-3.1-flash-lite","supportedGenerationMethods":["generateContent"]},
			{"name":"models/gemini-flash-latest","supportedGenerationMethods":["generateContent"]},
			{"name":"models/gemini-2.5-pro","supportedGenerationMethods":["generateContent"]}
		]}`)
	}))
	defer server.Close()

	models, err := FetchProviderModels(context.Background(), "gemini", "gem-key", server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2 pages", calls)
	}
	if got, want := modelIDs(models), "gemini-flash-latest,gemini-3.1-flash-lite,gemini-2.5-flash,gemini-2.5-pro"; got != want {
		t.Fatalf("models = %s, want %s", got, want)
	}
	if models[1].Name != "Gemini 3.1 Flash Lite" || !models[1].Vision || models[2].ContextLength != 1048576 {
		t.Fatalf("unexpected model fields: %+v", models)
	}
}

func TestFetchClaudeModelsUsesHeadersAndPages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Header.Get("x-api-key") != "ant-key" || r.Header.Get("anthropic-version") == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.URL.Query().Get("after_id") == "" {
			_, _ = io.WriteString(w, `{"data":[{"id":"claude-sonnet-4-6","type":"model","max_input_tokens":1000000,"capabilities":{"image_input":{"supported":true}}}],"has_more":true,"last_id":"claude-sonnet-4-6"}`)
			return
		}
		_, _ = io.WriteString(w, `{"data":[{"id":"claude-haiku-4-5-20251001","type":"model"},{"id":"claude-text-only","capabilities":{"image_input":{"supported":false}}}],"has_more":false}`)
	}))
	defer server.Close()

	models, err := FetchProviderModels(context.Background(), "claude", "ant-key", server.URL+"/")
	if err != nil {
		t.Fatal(err)
	}
	if got := modelIDs(models); got != "claude-sonnet-4-6,claude-haiku-4-5-20251001,claude-text-only" {
		t.Fatalf("models = %s", got)
	}
	if models[0].Name != "Claude Sonnet 4.6" || models[0].ContextLength != 1000000 || !models[1].Vision || models[2].Vision {
		t.Fatalf("unexpected model fields: %+v", models)
	}
}

func TestFetchOpenAIModelsFiltersNonChat(t *testing.T) {
	body := `{"data":[
		{"id":"gpt-4o-mini","created":100},
		{"id":"gpt-5.4-mini","created":300},
		{"id":"text-embedding-3-small","created":400},
		{"id":"whisper-1","created":400},
		{"id":"gpt-4o-mini-tts","created":400},
		{"id":"gpt-image-1","created":400},
		{"id":"gpt-4o-realtime-preview","created":400},
		{"id":"gpt-4o-search-preview","created":400},
		{"id":"omni-moderation-latest","created":400},
		{"id":"gpt-3.5-turbo-instruct","created":400},
		{"id":"dall-e-3","created":400},
		{"id":"o3-mini","created":200},
		{"id":"gpt-3.5-turbo","created":50},
		{"id":"deepseek-chat","created":500}
	]}`
	official := parseOpenAIModelsFromBody(t, body, true)
	if got := modelIDs(official); got != "gpt-5.4-mini,o3-mini,gpt-4o-mini,gpt-3.5-turbo" {
		t.Fatalf("official models = %s", got)
	}
	if official[0].Name != "GPT-5.4 Mini" || !official[0].Vision || official[1].Vision || official[3].Vision {
		t.Fatalf("unexpected model fields: %+v", official)
	}
	// A custom gateway keeps other vendors' chat models too.
	if got := modelIDs(parseOpenAIModelsFromBody(t, body, false)); got != "deepseek-chat,gpt-5.4-mini,o3-mini,gpt-4o-mini,gpt-3.5-turbo" {
		t.Fatalf("gateway models = %s", got)
	}
}

func parseOpenAIModelsFromBody(t *testing.T, body string, official bool) []ProviderModel {
	t.Helper()
	if official {
		var parsed struct {
			Data []openAIModelJSON `json:"data"`
		}
		if err := json.Unmarshal([]byte(body), &parsed); err != nil {
			t.Fatal(err)
		}
		return parseOpenAIModels(parsed.Data, true)
	}
	// Through a gateway URL (with the chat path the settings may hold).
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer oa-key" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, body)
	}))
	defer server.Close()
	models, err := FetchProviderModels(context.Background(), "openai", "oa-key", server.URL+"/v1/chat/completions")
	if err != nil {
		t.Fatal(err)
	}
	return models
}

func TestFetchProviderModelsErrorHidesKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"message":"Incorrect API key provided: sk-secret-123"}}`)
	}))
	defer server.Close()
	_, err := FetchProviderModels(context.Background(), "openai", "sk-secret-123", server.URL)
	var listErr *ProviderModelsError
	if !errors.As(err, &listErr) || !listErr.InvalidKey() {
		t.Fatalf("err = %v, want an invalid-key ProviderModelsError", err)
	}
	if strings.Contains(err.Error(), "sk-secret") {
		t.Fatalf("error leaks the key: %v", err)
	}
}

func TestFetchProviderModelsDoesNotFollowRedirects(t *testing.T) {
	var leaked int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "" {
			atomic.AddInt32(&leaked, 1)
		}
	}))
	defer other.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/v1/models", http.StatusFound)
	}))
	defer server.Close()
	if _, err := FetchProviderModels(context.Background(), "claude", "ant-key", server.URL); err == nil {
		t.Fatal("a redirect should fail the list")
	}
	if leaked != 0 {
		t.Fatal("the key followed a redirect")
	}
}

func TestProviderModelsCache(t *testing.T) {
	ResetProviderModelsCache()
	defer ResetProviderModelsCache()
	oldFetch, oldNow := providerModelsFetch, providerModelsNow
	defer func() { providerModelsFetch, providerModelsNow = oldFetch, oldNow }()

	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	providerModelsNow = func() time.Time { return now }
	var calls int
	var fail error
	providerModelsFetch = func(_ context.Context, provider, apiKey, baseURL string) ([]ProviderModel, error) {
		calls++
		if fail != nil {
			return nil, fail
		}
		return []ProviderModel{{ID: fmt.Sprintf("%s-model-%d", provider, calls)}}, nil
	}
	ctx := context.Background()
	get := func(refresh bool) ProviderModelsResult {
		t.Helper()
		result, err := ProviderModels(ctx, "gemini", "key-1", "", refresh)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}

	if r := get(false); r.Source != "live" || calls != 1 {
		t.Fatalf("first = %+v calls %d", r, calls)
	}
	if r := get(false); r.Source != "cache" || calls != 1 {
		t.Fatalf("cached = %+v calls %d", r, calls)
	}
	if r := get(true); r.Source != "cache" || calls != 1 {
		t.Fatalf("refresh within cooldown = %+v calls %d", r, calls)
	}
	now = now.Add(20 * time.Second)
	if r := get(true); r.Source != "live" || r.Models[0].ID != "gemini-model-2" || calls != 2 {
		t.Fatalf("refresh = %+v calls %d", r, calls)
	}
	// Another key is another cache entry.
	if _, err := ProviderModels(ctx, "gemini", "key-2", "", false); err != nil || calls != 3 {
		t.Fatalf("other key: err %v calls %d", err, calls)
	}
	// After the TTL a failed fetch serves the last good list as stale.
	now = now.Add(2 * time.Hour)
	fail = &ProviderModelsError{Provider: "gemini", Status: 500}
	if r := get(false); r.Source != "stale" || r.Err == nil || r.Models[0].ID != "gemini-model-2" || calls != 4 {
		t.Fatalf("stale = %+v calls %d", r, calls)
	}
	// With no list at all, a failure is an error, and is not retried at once.
	ResetProviderModelsCache()
	if _, err := ProviderModels(ctx, "gemini", "key-1", "", false); err == nil || calls != 5 {
		t.Fatalf("no list: err %v calls %d", err, calls)
	}
	if _, err := ProviderModels(ctx, "gemini", "key-1", "", true); err == nil || calls != 5 {
		t.Fatalf("retry within cooldown: err %v calls %d", err, calls)
	}
	if _, err := ProviderModels(ctx, "openrouter", "key-1", "", false); err == nil {
		t.Fatal("openrouter has its own catalog")
	}
	if _, err := ProviderModels(ctx, "gemini", " ", "", false); err == nil {
		t.Fatal("an empty key must not be sent")
	}
}
