package browseragent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/browseragent/playwright"
)

var ErrToolLimit = errors.New("step browser tool-call limit reached")

type CallBrowser func(ctx context.Context, page Snapshot, name string, args json.RawMessage) (playwright.Result, error)

type Executor struct{ Model Model }

type StepInput struct {
	Goal     string
	Step     Step
	Progress string
	Tools    []ai.ToolSpec
	Call     CallBrowser
	MaxCalls int
	Snapshot Snapshot
}

type StepOutput struct {
	Snapshot Snapshot
	Data     json.RawMessage
	Calls    int
}

type decision struct {
	Tool      string          `json:"tool,omitempty"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
	Done      bool            `json:"done,omitempty"`
	Data      json.RawMessage `json:"data,omitempty"`
}

func (e Executor) Run(ctx context.Context, in StepInput) (StepOutput, error) {
	out := StepOutput{Snapshot: in.Snapshot}
	if e.Model == nil || in.Call == nil {
		return out, errors.New("executor needs a model and browser dispatcher")
	}
	if in.MaxCalls <= 0 {
		return out, ErrToolLimit
	}
	limit := min(in.MaxCalls, ToolCallsPerStep)
	call := func(name string, args json.RawMessage) (playwright.Result, error) {
		if out.Calls >= limit {
			return playwright.Result{}, ErrToolLimit
		}
		if err := ctx.Err(); err != nil {
			return playwright.Result{}, err
		}
		out.Calls++
		return in.Call(ctx, out.Snapshot, name, args)
	}
	refresh := func() error {
		answer, err := call("browser_snapshot", json.RawMessage(`{}`))
		if err != nil {
			return err
		}
		if answer.IsError {
			return errors.New("browser snapshot unavailable")
		}
		out.Snapshot = ReadSnapshot(answer.Text)
		return nil
	}
	if out.Snapshot.Text == "" {
		if err := refresh(); err != nil {
			return out, err
		}
	}
	allowed := make(map[string]bool, len(in.Tools))
	for _, tool := range in.Tools {
		allowed[tool.Name] = true
	}
	progress := clip(in.Progress, 2000)
	for round := 0; round <= limit; round++ {
		payload := struct {
			Goal     string   `json:"goal"`
			Step     Step     `json:"step"`
			Progress string   `json:"progress"`
			Snapshot Snapshot `json:"snapshot"`
		}{clip(in.Goal, 4000), in.Step, progress, out.Snapshot}
		data, err := json.Marshal(payload)
		if err != nil {
			return out, err
		}
		tools := in.Tools
		if out.Calls >= limit {
			tools = nil
		}
		reply, err := e.Model.Complete(ctx, ModelRequest{
			Phase: "executor", System: executorPrompt, Input: string(data), Tools: tools, MaxOutputTokens: 900,
		})
		if err != nil {
			return out, err
		}
		action, err := parseDecision(reply)
		if err != nil {
			return out, err
		}
		if action.Done {
			out.Data = action.Data
			return out, nil
		}
		if out.Calls >= limit {
			return out, ErrToolLimit
		}
		if !allowed[action.Tool] {
			return out, errors.New("executor selected an unavailable browser tool")
		}
		args := action.Arguments
		if action.Tool == "browser_snapshot" {
			args = json.RawMessage(`{}`)
		}
		if err := ValidateToolArguments(tools, action.Tool, args); err != nil {
			return out, err
		}
		result, err := call(action.Tool, args)
		if err != nil {
			return out, err
		}
		if result.IsError {
			progress = clip(in.Progress, 1800) + "\nThe previous browser action returned an error. Inspect the current snapshot."
		} else {
			progress = clip(in.Progress, 1800) + "\nPrevious browser action: " + action.Tool
		}
		if action.Tool == "browser_snapshot" && !result.IsError {
			out.Snapshot = ReadSnapshot(result.Text)
		} else if err := refresh(); err != nil {
			return out, err
		}
	}
	return out, ErrToolLimit
}

func parseDecision(reply ModelResult) (decision, error) {
	var result decision
	if reply.ToolCall != nil {
		result.Tool, result.Arguments = reply.ToolCall.Name, reply.ToolCall.Arguments
	} else if err := decodeObject(reply.Text, &result); err != nil {
		return result, err
	}
	if result.Done && result.Tool == "" && len(result.Arguments) == 0 {
		return result, nil
	}
	var args map[string]json.RawMessage
	if !result.Done && result.Tool != "" && len(result.Data) == 0 && len(result.Arguments) <= 16<<10 &&
		json.Unmarshal(result.Arguments, &args) == nil && args != nil {
		return result, nil
	}
	return decision{}, errors.New("executor needs one valid browser action or completion")
}

func ReadSnapshot(text string) Snapshot {
	var result Snapshot
	if top, body, ok := strings.Cut(text, "\n### Snapshot"); ok {
		_, body, _ = strings.Cut(body, "\n")
		body = strings.TrimSpace(body)
		if yaml, ok := strings.CutPrefix(body, "```yaml\n"); ok {
			body, _, _ = strings.Cut(yaml, "\n```")
		}
		result.fullHash = sha256.Sum256([]byte(strings.TrimSpace(body)))
		result.Text = clip(strings.TrimSpace(body), 7000)
		text = top
	}
	if _, page, ok := strings.Cut(text, "### Page\n"); ok {
		for line := range strings.SplitSeq(page, "\n") {
			if strings.HasPrefix(line, "### ") {
				break
			}
			raw, ok := strings.CutPrefix(line, "- Page URL: ")
			if !ok {
				continue
			}
			raw = strings.TrimSpace(raw)
			u, err := url.Parse(raw)
			if err == nil && u.User == nil && (raw == "about:blank" || ((u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "")) {
				result.location = raw
				u.RawQuery, u.Fragment, u.RawFragment, u.ForceQuery = "", "", "", false
				result.URL = u.String()
			}
			break
		}
	}
	return result
}
