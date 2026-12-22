package agentreview

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentsession"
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
	maxPartRunes    = 5000
	minPartRunes    = 300
	allPartRunes    = 60000 // shared by every agent
	maxToolRunes    = 200
)

// Setup is what an agent is given today: its tools and the blocks of its
// prompt with the guides it can read, as the agent editor's prompt preview
// lists them. The caller builds it with that same preview, so a review never
// has its own idea of which rule reaches which agent.
type Setup struct {
	Name     string
	Audience string
	Tools    []string
	Parts    []agents.PromptPart
}

type setupInput struct {
	ID       string      `json:"id"`
	Name     string      `json:"name"`
	Audience string      `json:"audience,omitempty"`
	Tools    []string    `json:"tools"`
	Parts    []partInput `json:"parts"`
}

type partInput struct {
	Title  string   `json:"title"`
	Source string   `json:"source"`
	When   string   `json:"when,omitempty"`
	Tools  []string `json:"tools,omitempty"`
	Text   string   `json:"text"`
}

type toolInput struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type runInput struct {
	ID         string      `json:"id"`
	Agent      string      `json:"agent"`
	Setup      string      `json:"setup,omitempty"`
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

// reviewInput is the JSON the AI reads: the runs, and what their agents are
// given today.
func reviewInput(tenantID string, runs []Run, hide masker) (string, error) {
	var in struct {
		Setups []setupInput `json:"setups"`
		Tools  []toolInput  `json:"tools"`
		Runs   []runInput   `json:"runs"`
	}
	in.Setups = []setupInput{}
	in.Tools = describeTools(tenantID)
	var setups []*Setup
	for i, run := range runs {
		out := describeRun(runCode(i), run, allStepRunes/len(runs), hide)
		if run.Setup != nil {
			at := slices.Index(setups, run.Setup)
			if at < 0 {
				at, setups = len(setups), append(setups, run.Setup)
			}
			out.Setup = setupCode(at)
		}
		in.Runs = append(in.Runs, out)
	}
	for i, setup := range setups {
		in.Setups = append(in.Setups, describeSetup(setupCode(i), *setup, allPartRunes/len(setups), hide))
	}
	// json.Marshal escapes < and >, so no text can pose as markup.
	raw, err := json.Marshal(in)
	return string(raw), err
}

func describeSetup(code string, s Setup, runes int, hide masker) setupInput {
	out := setupInput{ID: code, Name: hide.mask(s.Name), Audience: s.Audience, Tools: s.Tools, Parts: []partInput{}}
	if out.Tools == nil {
		out.Tools = []string{}
	}
	each := min(maxPartRunes, max(minPartRunes, runes/max(1, len(s.Parts))))
	for _, p := range s.Parts {
		out.Parts = append(out.Parts, partInput{Title: hide.mask(p.Title), Source: p.Source, When: p.When, Tools: p.Tools, Text: clip(hide.mask(p.Text), each)})
	}
	return out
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
