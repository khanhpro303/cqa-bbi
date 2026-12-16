package browseragent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/browseragent/playwright"
)

type modelFunc func(context.Context, ModelRequest) (ModelResult, error)

func (f modelFunc) Complete(ctx context.Context, req ModelRequest) (ModelResult, error) {
	return f(ctx, req)
}

func TestPlannerValidatesSteps(t *testing.T) {
	step := Step{"inspect", []string{"open the report"}, Postcondition{Kind: "url_contains", Value: "/report"}}
	validJSON, _ := json.Marshal(Plan{[]Step{step, step, step}})
	for response, want := range map[string]bool{string(validJSON): true, `{"steps":[]}`: false, string(validJSON) + " {}": false} {
		f := modelFunc(func(_ context.Context, request ModelRequest) (ModelResult, error) {
			if request.Phase != "planner" || len(request.Tools) > 0 {
				t.Fatalf("unexpected request %+v", request)
			}
			return ModelResult{Text: response}, nil
		})
		_, err := (Planner{f}).Plan(t.Context(), "open report", "")
		if (err == nil) != want {
			t.Fatalf("%q error=%v", response, err)
		}
	}
}

func TestExecutorCountsAndBoundsBrowserCalls(t *testing.T) {
	const fixture = "### Page\n- Page URL: https://example.org/report\n### Snapshot\n- heading: Report"
	count := 0
	model := modelFunc(func(_ context.Context, req ModelRequest) (ModelResult, error) {
		var input map[string]json.RawMessage
		if json.Unmarshal([]byte(req.Input), &input) != nil || len(input) != 4 || input["snapshot"] == nil {
			t.Fatalf("unbounded executor input: %s", req.Input)
		}
		return ModelResult{Text: `{"tool":"browser_snapshot","arguments":{}}`}, nil
	})
	result, err := (Executor{model}).Run(t.Context(), StepInput{
		Tools: []ai.ToolSpec{{Name: "browser_snapshot"}}, MaxCalls: 999,
		Call: func(context.Context, Snapshot, string, json.RawMessage) (playwright.Result, error) {
			count++
			return playwright.Result{Text: fixture}, nil
		},
	})
	if !errors.Is(err, ErrToolLimit) || count != 15 || result.Calls != 15 || result.Snapshot.URL != "https://example.org/report" {
		t.Fatalf("result=%+v count=%d err=%v", result, count, err)
	}
}

func TestVerifierChecksCodeBeforeModel(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "report.csv"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	var calls int
	v := Verifier{ArtifactRoot: root, Model: modelFunc(func(_ context.Context, r ModelRequest) (ModelResult, error) {
		calls++
		if len(r.Tools) != 0 {
			t.Fatal("verifier must have no tools")
		}
		return ModelResult{Text: `{"pass":false,"reason":"missing evidence"}`}, nil
	})}
	for _, tc := range []struct {
		P Postcondition
		S Snapshot
		D json.RawMessage
		W bool
	}{
		{P: Postcondition{Kind: "url_contains", Value: "/report"}, S: Snapshot{URL: "https://example.org/report"}, W: true},
		{P: Postcondition{Kind: "element_text", Value: "Receipt"}, S: Snapshot{Text: "- heading: Report"}},
		{P: Postcondition{Kind: "file_exists", Path: "report.csv"}, W: true},
		{P: Postcondition{Kind: "data_schema", Schema: json.RawMessage(`{"type":"object","required":["id"],"properties":{"id":{"type":"integer"}}}`)}, D: json.RawMessage(`{"id":1}`), W: true},
	} {
		got, err := v.Verify(t.Context(), tc.P, tc.S, tc.D)
		if err != nil || got.Pass != tc.W || got.Source != "code" {
			t.Fatalf("%s: %+v, %v", tc.P.Kind, got, err)
		}
	}
	if calls > 0 {
		t.Fatal("AI overrode code results")
	}
	got, err := v.Verify(t.Context(), Postcondition{Kind: "element_text", Value: "Receipt"}, Snapshot{}, nil)
	if err != nil || calls != 1 || got.Pass || got.Source != "ai" {
		t.Fatalf("fallback: %+v calls=%d err=%v", got, calls, err)
	}
	if _, err := v.Verify(t.Context(), Postcondition{Kind: "file_exists", Path: "../report.csv"}, Snapshot{}, nil); err == nil {
		t.Fatal("relative traversal accepted")
	}
}
