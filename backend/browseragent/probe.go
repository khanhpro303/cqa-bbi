package browseragent

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// Probe asks the saved runtime to select a single read-only tool. The worker
// never dispatches an interaction or trusts a model's claim of connectivity.
func Probe(ctx context.Context, b Browser, tools []ai.ToolSpec, model Model, s Settings, t models.BrowserTask) (string, bool, error) {
	var read []ai.ToolSpec
	for _, tool := range tools {
		if tool.Name == "browser_snapshot" {
			read = append(read, tool)
		}
	}
	if len(read) != 1 {
		return "", false, errors.New("MCP thiếu công cụ đọc trang.")
	}
	res, err := model.Complete(ctx, ModelRequest{Phase: "executor", System: executorPrompt, Input: `{"goal":"Call browser_snapshot exactly once with empty arguments to check connectivity.","progress":"","step":{"goal":"Read page","checklist":["Use browser_snapshot"]},"snapshot":{}}`, Tools: read, MaxOutputTokens: 200})
	if err != nil {
		return "", false, errors.New("Không gọi được model hoặc flow trình duyệt.")
	}
	action, err := parseDecision(res)
	if err != nil || action.Tool != "browser_snapshot" || ValidateToolArguments(read, action.Tool, action.Arguments) != nil {
		return "", false, errors.New("Model hoặc flow trả về sai định dạng gọi công cụ.")
	}
	raw, err := b.CallTool(ctx, action.Tool, json.RawMessage(`{}`))
	page := ReadSnapshot(raw.Text)
	if err != nil || raw.IsError || page.URL == "" || page.URL == "about:blank" || page.Text == "" {
		return "", false, errors.New("Chromium không đọc được nội dung trang.")
	}
	for _, tool := range tools {
		if s.AllowsAction(t, page.location, tool.Name) {
			return page.location, true, nil
		}
	}
	return page.URL, false, nil
}
