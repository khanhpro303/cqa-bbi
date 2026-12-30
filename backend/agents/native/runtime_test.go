package native

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/engine"
)

// scriptedModel answers each request with the next scripted reply and keeps
// the requests it saw.
type scriptedModel struct {
	replies  []ai.ToolChatResponse
	requests []ai.ToolChatRequest
	err      error
}

func (m *scriptedModel) ChatWithTools(_ context.Context, req ai.ToolChatRequest) (ai.ToolChatResponse, error) {
	req.Messages = append([]ai.ToolChatMessage(nil), req.Messages...)
	m.requests = append(m.requests, req)
	if m.err != nil {
		return ai.ToolChatResponse{}, m.err
	}
	if len(m.replies) == 0 {
		return ai.ToolChatResponse{AIResponse: ai.AIResponse{Content: "hết kịch bản"}}, nil
	}
	r := m.replies[0]
	m.replies = m.replies[1:]
	r.Message = ai.ToolChatMessage{Role: ai.RoleAssistant, Text: r.Content, ToolCalls: r.ToolCalls}
	return r, nil
}

type fakeTools struct {
	listed []ai.ToolSpec
	auths  []Auth
	calls  []string
	lists  int
}

func (f *fakeTools) ListTools(_ context.Context, _ string, auth Auth) ([]ai.ToolSpec, error) {
	f.lists++
	f.auths = append(f.auths, auth)
	return f.listed, nil
}

func (f *fakeTools) CallTool(_ context.Context, _ string, auth Auth, name string, args json.RawMessage) (ToolResult, error) {
	f.auths = append(f.auths, auth)
	f.calls = append(f.calls, name+" "+string(args))
	return ToolResult{Text: `{"tool":"` + name + `","ok":true}`}, nil
}

func reply(text string, usage int, calls ...ai.ToolCall) ai.ToolChatResponse {
	return ai.ToolChatResponse{
		AIResponse: ai.AIResponse{Content: text, InputTokens: usage, OutputTokens: usage / 10, Provider: "openai", Model: "gpt-5-mini-2025"},
		ToolCalls:  calls,
	}
}

func call(id, name, args string) ai.ToolCall {
	return ai.ToolCall{ID: id, Name: name, Arguments: json.RawMessage(args)}
}

func newRuntime(model *scriptedModel, tools *fakeTools) *Runtime {
	return &Runtime{
		Tools: tools,
		Models: func(_ context.Context, tenantID, provider, modelID string) (Model, error) {
			if tenantID != "t1" || provider != "openai" || modelID != "gpt-5-mini" {
				return Model{}, fmt.Errorf("%w: unexpected model %s %s/%s", agents.ErrPermanent, tenantID, provider, modelID)
			}
			return Model{Client: model, Provider: provider, Model: modelID}, nil
		},
	}
}

func debtAgent() agents.Agent {
	temp := 0.2
	return agents.Agent{
		TenantID: "t1", Key: "cong-no", Runtime: agents.RuntimeNative, Provider: "openai", Model: "gpt-5-mini",
		Tools: []string{"lookup_debt", "search_knowledge"}, Options: agents.Options{Temperature: &temp},
	}
}

var catalog = []ai.ToolSpec{
	{Name: "lookup_debt", Description: "Tra công nợ", Parameters: map[string]any{"type": "object"}},
	{Name: "lookup_order", Description: "Tra đơn"},
	{Name: "search_knowledge", Description: "Tài liệu"},
}

