package handlers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/sepay"
)

var updateToolTexts = flag.Bool("update-tool-texts", false, "rewrite testdata/tool_texts.json with what the bots read now")

// toolText is one tool as a model reads it. Schema is the digest of its
// arguments, whose own words stay in the code.
type toolText struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Schema      string `json:"schema,omitempty"`
}

func newToolText(name, description string, schema map[string]any) toolText {
	raw, _ := json.Marshal(schema)
	return toolText{Name: name, Description: description, Schema: fmt.Sprintf("%x", sha256.Sum256(raw))[:16]}
}

// toolTextServer stands for the ERP MCP server behind the in-app chat.
type toolTextServer struct{ tools []ai.ToolSpec }

func (s toolTextServer) ListTools(context.Context, string, native.Auth) ([]ai.ToolSpec, error) {
	return slices.Clone(s.tools), nil
}

func (toolTextServer) CallTool(context.Context, string, native.Auth, string, json.RawMessage) (native.ToolResult, error) {
	return native.ToolResult{}, nil
}

func toolTextsOf(tools []erpMCPTool) []toolText {
	out := make([]toolText, 0, len(tools))
	for _, tool := range tools {
		out = append(out, newToolText(tool.Name, tool.Description, tool.InputSchema))
	}
	return out
}

func toolTextsOfSpecs(specs []ai.ToolSpec) []toolText {
	out := make([]toolText, 0, len(specs))
	for _, spec := range specs {
		out = append(out, newToolText(spec.Name, spec.Description, spec.Parameters))
	}
	return out
}

func toolTextSpecs(tools []erpMCPTool) []ai.ToolSpec {
	out := make([]ai.ToolSpec, 0, len(tools))
	for _, tool := range tools {
		out = append(out, ai.ToolSpec{Name: tool.Name, Description: tool.Description, Parameters: tool.InputSchema})
	}
	return out
}

// toolTextFixture is a company that edited nothing.
const toolTextFixture = "fixture"

var dayInText = regexp.MustCompile(`\d{4}-\d{2}-\d{2}`)

// digest stands for the rules in the prompts, which are long and mostly
// edited in AI Engine. It leaves out the day they name.
func digest(text string) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(dayInText.ReplaceAllString(text, "<ngày>"))))
}

