package ai

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// startTimes records when models were asked, from any goroutine.
type startTimes struct {
	sync.Mutex
	at []time.Duration
}

func (s *startTimes) count() int {
	s.Lock()
	defer s.Unlock()
	return len(s.at)
}

// answersAfter is a model that needs d, or gives up when its time ends.
func answersAfter(d time.Duration, text string, starts *startTimes, began time.Time) AIProvider {
	return fallbackTestClient{call: func(ctx context.Context) (AIResponse, error) {
		starts.Lock()
		starts.at = append(starts.at, time.Since(began))
		starts.Unlock()
		select {
		case <-time.After(d):
			return AIResponse{Content: text}, nil
		case <-ctx.Done():
			return AIResponse{}, ctx.Err()
		}
	}}
}

func threeModels(a, b, c AIProvider) AIProvider {
	return NewFallbackProvider([]ProviderCandidate{
		{Client: a, Provider: "9router", Model: "one", Task: "zalo_internal_work"},
		{Client: b, Provider: "gemini", Model: "two", Task: "zalo_internal_work"},
		{Client: c, Provider: "claude", Model: "three", Task: "zalo_internal_work"},
	})
}

func captureLog(t *testing.T) *bytes.Buffer {
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &logs
}

// The alert of 28/12/2026: 10 seconds, three models that each need more than
// a third of it.
func TestOverlappingFallbackLetsSlowModelsAnswer(t *testing.T) {
	for _, tc := range []struct {
		name          string
		need          [3]time.Duration
		wantModel     string
		wantTook      time.Duration
		wantStarts    int
		wantLogPieces []string
	}{
		{name: "the first model wins", need: [3]time.Duration{5 * time.Second, 5 * time.Second, 5 * time.Second},
			wantModel: "one", wantTook: 5 * time.Second, wantStarts: 2,
			wantLogPieces: []string{"task=zalo_internal_work provider=9router model=one try=1/3 took=5000ms limit=10000ms result=ok", "try=2/3 took=1666ms limit=6666ms result=cancelled"}},
		{name: "a backup wins", need: [3]time.Duration{time.Minute, 4 * time.Second, time.Minute},
			wantModel: "two", wantTook: 7333 * time.Millisecond, wantStarts: 3},
		{name: "a fast first model is alone", need: [3]time.Duration{2 * time.Second, time.Second, time.Second},
			wantModel: "one", wantTook: 2 * time.Second, wantStarts: 1},
		{name: "nobody answers: the deadline is unchanged", need: [3]time.Duration{time.Minute, time.Minute, time.Minute},
			wantTook: 10 * time.Second, wantStarts: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs := captureLog(t)
			synctest.Test(t, func(t *testing.T) {
				began, starts := time.Now(), startTimes{}
				client := threeModels(answersAfter(tc.need[0], "1", &starts, began),
					answersAfter(tc.need[1], "2", &starts, began), answersAfter(tc.need[2], "3", &starts, began))
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				resp, err := client.AnalyzeChat(ctx, "", "")
				took := time.Since(began).Truncate(time.Millisecond)
				synctest.Wait() // the losers have stopped and logged
				if resp.Model != tc.wantModel || (err == nil) != (tc.wantModel != "") || took != tc.wantTook || starts.count() != tc.wantStarts {
					t.Fatalf("model %q after %v, %d started, error %v", resp.Model, took, starts.count(), err)
				}
				if err != nil && (!errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) ||
					!strings.HasPrefix(err.Error(), "9router/one: ") || !strings.Contains(err.Error(), "claude/three: ")) {
					t.Fatalf("alert text changed: %v", err)
				}
			})
			for _, piece := range tc.wantLogPieces {
				if !strings.Contains(logs.String(), piece) {
					t.Fatalf("log is missing %q:\n%s", piece, logs)
				}
			}
		})
	}
}

