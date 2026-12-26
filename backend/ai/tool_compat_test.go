package ai

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

const toolConflict = `{"error":{"message":"On this model, function tools conflict with the default 'reasoning_effort' in Chat Completions. To disable reasoning in Chat, set 'reasoning_effort' to 'none'. For reasoning across tool turns, check whether /v1/responses supports your model and settings.","type":"invalid_request_error","param":"reasoning_effort","code":null}}`

func TestToolConflictPreservesToolCall(t *testing.T) {
	rec := &recorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rec.add(r)["reasoning_effort"] != "none" {
			http.Error(w, toolConflict, http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"choices":[{"message":{"tool_calls":[{"id":"q1","type":"function","function":{"name":"cqa_search_violations","arguments":"{}"}}]}}]}`)
	}))
	defer srv.Close()
	p := NewOpenAIProvider("k", "another-model", srv.URL)
	resp, err := p.ChatWithTools(t.Context(), ToolChatRequest{
		Messages: []ToolChatMessage{{Role: RoleUser, Text: "Tuần này cuộc chat nào bị đánh giá chưa đạt?"}},
		Tools:    []ToolSpec{{Name: "cqa_search_violations"}},
	})
	if err != nil || len(rec.bodies) != 2 || len(resp.ToolCalls) != 1 || resp.ToolCalls[0].ID != "q1" ||
		resp.ToolCalls[0].Name != "cqa_search_violations" {
		t.Fatalf("requests=%d calls=%v err=%v", len(rec.bodies), resp.ToolCalls, err)
	}
	delete(rec.bodies[1], "reasoning_effort")
	if !reflect.DeepEqual(rec.bodies[0], rec.bodies[1]) {
		t.Fatal("the retry modified other request fields")
	}
}

func TestToolCompatibilityAcrossProviders(t *testing.T) {
	for _, name := range []string{"openai", "9router", "openrouter"} {
		for _, first := range []string{"temperature", "reasoning_effort"} {
			t.Run(name+"/"+first, func(t *testing.T) {
				rec := &recorder{}
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					body := rec.add(r)
					_, temp := body["temperature"]
					reasoning := body["reasoning_effort"] != "none"
					switch {
					case temp && (first == "temperature" || !reasoning):
						http.Error(w, "Unsupported value for temperature", 400)
					case reasoning:
						http.Error(w, toolConflict, 400)
					default:
						fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}]}`)
					}
				}))
				defer srv.Close()
				p, err := NewProvider(name, "k", "future-model", srv.URL+"/v1", 100)
				if err != nil {
					t.Fatal(err)
				}
				temp := 0.3
				req := ToolChatRequest{System: "guide", Tools: testTools, Temperature: &temp, MaxOutputTokens: 110,
					ToolChoice: ToolChoiceNone, Messages: []ToolChatMessage{
						{Role: RoleUser, Text: "question"},
						{Role: RoleAssistant, ToolCalls: []ToolCall{{ID: "id1", Name: "lookup_debt"}}},
						{Role: RoleTool, ToolCallID: "id1", Text: "result"},
					},
				}
				resp, err := p.(ToolCaller).ChatWithTools(t.Context(), req)
				if err != nil || resp.Content != "ok" {
					t.Fatalf("response=%+v error=%v", resp, err)
				}
				if len(rec.bodies) != 3 || rec.bodies[0]["reasoning_effort"] != nil || rec.bodies[0]["temperature"] != 0.3 {
					t.Fatalf("unexpected requests: %v", rec.bodies)
				}
				for _, b := range rec.bodies[1:] {
					for _, k := range []string{"tools", "messages", "model", "tool_choice", "max_tokens", "max_completion_tokens"} {
						if !reflect.DeepEqual(b[k], rec.bodies[0][k]) {
							t.Fatalf("changed %s on retry", k)
						}
					}
				}
			})
		}
	}
}

func TestToolCompatibilityOnlyRetriesKnownConflicts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		tools  []ToolSpec
		calls  int
	}{
		{"repeated", 400, toolConflict, testTools, 2},
		{"unprocessable", 422, toolConflict, testTools, 1},
		{"missing_param", 400, strings.Replace(toolConflict, `"param":"reasoning_effort",`, "", 1), testTools, 1},
		{"wrong_param", 400, strings.Replace(toolConflict, `"param":"reasoning_effort"`, `"param":"tools"`, 1), testTools, 1},
		{"negated", 400, `{"error":{"param":"reasoning_effort","message":"Do not set reasoning_effort to none with function tools."}}`, testTools, 1},
		{"negated_advice", 400, strings.Replace(toolConflict, "set 'reasoning_effort'", "do not set 'reasoning_effort'", 1), testTools, 1},
		{"unrelated_advice", 400, strings.Replace(toolConflict, "function tools conflict with", "function tools work with", 1), testTools, 1},
		{"plain", 400, toolConflict, nil, 1},
		{"access", 403, toolConflict, testTools, 1},
		{"unknown", 400, `{"error":{"param":"reasoning_effort","message":"reasoning_effort must be high"}}`, testTools, 1},
		{"opposite", 400, `{"error":{"param":"reasoning_effort","message":"reasoning_effort 'none' is not supported with tools"}}`, testTools, 1},
		{"schema", 400, `{"error":{"param":"tools[0].parameters","message":"set reasoning_effort to none for tools"}}`, testTools, 1},
		{"missing", 404, `{"error":{"code":"model_not_found"}}`, testTools, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &recorder{}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				rec.add(r)
				http.Error(w, tc.body, tc.status)
			}))
			defer srv.Close()
			p := NewOpenAIProvider("k", "future-model", srv.URL)
			_, err := p.ChatWithTools(t.Context(), ToolChatRequest{Tools: tc.tools})
			if HTTPStatus(err) != tc.status {
				t.Fatalf("lost error: %v", err)
			}
			if len(rec.bodies) != tc.calls || rec.bodies[0]["reasoning_effort"] != nil {
				t.Fatalf("requests: %v", rec.bodies)
			}
		})
	}
}