// toolTextSurfaces is everything the bots are told about their tools, by who
// reads it: each security tier of the ERP MCP server (Zalo OA, personal Zalo
// and Internbot, native and Langflow agents), the turns that get more tools
// (staff chats, tasks, sales missions, SePay), the in-app chat (web and
// Telegram), the guide tool mapping, and the lookup rules in the prompts.
func toolTextSurfaces(t *testing.T, tenant string) map[string][]toolText {
	t.Helper()
	texts := engine.LoadToolTexts(t.Context(), tenant)
	toolTextsOf := func(tools []erpMCPTool) []toolText { return toolTextsOf(wordTools(texts, tools)) }
	visible := shipmentToolVisible
	shipmentToolVisible = func(string) bool { return true }
	t.Cleanup(func() { shipmentToolVisible = visible })

	surfaces := map[string][]toolText{}
	for _, tier := range []string{agents.TierPublic, agents.TierPrivate} {
		surfaces["erp-mcp/"+tier] = toolTextsOf(erpMCPListedTools(tenant, tier, false, false))
		surfaces["erp-mcp-preview/"+tier] = toolTextsOf(erpMCPListedTools(tenant, tier, true, true))
		surfaces["b2b-promotions/"+tier] = []toolText{{Name: agents.ToolB2BPromotions, Description: engine.PromotionAdvice(tenant, tier)}}
		var mapped []toolText
		for name, description := range mcpToolDescriptions(tenant, tier) {
			mapped = append(mapped, toolText{Name: name, Description: description})
		}
		slices.SortFunc(mapped, func(a, b toolText) int { return strings.Compare(a.Name, b.Name) })
		surfaces["guide-mapping/"+tier] = mapped
	}
	surfaces["reconciliation"] = toolTextsOf(reconciliationMCPTools())
	surfaces["sales-missions"] = toolTextsOf(salesMissionMCPTools())
	surfaces["internal-work"] = toolTextsOf(dongNghiepMCPTools())
	surfaces["internal-work/group"] = toolTextsOf(groupWorkMCPTools())
	surfaces["internal-groups"] = toolTextsOf(internalGroupMCPTools())
	surfaces["customer-email"] = toolTextsOf([]erpMCPTool{customerEmailMCPTool(tenant)})
	surfaces["customer-message"] = toolTextsOf([]erpMCPTool{customerMessageMCPTool()})
	surfaces["staff-app"] = toolTextsOf([]erpMCPTool{staffAppFindTool(appPageModules), staffAppDoTool(appPageActions), staffGiveWorkTool(), staffAppCommitTool()})
	surfaces["memory"] = toolTextsOf(agentMemoryMCPTools())
	surfaces["assistants"] = toolTextsOf(assistantMCPTools())
	surfaces["second-brain/zalo"] = toolTextsOf(secondBrainTools(true))
	staffDrive := wordTools(texts, []erpMCPTool{knowledgeMCPTool(tenant), staffDriveMCPTool()})
	describeSearchDriveToo(texts, staffDrive)
	for i := range staffDrive {
		staffDrive[i].words = nil // worded, with the line that sends one tool on to the other
	}
	surfaces["staff-drive"] = toolTextsOf(staffDrive)
	surfaces["second-brain/app"] = toolTextsOf(secondBrainTools(false))
	surfaces["app-read"] = toolTextsOf([]erpMCPTool{appReadMCPTool(appReadModules())})
	surfaces["work-suggestions"] = toolTextsOfSpecs([]ai.ToolSpec{lookSuggestTool(texts)})
	surfaces["chart"] = toolTextsOf([]erpMCPTool{chartMCPTool()})
	surfaces["sepay"] = toolTextsOfSpecs(append(sepay.Tools(texts), agents.SePayReportToolSpec(texts)))

	var taskTools, everyTool []string
	for _, spec := range agenttask.Specs() {
		taskTools = append(taskTools, spec.Name)
	}
	for _, info := range agents.Catalog() {
		everyTool = append(everyTool, info.Name)
	}
	surfaces["task-run"] = toolTextsOf(visibleAgentTaskMCPTools(mcpTurn{permissions: &engine.GroupPermissionContext{
		TenantID: tenant, AgentType: agents.TierPrivate, AgentKey: "fixture", AgentTaskID: "task", AgentTools: taskTools}}))

	erp := erpMCPListedTools(tenant, agents.TierPrivate, false, false)
	erp = append(erp, agentMemoryMCPTools()...)
	erp = append(erp, appReadMCPTool(appReadModules()), chartMCPTool())
	chat := &appChatTools{erp: toolTextServer{toolTextSpecs(wordTools(texts, erp))}, person: workspacePerson{tenantID: tenant},
		scope: engine.GroupPermissionContext{TenantID: tenant, AgentTools: everyTool}}
	chat.person.role = "owner"
	listed, err := chat.ListTools(t.Context(), tenant, native.Auth{})
	if err != nil {
		t.Fatal(err)
	}
	listed = slices.DeleteFunc(listed, func(spec ai.ToolSpec) bool { return spec.Name == agents.ToolAppFind || spec.Name == agents.ToolAppDo })
	surfaces["in-app-chat"] = toolTextsOfSpecs(append(listed, appPageFindTool(texts, appPageModules), appPageDoTool(texts, appPageActions)))

	rules := func(name string, p engine.GroupPermissionContext, draft bool) {
		p.TenantID = tenant
		p.Groups = []engine.GroupPermission{{GroupID: "private_bot", Resources: []engine.ResourcePermission{
			{Resource: "products", IsEnabled: true, ScopeType: "all"}, {Resource: "inventory", IsEnabled: true, ScopeType: "all"},
			{Resource: "orders", IsEnabled: true, ScopeType: "all"}, {Resource: "debt", IsEnabled: true, ScopeType: "all"}}}}
		_, prompt := engine.AddERPLookupInstructions("", "nền", &p, draft, engine.PromotionAdvice(tenant, p.AgentType))
		surfaces["prompt/"+name] = []toolText{{Name: "rules", Description: digest(prompt)},
			{Name: "guide:san-pham", Description: digest(engine.ProductLookupGuide(&p, draft))},
			{Name: "guide:don-hang", Description: digest(engine.OrderLookupGuide(&p, draft))},
			{Name: "guide:cong-no", Description: digest(engine.DebtLookupGuide(&p, draft))}}
	}
	rules("oa-customer", engine.GroupPermissionContext{AgentType: agents.TierPublic, CustomerCode: "S001"}, false)
	rules("oa-staff", engine.GroupPermissionContext{AgentType: agents.TierPrivate}, false)
	rules("personal-zalo-customer", engine.GroupPermissionContext{AgentType: agents.TierPublic, CustomerCode: "S001", PersonalZalo: true}, false)
	rules("personal-zalo-staff", engine.GroupPermissionContext{AgentType: agents.TierPrivate, PersonalZalo: true}, false)
	rules("internbot", engine.GroupPermissionContext{AgentType: agents.TierPublic, CustomerCode: "S001", PersonalZalo: true}, true)
	rules("task", engine.GroupPermissionContext{AgentType: agents.TierPrivate, AgentTaskID: "task", AgentKey: "fixture", AgentTools: everyTool}, false)
	surfaces["prompt/sepay"] = []toolText{{Name: "rules", Description: agents.SePayPrompt(texts, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))}}
	surfaces["prompt/arrivals"] = []toolText{{Name: "classify", Description: texts.Text(engine.PromptToolArrivalClassify, nil)},
		{Name: "review", Description: texts.Text(engine.PromptToolArrivalReview, nil)}, {Name: "answer", Description: texts.Text(engine.PromptToolArrivalAnswer, nil)}}
	surfaces["prompt/catalog-images"] = []toolText{{Name: "rules", Description: texts.Text(engine.PromptToolCatalogImageRules, nil)}}
	surfaces["prompt/task-run"] = []toolText{{Name: "rules", Description: agenttask.Guide(t.Context(), tenant)}}
	surfaces["sepay-replies"] = toolTextsOfSpecs(sepay.ReplyTools(texts))
	_, noPromotions := engine.PromotionTurnGuidance{}.AddFallback(tenant, "", "nền")
	surfaces["prompt/before-the-turn"] = []toolText{{Name: "agent", Description: agents.Selection{Agent: agents.Agent{TenantID: tenant, SystemPrompt: "nền"}}.SystemPrompt()},
		{Name: "guest-complaints-only", Description: engine.GuestComplaintOnlyPrompt(tenant)},
		{Name: "no-dealer-code", Description: engine.GuestPromotionGuide(tenant)}, {Name: "no-promotions", Description: noPromotions},
		{Name: "past-work", Description: texts.Text(engine.PromptToolPastWorkRules, nil)}, {Name: "kiotviet", Description: texts.Text(engine.PromptToolKiotVietRule, nil)},
	}
	for _, p := range engine.TaskPrompts() {
		// The fixed part of the debt prompt is only shown: its lookup builds
		// its own rules, above.
		if len(p.ToolRules()) > 0 && p.Key != engine.PromptDebtLookup {
			surfaces["prompt/ai-engine"] = append(surfaces["prompt/ai-engine"], toolText{Name: p.Key, Description: digest(engine.TaskPromptText(tenant, p.Key))})
		}
	}
	return surfaces
}

