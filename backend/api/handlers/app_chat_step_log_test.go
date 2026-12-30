package handlers

import (
	"bytes"
	"errors"
	"log"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agents/native"
)

// A step that failed leaves its tool and code in the log, and never words of
// the chat or of the company's data.
func TestAppChatLogsWhyAStepFailed(t *testing.T) {
	const privateTestText = "Lương của Lan"
	refused := func(text string) native.ToolResult { return native.ToolResult{Text: text, IsError: true} }
	for name, c := range map[string]struct {
		result native.ToolResult
		err    error
		want   string
	}{
		"a code":     {refused(`{"error":"not_found","message":"` + privateTestText + `"}`), nil, "[app-chat] turn a1: second_brain_read failed: not_found\n"},
		"words":      {refused(`{"error":"` + privateTestText + `"}`), nil, "[app-chat] turn a1: second_brain_read failed: no_code\n"},
		"no code":    {refused(`{"status":"error","message":"` + privateTestText + `"}`), nil, "[app-chat] turn a1: second_brain_read failed: no_code\n"},
		"plain text": {refused(privateTestText), nil, "[app-chat] turn a1: second_brain_read failed: no_code\n"},
		"an error":   {native.ToolResult{}, errors.New(privateTestText), "[app-chat] turn a1: second_brain_read failed: call_failed\n"},
		"done":       {native.ToolResult{Text: privateTestText}, nil, ""},
	} {
		var out bytes.Buffer
		was, flags := log.Writer(), log.Flags()
		log.SetOutput(&out)
		log.SetFlags(0)
		logFailedAppChatStep("a1", agents.ToolSecondBrainRead, c.result, c.err)
		log.SetOutput(was)
		log.SetFlags(flags)
		if out.String() != c.want || strings.Contains(out.String(), privateTestText) {
			t.Errorf("%s: logged %q, want %q", name, out.String(), c.want)
		}
	}
}
