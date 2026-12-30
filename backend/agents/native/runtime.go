// Package native runs specialist agents without Langflow: the agent's own
// model (its provider and model, with the tenant's key for that provider)
// calls MCP tools in a loop until it answers. Install it with
// agents.RegisterRuntime(agents.RuntimeNative, …).
package native

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/sepay"
)

const (
	// DefaultMaxToolCalls bounds a turn's tool calls when the agent leaves
	// options.max_tool_calls at 0. A stock question takes two or three
	// (search_products, then inventory_by_line).
	DefaultMaxToolCalls = 8
	// maxToolResultChars caps one tool result sent back to the model.
	maxToolResultChars = 40_000
	// DefaultTurnTimeout bounds a turn without a deadline: every model and
	// tool call of the turn, retries included (a Langflow turn gets 60s for
	// one call).
	DefaultTurnTimeout = 2 * time.Minute
	// Leave time for a final response once the clock becomes a constraint.
	budgetFeedbackTimeReserve = 10 * time.Second
	// For budget-aware turns, keep part of the deadline for the last model call.
	maxFinalResponseReserve = 5 * time.Second
)

// Model is the agent's model client.
type Model struct {
	Client   ai.ToolCaller
	Provider string
	Model    string
}

// ModelResolver builds the client for an agent's provider and model.
type ModelResolver func(ctx context.Context, tenantID, provider, model string) (Model, error)

// Runtime is the native agent runtime.
type Runtime struct {
	// Tools is the ERP MCP server the agent's tools live on.
	Tools ToolServer
	// Models builds the agent's model client (TenantModels in production).
	Models     ModelResolver
	sepay      sepay.Client
	sepayKey   string
	sepayStaff func(context.Context, engine.GroupPermissionContext) bool
}

// New returns the runtime that calls tools on tools and resolves models
// with the tenant's AI settings.
func New(cfg *config.Config, tools ToolServer, sepayStaff func(context.Context, engine.GroupPermissionContext) bool) *Runtime {
	return &Runtime{
		Tools: tools, Models: TenantModels(cfg),
		sepay: sepay.Client{Tokens: sepay.NewConnectionStore(cfg.EncryptionKey)}, sepayKey: cfg.EncryptionKey, sepayStaff: sepayStaff,
	}
}

// TenantModels resolves an agent's model with the tenant's key and base URL
// for its provider (engine.ResolveTenantAIModel).
func TenantModels(cfg *config.Config) ModelResolver {
	return func(_ context.Context, tenantID, provider, model string) (Model, error) {
		resolved, err := engine.ResolveTenantAIModel(tenantID, cfg, provider, model)
		if errors.Is(err, engine.ErrLoadTenantAISettings) {
			return Model{}, err
		}
		if err != nil {
			// No key, a bad model id, a key that does not decrypt.
			return Model{}, fmt.Errorf("%w: %v", agents.ErrPermanent, err)
		}
		caller, ok := resolved.Client.(ai.ToolCaller)
		if !ok || resolved.Client == nil {
			return Model{}, fmt.Errorf("%w: provider %s cannot call tools", agents.ErrPermanent, resolved.Provider)
		}
		return Model{Client: caller, Provider: resolved.Provider, Model: resolved.Model}, nil
	}
}

var _ agents.Runtime = (*Runtime)(nil)

