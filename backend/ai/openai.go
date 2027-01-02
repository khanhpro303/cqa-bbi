package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

var openAIHTTPClient = NewHTTPClientWithTimeout()

type OpenAIProvider struct {
	apiKey  string
	model   string
	baseURL string
	// name is the provider reported in AIResponse and logs: "openai", or
	// "openrouter" for the OpenRouter flavour (see NewOpenRouterProvider).
	name string
	// chatOnly skips the Responses API: the endpoint only serves Chat
	// Completions.
	chatOnly bool
	headers  map[string]string
	callWatch
}

func NewOpenAIProvider(apiKey, model, baseURL string) *OpenAIProvider {
	if model == "" {
		model = "gpt-5.4-mini"
	}
	return &OpenAIProvider{
		apiKey:  apiKey,
		model:   model,
		baseURL: strings.TrimRight(baseURL, "/"),
		name:    "openai",
	}
}

// providerName is the provider recorded on responses and in cost logs.
func (o *OpenAIProvider) providerName() string {
	if o.name == "" {
		return "openai"
	}
	return o.name
}

func (o *OpenAIProvider) AnalyzeChat(ctx context.Context, systemPrompt string, chatTranscript string) (AIResponse, error) {
	return o.analyze(ctx, systemPrompt, chatTranscript, false)
}

func (o *OpenAIProvider) AnalyzeJSON(ctx context.Context, systemPrompt string, input string) (AIResponse, error) {
	return o.analyze(ctx, systemPrompt, input, true)
}

func (o *OpenAIProvider) AnalyzeJSONSchema(ctx context.Context, systemPrompt, input string, schema map[string]interface{}) (AIResponse, error) {
	return o.analyze(ctx, systemPrompt, input, true, schema)
}

func (o *OpenAIProvider) analyze(ctx context.Context, systemPrompt string, input string, jsonOutput bool, schemas ...map[string]interface{}) (AIResponse, error) {
	return o.withRetry(ctx, o.providerName(), func() (AIResponse, error) {
		if o.chatOnly {
			return o.analyzeWithChatCompletions(ctx, systemPrompt, input, jsonOutput, schemas...)
		}
		// Prefer Responses API for modern OpenAI models, then fallback to Chat Completions
		// for compatible proxies/older deployments.
		resp, err := o.analyzeWithResponses(ctx, systemPrompt, input, jsonOutput, schemas...)
		if err == nil {
			return resp, nil
		}

		if !shouldFallbackToChatCompletions(err) {
			return AIResponse{}, err
		}

		resp, chatErr := o.analyzeWithChatCompletions(ctx, systemPrompt, input, jsonOutput, schemas...)
		if chatErr == nil {
			return resp, nil
		}

		return AIResponse{}, fmt.Errorf("openai responses failed (%v); chat_completions failed (%w)", err, chatErr)
	})
}

func (o *OpenAIProvider) AnalyzeChatBatch(ctx context.Context, systemPrompt string, items []BatchItem) (AIResponse, error) {
	batchPrompt := WrapBatchPrompt(systemPrompt, len(items))
	batchTranscript := FormatBatchTranscript(items)
	return o.AnalyzeChat(ctx, batchPrompt, batchTranscript)
}

func (o *OpenAIProvider) chatCompletionsURL() string {
	base := o.baseURL
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	if strings.HasSuffix(base, "/chat/completions") {
		return base
	}
	return base + "/chat/completions"
}

func (o *OpenAIProvider) responsesURL() string {
	base := o.baseURL
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	if strings.HasSuffix(base, "/responses") {
		return base
	}
	return base + "/responses"
}