func TestOverlappingFallbackFailures(t *testing.T) {
	refuse := func(code int, after time.Duration) AIProvider {
		return fallbackTestClient{call: func(ctx context.Context) (AIResponse, error) {
			time.Sleep(after)
			return failWithStatus(code)(ctx)
		}}
	}
	panics := fallbackTestClient{call: func(context.Context) (AIResponse, error) { panic("broken client") }}
	for _, tc := range []struct {
		name       string
		first      AIProvider
		wantModel  string
		wantTook   time.Duration
		wantStarts int
	}{
		{name: "a refused model hands over at once", first: refuse(http.StatusTooManyRequests, time.Second),
			wantModel: "two", wantTook: 5 * time.Second, wantStarts: 1},
		{name: "a bad request stops the chain", first: refuse(http.StatusBadRequest, time.Second),
			wantTook: time.Second},
		{name: "a late bad request leaves the backups alone", first: refuse(http.StatusBadRequest, 4*time.Second),
			wantModel: "two", wantTook: 7333 * time.Millisecond, wantStarts: 2},
		{name: "a panic is an error, not a crash", first: panics},
	} {
		t.Run(tc.name, func(t *testing.T) {
			captureLog(t)
			synctest.Test(t, func(t *testing.T) {
				began, starts := time.Now(), startTimes{}
				client := threeModels(tc.first, answersAfter(4*time.Second, "2", &starts, began), answersAfter(time.Minute, "3", &starts, began))
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				resp, err := client.AnalyzeChat(ctx, "", "")
				took := time.Since(began).Truncate(time.Millisecond)
				synctest.Wait()
				if resp.Model != tc.wantModel || (err == nil) != (tc.wantModel != "") || took != tc.wantTook || starts.count() != tc.wantStarts {
					t.Fatalf("model %q after %v, %d backups started, error %v", resp.Model, took, starts.count(), err)
				}
			})
		})
	}
}

func TestOverlappingFallbackStopsWithItsCaller(t *testing.T) {
	captureLog(t)
	synctest.Test(t, func(t *testing.T) {
		began, starts := time.Now(), startTimes{}
		client := threeModels(answersAfter(time.Minute, "1", &starts, began), answersAfter(time.Minute, "2", &starts, began), answersAfter(time.Minute, "3", &starts, began))
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		time.AfterFunc(2*time.Second, cancel)
		_, err := client.AnalyzeChat(ctx, "", "")
		if !errors.Is(err, context.Canceled) || time.Since(began) != 2*time.Second || starts.count() != 1 {
			t.Fatalf("after %v, %d started, error %v", time.Since(began), starts.count(), err)
		}
	})
}

// A model that breaks after its share must not cost the later ones their turn.
func TestOverlappingFallbackLateErrorKeepsTheLastModel(t *testing.T) {
	captureLog(t)
	synctest.Test(t, func(t *testing.T) {
		began, starts := time.Now(), startTimes{}
		late := fallbackTestClient{call: func(context.Context) (AIResponse, error) {
			time.Sleep(4 * time.Second)
			return AIResponse{}, errors.New("model returned empty content")
		}}
		client := threeModels(late, answersAfter(time.Minute, "2", &starts, began), answersAfter(time.Second, "3", &starts, began))
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		resp, err := client.AnalyzeChat(ctx, "", "")
		if err != nil || resp.Model != "three" || time.Since(began) > 8*time.Second {
			t.Fatalf("model %q after %v, error %v", resp.Model, time.Since(began), err)
		}
	})
}

// A long deadline leaves each model enough time, so they do not overlap.
func TestFallbackLongDeadlineAsksOneModelAtATime(t *testing.T) {
	captureLog(t)
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		open, most := 0, 0
		slow := fallbackTestClient{call: func(ctx context.Context) (AIResponse, error) {
			mu.Lock()
			open++
			most = max(most, open)
			mu.Unlock()
			<-ctx.Done()
			mu.Lock()
			open--
			mu.Unlock()
			return AIResponse{}, ctx.Err()
		}}
		ctx, cancel := context.WithTimeout(t.Context(), 3*minModelShare+time.Second)
		defer cancel()
		if _, err := threeModels(slow, slow, slow).AnalyzeChat(ctx, "", ""); err == nil || most != 1 {
			t.Fatalf("%d models at once, error %v", most, err)
		}
	})
}

