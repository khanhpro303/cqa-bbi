package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"google.golang.org/genai"

	"github.com/vietbui/chat-quality-agent/plainerr"
)

// ProviderCandidate binds a provider to the model selected for the task.
type ProviderCandidate struct {
	Client   AIProvider
	Provider string
	Model    string
	Task     string // names the task in the timing log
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
// its candidate anew: the messages carry the whole conversation. The caller
// runs the tools of the one answer returned, so overlapping models act once.
func (p *fallbackProvider) ChatWithTools(ctx context.Context, req ToolChatRequest) (ToolChatResponse, error) {
	answers := make([]ToolChatResponse, len(p.candidates))
	winner, response, err := p.choose(ctx, func(ctx context.Context, index int) (AIResponse, error) {
		caller, ok := p.candidates[index].Client.(ToolCaller)
		if !ok {
			return AIResponse{}, errToolsUnavailable
		}
		var err error
		answers[index], err = caller.ChatWithTools(ctx, req)
		return answers[index].AIResponse, err
	})
	if err != nil {
		return ToolChatResponse{}, err
	}
	out := answers[winner]
	out.AIResponse = response
	return out, nil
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

// minModelShare is the time a model needs to answer without being rushed.
// Where a task's deadline gives each candidate less, they overlap instead of
// being cut off one after another.
const minModelShare = 20 * time.Second

var (
	errVisionUnavailable = errors.New("configured AI provider does not support images")
	errToolsUnavailable  = errors.New("configured AI provider does not support tool calls")
)

func (p *fallbackProvider) run(ctx context.Context, call func(context.Context, AIProvider) (AIResponse, error)) (AIResponse, error) {
	_, response, err := p.choose(ctx, func(ctx context.Context, index int) (AIResponse, error) {
		return call(ctx, p.candidates[index].Client)
	})
	return response, err
}

// chainCall asks the candidate at index.
type chainCall func(ctx context.Context, index int) (AIResponse, error)

// choose asks the candidates in priority order within the task's deadline and
// returns the one that answered. Every call of a chain comes through here, so
// a task with a short deadline is covered without doing anything itself.
func (p *fallbackProvider) choose(ctx context.Context, call chainCall) (int, AIResponse, error) {
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline)/time.Duration(len(p.candidates)) < minModelShare {
		return p.runOverlapping(ctx, deadline, call)
	}
	return p.runInOrder(ctx, call)
}

func (p *fallbackProvider) runInOrder(ctx context.Context, call chainCall) (int, AIResponse, error) {
	var failures []error
	for i := range p.candidates {
		if err := ctx.Err(); err != nil {
			return 0, AIResponse{}, err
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
		response, err := p.attempt(attemptCtx, i, call)
		cancel()
		if err == nil {
			return i, response, nil
		}
		failures = append(failures, err)
		if !canFailOver(err) {
			break
		}
	}
	return 0, AIResponse{}, errors.Join(failures...)
}

// runOverlapping starts candidates when runInOrder would, but one whose share
// has ended keeps running until any of them answers or the deadline passes.
func (p *fallbackProvider) runOverlapping(ctx context.Context, deadline time.Time, call chainCall) (int, AIResponse, error) {
	if err := ctx.Err(); err != nil {
		return 0, AIResponse{}, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel() // stops the candidates that lost

	type result struct {
		index    int
		response AIResponse
		err      error
	}
	results := make(chan result, len(p.candidates))
	failures := make([]error, len(p.candidates))
	started, running := 0, 0
	var shareEnded <-chan time.Time
	start := func() {
		index := started
		started++
		running++
		attemptCtx := ctx
		shareEnded = nil
		if remaining := len(p.candidates) - index; remaining > 1 {
			attemptCtx = context.WithValue(ctx, fallbackAvailableKey{}, true)
			shareEnded = time.After(time.Until(deadline) / time.Duration(remaining))
		}
		go func() {
			done := result{index: index}
			defer func() {
				// Off the caller's goroutine nothing else would catch a panic.
				if r := recover(); r != nil {
					log.Printf("[ai-attempt] panic: %v\n%s", r, debug.Stack())
					done.err = fmt.Errorf("%s/%s: panic in provider call", p.candidates[index].Provider, p.candidates[index].Model)
				}
				results <- done
			}()
			done.response, done.err = p.attempt(attemptCtx, index, call)
		}()
	}

	start()
	for running > 0 {
		select {
		case <-shareEnded:
			start()
		case done := <-results:
			running--
			if done.err == nil {
				return done.index, done.response, nil
			}
			failures[done.index] = done.err
			if done.index != started-1 || shareEnded == nil {
				continue // its successor has started already, or there is none
			}
			if canFailOver(done.err) && ctx.Err() == nil {
				start()
			} else {
				shareEnded = nil // start no more; the ones running may still answer
			}
		}
	}
	return 0, AIResponse{}, errors.Join(failures...)
}

// attempt calls one candidate, names it in the response or the error, and logs
// how long it took. The log holds no prompt, answer or error text.
func (p *fallbackProvider) attempt(ctx context.Context, index int, call chainCall) (AIResponse, error) {
	candidate := p.candidates[index]
	limit := "none"
	if deadline, ok := ctx.Deadline(); ok {
		limit = fmt.Sprintf("%dms", time.Until(deadline).Milliseconds())
	}
	began := time.Now()
	response, err := call(ctx, index)
	log.Printf("[ai-attempt] task=%s provider=%s model=%s try=%d/%d took=%dms limit=%s result=%s",
		candidate.Task, candidate.Provider, candidate.Model, index+1, len(p.candidates),
		time.Since(began).Milliseconds(), limit, attemptResult(err))
	if err != nil {
		return AIResponse{}, fmt.Errorf("%s/%s: %w", candidate.Provider, candidate.Model, err)
	}
	if response.Provider == "" {
		response.Provider = candidate.Provider
	}
	if response.Model == "" {
		response.Model = candidate.Model
	}
	return response, nil
}

func attemptResult(err error) string {
	var networkErr net.Error
	switch status := providerHTTPStatus(err); {
	case err == nil:
		return "ok"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case status != 0:
		return fmt.Sprintf("http_%d", status)
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &networkErr) && networkErr.Timeout():
		return "timeout"
	default:
		return "error"
	}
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
		// Claude and Gemini answer 400 for an empty account and a wrong key.
		return status >= 500 && status <= 599 || plainerr.Lasting(err.Error(), status)
	}
}
