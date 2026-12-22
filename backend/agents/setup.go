package agents

import (
	"context"
	"encoding/json"
	"log"
	"maps"
	"slices"
	"strings"

	"github.com/vietbui/chat-quality-agent/agentsession"
)

// Setup is what an agent was given for a turn: the agent as planned, the
// prompt it spoke from, the reply rules and the tools it was signed with. It
// is made of what the turn already read, and holds nothing from the chat.
//
// Left out: the built-in lookup, advice, image and promotion rules, which are
// written for each turn (the customer's grant, the day, the message), and the
// flow and model that answered, which the run itself records.
type Setup struct {
	Tier string `json:"tier"`
	// TeamID is the team whose voice is in Prompt.
	TeamID string `json:"team_id,omitempty"`
	// AllowQuiet and PersonalZalo pick the reply rules (Plan.ReplyGuideParts).
	AllowQuiet   bool `json:"allow_quiet,omitempty"`
	PersonalZalo bool `json:"personal_zalo,omitempty"`
	// Guest is the turn of an unverified guest (Plan.GuestTurn): Rules then
	// open with the guest rules.
	Guest bool `json:"guest,omitempty"`
	// SignedTools are the tools of the turn: the agent's, less what this
	// person may not use, with the ones the harness adds.
	SignedTools []string `json:"signed_tools"`
	Agent       Agent    `json:"agent"`
	Prompt      string   `json:"prompt"`
	// Rules are the reply rules of the prompt and the section rules the
	// agent could read on demand.
	Rules []PromptPart `json:"rules"`
}

// Setup is the setup of a turn of the plan. reply are its ReplyGuideParts, as
// read for the prompt.
func (p Plan) Setup(tier string, allowQuiet, personalZalo bool, reply []PromptPart) Setup {
	out := Setup{
		Tier: tier, TeamID: p.Selection.voice().ID, AllowQuiet: allowQuiet, PersonalZalo: personalZalo,
		SignedTools: []string{}, Agent: p.Selection.Agent, Prompt: strings.TrimSpace(p.BasePrompt()), Rules: []PromptPart{},
	}
	// The coordinator reads the description, not the agent, and a sales
	// mission adds the customer's own work to it for one turn (WithSales).
	out.Agent.Description = ""
	for _, part := range reply {
		out.Rules = append(append(out.Rules, part), part.rules...)
	}
	return out
}

// WithSetup records s on the run its agent starts under ctx, with the tools
// the turn is signed with.
func WithSetup(ctx context.Context, s Setup) context.Context {
	return agentsession.WithSetup(ctx, s.Agent.ID, s.Agent.Key, func(signedTools []string) string {
		s := s
		s.SignedTools = append([]string{}, signedTools...)
		raw, err := json.Marshal(s)
		if err != nil {
			log.Printf("[agents] describe the setup of agent %s: %v", s.Agent.Key, err)
			return ""
		}
		return string(raw)
	})
}

// Tools are the agent's tools the turn was signed with.
func (s Setup) Tools() []string {
	return slices.DeleteFunc(append([]string{}, s.Agent.Tools...), func(tool string) bool { return !slices.Contains(s.SignedTools, tool) })
}

// ReadsGuides reports whether the turn could read guides on demand.
func (s Setup) ReadsGuides() bool { return slices.Contains(s.SignedTools, ToolReadAgentPlaybook) }

// Parts are the texts of the setup: the prompt, the rules and, on a turn that
// could read them, the agent's own playbooks.
func (s Setup) Parts() []PromptPart {
	out := append([]PromptPart{{Key: "agent", Title: "Prompt của agent", Source: "agent", Text: s.Prompt}}, s.Rules...)
	if !s.ReadsGuides() {
		return out
	}
	books := s.Agent.Options.Playbooks
	for _, key := range slices.Sorted(maps.Keys(books)) {
		out = append(out, PromptPart{Key: "playbook:" + key, Title: books[key].Description, Source: "guide", Tools: books[key].Tools, Text: books[key].Content})
	}
	return out
}

// ruleGuides are the section rules among guides, with their text.
func ruleGuides(guides []Guide) []PromptPart {
	var out []PromptPart
	for _, g := range guides {
		if g.rule != "" {
			out = append(out, PromptPart{Key: "guide:" + g.Key, Title: g.Summary, Source: "guide", Tools: g.JITTools, Text: g.rule})
		}
	}
	return out
}
