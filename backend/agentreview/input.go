package agentreview

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/engine"
)

// What the AI reads, in characters. The shares keep a review of ten long
// runs about the size of one of three.
const (
	maxRequestRunes = 3000
	maxAnswerRunes  = 3000
	maxStepRunes    = 1500
	minStepRunes    = 200
	maxSteps        = 60
	allStepRunes    = 60000 // shared by every run
	allGuideRunes   = 40000 // shared by every agent
	maxRoleRunes    = 6000
	maxToolRunes    = 200
	maxBuiltinRunes = 1200
)

type agentInput struct {
	Name     string       `json:"name"`
	Audience string       `json:"audience,omitempty"`
	Role     string       `json:"role,omitempty"`
	Tools    []string     `json:"tools"`
	Guides   []guideInput `json:"guides,omitempty"`
}

type guideInput struct {
	Topic string `json:"topic"`
	Text  string `json:"text"`
}

type ruleInput struct {
	Title string   `json:"title"`
	Text  string   `json:"text"`
	Tools []string `json:"tools,omitempty"`
}

type toolInput struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type runInput struct {
	ID         string      `json:"id"`
	Agent      string      `json:"agent"`
	Channel    string      `json:"channel,omitempty"`
	Asker      string      `json:"asker,omitempty"`
	Status     string      `json:"status"`
	Error      string      `json:"error,omitempty"`
	Request    string      `json:"request"`
	Steps      []stepInput `json:"steps"`
	StepsGone  bool        `json:"steps_no_longer_kept,omitempty"`
	StepsCut   bool        `json:"steps_cut,omitempty"`
	FinalReply string      `json:"answer"`
}

type stepInput struct {
	Kind   string `json:"kind"`
	Tool   string `json:"tool,omitempty"`
	Status string `json:"status,omitempty"`
	Error  string `json:"error,omitempty"`
	Input  string `json:"input,omitempty"`
	Output string `json:"output,omitempty"`
	Text   string `json:"text,omitempty"`
}

// reviewInput is the JSON the AI reads: the runs and what their agents were
// given. It reads settings only; in particular it does not go through
// Plan.Guides, which can start a new tool mapping in the background.
func reviewInput(ctx context.Context, tenantID string, runs []Run, hide masker) (string, error) {
	var in struct {
		Agents []agentInput `json:"agents"`
		Rules  []ruleInput  `json:"rules"`
		Tools  []toolInput  `json:"tools"`
		Runs   []runInput   `json:"runs"`
	}
	in.Agents, in.Rules = []agentInput{}, []ruleInput{}
	var used []agents.Agent
	seen := map[string]bool{}
	for _, run := range runs {
		id := run.Session.Agent.ID
		if seen[id] {
			continue
		}
		seen[id] = true
		a, ok, err := agentOf(ctx, tenantID, id)
		if err != nil {
			return "", err
		}
		if ok {
			used = append(used, a)
		}
	}
	for _, a := range used {
		in.Agents = append(in.Agents, describeAgent(a, allGuideRunes/len(used)))
	}
	rules, err := rulesInForce(ctx, tenantID, used)
	if err != nil {
		return "", err
	}
	in.Rules = append(in.Rules, rules...)
	in.Tools = describeTools(tenantID)
	for i, run := range runs {
		in.Runs = append(in.Runs, describeRun(runCode(i), run, allStepRunes/len(runs), hide))
	}
	// json.Marshal escapes < and >, so no text can pose as markup.
	raw, err := json.Marshal(in)
	return string(raw), err
}

func describeAgent(a agents.Agent, guideRunes int) agentInput {
	out := agentInput{Name: a.Name, Audience: a.Audience, Role: clip(a.SystemPrompt, maxRoleRunes), Tools: a.Tools}
	if out.Tools == nil {
		out.Tools = []string{}
	}
	topics := make([]string, 0, len(a.Options.Playbooks))
	for topic := range a.Options.Playbooks {
		topics = append(topics, topic)
	}
	slices.Sort(topics)
	for _, topic := range topics {
		book := a.Options.Playbooks[topic]
		out.Guides = append(out.Guides, guideInput{Topic: topic + ": " + book.Description, Text: clip(book.Content, guideRunes/len(topics))})
	}
	return out
}

// rulesInForce are the tenant's section rules and the built-in tool rules
// that reach one of these agents.
func rulesInForce(ctx context.Context, tenantID string, used []agents.Agent) ([]ruleInput, error) {
	reaches := func(tools []string) bool {
		return len(tools) == 0 || slices.ContainsFunc(used, func(a agents.Agent) bool { return slices.ContainsFunc(tools, a.HasTool) })
	}
	var out []ruleInput
	custom, err := engine.SectionRules(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	for _, r := range custom {
		if reaches(r.Tools) {
			out = append(out, ruleInput{Title: r.Title, Text: r.Value, Tools: r.Tools})
		}
	}
	for _, p := range engine.TaskPrompts() {
		scope, tools := agents.TaskPromptScope(p.Key)
		if scope != "tool" || !reaches(tools) {
			continue
		}
		if text := clip(engine.TaskPromptInstructions(tenantID, p.Key), maxBuiltinRunes); text != "" {
			out = append(out, ruleInput{Title: p.Title, Text: text, Tools: tools})
		}
	}
	return out, nil
}

// describeTools lists every tool an agent can be given, with the start of
// what the MCP server says about it.
func describeTools(tenantID string) []toolInput {
	var public, private map[string]string
	if agents.ToolDescriptions != nil {
		public, private = agents.ToolDescriptions(tenantID, agents.TierPublic), agents.ToolDescriptions(tenantID, agents.TierPrivate)
	}
	out := []toolInput{}
	for _, t := range agents.Catalog() {
		if t.Hidden {
			continue
		}
		text := public[t.Name]
		if text == "" {
			text = private[t.Name]
		}
		out = append(out, toolInput{Name: t.Name, Description: clip(strings.Join(strings.Fields(text), " "), maxToolRunes)})
	}
	return out
}

func describeRun(code string, run Run, stepRunes int, hide masker) runInput {
	s := run.Session
	text := func(v string, n int) string { return clip(hide.mask(v), n) }
	out := runInput{
		ID: code, Agent: s.Agent.Name, Status: s.Status, Error: text(s.Error, maxStepRunes),
		Request: text(s.Brief, maxRequestRunes), FinalReply: text(s.Answer, maxAnswerRunes),
		Steps: []stepInput{}, StepsGone: s.StepsPruned,
	}
	if out.Agent == "" {
		out.Agent = s.Agent.Key
	}
	if out.Request == "" {
		out.Request = text(s.Title, maxRequestRunes)
	}
	if s.Channel != nil {
		out.Channel = s.Channel.Type
	}
	if s.Requester != nil {
		out.Asker = s.Requester.Kind
	}
	// The request and the answer are already above.
	events := slices.DeleteFunc(slices.Clone(run.Events), func(e agentsession.EventView) bool {
		return e.Kind == agentsession.KindRequest || e.Kind == agentsession.KindAnswer
	})
	if len(events) > maxSteps {
		events, out.StepsCut = events[:maxSteps], true
	}
	if len(events) == 0 {
		return out
	}
	each := min(maxStepRunes, max(minStepRunes, stepRunes/len(events)))
	for _, e := range events {
		out.Steps = append(out.Steps, stepInput{
			Kind: e.Kind, Tool: e.Tool, Status: e.Status, Error: text(e.Name, minStepRunes),
			Input: text(inputText(e.Input), each/3), Output: text(e.Output, each), Text: text(e.Text, each),
		})
	}
	return out
}

func inputText(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(raw)
}