// Run answers one turn: the composed system prompt, the conversation from
// chat memory and the user's message go to the agent's model with the
// agent's tools; tool calls run on the ERP MCP server with the turn's
// tokens until the model answers or the agent's tool-call budget is spent.
//
// The turn is recorded as an agent session (package agentsession): the
// ERP MCP server adds the tool calls it serves, this runtime its reasoning
// notes, the calls it answers itself and the outcome.
func (r *Runtime) Run(ctx context.Context, in agents.RunInput) (agents.RunResult, error) {
	agent := in.Agent
	// A SePay-enabled staff turn can put financial details into its answer
	// and subsequent tool calls. Keep the whole turn in the requesting chat.
	// A caller that keeps the turn private to one person asks for the same.
	if (in.Tier == agents.TierPrivate && agent.SePayLookupEnabled()) || agentsession.RecordingSuppressed(ctx) {
		return r.run(agentsession.WithoutRecording(ctx), in, nil)
	}
	meta := engine.AgentRunMeta(ctx, in.PermissionToken, agentsession.Meta{
		Runtime: agentsession.RuntimeNative, AgentID: agent.ID, AgentKey: agent.Key, Tier: in.Tier,
		Model: agentsession.ModelLabel(agent.Provider, agent.Model), ConversationKey: in.SessionID,
		CustomerCode: in.CustomerCode, Brief: in.Input,
	})
	// The token and billing scope name the person; the caller's sender id
	// (a flow scope on personal Zalo) only fills a gap.
	if meta.RequesterID == "" {
		meta.RequesterID = in.SenderID
	}
	rec := agentsession.Start(agent.TenantID, agentsession.TokenKey(in.PermissionToken), meta)
	res, err := r.run(agentsession.WithRun(ctx, rec), in, rec)
	out := agentsession.Outcome{Answer: res.Text, Err: err, Provider: res.Usage.Provider, Model: res.Usage.Model,
		InputTokens: res.Usage.InputTokens, OutputTokens: res.Usage.OutputTokens, CostUSD: res.Usage.ReportedCostUSD}
	rec.Finish(out)
	return res, err
}

