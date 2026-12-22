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

// Setup is what an agent is given: its tools and the blocks of its prompt with
// the guides it can read, as the agent editor's prompt preview lists them, and
// what it runs on. The caller builds it with that same preview, so a review
// never has its own idea of which rule reaches which agent. Its JSON is the
// text a run's setup is kept as (agentsession.SetupSource).
type Setup struct {
	Name          string              `json:"name"`
	Audience      string              `json:"audience"`
	Tier          string              `json:"tier"`
	TeamID        string              `json:"team_id,omitempty"`
	Runtime       string              `json:"runtime"`
	FlowID        string              `json:"flow_id,omitempty"`
	Provider      string              `json:"provider,omitempty"`
	Model         string              `json:"model,omitempty"`
	Tools         []string            `json:"tools"`
	KnowledgeTags []string            `json:"knowledge_tags"`
	Options       agents.Options      `json:"options"`
	Parts         []agents.PromptPart `json:"parts"`
}

type setupInput struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Audience string `json:"audience,omitempty"`
	// AtRun says the setup is the one the runs had, not today's.
	AtRun bool        `json:"at_run"`
	Tools []string    `json:"tools"`
	Parts []partInput `json:"parts"`
	Now   *nowInput   `json:"now,omitempty"`
}

// nowInput is what changed in a setup since the runs that had it.
type nowInput struct {
	AgentGone bool        `json:"agent_gone,omitempty"`
	Tools     []string    `json:"tools,omitempty"`
	Parts     []partInput `json:"parts,omitempty"`
	Removed   []string    `json:"removed,omitempty"`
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

// reviewInput is the JSON the AI reads: the runs, what their agents were given
// and what changed in that since.
func reviewInput(tenantID string, runs []Run, hide masker) (string, error) {
	var in struct {
		Setups []setupInput `json:"setups"`
		Tools  []toolInput  `json:"tools"`
		Runs   []runInput   `json:"runs"`
	}
	in.Setups = []setupInput{}
	in.Tools = describeTools(tenantID)
	type given struct{ setup, now *Setup }
	var setups []given
	for i, run := range runs {
		out := describeRun(runCode(i), run, allStepRunes/len(runs), hide)
		if g := (given{run.Setup, run.Now}); g != (given{}) {
			at := slices.Index(setups, g)
			if at < 0 {
				at, setups = len(setups), append(setups, g)
			}
			out.Setup = setupCode(at)
		}
		in.Runs = append(in.Runs, out)
	}
	for i, g := range setups {
		in.Setups = append(in.Setups, describeSetup(setupCode(i), g.setup, g.now, allPartRunes/len(setups), hide))
	}
	// json.Marshal escapes < and >, so no text can pose as markup.
	raw, err := json.Marshal(in)
	return string(raw), err
}

// describeSetup describes the setup the runs had and what changed since, or
// today's when theirs was not kept. One of the two is set.
func describeSetup(code string, atRun, now *Setup, runes int, hide masker) setupInput {
	s := atRun
	if s == nil {
		s = now
	}
	out := setupInput{ID: code, Name: hide.mask(s.Name), Audience: s.Audience, AtRun: atRun != nil, Tools: s.Tools, Parts: []partInput{}}
	if out.Tools == nil {
		out.Tools = []string{}
	}
	var changed []agents.PromptPart
	if atRun != nil {
		out.Now, changed = setupChanges(*atRun, now, hide)
	}
	each := min(maxPartRunes, max(minPartRunes, runes/max(1, len(s.Parts)+len(changed))))
	describe := func(p agents.PromptPart) partInput {
		return partInput{Title: hide.mask(p.Title), Source: p.Source, When: p.When, Tools: p.Tools, Text: hide.clip(p.Text, each)}
	}
	for _, p := range s.Parts {
		out.Parts = append(out.Parts, describe(p))
	}
	for _, p := range changed {
		out.Now.Parts = append(out.Now.Parts, describe(p))
	}
	return out
}

// setupChanges is how today's setup differs from the one runs had, and the
// parts that are new or worded differently; nil when nothing the AI reads
// changed. now is nil when the agent is gone.
func setupChanges(atRun Setup, now *Setup, hide masker) (*nowInput, []agents.PromptPart) {
	if now == nil {
		return &nowInput{AgentGone: true}, nil
	}
	had, has := map[string]string{}, map[string]bool{}
	for _, p := range atRun.Parts {
		had[p.Key] = p.Text
	}
	var out nowInput
	var changed []agents.PromptPart
	for _, p := range now.Parts {
		has[p.Key] = true
		if text, ok := had[p.Key]; !ok || text != p.Text {
			changed = append(changed, p)
		}
	}
	for _, p := range atRun.Parts {
		if !has[p.Key] {
			out.Removed = append(out.Removed, hide.mask(p.Title))
		}
	}
	if !slices.Equal(atRun.Tools, now.Tools) {
		out.Tools = append([]string{}, now.Tools...)
	}
	if len(changed) == 0 && out.Removed == nil && out.Tools == nil {
		return nil, nil
	}
	return &out, changed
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
	out := runInput{
		ID: code, Agent: hide.mask(s.Agent.Name), Status: s.Status, Error: hide.clip(s.Error, maxStepRunes),
		Request: hide.clip(s.Brief, maxRequestRunes), FinalReply: hide.clip(s.Answer, maxAnswerRunes),
		Steps: []stepInput{}, StepsGone: s.StepsPruned,
	}
	if out.Agent == "" {
		out.Agent = s.Agent.Key
	}
	if out.Request == "" {
		out.Request = hide.clip(s.Title, maxRequestRunes)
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
			Kind: e.Kind, Tool: e.Tool, Status: e.Status, Error: hide.clip(e.Name, minStepRunes),
			Input: hide.clip(inputText(e.Input), each/3), Output: hide.clip(e.Output, each), Text: hide.clip(e.Text, each),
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
