package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"google.golang.org/genai"
)

// ProviderCandidate binds a provider to the model selected for the task.
type ProviderCandidate struct {
	Client   AIProvider
	Provider string
	Model    string
}

// NewFallbackProvider tries the supplied clients in priority order. Each
// candidate has already been resolved with its own credentials and endpoint.
func NewFallbackProvider(candidates []ProviderCandidate) AIProvider {
	switch len(candidates) {
	case 0:
		return nil
	case 1:
		return candidates[0].Client
	}
	chain := &fallbackProvider{candidates: candidates}
	if _, ok := candidates[0].Client.(JSONSchemaProvider); ok {
		return &schemaFallbackProvider{chain}
	}
	return chain
}

type fallbackProvider struct {
	candidates []ProviderCandidate
}

func (p *fallbackProvider) AnalyzeChat(ctx context.Context, system, input string) (AIResponse, error) {
	return p.run(ctx, func(ctx context.Context, client AIProvider) (AIResponse, error) {
		return client.AnalyzeChat(ctx, system, input)
	})
}

func (p *fallbackProvider) AnalyzeChatBatch(ctx context.Context, system string, items []BatchItem) (AIResponse, error) {
	return p.run(ctx, func(ctx context.Context, client AIProvider) (AIResponse, error) {
		return client.AnalyzeChatBatch(ctx, system, items)
	})
}

func (p *fallbackProvider) AnalyzeJSON(ctx context.Context, system, input string) (AIResponse, error) {
	return p.run(ctx, func(ctx context.Context, client AIProvider) (AIResponse, error) {
		return analyzeTaskJSON(ctx, client, system, input)
	})
}

func analyzeTaskJSON(ctx context.Context, client AIProvider, system, input string) (AIResponse, error) {
	if typed, ok := client.(JSONProvider); ok {
		return typed.AnalyzeJSON(ctx, system, input)
	}
	return client.AnalyzeChat(ctx, system, input)
}

func (p *fallbackProvider) AnalyzeImages(ctx context.Context, system, input string, images []ImageInput) (AIResponse, error) {
	return p.run(ctx, func(ctx context.Context, client AIProvider) (AIResponse, error) {
		if vision, ok := client.(VisionProvider); ok {
			return vision.AnalyzeImages(ctx, system, input, images)
		}
		return AIResponse{}, errVisionUnavailable
	})
}

// ChatWithTools sends one request of a tool conversation. Each request picks
// its candidate anew: the messages carry the whole conversation.
func (p *fallbackProvider) ChatWithTools(ctx context.Context, req ToolChatRequest) (ToolChatResponse, error) {
	var out ToolChatResponse
	response, err := p.run(ctx, func(ctx context.Context, client AIProvider) (AIResponse, error) {
		caller, ok := client.(ToolCaller)
		if !ok {
			return AIResponse{}, errToolsUnavailable
		}
		var err error
		out, err = caller.ChatWithTools(ctx, req)
		return out.AIResponse, err
	})
	out.AIResponse = response
	return out, err
}

type schemaFallbackProvider struct{ *fallbackProvider }

func (p *schemaFallbackProvider) AnalyzeJSONSchema(ctx context.Context, system, input string, schema map[string]interface{}) (AIResponse, error) {
	return p.run(ctx, func(ctx context.Context, client AIProvider) (AIResponse, error) {
		if typed, ok := client.(JSONSchemaProvider); ok {
			return typed.AnalyzeJSONSchema(ctx, system, input, schema)
		}
		// Keep the requested shape in the prompt for providers that do not
		// enforce a schema at the transport layer. The caller validates it.
		encoded, err := json.Marshal(schema)
		if err != nil {
			return AIResponse{}, err
		}
		return analyzeTaskJSON(ctx, client, system+"\nReturn JSON matching this schema: "+string(encoded), input)
	})
}

type fallbackAvailableKey struct{}

var (
	errVisionUnavailable = errors.New("configured AI provider does not support images")
	errToolsUnavailable  = errors.New("configured AI provider does not support tool calls")
)

func (p *fallbackProvider) run(ctx context.Context, call func(context.Context, AIProvider) (AIResponse, error)) (AIResponse, error) {
	var failures []error
	for i, candidate := range p.candidates {
		if err := ctx.Err(); err != nil {
			return AIResponse{}, err
		}
		remaining := len(p.candidates) - i
		attemptCtx := ctx
		cancel := func() {}
		if remaining > 1 {
			attemptCtx = context.WithValue(ctx, fallbackAvailableKey{}, true)
			if deadline, ok := ctx.Deadline(); ok {
				// Reserve time for the remaining candidates inside the task's deadline.
				attemptCtx, cancel = context.WithTimeout(attemptCtx, time.Until(deadline)/time.Duration(remaining))
			}
		}
		response, err := call(attemptCtx, candidate.Client)
		cancel()
		if err == nil {
			if response.Provider == "" {
				response.Provider = candidate.Provider
			}
			if response.Model == "" {
				response.Model = candidate.Model
			}
			return response, nil
		}
		failures = append(failures, fmt.Errorf("%s/%s: %w", candidate.Provider, candidate.Model, err))
		if !canFailOver(err) {
			break
		}
	}
	return AIResponse{}, errors.Join(failures...)
}

type providerHTTPError struct {
	status int
	body   string
}

func (e *providerHTTPError) Error() string {
	return fmt.Sprintf("openai api error %d: %s", e.status, e.body)
}

// HTTPStatus is the HTTP status of an upstream failure (a model provider,
// or any error with an HTTPStatus method, such as Langflow's) in err's
// chain, or 0. Its body is not part of the answer.
func HTTPStatus(err error) int {
	return providerHTTPStatus(err)
}

// httpStatusError is an error that knows the HTTP status it came with.
type httpStatusError interface {
	error
	HTTPStatus() int
}

func providerHTTPStatus(err error) int {
	var compatible *providerHTTPError
	if errors.As(err, &compatible) {
		return compatible.status
	}
	var withStatus httpStatusError
	if errors.As(err, &withStatus) {
		return withStatus.HTTPStatus()
	}
	var claude *anthropic.Error
	if errors.As(err, &claude) {
		return claude.StatusCode
	}
	var gemini genai.APIError
	if errors.As(err, &gemini) {
		return gemini.Code
	}
	return 0
}

func canFailOver(err error) bool {
	switch status := providerHTTPStatus(err); status {
	case http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden, http.StatusNotFound,
		http.StatusRequestTimeout, http.StatusTooManyRequests:
		return true
	case 0:
		var networkErr net.Error
		return errors.As(err, &networkErr) || errors.Is(err, io.EOF) ||
			errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, errVisionUnavailable) || errors.Is(err, errToolsUnavailable) || errors.Is(err, errVideoUnavailable)
	default:
		return status >= 500 && status <= 599
	}
}