func (o *OpenAIProvider) analyzeWithResponses(ctx context.Context, systemPrompt string, chatTranscript string, jsonOutput bool, schemas ...map[string]interface{}) (AIResponse, error) {
	reqBody := map[string]interface{}{
		"model": o.model,
		"input": []map[string]interface{}{
			{
				"role": "system",
				"content": []map[string]string{
					{"type": "input_text", "text": systemPrompt},
				},
			},
			{
				"role": "user",
				"content": []map[string]string{
					{"type": "input_text", "text": chatTranscript},
				},
			},
		},
	}
	if jsonOutput {
		reqBody["text"] = map[string]interface{}{
			"format": map[string]string{"type": "json_object"},
		}
	}
	if len(schemas) > 0 && schemas[0] != nil {
		reqBody["text"] = map[string]interface{}{"format": map[string]interface{}{"type": "json_schema", "name": "product_grouping", "strict": true, "schema": schemas[0]}}
	}

	body, err := o.doJSONPost(ctx, o.responsesURL(), reqBody)
	if err != nil {
		return AIResponse{}, err
	}

	var parsed struct {
		Model      string `json:"model"`
		OutputText string `json:"output_text"`
		Output     []struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return AIResponse{}, fmt.Errorf("openai parse responses response failed: %w", err)
	}

	content := strings.TrimSpace(parsed.OutputText)
	if content == "" {
		for _, out := range parsed.Output {
			for _, c := range out.Content {
				if c.Type == "output_text" || c.Type == "text" {
					if strings.TrimSpace(c.Text) != "" {
						content = c.Text
						break
					}
				}
			}
			if content != "" {
				break
			}
		}
	}
	if content == "" {
		return AIResponse{}, fmt.Errorf("openai responses api returned empty content")
	}

	model := parsed.Model
	if model == "" {
		model = o.model
	}

	return AIResponse{
		Content:      content,
		InputTokens:  parsed.Usage.InputTokens,
		OutputTokens: parsed.Usage.OutputTokens,
		Model:        model,
		Provider:     o.providerName(),
	}, nil
}

func (o *OpenAIProvider) analyzeWithChatCompletions(ctx context.Context, systemPrompt string, chatTranscript string, jsonOutput bool, schemas ...map[string]interface{}) (AIResponse, error) {
	reqBody := map[string]interface{}{
		"model": o.model,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": chatTranscript},
		},
	}
	if jsonOutput {
		reqBody["response_format"] = map[string]string{"type": "json_object"}
	}
	if len(schemas) > 0 && schemas[0] != nil {
		reqBody["response_format"] = map[string]interface{}{"type": "json_schema", "json_schema": map[string]interface{}{"name": "product_grouping", "strict": true, "schema": schemas[0]}}
	}

	body, err := o.doJSONPost(ctx, o.chatCompletionsURL(), reqBody)
	if err != nil {
		return AIResponse{}, err
	}

	resp, err := parseChatCompletion(body, o.model)
	resp.Provider = o.providerName()
	return resp, err
}

// parseChatCompletion reads a Chat Completions response.
func parseChatCompletion(body []byte, fallbackModel string) (AIResponse, error) {
	var parsed struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int      `json:"prompt_tokens"`
			CompletionTokens int      `json:"completion_tokens"`
			Cost             *float64 `json:"cost"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return AIResponse{}, fmt.Errorf("openai parse chat_completions response failed: %w", err)
	}
	if len(parsed.Choices) == 0 || strings.TrimSpace(parsed.Choices[0].Message.Content) == "" {
		return AIResponse{}, fmt.Errorf("openai chat_completions api returned empty content")
	}

	model := parsed.Model
	if model == "" {
		model = fallbackModel
	}

	return AIResponse{
		Content:         parsed.Choices[0].Message.Content,
		InputTokens:     parsed.Usage.PromptTokens,
		OutputTokens:    parsed.Usage.CompletionTokens,
		ReportedCostUSD: parsed.Usage.Cost,
		Model:           model,
		Provider:        "openai",
		Truncated:       parsed.Choices[0].FinishReason == "length",
	}, nil
}

func (o *OpenAIProvider) doJSONPost(ctx context.Context, url string, reqBody interface{}) ([]byte, error) {
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("openai marshal request failed: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("openai create request failed: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+o.apiKey)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range o.headers {
		req.Header.Set(k, v)
	}

	resp, err := openAIHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("openai request failed: %w", err)
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return nil, &providerHTTPError{status: resp.StatusCode, body: strings.TrimSpace(string(body))}
	}
	if readErr != nil {
		// Headers came but the answer did not: a timeout or a dropped line,
		// which a backup can serve, not a malformed answer.
		return nil, fmt.Errorf("openai read response failed: %w", readErr)
	}

	return body, nil
}

func shouldFallbackToChatCompletions(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "api error 401") || strings.Contains(msg, "api error 403") {
		return false
	}
	if strings.Contains(msg, "api error 404") || strings.Contains(msg, "api error 405") ||
		strings.Contains(msg, "api error 415") || strings.Contains(msg, "api error 422") {
		return true
	}
	return strings.Contains(msg, "unsupported") ||
		strings.Contains(msg, "not found") ||
		strings.Contains(msg, "unknown endpoint") ||
		strings.Contains(msg, "invalid_request_error")
}
