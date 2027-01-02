package agentreview

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/legalrag"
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
	// Guest is what the agent is given for an unverified guest.
	Guest bool
	Tools []string
	Parts []agents.PromptPart
}

type setupInput struct {
	ID       string      `json:"id"`
	Name     string      `json:"name"`
	Audience string      `json:"audience,omitempty"`
	Guest    bool        `json:"guest,omitempty"`
	Tools    []string    `json:"tools"`
	Parts    []partInput `json:"parts"`
}

// What a run's setup was when it ran: today's, one of pastInput, or not known.
const (
	setupSame    = "same"
	setupUnknown = "unknown"
)

// pastInput is how the setup of a run differed from today's. A field that is
// absent did not differ.
type pastInput struct {
	ID    string    `json:"id"`
	Agent string    `json:"agent"`
	Tools *[]string `json:"tools,omitempty"`
	// RunsOn is the runtime, provider and model.
	RunsOn        *string         `json:"runs_on,omitempty"`
	KnowledgeTags *[]string       `json:"knowledge_tags,omitempty"`
	Options       *agents.Options `json:"options,omitempty"`
	// Parts were worded differently or have been removed since.
	Parts []partInput `json:"parts,omitempty"`
	// Added are the titles of parts the run did not have.
	Added     []string `json:"added_since,omitempty"`
	AgentGone bool     `json:"agent_gone,omitempty"`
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
	SetupThen  string      `json:"setup_then"`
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

// reviewInput is the JSON the AI reads: the runs, what their agents are given
// today, and how that differed when they ran.
func reviewInput(tenantID string, runs []Run, hide masker) (string, error) {
	var in struct {
		Setups []setupInput `json:"setups"`
		Past   []pastInput  `json:"past_setups"`
		Tools  []toolInput  `json:"tools"`
		Runs   []runInput   `json:"runs"`
	}
	in.Past = []pastInput{}
	in.Setups = []setupInput{}
	in.Tools = describeTools(tenantID)
	var setups []*Setup
	then := map[[2]*agents.Setup]string{}
	for i, run := range runs {
		out := describeRun(runCode(i), run, allStepRunes/len(runs), hide)
		if run.Setup != nil {
			at := slices.Index(setups, run.Setup)
			if at < 0 {
				at, setups = len(setups), append(setups, run.Setup)
			}
			out.Setup = setupCode(at)
		}
		pair := [2]*agents.Setup{run.AtRun, run.Now}
		if then[pair] == "" {
			then[pair] = setupUnknown
			if run.AtRun != nil {
				then[pair] = setupSame
				if past, differs := describePast(*run.AtRun, run.Now, allPartRunes/len(runs), hide); differs {
					past.ID = pastCode(len(in.Past))
					in.Past, then[pair] = append(in.Past, past), past.ID
				}
			}
		}
		out.SetupThen = then[pair]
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
	out := setupInput{ID: code, Name: hide.mask(s.Name), Audience: s.Audience, Guest: s.Guest, Tools: s.Tools, Parts: []partInput{}}
	if out.Tools == nil {
		out.Tools = []string{}
	}
	each := min(maxPartRunes, max(minPartRunes, runes/max(1, len(s.Parts))))
	for _, p := range s.Parts {
		out.Parts = append(out.Parts, describePart(p, each, hide))
	}
	return out
}

func describePart(p agents.PromptPart, runes int, hide masker) partInput {
	return partInput{Title: hide.mask(p.Title), Source: p.Source, When: p.When, Tools: p.Tools, Text: hide.clip(p.Text, runes)}
}

// describePast says how was, the setup of a run, differs from now's; now is
// nil when the agent is gone, and then everything it had is told.
func describePast(was agents.Setup, now *agents.Setup, runes int, hide masker) (pastInput, bool) {
	out := pastInput{Agent: hide.mask(was.Agent.Name), AgentGone: now == nil}
	if now == nil {
		now = &agents.Setup{}
	}
	if tools := was.Tools(); !slices.Equal(tools, now.Tools()) {
		out.Tools = &tools
	}
	if on := runsOn(was.Agent); on != runsOn(now.Agent) {
		out.RunsOn = &on
	}
	if !slices.Equal(was.Agent.KnowledgeTags, now.Agent.KnowledgeTags) {
		tags := append([]string{}, was.Agent.KnowledgeTags...)
		out.KnowledgeTags = &tags
	}
	if options := ownOptions(was.Agent); inputText(options) != inputText(ownOptions(now.Agent)) {
		out.Options = &options
	}
	today := map[string]agents.PromptPart{}
	for _, p := range now.Parts() {
		today[p.Key] = p
	}
	var changed []agents.PromptPart
	for _, p := range was.Parts() {
		same, ok := today[p.Key]
		delete(today, p.Key)
		if !ok || p.Text != same.Text || p.Title != same.Title || !slices.Equal(p.Tools, same.Tools) {
			changed = append(changed, p)
		}
	}
	each := min(maxPartRunes, max(minPartRunes, runes/max(1, len(changed))))
	for _, p := range changed {
		out.Parts = append(out.Parts, describePart(p, each, hide))
	}
	for _, p := range now.Parts() {
		if _, added := today[p.Key]; added && !out.AgentGone {
			out.Added = append(out.Added, hide.mask(p.Title))
		}
	}
	return out, out.AgentGone || out.Tools != nil || out.RunsOn != nil || out.KnowledgeTags != nil || out.Options != nil ||
		len(out.Parts) > 0 || len(out.Added) > 0
}

func runsOn(a agents.Agent) string {
	return strings.Join(strings.Fields(a.Runtime+" "+a.Provider+" "+a.Model+" "+a.LangflowFlowID), " ")
}

// ownOptions are the options without the playbooks, which are parts.
func ownOptions(a agents.Agent) agents.Options {
	a.Options.Playbooks = nil
	return a.Options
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
		// No advice to tick what this server cannot serve.
		if t.Hidden || t.Name == agents.ToolSearchLaw && !legalrag.Configured() {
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
