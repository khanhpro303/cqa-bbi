package handlers

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/engine"
)

// Nothing about a tool is worded in the code any more: each tool a bot is
// given has a text on the AI Engine page, and each text there words a tool
// some bot is given.
func TestEveryToolIsWordedInAIEngine(t *testing.T) {
	served := map[string]bool{}
	for surface, tools := range toolTextSurfaces(t, toolTextFixture) {
		if strings.HasPrefix(surface, "prompt/") {
			continue
		}
		for _, tool := range tools {
			served[tool.Name] = true
		}
	}
	worded := map[string]bool{}
	for _, p := range engine.TaskPrompts() {
		for _, name := range p.DescribesTools {
			worded[name] = true
			if !served[name] {
				t.Errorf("%s words %s, which no bot is given", p.Key, name)
			}
		}
	}
	for name := range served {
		if !worded[name] {
			t.Errorf("no text on the AI Engine page words %s", name)
		}
	}
}

// The parts of a tool text the code owns name arguments, values and result
// fields. Each must still exist: in the schema of a tool it describes, or as a
// word the code writes or reads. A renamed field fails here instead of leaving
// the bots with a description of a tool that is gone.
func TestToolTextsNameWhatTheCodeHas(t *testing.T) {
	schemas := map[string]string{}
	for _, tools := range [][]erpMCPTool{
		erpMCPListedTools(toolTextFixture, agents.TierPublic, false, false), erpMCPListedTools(toolTextFixture, agents.TierPrivate, false, false),
		erpMCPOrderTools, reconciliationMCPTools(), salesMissionMCPTools(), dongNghiepMCPTools(), internalGroupMCPTools(), agentMemoryMCPTools(),
		assistantMCPTools(), secondBrainTools(true), {customerEmailMCPTool(""), customerMessageMCPTool(), chartMCPTool(), shipmentMCPTool("")}, shipmentStaffMCPTools(""),
		{staffAppFindTool(appPageModules), staffAppDoTool(appPageActions), staffGiveWorkTool(), staffAppCommitTool()},
	} {
		for _, tool := range tools {
			raw, _ := json.Marshal(tool.InputSchema)
			schemas[tool.Name] += string(raw)
		}
	}
	for _, spec := range agenttask.Specs() {
		raw, _ := json.Marshal(spec.Schema)
		schemas[spec.Name] += string(raw)
	}
	source := productionWords(t)
	word := regexp.MustCompile(`[A-Za-z0-9]+(?:_[A-Za-z0-9]+)+|\b[a-z_]+=`)
	for _, p := range engine.TaskPrompts() {
		if len(p.DescribesTools) == 0 {
			continue
		}
		text := p.Instructions
		if p.Kind == engine.TaskKindTool {
			text = engine.DefaultToolText(p.Key, nil)
		}
		for _, name := range word.FindAllString(text, -1) {
			name = strings.TrimSuffix(name, "=")
			known := source[name] || slices.ContainsFunc(p.DescribesTools, func(tool string) bool { return strings.Contains(schemas[tool], `"`+name+`"`) })
			if !known && !slices.Contains(toolTextLooseNames, p.Key+": "+name) {
				t.Errorf("%s names %q, which no tool it describes has", p.Key, name)
			}
		}
	}
}

// toolTextLooseNames were already loose when the texts moved out of the code,
// kept word for word. Correcting one changes what a bot reads, so it is a
// change of its own.
var toolTextLooseNames = []string{
	engine.PromptToolSePayGuide + ": list_bank_accounts", // sepay_list_bank_accounts
}

// productionWords is every quoted name in the backend's code, apart from the
// tests and the prompts themselves.
func productionWords(t *testing.T) map[string]bool {
	t.Helper()
	// "name", 'name', `name`, "[MARKER]", "name,omitempty", \"name\" inside a string, [MARKER] inside a longer one, and a closing </tag>.
	quoted := regexp.MustCompile("[\"`'][[]?([A-Za-z0-9_]+)(?:]|,[a-z]+)?[\"`'=]|\\\\\"([a-z0-9_]+)\\\\\"|\\[([A-Z_]+)\\\\?\\]|</([a-z_]+)>")
	words := map[string]bool{}
	for _, marker := range []string{engine.HumanReviewMarker, engine.GuestVerificationMarker} {
		words[strings.Trim(marker, "[]")] = true
	}
	err := filepath.WalkDir("../..", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			if entry != nil && entry.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return err
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, "task_prompts") {
			return nil
		}
		raw, err := os.ReadFile(path)
		for _, m := range quoted.FindAllStringSubmatch(string(raw), -1) {
			for _, name := range m[1:] {
				words[name] = true
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return words
}

// The limits a text quotes are the ones the code keeps.
func TestToolTextsQuoteTheCodesLimits(t *testing.T) {
	texts := map[string]string{}
	for _, spec := range agenttask.Specs() {
		texts[spec.Name] = spec.Words(nil)
	}
	for key, want := range map[string]string{
		engine.PromptToolLookupOrder:  fmt.Sprintf("tối đa %d ngày mỗi lần", maxOrderLookupDays),
		engine.PromptToolSearchWebApp: appChatWebMCPTool(nil).Description,
		engine.PromptToolSearchWeb:    texts[agents.ToolSearchWeb],
	} {
		if got := engine.DefaultToolText(key, nil); !strings.Contains(got, want) {
			t.Errorf("%s = %q\nthe code: %q", key, got, want)
		}
	}
}
