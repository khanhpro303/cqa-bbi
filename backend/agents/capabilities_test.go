package agents

import (
	"slices"
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
)

// Tools the in-app chat has that no given task has, on purpose. A tool that is
// not here works on a task: an assistant is not less able than the chat by
// accident.
var notOnTasks = map[string]string{
	ToolAssignShipment:       "it saves at once: there is no card to confirm on",
	"draft_order_create":     "propose_order, which waits for the giver's approval",
	"draft_order_update":     "propose_order",
	"draft_order_cancel":     "propose_order",
	ToolInternalWorkFind:     "an assistant reads its owner's board with app_read; a company agent is shown nobody's own board",
	ToolInternalWorkPlan:     "it gives colleagues work: only its giver confirms that, in a chat",
	ToolInternalWorkProgress: "it writes at once, in the name of the one who does the work",
	ToolInternalWorkReminder: "it writes to colleagues, and is confirmed in a chat",
	ToolRemember:             "what someone teaches is confirmed in their chat; work saves no memory",
	ToolRecallMemory:         "an assistant is told what its owner taught (handlers.assistantMemory); a company agent, nobody's memory",
	ToolForgetMemory:         "memory is kept by its owner",
	ToolSecondBrainRead:      "the vault is trained in a chat, where each change is confirmed",
	ToolSecondBrainDraft:     "the vault is trained in a chat, where each change is confirmed",
	ToolMyAssistants:         "an assistant gives work to its teammates with delegate_task",
	ToolSaveMyAssistant:      "nobody but the owner makes assistants",
	ToolMyAssistantWork:      "an assistant gives work to its teammates with delegate_task",
	ToolGiveAgentWork:        "delegate_task",
	ToolAppFind:              "app_read; the pages' buttons are confirmed on a card in the chat",
	ToolAppDo:                "the pages' buttons are confirmed on a card in the chat",
	ToolDrawChart:            "the chart is drawn in the chat; a task makes a file",
}

// A tool is ticked, or the harness brings it and the catalog says when. A new
// one cannot be hidden in silence.
func TestNoAbilityIsHiddenInSilence(t *testing.T) {
	for _, tool := range Catalog() {
		if !tool.Hidden && len(tool.Comes) > 0 {
			t.Errorf("%s is ticked, and comes by itself (%v)", tool.Name, tool.Comes)
		}
		if tool.Hidden && len(tool.Comes) == 0 {
			t.Errorf("%s is hidden from every agent: offer it, or say when it comes (Comes)", tool.Name)
		}
		if tool.TasksOnly && !tool.Tasks {
			t.Errorf("%s works on tasks only, and not on tasks", tool.Name)
		}
	}
}

// What the catalog says of a tool that comes by itself is what the harness does.
func TestComesSaysWhatTheHarnessDoes(t *testing.T) {
	company := Agent{Options: Options{Delegates: []string{"kho"}}}
	onTask, onOwnTask := company.TaskTools(), Agent{OwnerUserID: "user"}.TaskTools()
	assigns := Agent{Tools: []string{ToolInternalWorkCommit}}
	for _, tool := range Catalog() {
		if got := slices.Contains(tool.Comes, ComesTask); got != slices.Contains(onTask, tool.Name) {
			t.Errorf("%s: comes with a task = %t", tool.Name, got)
		}
		if got := slices.Contains(tool.Comes, ComesOwnTask); got != (slices.Contains(onOwnTask, tool.Name) && !slices.Contains(onTask, tool.Name)) {
			t.Errorf("%s: comes with an assistant's task = %t", tool.Name, got)
		}
		guide := tool.Name == ToolReadAgentPlaybook
		if got := slices.Contains(tool.Comes, ComesStaffChat); !guide && got != assigns.ComesWithTurn(tool.Name, TierPrivate) {
			t.Errorf("%s: comes with a staff chat = %t", tool.Name, got)
		}
		if got := slices.Contains(tool.Comes, ComesAppChat); tool.Hidden && got != (appChatRules[tool.Name].Mode != AppChatNo) {
			t.Errorf("%s: comes with the in-app chat = %t", tool.Name, got)
		}
		if got := slices.Contains(tool.Comes, ComesGuides); got != guide {
			t.Errorf("%s: comes with the guides = %t", tool.Name, got)
		}
	}
}

