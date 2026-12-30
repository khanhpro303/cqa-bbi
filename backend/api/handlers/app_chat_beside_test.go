package handlers

import (
	"testing"

	"github.com/vietbui/chat-quality-agent/agents"
)

// Work beside a conversation asks which it is about when it could reach the
// web, through whoever it is given on to.
func TestSearchesWeb(t *testing.T) {
	agent := func(id string, tools []string, delegates ...string) agents.Agent {
		return agents.Agent{ID: id, IsActive: true, Audience: agents.AudienceStaff, Runtime: agents.RuntimeNative, Tools: tools, Options: agents.Options{Delegates: delegates}}
	}
	web := []string{"search_knowledge", agents.ToolSearchWeb}
	off := agent("off", web)
	off.IsActive = false
	team := []agents.Agent{
		agent("web", web),
		agent("plain", []string{"search_knowledge"}),
		agent("lead", nil, "plain", "web"),
		agent("head", nil, "lead"),
		agent("loop", nil, "circle"),
		agent("circle", nil, "loop", "gone"),
		off,
		agent("over-off", nil, "off"),
	}
	for id, want := range map[string]bool{
		"web": true, "lead": true, "head": true,
		"plain": false, "loop": false, "off": false, "over-off": false, "unknown": false,
	} {
		if got := searchesWeb(team, id); got != want {
			t.Errorf("%s reaches the web = %v, want %v", id, got, want)
		}
	}
}