func (r *Runtime) run(ctx context.Context, in agents.RunInput, rec *agentsession.Run) (agents.RunResult, error) {
	deadline := in.Deadline
	if deadline.IsZero() {
		deadline = time.Now().Add(DefaultTurnTimeout)
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	deadline, _ = ctx.Deadline()
	started := time.Now()
	agent := in.Agent
	if r.Models == nil {
		return agents.RunResult{}, fmt.Errorf("%w: native runtime has no model resolver", agents.ErrPermanent)
	}
	model, err := r.Models(ctx, agent.TenantID, agent.Provider, agent.Model)
	if err != nil {
		return agents.RunResult{}, fmt.Errorf("agent %s model %s/%s: %w", agent.Key, agent.Provider, agent.Model, err)
	}
	tools, err := r.agentTools(ctx, in)
	if err != nil {
		return agents.RunResult{}, err
	}
	if agent.Runtime == agents.RuntimeNative && r.sepayAuthorized(ctx, in) {
		texts := engine.LoadToolTexts(ctx, agent.TenantID)
		in.SystemPrompt += agents.SePayPrompt(texts, started)
		if r.sepayConnected(ctx, agent.TenantID) {
			tools = append(tools, sepay.Tools(texts)...)
			tools = append(tools, agents.SePayReportToolSpec(texts))
		}
	}
	allowed := make(map[string]bool, len(tools))
	for _, t := range tools {
		allowed[t.Name] = true
	}

	budget := agent.Options.MaxToolCalls
	if budget <= 0 {
		budget = DefaultMaxToolCalls
	}
	var meter *agents.TurnMeter
	if in.Meter != nil {
		meter = &agents.TurnMeter{Feedback: in.Meter.Feedback}
		if len(tools) > 0 {
			meter.ToolCallLimit = budget
		}
	}
	feedback := meter != nil && meter.Feedback
	toolCtx := ctx
	if feedback && len(tools) > 0 {
		reserve := min(maxFinalResponseReserve, max(0, deadline.Sub(started))/2)
		var cancelTools context.CancelFunc
		toolCtx, cancelTools = context.WithDeadline(ctx, deadline.Add(-reserve))
		defer cancelTools()
	}

	messages := conversation(in.History, in.Input, chatmemory.SenderLabel(in.Tier == agents.TierPrivate))
	usage := agents.Usage{Provider: model.Provider, Model: model.Model}
	allCosts := true
	var called []string
	calls := 0
	sepayRead := false
	var sepayReport sePayReportDraft
	for round := 0; ; round++ {
		req := ai.ToolChatRequest{
			System: in.SystemPrompt, Messages: messages, Tools: tools,
			Temperature: agent.Options.Temperature,
		}
		// The budget is spent (or the model keeps asking for tools it may
		// not use): this request must answer with what it has.
		final := calls >= budget || round > budget || (feedback && toolCtx.Err() != nil)
		if final && len(tools) > 0 {
			req.ToolChoice = ai.ToolChoiceNone
		}
		resp, err := model.Client.ChatWithTools(ctx, req)
		if err != nil {
			return agents.RunResult{Usage: usage}, classifyModelError(err)
		}
		addUsage(&usage, &allCosts, resp.AIResponse)
		if meter != nil {
			meter.ModelRounds = round + 1
			meter.LastInputTokens = resp.InputTokens
			if resp.InputTokens > 0 || resp.OutputTokens > 0 {
				meter.UsageRounds++
			}
		}
		if len(resp.ToolCalls) == 0 || len(tools) == 0 || final {
			log.Printf("[agents/native] agent=%s model=%s/%s rounds=%d tools=%s took=%s",
				agent.Key, usage.Provider, usage.Model, round+1, strings.Join(called, ","), time.Since(started).Round(time.Millisecond))
			if meter != nil {
				meter.ElapsedMS = time.Since(started).Milliseconds()
				meter.ToolCalls = calls
			}
			answer := strings.TrimSpace(resp.Content)
			if answer == "" && len(sepayReport.png) != 0 {
				answer = "Em gửi báo cáo tổng hợp SePay theo kỳ đã tra cứu."
			}
			return agents.RunResult{Text: answer, Usage: usage, Meter: meter, SePayReportPNG: sepayReport.png}, nil
		}
		messages = append(messages, resp.Message)
		if note := strings.TrimSpace(resp.Content); note != "" {
			rec.Event(agentsession.Event{Kind: agentsession.KindThinking, Text: note})
		}
		for _, call := range resp.ToolCalls {
			callStarted := time.Now()
			var result ToolResult
			var toolErr error
			refused := true
			sepayTool := sepay.IsTool(call.Name)
			reportTool := call.Name == sePayRenderReport
			if allowed[call.Name] && call.Name == sePayCashflowReport {
				sepayReport = sePayReportDraft{}
			}
			switch {
			case !allowed[call.Name]:
				result = refusal("tool_not_allowed", "Công cụ này không thuộc phạm vi của trợ lý đang trả lời.")
			case sepayRead && !sepayTool && !reportTool && agents.ToolWrites(call.Name):
				result = refusal("sepay_read_only", "Lượt tra cứu SePay chỉ được đọc dữ liệu và trả lời trong cuộc trò chuyện này.")
			case !json.Valid(call.Arguments):
				result = refusal("invalid_arguments", "Tham số công cụ không phải JSON hợp lệ.")
			case calls >= budget:
				result = refusal("tool_call_limit", "Đã hết lượt gọi công cụ của tin nhắn này.")
			case feedback && toolCtx.Err() != nil:
				result = refusal("tool_deadline", "Không còn thời gian tra cứu. Chỉ dùng các kết quả đã xác minh và nói rõ phần chưa xác minh.")
			default:
				refused = false
				calls++
				called = append(called, call.Name)
				if reportTool {
					result = r.renderSePayReport(toolCtx, in, &sepayReport, call.Arguments)
				} else {
					result, toolErr = r.callTool(toolCtx, in, call)
				}
				sepayRead = sepayRead || sepayTool
				if toolErr != nil {
					log.Printf("[agents/native] agent=%s tool %s failed: %v", agent.Key, call.Name, toolErr)
					result = refusal("tool_unavailable", "Chưa gọi được công cụ. Vui lòng thử lại sau.")
				}
				if feedback && result.IsError && toolCtx.Err() != nil && ctx.Err() == nil {
					result = refusal("tool_deadline", "Công cụ không trả kết quả kịp. Chỉ dùng các kết quả đã xác minh và nói rõ phần chưa xác minh.")
				}
				if call.Name == sePayCashflowReport {
					sepayReport = sePayReportDraft{source: result, arguments: call.Arguments}
				}
			}
			recordLocalCall(rec, call, result, refused || sepayTool || reportTool || toolErr != nil, time.Since(callStarted))
			messages = append(messages, ai.ToolChatMessage{
				Role: ai.RoleTool, ToolCallID: call.ID, ToolName: call.Name,
				Text: capText(result.Text, maxToolResultChars), IsError: result.IsError,
			})
		}
		if !feedback {
			continue
		}
		remaining := budget - calls
		if round+1 > budget || toolCtx.Err() != nil {
			remaining = 0
		}
		remainingTime := time.Until(deadline)
		if remaining > 1 && remainingTime > budgetFeedbackTimeReserve {
			continue
		}
		last := &messages[len(messages)-1]
		last.Text = withBudgetFeedback(last.Text, budgetFeedback{
			ToolCallsRemaining:  remaining,
			ElapsedMS:           time.Since(started).Milliseconds(),
			RemainingMS:         max(0, remainingTime.Milliseconds()),
			PreviousInputTokens: meter.LastInputTokens,
			ReportedCostUSD:     usage.ReportedCostUSD,
		})
	}
}

type budgetFeedback struct {
	ToolCallsRemaining  int      `json:"tool_calls_remaining"`
	ElapsedMS           int64    `json:"elapsed_ms"`
	RemainingMS         int64    `json:"remaining_ms"`
	PreviousInputTokens int      `json:"previous_input_tokens,omitempty"`
	ReportedCostUSD     *float64 `json:"reported_cost_usd,omitempty"`
}

// Keep the tool IDs and roles intact across providers and put the feedback
// at the end of the new tool batch so earlier prompt content stays stable.
func withBudgetFeedback(text string, feedback budgetFeedback) string {
	payload, err := json.Marshal(feedback)
	if err != nil {
		return text
	}
	return "Runtime budget (internal): " + string(payload) + "\nTool result:\n" + text
}

// agentTools lists the tools the turn may call: those the MCP server lists
// for the turn's tokens (already narrowed to the agent when the permission
// token carries it) and that the agent has. Without an agent token the MCP
// server serves nothing, so the agent answers without tools.
func (r *Runtime) agentTools(ctx context.Context, in agents.RunInput) ([]ai.ToolSpec, error) {
	// Some tools are never ticked: Selection.ApplyTo signs them into the
	// permission token. An agent with nothing to work with has no guides to
	// read, but a staff turn still has its long-term memory.
	hasWork := len(in.Agent.Tools) > 0 || (in.Agent.GuidesOnDemand() && in.Agent.HasPlaybooks())
	if !hasWork && in.Tier != agents.TierPrivate {
		return nil, nil
	}
	allowed := func(name string) bool {
		if name == agents.ToolReadAgentPlaybook && !hasWork {
			return false
		}
		return in.Agent.HasTool(name) || in.Agent.ComesWithTurn(name, in.Tier)
	}
	if in.AgentToken == "" || r.Tools == nil {
		log.Printf("[agents/native] agent=%s has tools but this turn has no ERP agent token; answering without tools", in.Agent.Key)
		return nil, nil
	}
	listed, err := r.Tools.ListTools(ctx, in.Agent.TenantID, Auth{AgentToken: in.AgentToken, PermissionToken: in.PermissionToken})
	if err != nil {
		return nil, fmt.Errorf("list agent tools: %w", err)
	}
	out := make([]ai.ToolSpec, 0, len(listed))
	for _, t := range listed {
		if allowed(t.Name) {
			out = append(out, t)
		}
	}
	return out, nil
}

// conversation turns the chat-memory excerpt and the user's message into
// model messages: the turns of sender (a customer, or staff in their own chat)
// are the user, bot and staff turns the assistant (staff replies keep their label, so the model does not take
// them for its own). Turns of one role are merged. Bot or staff turns before
// the first customer turn are folded into it, each with its speaker label,
// because some providers refuse a conversation that opens with the
// assistant.
func conversation(history []chatmemory.RecentTurn, input, sender string) []ai.ToolChatMessage {
	var out []ai.ToolChatMessage
	var lead []string
	add := func(role, speaker, text string) {
		text = strings.TrimSpace(text)
		if text == "" {
			return
		}
		if speaker == speakerStaff {
			text = speaker + ": " + text
		}
		if len(out) == 0 {
			if role == ai.RoleAssistant {
				if speaker != speakerStaff {
					text = speaker + ": " + text
				}
				lead = append(lead, text)
				return
			}
			if len(lead) > 0 {
				text = strings.Join(lead, "\n") + "\n" + speaker + ": " + text
			}
		}
		if n := len(out); n > 0 && out[n-1].Role == role {
			out[n-1].Text += "\n" + text
			return
		}
		out = append(out, ai.ToolChatMessage{Role: role, Text: text})
	}
	for _, turn := range history {
		switch turn.Speaker {
		case speakerBot, speakerStaff:
			add(ai.RoleAssistant, turn.Speaker, turn.Text)
		default:
			add(ai.RoleUser, sender, turn.Text)
		}
	}
	add(ai.RoleUser, sender, input)
	return out
}

// Speakers of chatmemory.RecentTurn.
const (
	speakerBot   = "Bot"
	speakerStaff = "Nhân viên"
)

func addUsage(u *agents.Usage, allCosts *bool, resp ai.AIResponse) {
	if resp.Provider != "" {
		u.Provider = resp.Provider
	}
	if resp.Model != "" {
		u.Model = resp.Model
	}
	u.InputTokens += resp.InputTokens
	u.OutputTokens += resp.OutputTokens
	if resp.InputTokens > 0 || resp.OutputTokens > 0 {
		u.HasUsage = true
	}
	switch {
	case resp.ReportedCostUSD == nil:
		*allCosts = false
		u.ReportedCostUSD = nil
	case *allCosts:
		total := *resp.ReportedCostUSD
		if u.ReportedCostUSD != nil {
			total += *u.ReportedCostUSD
		}
		u.ReportedCostUSD = &total
	}
}

// recordLocalCall records a tool call the ERP MCP server did not serve
// (and so did not record): a refusal of the runtime's own, a SePay tool, the
// report renderer, or a call that never reached the server.
func recordLocalCall(rec *agentsession.Run, call ai.ToolCall, result ToolResult, local bool, took time.Duration) {
	if rec == nil || !local {
		return
	}
	status, name := agentsession.StatusOK, ""
	if result.IsError {
		status = agentsession.StatusError
		var refusal struct {
			Error string `json:"error"`
		}
		if json.Unmarshal([]byte(result.Text), &refusal) == nil && refusal.Error != "" {
			name = refusal.Error
			if refusal.Error != "tool_unavailable" {
				status = agentsession.StatusBlocked
			}
		}
	}
	input := call.Arguments
	if agents.IsSecondBrainTool(call.Name) {
		var args map[string]json.RawMessage
		_ = json.Unmarshal(input, &args)
		input, _ = json.Marshal(agents.LoggedToolArgs(call.Name, args))
	}
	output := result.Text
	if status == agentsession.StatusOK && !agents.ToolResultShareable(call.Name) {
		output = "" // staff-only data (SePay, reports) stays in the chat that asked
	}
	rec.Event(agentsession.Event{Kind: agentsession.KindTool, Tool: call.Name, Name: name, Status: status,
		Duration: took, Input: input, Output: output})
	if status == agentsession.StatusOK {
		rec.RecordArtifact(call.Name, result.Text)
	}
}

// refusal is a tool result the runtime gives itself, in the MCP server's
// error shape.
func refusal(code, message string) ToolResult {
	b, _ := json.Marshal(map[string]string{"error": code, "message": message})
	return ToolResult{Text: string(b), IsError: true}
}

func capText(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// refusedRequest matches the client errors (bad key, unknown model, bad
// request) that the provider will refuse again.
var refusedRequest = regexp.MustCompile(`\b(400|401|403|404|422)\b`)

func classifyModelError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if msg := err.Error(); refusedRequest.MatchString(msg) && !strings.Contains(msg, "429") {
		return fmt.Errorf("%w: %v", agents.ErrPermanent, err)
	}
	return err
}