// lookupRulesOfEveryGrant digests the lookup rules of every kind of turn, by
// tier and place: each customer scope, channel, set of tools and resources.
func lookupRulesOfEveryGrant(tenant string) []toolText {
	lookups := []string{"search_products", "search_product_variants", "inventory_by_line", "inventory_by_sku", "lookup_order", "lookup_debt", "lookup_customer_debt", engine.ToolLookupIncomingStock}
	toolSets := [][]string{lookups, lookups[:2], lookups[2:4], {"search_products", "inventory_by_sku"}}
	for _, tool := range lookups {
		toolSets = append(toolSets, []string{tool})
	}
	var out []toolText
	for _, tier := range []string{agents.TierPublic, agents.TierPrivate} {
		for _, place := range []string{"chat", "task", "app"} {
			var all strings.Builder
			for _, customers := range [][]string{nil, {"S001"}, {"S001", "S002"}} {
				for _, tools := range toolSets {
					for _, resources := range [][]string{{"products", "inventory", "orders", "debt"}, {"products"}, {"inventory"}, {"orders"}, {"debt"}} {
						for mode := range 4 {
							personal, draft := mode&1 != 0, mode&2 != 0
							p := engine.GroupPermissionContext{TenantID: tenant, AgentType: tier, AgentKey: "fixture", AgentTools: tools, PersonalZalo: personal, CustomerCodes: customers}
							if len(customers) == 1 {
								p.CustomerCode = customers[0]
							}
							switch place {
							case "task":
								p.AgentTaskID = "task"
							case "app":
								p.AppChatTurnID = "turn"
							}
							group := engine.GroupPermission{GroupID: "private_bot"}
							for _, resource := range resources {
								group.Resources = append(group.Resources, engine.ResourcePermission{Resource: resource, IsEnabled: true, ScopeType: "all"})
							}
							p.Groups = []engine.GroupPermission{group}
							input, prompt := engine.AddERPLookupInstructions("hỏi", "", &p, draft, "khuyến mãi")
							fmt.Fprintln(&all, customers, tools, resources, personal, draft, input, prompt,
								engine.OrderLookupGuide(&p, draft), engine.DebtLookupGuide(&p, draft), engine.ProductLookupGuide(&p, draft))
						}
					}
				}
			}
			out = append(out, toolText{Name: tier + "/" + place, Description: digest(all.String())})
		}
	}
	return out
}