func TestRunCallsAgentToolsAndAnswers(t *testing.T) {
	model := &scriptedModel{replies: []ai.ToolChatResponse{
		reply("", 1000, call("c1", "lookup_debt", `{"search":"tháng này"}`)),
		reply("Dạ, công nợ tháng này là 0đ ạ.", 1500),
	}}
	tools := &fakeTools{listed: catalog}
	res, err := newRuntime(model, tools).Run(context.Background(), agents.RunInput{
		Agent: debtAgent(), SystemPrompt: "Bạn là bot công nợ.", Input: "nợ bao nhiêu",
		History:    []chatmemory.RecentTurn{{Speaker: "Khách", Text: "chào"}, {Speaker: "Bot", Text: "Dạ em chào anh"}},
		AgentToken: "agent-public", PermissionToken: "perm-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "Dạ, công nợ tháng này là 0đ ạ." {
		t.Fatalf("text = %q", res.Text)
	}
	if res.Usage.InputTokens != 2500 || res.Usage.OutputTokens != 250 || !res.Usage.HasUsage ||
		res.Usage.Provider != "openai" || res.Usage.Model != "gpt-5-mini-2025" {
		t.Errorf("usage = %+v", res.Usage)
	}
	if len(tools.calls) != 1 || tools.calls[0] != `lookup_debt {"search":"tháng này"}` {
		t.Errorf("tool calls = %v", tools.calls)
	}
	for _, a := range tools.auths {
		if a != (Auth{AgentToken: "agent-public", PermissionToken: "perm-1"}) {
			t.Errorf("MCP auth = %+v, want the turn's tokens", a)
		}
	}

	first := model.requests[0]
	if first.System != "Bạn là bot công nợ." || first.Temperature == nil || *first.Temperature != 0.2 || first.ToolChoice != "" {
		t.Errorf("first request = %+v", first)
	}
	var offered []string
	for _, tool := range first.Tools {
		offered = append(offered, tool.Name)
	}
	if strings.Join(offered, ",") != "lookup_debt,search_knowledge" {
		t.Errorf("offered tools = %v, want only the agent's", offered)
	}
	if len(first.Messages) != 3 || first.Messages[0].Text != "chào" || first.Messages[1].Role != ai.RoleAssistant ||
		first.Messages[2].Text != "nợ bao nhiêu" {
		t.Errorf("conversation = %+v", first.Messages)
	}
	second := model.requests[1]
	last := second.Messages[len(second.Messages)-1]
	if last.Role != ai.RoleTool || last.ToolCallID != "c1" || last.ToolName != "lookup_debt" || !strings.Contains(last.Text, `"ok":true`) {
		t.Errorf("tool result message = %+v", last)
	}
}

func TestRunStopsAtToolCallBudget(t *testing.T) {
	agent := debtAgent()
	agent.Options.MaxToolCalls = 1
	model := &scriptedModel{replies: []ai.ToolChatResponse{
		reply("", 10, call("c1", "lookup_debt", `{}`), call("c2", "lookup_debt", `{"search":"quý 2"}`)),
		reply("Dạ em gửi kết quả đã tra.", 10),
	}}
	tools := &fakeTools{listed: catalog}
	res, err := newRuntime(model, tools).Run(context.Background(), agents.RunInput{Agent: agent, Input: "nợ", AgentToken: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.calls) != 1 {
		t.Fatalf("tool calls = %v, want 1 (budget)", tools.calls)
	}
	if res.Text != "Dạ em gửi kết quả đã tra." || len(model.requests) != 2 {
		t.Fatalf("text %q after %d requests", res.Text, len(model.requests))
	}
	final := model.requests[1]
	if final.ToolChoice != ai.ToolChoiceNone || len(final.Tools) == 0 {
		t.Errorf("after the budget the model must answer (tool_choice none, tools still defined): %+v", final.ToolChoice)
	}
	refused := final.Messages[len(final.Messages)-1]
	if refused.ToolCallID != "c2" || !refused.IsError || !strings.Contains(refused.Text, "tool_call_limit") {
		t.Errorf("over-budget call must get an error result: %+v", refused)
	}
}

func TestRunRefusesToolsOutsideTheAgent(t *testing.T) {
	model := &scriptedModel{replies: []ai.ToolChatResponse{
		reply("", 10, call("c1", "lookup_order", `{}`), call("c2", "lookup_debt", `not json`)),
		reply("Dạ em chỉ hỗ trợ công nợ.", 10),
	}}
	tools := &fakeTools{listed: catalog}
	res, err := newRuntime(model, tools).Run(context.Background(), agents.RunInput{Agent: debtAgent(), Input: "đơn đâu", AgentToken: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.calls) != 0 {
		t.Fatalf("tool server reached for refused calls: %v", tools.calls)
	}
	msgs := model.requests[1].Messages
	if !strings.Contains(msgs[len(msgs)-2].Text, "tool_not_allowed") || !strings.Contains(msgs[len(msgs)-1].Text, "invalid_arguments") {
		t.Errorf("refusals = %+v", msgs[len(msgs)-2:])
	}
	if res.Text != "Dạ em chỉ hỗ trợ công nợ." {
		t.Errorf("text = %q", res.Text)
	}
}

func TestRunWithoutAgentTokenOffersNoTools(t *testing.T) {
	model := &scriptedModel{replies: []ai.ToolChatResponse{reply("Dạ.", 10, call("c1", "lookup_debt", `{}`))}}
	tools := &fakeTools{listed: catalog}
	res, err := newRuntime(model, tools).Run(context.Background(), agents.RunInput{Agent: debtAgent(), Input: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	if tools.lists != 0 || len(tools.calls) != 0 || len(model.requests[0].Tools) != 0 {
		t.Fatalf("lists=%d calls=%v tools=%v", tools.lists, tools.calls, model.requests[0].Tools)
	}
	if res.Text != "Dạ." {
		t.Errorf("text = %q", res.Text)
	}
}

func TestRunAgentWithoutToolsSkipsTheServer(t *testing.T) {
	agent := debtAgent()
	agent.Tools = nil
	model := &scriptedModel{replies: []ai.ToolChatResponse{reply("Dạ.", 10)}}
	tools := &fakeTools{listed: catalog}
	if _, err := newRuntime(model, tools).Run(context.Background(), agents.RunInput{Agent: agent, Input: "hi", AgentToken: "a"}); err != nil {
		t.Fatal(err)
	}
	if tools.lists != 0 || len(model.requests[0].Tools) != 0 {
		t.Fatalf("an agent without tools must get none (lists=%d)", tools.lists)
	}
}

func TestRunErrorsArePermanentWhenRetryingCannotHelp(t *testing.T) {
	agent := debtAgent()
	agent.Model = "khong-co"
	_, err := newRuntime(&scriptedModel{}, &fakeTools{}).Run(context.Background(), agents.RunInput{Agent: agent, Input: "hi"})
	if !errors.Is(err, agents.ErrPermanent) {
		t.Fatalf("missing model/key: err = %v, want permanent", err)
	}

	refused := &scriptedModel{err: errors.New("openai api error 401: invalid key")}
	_, err = newRuntime(refused, &fakeTools{}).Run(context.Background(), agents.RunInput{Agent: debtAgent(), Input: "hi"})
	if !errors.Is(err, agents.ErrPermanent) {
		t.Fatalf("refused key: err = %v, want permanent", err)
	}
	busy := &scriptedModel{err: errors.New("openai api error 503: overloaded")}
	_, err = newRuntime(busy, &fakeTools{}).Run(context.Background(), agents.RunInput{Agent: debtAgent(), Input: "hi"})
	if err == nil || errors.Is(err, agents.ErrPermanent) {
		t.Fatalf("overloaded: err = %v, want a retryable error", err)
	}
}

func TestRunSumsReportedCostOnlyWhenEveryRequestHasOne(t *testing.T) {
	cost := 0.001
	withCost := func(r ai.ToolChatResponse) ai.ToolChatResponse { r.ReportedCostUSD = &cost; return r }
	model := &scriptedModel{replies: []ai.ToolChatResponse{
		withCost(reply("", 10, call("c1", "lookup_debt", `{}`))),
		withCost(reply("ok", 10)),
	}}
	res, err := newRuntime(model, &fakeTools{listed: catalog}).Run(context.Background(), agents.RunInput{Agent: debtAgent(), Input: "nợ", AgentToken: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Usage.ReportedCostUSD == nil || *res.Usage.ReportedCostUSD != 0.002 {
		t.Fatalf("reported cost = %v", res.Usage.ReportedCostUSD)
	}

	model = &scriptedModel{replies: []ai.ToolChatResponse{
		withCost(reply("", 10, call("c1", "lookup_debt", `{}`))),
		reply("ok", 10),
	}}
	res, _ = newRuntime(model, &fakeTools{listed: catalog}).Run(context.Background(), agents.RunInput{Agent: debtAgent(), Input: "nợ", AgentToken: "a"})
	if res.Usage.ReportedCostUSD != nil {
		t.Fatalf("a request without a reported cost makes the total unknown, got %v", *res.Usage.ReportedCostUSD)
	}
}

func TestConversation(t *testing.T) {
	got := conversation([]chatmemory.RecentTurn{
		{Speaker: "Bot", Text: "Đơn DH1 đang giao"},
		{Speaker: "Nhân viên", Text: "Em gửi ảnh nhé"},
		{Speaker: "Khách", Text: "ok"},
		{Speaker: "Khách", Text: "khi nào tới"},
		{Speaker: "Bot", Text: "Dạ chiều nay"},
		{Speaker: "Nhân viên", Text: "Em xác nhận"},
		{Speaker: "Khách", Text: "  "},
	}, "cảm ơn", chatmemory.SenderLabel(false))
	want := []ai.ToolChatMessage{
		{Role: ai.RoleUser, Text: "Bot: Đơn DH1 đang giao\nNhân viên: Em gửi ảnh nhé\nKhách: ok\nkhi nào tới"},
		{Role: ai.RoleAssistant, Text: "Dạ chiều nay\nNhân viên: Em xác nhận"},
		{Role: ai.RoleUser, Text: "cảm ơn"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i].Role != want[i].Role || got[i].Text != want[i].Text {
			t.Errorf("message %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	only := conversation([]chatmemory.RecentTurn{{Speaker: "Bot", Text: "Anh cần màu nào?"}}, "đỏ", chatmemory.SenderLabel(false))
	if len(only) != 1 || only[0].Role != ai.RoleUser || only[0].Text != "Bot: Anh cần màu nào?\nKhách: đỏ" {
		t.Errorf("bot question then answer = %+v", only)
	}
}

// A staff member's own lines stay the user's: they are not the staff who
// answer from our side, and never called a customer.
func TestConversationOfStaff(t *testing.T) {
	sender := chatmemory.SenderLabel(true)
	got := conversation([]chatmemory.RecentTurn{
		{Speaker: "Bot", Text: "Anh giao việc cho ai?"},
		{Speaker: sender, Text: "cho Mia"},
		{Speaker: "Bot", Text: "Dạ, hạn khi nào ạ?"},
	}, "15h", sender)
	if len(got) != 3 || got[0].Role != ai.RoleUser || got[0].Text != "Bot: Anh giao việc cho ai?\nNgười nhắn (nhân viên): cho Mia" ||
		got[1].Role != ai.RoleAssistant || got[2].Role != ai.RoleUser || got[2].Text != "15h" {
		t.Fatalf("got %+v", got)
	}
}

func TestRunBudgetFeedback(t *testing.T) {
	agent := debtAgent()
	agent.Options.MaxToolCalls = 2
	cost := 0.001
	first := reply("", 100, call("c1", "search_knowledge", `{"query":"đổi trả"}`))
	first.ReportedCostUSD = &cost
	model := &scriptedModel{replies: []ai.ToolChatResponse{
		first,
		reply("", 0, call("c2", "search_knowledge", `{"query":"bảo hành"}`), call("c3", "search_knowledge", `{}`)),
		reply("Dạ em gửi chính sách.", 250),
	}}
	tools := &fakeTools{listed: catalog}
	res, err := newRuntime(model, tools).Run(context.Background(), agents.RunInput{
		Agent: agent, Input: "đổi trả và bảo hành?", SystemPrompt: "Chỉ trả lời theo tài liệu.",
		AgentToken: "a", PermissionToken: "p", Meter: &agents.MeterOptions{Feedback: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "Dạ em gửi chính sách." || len(model.requests) != 3 || len(tools.calls) != 2 {
		t.Fatalf("reply = %q, model calls = %d, MCP calls = %v", res.Text, len(model.requests), tools.calls)
	}
	meter := res.Meter
	if meter == nil || !meter.Feedback || meter.ModelRounds != 3 || meter.UsageRounds != 2 ||
		meter.ToolCalls != 2 || meter.ToolCallLimit != 2 || meter.LastInputTokens != 250 {
		t.Fatalf("meter = %+v", meter)
	}
	system := model.requests[0].System
	if system != "Chỉ trả lời theo tài liệu." || model.requests[1].System != system || model.requests[2].System != system {
		t.Fatal("budget feedback must leave the system prompt intact")
	}

	decodeLast := func(req ai.ToolChatRequest, id string) (string, budgetFeedback) {
		t.Helper()
		last := req.Messages[len(req.Messages)-1]
		header, toolResult, ok := strings.Cut(last.Text, "\nTool result:\n")
		rawBudget, hasHeader := strings.CutPrefix(header, "Runtime budget (internal): ")
		var budget budgetFeedback
		if last.Role != ai.RoleTool || last.ToolCallID != id || !ok || !hasHeader || json.Unmarshal([]byte(rawBudget), &budget) != nil {
			t.Fatalf("invalid tool response: %+v", last)
		}
		return toolResult, budget
	}
	result, second := decodeLast(model.requests[1], "c1")
	if result != `{"tool":"search_knowledge","ok":true}` || second.ToolCallsRemaining != 1 ||
		second.PreviousInputTokens != 100 || second.RemainingMS <= 0 ||
		second.ReportedCostUSD == nil || *second.ReportedCostUSD != cost {
		t.Fatalf("first budget update = %+v, payload = %s", second, result)
	}
	final := model.requests[2]
	result, third := decodeLast(final, "c3")
	previous := final.Messages[len(final.Messages)-2]
	last := final.Messages[len(final.Messages)-1]
	if previous.ToolCallID != "c2" || previous.Text != `{"tool":"search_knowledge","ok":true}` || final.ToolChoice != ai.ToolChoiceNone ||
		!last.IsError || !strings.Contains(result, "tool_call_limit") ||
		third.ToolCallsRemaining != 0 || third.PreviousInputTokens != 0 || third.ReportedCostUSD != nil {
		t.Fatalf("last tool response = %+v, choice = %s", last, final.ToolChoice)
	}
	// Verify the earlier snapshot is kept verbatim when the next one is added.
	if final.Messages[2].Text != model.requests[1].Messages[2].Text {
		t.Fatal("a prior tool response was changed")
	}
}

func TestRunMeterBaselineDoesNotChangeModelRequests(t *testing.T) {
	for _, feedback := range []bool{false, true} {
		t.Run(fmt.Sprintf("feedback=%t", feedback), func(t *testing.T) {
			model := &scriptedModel{replies: []ai.ToolChatResponse{
				reply("", 100, call("c1", "search_knowledge", `{}`)), reply("ok", 120),
			}}
			res, err := newRuntime(model, &fakeTools{listed: catalog}).Run(context.Background(), agents.RunInput{
				Agent: debtAgent(), Input: "đổi trả?", SystemPrompt: "System", AgentToken: "a",
				Meter: &agents.MeterOptions{Feedback: feedback},
			})
			if err != nil {
				t.Fatal(err)
			}
			if res.Meter == nil || res.Meter.Feedback != feedback || res.Meter.ModelRounds != 2 || res.Meter.ToolCalls != 1 {
				t.Fatalf("meter = %+v", res.Meter)
			}
			next := model.requests[1]
			if model.requests[0].System != "System" || next.System != "System" ||
				next.Messages[len(next.Messages)-1].Text != `{"tool":"search_knowledge","ok":true}` {
				t.Fatal("ample budget must leave model requests intact")
			}
		})
	}
}

func TestRunBudgetFeedbackNearParentDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	model := &scriptedModel{replies: []ai.ToolChatResponse{
		reply("", 100, call("c1", "search_knowledge", `{}`)), reply("ok", 120),
	}}
	_, err := newRuntime(model, &fakeTools{listed: catalog}).Run(ctx, agents.RunInput{
		Agent: debtAgent(), Input: "đổi trả?", SystemPrompt: "System", AgentToken: "a",
		Meter: &agents.MeterOptions{Feedback: true},
	})
	if err != nil || len(model.requests) != 2 {
		t.Fatalf("expected two model rounds: %v, %d rounds", err, len(model.requests))
	}
	next := model.requests[1]
	header, _, ok := strings.Cut(next.Messages[len(next.Messages)-1].Text, "\nTool result:\n")
	payload, prefixed := strings.CutPrefix(header, "Runtime budget (internal): ")
	var feedback budgetFeedback
	if !ok || !prefixed || json.Unmarshal([]byte(payload), &feedback) != nil ||
		feedback.RemainingMS < 0 || feedback.RemainingMS > 5000 || feedback.ToolCallsRemaining != DefaultMaxToolCalls-1 {
		t.Fatalf("wrong meter near parent deadline: %s", header)
	}
}

type deadlineTools struct {
	fakeTools
	timedOut bool
}

func (t *deadlineTools) CallTool(ctx context.Context, tenant string, auth Auth, name string, args json.RawMessage) (ToolResult, error) {
	result, err := t.fakeTools.CallTool(ctx, tenant, auth, name, args)
	if len(t.calls) == 2 {
		<-ctx.Done()
		t.timedOut = errors.Is(ctx.Err(), context.DeadlineExceeded)
		return ToolResult{}, ctx.Err()
	}
	return result, err
}

func TestRunBudgetFeedbackReservesTimeToAnswer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()
	model := &scriptedModel{replies: []ai.ToolChatResponse{
		reply("", 100, call("known", "search_knowledge", `{"topic":"known"}`),
			call("slow", "lookup_debt", `{}`), call("skipped", "search_knowledge", `{"topic":"skipped"}`)),
		reply("Dạ em chỉ xác minh được chính sách đổi trả.", 120),
	}}
	tools := &deadlineTools{fakeTools: fakeTools{listed: catalog}}
	runtime := newRuntime(model, &tools.fakeTools)
	runtime.Tools = tools

	res, err := runtime.Run(ctx, agents.RunInput{
		Agent: debtAgent(), Input: "đổi trả và công nợ?", AgentToken: "a", PermissionToken: "p",
		Meter: &agents.MeterOptions{Feedback: true},
	})
	if err != nil || ctx.Err() != nil || len(model.requests) != 2 || !tools.timedOut {
		t.Fatalf("turn error = %v, parent error = %v, model requests = %d, tool deadline reached = %t",
			err, ctx.Err(), len(model.requests), tools.timedOut)
	}
	if res.Text != "Dạ em chỉ xác minh được chính sách đổi trả." || res.Meter.ToolCalls != 2 || len(tools.calls) != 2 {
		t.Fatalf("result = %+v, tool calls = %v", res, tools.calls)
	}
	final := model.requests[1]
	if final.ToolChoice != ai.ToolChoiceNone {
		t.Fatalf("tool choice = %q, want none", final.ToolChoice)
	}
	lastTools := final.Messages[len(final.Messages)-3:]
	if lastTools[0].ToolCallID != "known" || lastTools[0].IsError || !strings.Contains(lastTools[0].Text, `"ok":true`) {
		t.Fatalf("verified evidence discarded: %+v", lastTools[0])
	}
	for i, id := range []string{"slow", "skipped"} {
		msg := lastTools[i+1]
		if msg.ToolCallID != id || !msg.IsError || !strings.Contains(msg.Text, "tool_deadline") {
			t.Fatalf("wrong deadline result for %s: %+v", id, msg)
		}
	}
	if !strings.Contains(lastTools[2].Text, `"tool_calls_remaining":0`) {
		t.Fatalf("feedback must report no calls left: %s", lastTools[2].Text)
	}
}

func TestBudgetFeedbackPreservesTextToolResults(t *testing.T) {
	text := strings.Repeat("<&>", 10_000) + "…"
	got := withBudgetFeedback(text, budgetFeedback{})
	_, result, ok := strings.Cut(got, "\nTool result:\n")
	if !ok || result != text || len(got) > len(text)+200 {
		t.Fatal("budget feedback must preserve the capped tool text and add only a small header")
	}
}

// The guide tool is never ticked: an agent that reads its guides on demand
// must still be offered it, or it can never read them.
func TestRunOffersGuideToolToOnDemandAgent(t *testing.T) {
	listed := append(append([]ai.ToolSpec(nil), catalog...), ai.ToolSpec{Name: agents.ToolReadAgentPlaybook})
	offered := func(agent agents.Agent) []string {
		model := &scriptedModel{replies: []ai.ToolChatResponse{reply("Dạ.", 10)}}
		if _, err := newRuntime(model, &fakeTools{listed: listed}).Run(context.Background(), agents.RunInput{Agent: agent, Input: "hi", AgentToken: "a"}); err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, tool := range model.requests[0].Tools {
			names = append(names, tool.Name)
		}
		return names
	}
	if got := strings.Join(offered(debtAgent()), ","); got != "lookup_debt,search_knowledge,"+agents.ToolReadAgentPlaybook {
		t.Errorf("on-demand agent offered %s", got)
	}
	inline := debtAgent()
	inline.Options.InlineGuides = true
	if got := strings.Join(offered(inline), ","); got != "lookup_debt,search_knowledge" {
		t.Errorf("inline-guides agent offered %s", got)
	}
	playbooksOnly := debtAgent()
	playbooksOnly.Tools = nil
	playbooksOnly.Options.Playbooks = map[string]agents.Playbook{"quy-trinh": {Description: "d", Content: "c"}}
	if got := strings.Join(offered(playbooksOnly), ","); got != agents.ToolReadAgentPlaybook {
		t.Errorf("agent with only playbooks offered %s", got)
	}
}

// Every tool ApplyTo signs into a turn must be offered to the model, or the
// native runtime silently has fewer tools than the grant (and Langflow).
func TestRunOffersEveryToolSignedIntoTheTurn(t *testing.T) {
	offered := func(agent agents.Agent, tier string, listed []string) string {
		specs := make([]ai.ToolSpec, len(listed))
		for i, name := range listed {
			specs[i] = ai.ToolSpec{Name: name}
		}
		model := &scriptedModel{replies: []ai.ToolChatResponse{reply("Dạ.", 10)}}
		if _, err := newRuntime(model, &fakeTools{listed: specs}).Run(context.Background(), agents.RunInput{
			Agent: agent, Tier: tier, Input: "hi", AgentToken: "a"}); err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, tool := range model.requests[0].Tools {
			names = append(names, tool.Name)
		}
		return strings.Join(names, ",")
	}
	for _, p := range []engine.GroupPermissionContext{
		{AgentType: agents.TierPrivate, StaffID: "staff-1"}, {AgentType: agents.TierPrivate}, {AgentType: agents.TierPublic},
		{AgentType: agents.TierPrivate, StaffID: "staff-1", Assistants: &engine.AssistantsGrant{UserID: "user-1", TurnID: "turn-1"}},
	} {
		agents.Selection{Agent: debtAgent()}.ApplyTo(&p)
		if got, want := offered(debtAgent(), p.AgentType, p.AgentTools), strings.Join(p.AgentTools, ","); got != want {
			t.Errorf("%s turn (staff %q) offered %s, signed %s", p.AgentType, p.StaffID, got, want)
		}
	}
	toolless := debtAgent()
	toolless.Tools = nil
	listed := append([]string{agents.ToolReadAgentPlaybook, "lookup_debt"}, agents.MemoryTools...)
	if got, want := offered(toolless, agents.TierPrivate, listed), strings.Join(agents.MemoryTools, ","); got != want {
		t.Errorf("staff agent without tools offered %s, want %s", got, want)
	}
	if got := offered(toolless, agents.TierPublic, listed); got != "" {
		t.Errorf("customer agent without tools offered %s", got)
	}
}