// What the in-app chat can do for a member, an agent can be given, and does on
// a task, unless notOnTasks says why not.
func TestAgentsAreNotLessAbleThanTheAppChat(t *testing.T) {
	for _, tool := range Catalog() {
		why, off := notOnTasks[tool.Name]
		if appChatRules[tool.Name].Mode == AppChatNo {
			if off {
				t.Errorf("%s is not in the in-app chat: take it off notOnTasks (%s)", tool.Name, why)
			}
			continue
		}
		if tool.Tasks == off {
			t.Errorf("%s: on tasks = %t, notOnTasks says %q", tool.Name, tool.Tasks, why)
		}
	}
}

// Tools the in-app chat has that a staff member's own Zalo chat with the bot
// has not, on purpose. What is not here is ticked on the bot's agent or comes
// by itself: nobody is told that the bot cannot do something, so what is missing
// by accident ends up as some other tool's work.
var notOnStaffZalo = map[string]string{
	"draft_order_create":  "orders are taken through the cart (order_cart_checkout), which is ticked",
	ToolReadAgentPlaybook: "it comes with the guides of the agent that answers",
	ToolReadFile:          "it reads the files of a chat of the app; the bot is given those sent on Zalo",
	ToolDrawChart:         "a Zalo message shows no chart",
	ToolSearchWeb:         "a Zalo chat never ends, and the web is closed to a chat that read customers' data",
}

// What the in-app chat can do for a member, the bot can do for them in their
// own Zalo chat, unless notOnStaffZalo says why not.
func TestStaffZaloIsNotLessAbleThanTheAppChat(t *testing.T) {
	for _, tool := range Catalog() {
		why, off := notOnStaffZalo[tool.Name]
		there := slices.Contains(tool.Comes, ComesStaffChat) ||
			!tool.Hidden && !tool.TasksOnly && slices.Contains(tool.Tiers, TierPrivate)
		if appChatRules[tool.Name].Mode == AppChatNo {
			if off {
				t.Errorf("%s is not in the in-app chat: take it off notOnStaffZalo (%s)", tool.Name, why)
			}
			continue
		}
		if there == off {
			t.Errorf("%s: on staff Zalo = %t, notOnStaffZalo says %q", tool.Name, there, why)
		}
	}
}

// The company's agents may be given what the assistants of its staff may.
func TestCompanyAgentsAndAssistantsArePickedFromOneList(t *testing.T) {
	everything := func(string, string) bool { return true }
	for _, tool := range PersonalTools(everything) {
		draft := personalDraft("Kho")
		draft.Key, draft.Kind, draft.OwnerUserID, draft.Audience, draft.Tools = "kho", "", "", AudienceStaff, []string{tool.Name}
		saved, err := Normalize(draft)
		if err != nil || !slices.Contains(saved.TaskTools(), tool.Name) {
			t.Errorf("%s: a company agent has %v on a task, %v", tool.Name, saved.TaskTools(), err)
		}
	}
}

// On a task each tool takes the rights the in-app chat asks for, so a member's
// assistant never reads for them what the chat would refuse.
func TestTasksAskForNoLessThanTheAppChat(t *testing.T) {
	for _, tool := range Catalog() {
		rule := appChatRules[tool.Name]
		if !tool.Tasks || rule.Mode == AppChatNo {
			continue
		}
		switch tool.Name {
		case "search_products", "search_product_variants", "inventory_by_sku", "inventory_by_line", "lookup_incoming_stock":
			continue // stock and prices have no page: whoever may give work may ask
		}
		for _, role := range []string{"member", "admin"} {
			for _, held := range [][]string{nil, {"orders:r"}, {"crm:r"}, {"orders:r", "crm:r"}, {"jobs:r", "crm:r"}, {"jobs:w", "jobs:r", "crm:r"},
				{"dropship:r"}, {"dropship:w", "dropship:r"}, {"knowledge:r"}, {"ai_agents:r", "orders:r", "crm:r"}} {
				may := func(permission, action string) bool {
					return role == "admin" || slices.Contains(held, permission+":"+action)
				}
				if len(ToolsFor([]string{tool.Name}, may)) == 1 && !rule.Allows(role, may) {
					t.Errorf("%s: a %s with %v has it on a task, not in the in-app chat", tool.Name, role, held)
				}
			}
		}
	}
}

// PermAdmin is no grant anybody can be given: only the roles have it.
func TestPermAdminIsTheRole(t *testing.T) {
	for role, want := range map[string]bool{"owner": true, "admin": true, "member": false, "": false} {
		if got := models.HasMemberPermission(role, `{"orders":"rwd","ai_agents":"rwd"}`, PermAdmin, "r"); got != want {
			t.Errorf("%q = %t", role, got)
		}
	}
	if slices.Contains(models.MemberPermissionGroups, PermAdmin) {
		t.Error("the Users page can grant it")
	}
}