type slowToolClient struct {
	fallbackTestClient
	need time.Duration
	tool string
}

func (c slowToolClient) ChatWithTools(ctx context.Context, _ ToolChatRequest) (ToolChatResponse, error) {
	select {
	case <-time.After(c.need):
		return ToolChatResponse{ToolCalls: []ToolCall{{Name: c.tool}}}, nil
	case <-ctx.Done():
		return ToolChatResponse{}, ctx.Err()
	}
}

func TestOverlappingFallbackReturnsTheWinnersToolCalls(t *testing.T) {
	captureLog(t)
	synctest.Test(t, func(t *testing.T) {
		client := threeModels(slowToolClient{need: 5 * time.Second, tool: "first"},
			slowToolClient{need: 5 * time.Second, tool: "second"}, slowToolClient{need: 5 * time.Second, tool: "third"})
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		resp, err := client.(ToolCaller).ChatWithTools(ctx, ToolChatRequest{})
		if err != nil || resp.Model != "one" || len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "first" {
			t.Fatalf("response = %+v, error = %v", resp, err)
		}
	})
}

// A gateway that sends headers and then stalls has timed out, so the backup is
// asked, also where models take turns.
func TestFallbackWhenTheGatewayStallsMidAnswer(t *testing.T) {
	logs := captureLog(t)
	stalled := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer stalled.Close()
	gateway, err := newNineRouterProvider("key", "one", stalled.URL+"/v1")
	if err != nil {
		t.Fatal(err)
	}
	chain := &fallbackProvider{candidates: []ProviderCandidate{
		{Client: gateway, Provider: "9router", Model: "one"},
		{Client: fallbackTestClient{call: func(context.Context) (AIResponse, error) { return AIResponse{Content: "ok"}, nil }}, Provider: "gemini", Model: "two"},
	}}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_, resp, err := chain.runInOrder(ctx, func(ctx context.Context, index int) (AIResponse, error) {
		return chain.candidates[index].Client.AnalyzeChat(ctx, "", "")
	})
	if err != nil || resp.Model != "two" || !strings.Contains(logs.String(), "result=timeout") {
		t.Fatalf("response = %+v, error = %v, log:\n%s", resp, err, logs)
	}
}

type clipReader struct{ fallbackTestClient }

func (clipReader) AnalyzeVideo(_ context.Context, _, _ string, video VideoInput) (AIResponse, error) {
	// Read slowly, a byte at a time, so that readers sharing a position clash.
	var text []byte
	for one := make([]byte, 1); ; time.Sleep(time.Second) {
		n, err := video.Content.Read(one)
		text = append(text, one[:n]...)
		if err != nil {
			return AIResponse{Content: string(text)}, nil
		}
	}
}

func TestOverlappingModelsReadTheirOwnClip(t *testing.T) {
	captureLog(t)
	for name, content := range map[string]io.ReadSeeker{
		"file": strings.NewReader("clip!"), "stream": struct{ io.ReadSeeker }{strings.NewReader("clip!")},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 9*time.Second)
				defer cancel()
				resp, err := threeModels(clipReader{}, clipReader{}, clipReader{}).(VideoProvider).AnalyzeVideo(ctx, "", "", VideoInput{Content: content, Size: 5})
				time.Sleep(10 * time.Second) // the losers finish reading
				if err != nil || resp.Content != "clip!" || resp.Model != "one" {
					t.Fatalf("response = %+v, error = %v", resp, err)
				}
			})
		})
	}
}
