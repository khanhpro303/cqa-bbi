package ai

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Descriptions of photos stay short; a page may be copied out in full, and one
// that was cut says so.
func TestClaudeImageAnswerLimit(t *testing.T) {
	var limit int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			MaxTokens int `json:"max_tokens"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		limit = body.MaxTokens
		stop := "end_turn"
		if limit > imageAnswerTokens {
			stop = "max_tokens"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"type": "message", "role": "assistant", "model": "claude-x", "stop_reason": stop,
			"content": []any{map[string]any{"type": "text", "text": "chép"}}, "usage": map[string]any{"input_tokens": 1, "output_tokens": 1}})
	}))
	defer server.Close()
	client, err := NewProvider("claude", "key", "claude-x", server.URL, 8000)
	if err != nil {
		t.Fatal(err)
	}
	images := []ImageInput{{MediaType: "image/jpeg", Data: []byte{0xFF, 0xD8}}}
	for _, long := range []bool{false, true} {
		ctx, want := t.Context(), imageAnswerTokens
		if long {
			ctx, want = WithLongImageAnswer(ctx), 8000
		}
		resp, err := client.(VisionProvider).AnalyzeImages(ctx, "system", "text", images)
		if err != nil || limit != want || resp.Truncated != long {
			t.Errorf("long %v: limit %d, truncated %v, %v", long, limit, resp.Truncated, err)
		}
	}
}
