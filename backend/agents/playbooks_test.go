package agents

import (
	"slices"
	"strings"
	"testing"
)

func TestPlaybookPromptContainsIndexWithoutContent(t *testing.T) {
	for _, audience := range []string{AudienceCustomer, AudienceStaff} {
		t.Run(audience, func(t *testing.T) {
			a := Agent{Key: "fixture", Name: "Fixture", Audience: audience, SystemPrompt: "Mô tả vai trò ngắn.",
				Tools: []string{"search_knowledge", ToolReadAgentPlaybook}, Options: Options{Playbooks: map[string]Playbook{
					"service": {Description: "Bảo hành và đổi trả", Content: "Chỉ tải hướng dẫn này khi cần."},
					"orders":  {Description: "Tra cứu đơn hàng", Content: "Chỉ tải quy trình đơn hàng khi cần."},
				}}}
			a, err := Normalize(a)
			if err != nil {
				t.Fatal(err)
			}
			selection := Selection{Agent: a, Team: Team{PersonaPrompt: "Giọng của nhóm."}}
			prompt := selection.SystemPrompt()
			for _, want := range []string{"Giọng của nhóm.", "Mô tả vai trò ngắn.", "read_agent_playbook", "search_knowledge", "Bảo hành và đổi trả"} {
				if !strings.Contains(prompt, want) {
					t.Errorf("missing %q", want)
				}
			}
			if strings.Contains(prompt, "Chỉ tải") || strings.Index(prompt, "- orders") > strings.Index(prompt, "- service") {
				t.Fatal("base prompt exposes content or uses an unstable topic order")
			}
			selection.Agent.Tools = []string{"search_knowledge"}
			if got := selection.SystemPrompt(); got != "Giọng của nhóm.\n\nMô tả vai trò ngắn." {
				t.Fatalf("legacy prompt changed: %q", got)
			}
		})
	}
	if slices.Contains(AllToolNames(), ToolReadAgentPlaybook) || ToolWrites(ToolReadAgentPlaybook) {
		t.Fatal("playbook grant must be explicit and read-only")
	}
}

func TestValidatePlaybooksRejectsLargeRoleAndTopic(t *testing.T) {
	a := Agent{Key: "fixture", Name: "Fixture", Audience: AudienceCustomer, Tools: []string{ToolReadAgentPlaybook},
		Options: Options{Playbooks: map[string]Playbook{"products": {Description: "Sản phẩm", Content: "Hướng dẫn mẫu"}}}}
	a.SystemPrompt = strings.Repeat("ệ", 2001)
	if _, err := Normalize(a); err == nil {
		t.Fatal("allowed a large role prompt with on-demand playbooks")
	}
	a.SystemPrompt = "Vai trò"
	a.Options.Playbooks["products"] = Playbook{Description: "Sản phẩm", Content: strings.Repeat("ệ", 12001)}
	if _, err := Normalize(a); err == nil {
		t.Fatal("allowed a topic exceeding the tool result budget")
	}
}
