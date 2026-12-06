package ai

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestVideoProvidersSendOriginalClip(t *testing.T) {
	const rawClip = "original clip bytes"
	const encoded = "b3JpZ2luYWwgY2xpcCBieXRlcw=="
	for _, variant := range []string{"gemini", "openrouter", "9router"} {
		t.Run(variant, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request json.RawMessage
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
					http.Error(w, "bad request", http.StatusBadRequest)
					return
				}
				body := string(request)
				w.Header().Set("Content-Type", "application/json")
				if variant == "gemini" {
					if !strings.Contains(body, `"inlineData":{`) || !strings.Contains(body, `"mimeType":"video/mp4"`) ||
						!strings.Contains(body, `"data":"`+encoded+`"`) || !strings.Contains(r.URL.Path, "fixture-video:generateContent") {
						t.Errorf("unexpected Gemini video payload: %s", body)
					}
					_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"Đã đọc video"}],"role":"model"}}]}`))
					return
				}
				if !strings.Contains(body, `"type":"video_url"`) || !strings.Contains(body, "data:video/mp4;base64,"+encoded) ||
					!strings.Contains(body, `"model":"fixture-video"`) || strings.Contains(body, "image_url") {
					t.Errorf("unexpected compatible video payload: %s", body)
				}
				_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"Đã đọc video"}}]}`))
			}))
			defer server.Close()

			base := server.URL
			if variant == "9router" {
				base += "/v1"
			}
			client, err := NewProvider(variant, "fixture-key", "fixture-video", base, 100)
			if err != nil {
				t.Fatal(err)
			}
			result, err := client.(VideoProvider).AnalyzeVideo(t.Context(), "Mô tả thực tế", "Lời khách", VideoInput{
				MediaType: "video/mp4", Content: strings.NewReader(rawClip), Size: int64(len(rawClip)),
			})
			if err != nil || result.Content != "Đã đọc video" || result.Provider != variant {
				t.Fatalf("response=%+v err=%v", result, err)
			}
		})
	}
}

func TestGeminiVideoUsesFileAPIForLargerOriginal(t *testing.T) {
	clip := strings.Repeat("v", geminiInlineVideoLimit+1)
	var received atomic.Int64
	var deleted atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Header.Get("X-Goog-Upload-Command") == "start":
			if r.Header.Get("X-Goog-Upload-Header-Content-Type") != "video/mp4" {
				t.Error("upload did not declare video/mp4")
			}
			w.Header().Set("X-Goog-Upload-URL", "http://"+r.Host+"/fixture-upload")
		case r.URL.Path == "/fixture-upload":
			n, err := io.Copy(io.Discard, r.Body)
			if err != nil {
				t.Error(err)
			}
			received.Add(n)
			if strings.Contains(r.Header.Get("X-Goog-Upload-Command"), "finalize") {
				w.Header().Set("X-Goog-Upload-Status", "final")
				_, _ = io.WriteString(w, `{"file":{"name":"files/fixture","state":"ACTIVE","uri":"https://example.invalid/fixture"}}`)
			} else {
				w.Header().Set("X-Goog-Upload-Status", "active")
			}
		case strings.HasSuffix(r.URL.Path, ":generateContent"):
			body, err := io.ReadAll(r.Body)
			if err != nil || !strings.Contains(string(body), `"fileUri":"https://example.invalid/fixture"`) {
				t.Error("the model did not receive the original uploaded video reference")
			}
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"parts":[{"text":"Clip đã đọc"}],"role":"model"}}]}`)
		case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/files/fixture"):
			deleted.Store(true)
			_, _ = io.WriteString(w, "{}")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	provider := NewGeminiProvider("fixture", "fixture-video", server.URL)
	result, err := provider.AnalyzeVideo(t.Context(), "Mô tả", "Lời khách", VideoInput{
		MediaType: "video/mp4", Content: strings.NewReader(clip), Size: int64(len(clip)),
	})
	if err != nil || result.Content != "Clip đã đọc" || received.Load() != int64(len(clip)) || !deleted.Load() {
		t.Fatalf("large clip response=%+v received=%d deleted=%t err=%v", result, received.Load(), deleted.Load(), err)
	}
}

func TestVideoFallbackSkipsIncompatibleProvidersAndRedactsError(t *testing.T) {
	var calls int
	reject := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		http.Error(w, "unsupported video with signed-media-secret", http.StatusBadRequest)
	}))
	defer reject.Close()
	accept := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"Video received"}}]}`))
	}))
	defer accept.Close()
	video := VideoInput{MediaType: "video/mp4", Content: strings.NewReader("clip"), Size: 4}
	rejected := NewOpenRouterProvider("fixture", "reject", reject.URL)
	if _, err := rejected.AnalyzeVideo(t.Context(), "", "", video); err == nil || strings.Contains(err.Error(), "signed-media-secret") {
		t.Fatalf("expected a redacted rejection, got %v", err)
	}
	chain := NewFallbackProvider([]ProviderCandidate{
		{Client: NewOpenAIProvider("fixture", "gpt-5.4", ""), Provider: "openai"},
		{Client: rejected, Provider: "openrouter"},
		{Client: NewOpenRouterProvider("fixture", "accept", accept.URL), Provider: "openrouter"},
	})
	got, err := chain.(VideoProvider).AnalyzeVideo(t.Context(), "", "", video)
	if err != nil || got.Content != "Video received" || calls != 3 {
		t.Fatalf("fallback response = %+v, calls = %d, err = %v", got, calls, err)
	}
}
