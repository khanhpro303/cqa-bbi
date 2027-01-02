package ai

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// An error a person has to fix is returned at once, and a wait that does not
// fit into the caller's deadline is not started: both keep the real reason.
func TestRetryKeepsTheProvidersOwnError(t *testing.T) {
	for name, tc := range map[string]struct {
		status   int
		body     string
		deadline time.Duration
	}{
		"account not active": {429, `{"error":{"message":"Your account is not active, please check your billing details on our website.","type":"billing_not_active","code":"billing_not_active"}}`, time.Minute},
		"no credit":          {402, `{"error":{"message":"Insufficient credits"}}`, time.Minute},
		"refused key":        {401, `{"error":{"code":"invalid_api_key"}}`, time.Minute},
		"bad request":        {400, `{"error":{"message":"cannot generate: rate, timeout, 500"}}`, time.Minute},
		"busy, no time left": {429, `{"error":{"code":"rate_limit_exceeded","message":"see your billing page"}}`, 4 * time.Second},
		"down, no time left": {503, `overloaded`, 4 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls++
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			client := NewOpenAIProvider("k", "gpt-5.4", server.URL)
			var heard []error
			Watch(client, func(err error) { heard = append(heard, err) })
			ctx, cancel := context.WithTimeout(context.Background(), tc.deadline)
			defer cancel()
			began := time.Now()
			_, err := client.ChatWithTools(ctx, ToolChatRequest{Messages: []ToolChatMessage{{Role: "user", Text: "x"}}})
			if HTTPStatus(err) != tc.status || errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "deadline") {
				t.Fatalf("lost the provider's error: %v", err)
			}
			if calls != 1 || time.Since(began) > 2*time.Second {
				t.Fatalf("%d calls in %s", calls, time.Since(began))
			}
			if len(heard) != 1 || HTTPStatus(heard[0]) != tc.status {
				t.Fatalf("the watcher heard %v", heard)
			}
		})
	}
}

func TestRetryCancelledDuringTheWaitKeepsBothReasons(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) }))
	defer server.Close()
	client := NewOpenRouterProvider("k", "m", server.URL)
	Watch(client, func(err error) { t.Errorf("a call its caller gave up was reported: %v", err) })
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	_, err := client.AnalyzeChat(ctx, "s", "u")
	if !errors.Is(err, context.Canceled) || HTTPStatus(err) != 503 {
		t.Fatalf("err = %v", err)
	}
}

func TestWatchHearsAnswersAndEmbeddings(t *testing.T) {
	status := 200
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		if strings.HasSuffix(r.URL.Path, "/embeddings") {
			_, _ = w.Write([]byte(`{"data":[{"embedding":[1]}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{}"}}]}`))
	}))
	defer server.Close()
	var heard []int
	watch := func(err error) {
		if err == nil {
			heard = append(heard, 0)
			return
		}
		heard = append(heard, HTTPStatus(err))
	}
	chat, err := NewProvider("9router", "k", "m", server.URL+"/v1", 0)
	if err != nil {
		t.Fatal(err)
	}
	Watch(chat, watch)
	if _, err := chat.AnalyzeChat(context.Background(), "s", "u"); err != nil {
		t.Fatal(err)
	}
	embed := NewEmbeddingsClient("k", "", server.URL)
	embed.Watch(watch)
	_, _ = embed.Embed(context.Background(), "x")
	status = 429
	_, _ = embed.Embed(context.Background(), "x")
	if len(heard) != 3 || heard[0] != 0 || heard[1] != 0 || heard[2] != 429 {
		t.Fatalf("heard %v", heard)
	}
}