// toolTextRecord is one text and the surfaces that read it.
type toolTextRecord struct {
	toolText
	ReadBy []string `json:"read_by"`
}

// toolTextRecords is the snapshot: each surface's tools in order, and every
// distinct text once.
type toolTextRecords struct {
	Surfaces map[string][]string `json:"surfaces"`
	Texts    []toolTextRecord    `json:"texts"`
}

func recordToolTexts(surfaces map[string][]toolText) toolTextRecords {
	out := toolTextRecords{Surfaces: map[string][]string{}}
	at := map[string]int{}
	for _, surface := range slices.Sorted(maps.Keys(surfaces)) {
		for _, tool := range surfaces[surface] {
			out.Surfaces[surface] = append(out.Surfaces[surface], tool.Name)
			key, _ := json.Marshal(tool)
			i, seen := at[string(key)]
			if !seen {
				i = len(out.Texts)
				at[string(key)] = i
				out.Texts = append(out.Texts, toolTextRecord{toolText: tool})
			}
			out.Texts[i].ReadBy = append(out.Texts[i].ReadBy, surface)
		}
	}
	slices.SortStableFunc(out.Texts, func(a, b toolTextRecord) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// The app's own words for every tool, as each bot reads them, are kept in
// testdata/tool_texts.json: a change there is a change in what the bots are
// told, so it shows in the diff of the pull request that makes it. After a
// deliberate one: go test ./api/handlers -run TestToolTexts -update-tool-texts
func TestToolTextsAreWhatTheBotsRead(t *testing.T) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", " ")
	surfaces := toolTextSurfaces(t, toolTextFixture)
	surfaces["prompt/every-grant"] = lookupRulesOfEveryGrant(toolTextFixture)
	if err := encoder.Encode(recordToolTexts(surfaces)); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("testdata", "tool_texts.json")
	if *updateToolTexts {
		if err := os.WriteFile(path, buffer.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(buffer.Bytes(), want) {
		return
	}
	had, now := strings.Split(string(want), "\n"), strings.Split(buffer.String(), "\n")
	for i := range now {
		if i >= len(had) || now[i] != had[i] {
			t.Errorf("line %d of what the bots read changed\n now: %s", i+1, now[i])
			if i < len(had) {
				t.Errorf("had: %s", had[i])
			}
			break
		}
	}
	t.Error("the bots would read other words than testdata/tool_texts.json")
}
