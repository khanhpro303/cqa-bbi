package ai

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/plainerr"
)

const (
	maxRetries     = 3
	initialBackoff = 5 * time.Second
	// minRetryTime is the least a repeated call needs to be worth the wait.
	minRetryTime = 2 * time.Second
)

// retryableError checks if an error should be retried (rate limit, server
// error, network). A refused key, an account without credit or an unknown
// model stays until a person changes a setting, so it is never retried.
func retryableError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	status := providerHTTPStatus(err)
	if plainerr.Lasting(msg, status) {
		return false
	}
	if status != 0 {
		return status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= 500
	}
	// Rate limit
	if strings.Contains(msg, "429") || strings.Contains(msg, "rate") || strings.Contains(msg, "Rate") ||
		strings.Contains(msg, "RESOURCE_EXHAUSTED") || strings.Contains(msg, "quota") {
		return true
	}
	// Server errors
	if strings.Contains(msg, "500") || strings.Contains(msg, "502") ||
		strings.Contains(msg, "503") || strings.Contains(msg, "529") {
		return true
	}
	// Network errors
	if strings.Contains(msg, "timeout") || strings.Contains(msg, "connection") ||
		strings.Contains(msg, "EOF") || strings.Contains(msg, "reset") {
		return true
	}
	return false
}

// callWatch lets the app hear how each call of a client ended.
type callWatch struct{ watch func(error) }

func (w *callWatch) setWatch(watch func(error)) { w.watch = watch }

// ended reports a finished call, unless its caller gave up on it.
func (w callWatch) ended(ctx context.Context, err error) {
	if w.watch == nil || errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		return
	}
	w.watch(err)
}

// Watch has client report how each of its calls ended, after its retries: nil
// for an answer, else the error. Calls their caller gave up are left out. A
// client made by NewProvider can be watched; any other is left as it is.
func Watch(client AIProvider, watch func(error)) {
	if watched, ok := client.(interface{ setWatch(func(error)) }); ok {
		watched.setWatch(watch)
	}
}

// withRetry wraps an AI call with exponential backoff retry for transient
// errors. It always returns the provider's own last error: a wait that does
// not fit into the caller's deadline is not started, as it could only turn
// that error into "deadline exceeded".
func (w callWatch) withRetry(ctx context.Context, provider string, fn func() (AIResponse, error)) (AIResponse, error) {
	resp, err := retry(ctx, provider, fn)
	w.ended(ctx, err)
	return resp, err
}

func retry(ctx context.Context, provider string, fn func() (AIResponse, error)) (AIResponse, error) {
	var lastErr error
	backoff := initialBackoff

	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < backoff+minRetryTime {
				return AIResponse{}, fmt.Errorf("%s failed, no time left to try again: %w", provider, lastErr)
			}
			log.Printf("[%s] retry attempt %d/%d after error: %v (backoff: %v)", provider, attempt, maxRetries, lastErr, backoff)
			select {
			case <-ctx.Done():
				return AIResponse{}, fmt.Errorf("%s retry cancelled: %w (last error: %w)", provider, ctx.Err(), lastErr)
			case <-time.After(backoff):
			}
			backoff *= 3 // exponential: 5s → 15s → 45s
		}

		resp, err := fn()
		if err == nil {
			return resp, nil
		}
		lastErr = err

		if (ctx.Value(fallbackAvailableKey{}) == true && canFailOver(err)) || !retryableError(err) {
			return AIResponse{}, err
		}
	}

	return AIResponse{}, fmt.Errorf("%s failed after %d retries: %w", provider, maxRetries, lastErr)
}

// NewHTTPClientWithTimeout creates an HTTP client with explicit timeout per go-safety rules.
func NewHTTPClientWithTimeout() *http.Client {
	return &http.Client{Timeout: 2 * time.Minute}
}
