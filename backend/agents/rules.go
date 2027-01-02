package agents

import (
	"context"
	"log"
	"slices"
	"strings"

	"github.com/vietbui/chat-quality-agent/engine"
)

// Every task prompt in the AI Engine registry (engine.TaskPrompts) falls in
// one of five kinds, and a test keeps the lists below complete:
//
//   - standalonePrompts run their own AI call (classifiers, summaries,
//     matchers). Agents do not change them.
//   - sharedRules are added to the answering bot's prompt on every turn
//     their condition holds, whatever the agent: they are about the chat
//     (handover, group, customer card, session), not about a tool.
//   - toolRules are added only when the answering agent has a tool they
//     are about, so a debt agent is not taught stock rules it cannot use.
//   - tool texts (engine.TaskKindTool) word an MCP tool in a tool list, for
//     the agents that have it. Each names its tools itself (toolNeed).
//   - messageTemplates are not prompts: the code sends them to people as is
//     (engine.TaskKindMessage), so agents never add them to a prompt.

// ruleNeed is the tools that make a rule relevant: any tool named, or any
// tool of a catalog group.
type ruleNeed struct {
	tools  []string
	groups []string
}

const toolSearchKnowledge = "search_knowledge"

var (
	needProducts   = ruleNeed{groups: []string{ToolGroupProducts}}
	needKnowledge  = ruleNeed{tools: []string{toolSearchKnowledge}}
	needComplaints = ruleNeed{tools: []string{ToolComplaintRecord}}
	needCart       = ruleNeed{tools: []string{"order_cart_update", "order_cart_view", "order_cart_checkout", "order_cart_clear"}}
)

var toolRules = map[string]ruleNeed{
	engine.PromptMissingDataRules:    needProducts,
	engine.PromptPublicStockRules:    needProducts,
	engine.PromptProductAdvice:       needProducts,
	engine.PromptProductLookup:       {tools: []string{"search_products", "search_product_variants", "inventory_by_line", "inventory_by_sku"}},
	engine.PromptPublicOrderLookup:   {tools: []string{ToolLookupOrder}},
	engine.PromptDebtLookup:          {tools: []string{"lookup_debt", ToolLookupCustomerDebt}},
	engine.PromptB2BPromotions:       {tools: []string{ToolB2BPromotions}},
	engine.PromptOrderCart:           needCart,
	engine.PromptOrderPricesHidden:   needCart,
	engine.PromptReconciliationSkill: {groups: []string{ToolGroupReconciliation}},
	engine.PromptSalesMissionGuide:   {groups: []string{ToolGroupSales}},
	// Đồng nghiệp: assigning and following up internal work by chat.
	engine.PromptInternalWorkGuide:     {groups: []string{ToolGroupInternalWork}},
	engine.PromptInternalWorkUnlinked:  {groups: []string{ToolGroupInternalWork}},
	engine.PromptInternalWorkQuoted:    {groups: []string{ToolGroupInternalWork}},
	engine.PromptInternalWorkGroup:     {groups: []string{ToolGroupInternalWork}},
	engine.PromptInternalWorkInternbot: {groups: []string{ToolGroupInternalWork}},
	// The pre-loaded customer data: only the answers of these read tools.
	engine.PromptSalesCustomerContext: {tools: SalesContextTools},

	// Placing, adding to or editing an order: the bot looks the items up or
	// writes the draft, so a bot without product or order tools (a sales
	// agent with only its mission tools) is not taught it.
	engine.PromptOrderRequest: {groups: []string{ToolGroupProducts, ToolGroupOrders}},
	// Stock-by-attribute follow-ups need the product tools.
	engine.PromptZaloStockFollowUp: needProducts,

	engine.PromptKnowledgeImages:   needKnowledge,
	engine.PromptPZKnowledgeImages: needKnowledge,
	engine.PromptGuestKnowledge:    needKnowledge,
	// Evidence rules for document answers: only agents that search documents.
	engine.PromptKnowledgeGrounding: needKnowledge,
	// The search_knowledge tool description: the MCP server lists the tool
	// only to agents that have it.
	engine.PromptKnowledgeTool: needKnowledge,
	// Comes in the answer of second_brain_read, not in a bot's prompt.
	engine.PromptSecondBrainSkill: {tools: []string{ToolSecondBrainRead, ToolSecondBrainDraft}},
	// Tool descriptions of the recommender: listed only to agents that
	// have the tool.
	engine.PromptRecommendTool:       {tools: []string{ToolRecommendProducts}},
	engine.PromptPurchaseHistoryTool: {tools: []string{ToolPurchaseHistory}},
	// The lookup_delivery tool description.
	engine.PromptDeliveryTool: {tools: []string{ToolLookupDelivery}},
	// The lookup_shipment tool description and its "van-chuyen" guide.
	engine.PromptShipmentTool:  {tools: []string{ToolLookupShipment}},
	engine.PromptShipmentGuide: {tools: []string{ToolLookupShipment}},
	// The staff shipment tools' descriptions.
	engine.PromptShipmentAssignTool: {tools: []string{ToolAssignShipment}},
	engine.PromptShipmentDraftTool:  {tools: []string{ToolDraftShipment}},
	// How the email_customer tool writes to a customer.
	engine.PromptCustomerEmailTool: {tools: []string{ToolEmailCustomer}},
	// The lookup_payment_account tool description.
	engine.PromptPaymentAccountTool: {tools: []string{ToolLookupPaymentAccount}},

	engine.PromptComplaintBot:            needComplaints,
	engine.PromptComplaintStaff:          needComplaints,
	engine.PromptPZComplaintRules:        needComplaints,
	engine.PromptPZComplaintGroup:        needComplaints,
	engine.PromptPZHandoverComplaintLead: needComplaints,
	engine.PromptPZGuestComplaint:        needComplaints,
	engine.PromptPZStaffNoCode:           needComplaints,
	engine.PromptPZStaffCode:             needComplaints,
	engine.PromptPZStaffConfirmed:        needComplaints,
	engine.PromptPZStaffGroup:            needComplaints,
}

var sharedRules = []string{
	engine.PromptUnansweredHandover,
	engine.PromptZaloFollowUp,
	engine.PromptZaloQuietEnding,
	engine.PromptZaloClosingEnding,
	engine.PromptGroupAssistant,
	engine.PromptChatMemoryContext,
	// The files the person sent in the chat: added when there are some.
	engine.PromptChatFiles,
	// What staff taught the AI (agentmemory): added on staff turns, whatever the agent.
	engine.PromptAgentMemoryContext,
	// The staff member's personal assistants: added when the turn may run them.
	engine.PromptMyAssistants,
	engine.PromptMyAssistantFiles,
	engine.PromptMyAssistantSchedules,
	// Files, web and tagged agents: added in the in-app chat alone.
	engine.PromptAppChatAbilities,
	// The customer conversation a chat was opened beside, there alone.
	engine.PromptAppChatConversation,
	// The suggestion a chat was opened to do, there alone.
	engine.PromptAppChatSuggestion,
	engine.PromptPZDirectTurn,
	engine.PromptPZNoERP,
	engine.PromptPZHandover,
	// What a staff member asks of the app, in their own chat alone.
	engine.PromptStaffAppTurn,
	engine.PromptPZInternbotDraft,
	engine.PromptPZInternbotRecent,
	engine.PromptPZInternbotStaffDraft,
	engine.PromptPZInternbotStaffRecent,
	engine.PromptPZGuestChannelLead,
}

var messageTemplates = []string{
	engine.PromptZaloScopeWaitMessage,
	engine.PromptPZInternbotFrame,
	engine.PromptPZInternbotHandover,
	engine.PromptPZInternbotStaffHandover,
	engine.PromptAIFailureAlert,
	engine.PromptSePayTransferAlert,
	engine.PromptSePayReplyAnswer,
	engine.PromptInternalWorkAlert,
	engine.PromptInternalWorkAssignedMessage,
	engine.PromptInternalWorkReminderMessage,
	engine.PromptInternalWorkDueReminder,
	engine.PromptInternalWorkUnchanged,
	engine.PromptInternalWorkManagerProgress,
	engine.PromptInternalWorkManagerDue,
	engine.PromptMyAssistantAsks,
	engine.PromptMyAssistantDone,
	engine.PromptMyAssistantCustomerDraft,
	engine.PromptCustomerEmailFrame,
	engine.PromptCustomerEmailReadBack,
	engine.PromptCustomerMessageReadBack,
	engine.PromptCustomerMessageCancelReadBack,
	engine.PromptCustomerMessageLong,
	engine.PromptCustomerMessageSame,
	engine.PromptStaffActionReadBack,
	engine.PromptMyAssistantScheduled,
	engine.PromptReconSendZaloText,
	engine.PromptReconSendEmailSubject,
	engine.PromptReconSendEmailText,
	engine.PromptSalesMissionAlert,
	engine.PromptSalesRouterHint,
	engine.PromptSalesOpeningQuestion,
	engine.PromptSalesMissionQuestion,
	engine.PromptSalesMissionAck,
	engine.PromptSalesAgentTemplate,
	engine.PromptSalesAgentClearanceTemplate,
	engine.PromptSalesAgentConsultativeTemplate,
	engine.PromptSalesTeamTemplate,
	engine.PromptSalesMissionNoteTemplate,
	engine.PromptSalesMissionLoyalTemplate,
	engine.PromptOrderDebtHoldConfirm,
	engine.PromptOrderDebtHoldClosing,
	engine.PromptOrderDebtHoldStaff,
	engine.PromptOrderClosing,
	engine.PromptCRMCampaignOfferDraft,
	engine.PromptCRMCampaignOfferImageCaption,
	engine.PromptCRMCampaignBroadcastDraft,
	engine.PromptCRMCampaignBroadcastImageCaption,
	engine.PromptCRMCampaignDebtDraft,
	engine.PromptReconSendInternbotDraft,
	engine.PromptAgentMemoryGuardAlert,
	engine.PromptAgentMemoryGuardAlertMore,
}

var standalonePrompts = []string{
	engine.PromptChatMemorySummary,
	engine.PromptChatMemoryProfile,
	engine.PromptChatMemoryIssues,
	engine.PromptIntentClassifier,
	engine.PromptStaffSenderIntent,  // added to the 1:1 classifier's prompt
	engine.PromptBusinessScope,      // added to the classifiers' prompts
	engine.PromptMyAssistantsIntent, // added to the 1:1 classifier's prompt
	engine.PromptSecondBrainIntent,  // likewise
	engine.PromptStaffDriveIntent,   // likewise
	engine.PromptStaffLawIntent,     // likewise
	engine.PromptAgentRouter,
	engine.PromptAgentGuideToolMapper,
	engine.PromptAgentRunReview,
	engine.PromptGroupClassifier,
	engine.PromptZaloHandoverContext,
	engine.PromptPZInternbotCollection,
	engine.PromptPZInternbotHandoverDraft,
	engine.PromptPZInternbotWork,
	engine.PromptInternalWork,
	engine.PromptInternalWorkStream,
	engine.PromptInternalWorkTitle,
	engine.PromptInternalWorkDueLevel,
	engine.PromptWorkSuggestions,
	engine.PromptWorkSuggestionMatch,
	engine.PromptCasualReply,
	engine.PromptInventoryKeyword,
	engine.PromptImageReader,
	engine.PromptAssistantFileReader,
	engine.PromptComplaintMatch,
	engine.PromptZaloProductDefect,
	engine.PromptComplaintPhotos,
	engine.PromptComplaintTitle,
	engine.PromptAppChatTitle,
	engine.PromptAgentSessionTitle,
	engine.PromptProductCodeMatch,
	engine.PromptAttributeMatch,
	engine.PromptOrderApproval,
	engine.PromptSePayReplyReader,
	engine.PromptKnowledgeSummary,
	engine.PromptKnowledgeImageCaption,
	engine.PromptOpsReportDigest,
	engine.PromptOpsReportZaloOverview,
	engine.PromptOpsReportMessengerNote,
	engine.PromptCRMGroupCustomerMatch,
	engine.PromptCRMCampaignOffer,
	engine.PromptReconSendZaloAI,
	engine.PromptReconSendEmailAI,
	engine.PromptSalesMissionFollowup,
	engine.PromptSalesMissionOpening,
	engine.PromptSalesOpeningChoice,
	engine.PromptSalesCustomerSummary,
	engine.AITaskCustomerLocation,
	engine.PromptAgentMemoryGuard,
}

// toolNeed is the tools that make a task prompt relevant: a tool rule's, or
// the tools a tool text describes.
func toolNeed(prompt engine.TaskPrompt) (ruleNeed, bool) {
	if prompt.Kind == engine.TaskKindTool {
		return ruleNeed{tools: prompt.DescribesTools}, true
	}
	need, ok := toolRules[prompt.Key]
	return need, ok
}

// TaskPromptRunWhen describes the task's existing runtime conditions for the
// AI Engine prompt editor, using the same tool requirements as Plan.UsesRule.
func TaskPromptRunWhen(prompt engine.TaskPrompt) string {
	need, ok := toolNeed(prompt)
	if !ok || prompt.Kind == engine.TaskKindTool { // its own words say who reads it
		return prompt.Description
	}
	names := slices.Concat(need.tools, need.groups)
	return prompt.Description + " Agent cần ít nhất một công cụ hoặc nhóm công cụ sau: " + strings.Join(names, ", ") + "."
}

// UsesRule reports whether the task prompt key belongs in the answering
// agent's prompt this turn as far as tools go: shared rules always, tool rules
// when the agent has a tool they are about. Callers still check the rule's
// own condition (a customer turn, a verified sender, a channel setting).
func (p Plan) UsesRule(key string) bool {
	if p.Mode != ModeAgent {
		return false
	}
	need, ok := toolRules[key]
	if !ok {
		return true
	}
	a := p.Selection.Agent
	for _, t := range need.tools {
		if a.HasTool(t) {
			return true
		}
	}
	for _, g := range need.groups {
		if a.HasToolGroup(g) {
			return true
		}
	}
	return false
}

// PromptPart is one block of a bot prompt, named for the prompt preview.
type PromptPart struct {
	// Key is the AI Engine task prompt key, or "rule:<id>" for a section rule.
	Key   string `json:"key"`
	Title string `json:"title"`
	// Source: "shared" (every bot), "tool" (the agent has Tools), "custom"
	// (a section rule of the tenant), "agent", "context" (added only when
	// the turn has it), "guide" (the guide index, and guides the agent
	// reads on demand).
	Source string   `json:"source"`
	Tools  []string `json:"tools,omitempty"`
	// When says when the part is added, for the parts that depend on the
	// turn (empty: every turn).
	When string `json:"when,omitempty"`
	Text string `json:"text"`
	// rules are the section rules the guide index lists, with their text
	// (Plan.Setup).
	rules []PromptPart
}

// taskPromptPart is the AI Engine rule key of a bot prompt, as the tenant
// wrote it.
func taskPromptPart(tenantID, key string) PromptPart {
	prompt, _ := engine.LookupTaskPrompt(key)
	source, tools := "shared", []string(nil)
	if need, ok := toolRules[key]; ok {
		source, tools = "tool", ruleTools(need)
	}
	return PromptPart{Key: key, Title: prompt.Title, Source: source, Tools: tools, Text: strings.TrimSpace(engine.TaskPromptText(tenantID, key))}
}

// ReplyGuideParts are the blocks every chat path adds after the agent's own
// prompt and its tool rules: the follow-up rules (the stock part only for an
// agent that can look stock up), the order request rules for one with
// product or order tools, and the tenant's section rules that apply to the
// agent. A signed plan (ForGrant) gets the rules about the tools of its
// grant. Zalo OA, personal Zalo and the test consoles all build them here,
// so a test turn reads what a real one does. allowQuiet: see
// engine.ZaloReplyGuide; personalZalo adds the section rules of the
// personal Zalo section.
func (p Plan) ReplyGuideParts(tenantID string, allowQuiet, personalZalo bool) []PromptPart {
	if p.Mode != ModeAgent {
		return nil
	}
	if p.signed != nil {
		p.Selection.Agent.Tools = p.signed.tools // this copy of the plan only
	}
	part := func(key string) PromptPart { return taskPromptPart(tenantID, key) }
	onDemand := p.readsGuides()
	inline := func(key string) bool {
		return p.UsesRule(key) && !(onDemand && slices.Contains(inlineOnlyRules, key))
	}
	parts := []PromptPart{part(engine.PromptZaloFollowUp)}
	if inline(engine.PromptZaloStockFollowUp) {
		parts = append(parts, part(engine.PromptZaloStockFollowUp))
	}
	ending := engine.PromptZaloClosingEnding
	if allowQuiet {
		ending = engine.PromptZaloQuietEnding
	}
	parts = append(parts, part(ending))
	if inline(engine.PromptOrderRequest) {
		parts = append(parts, part(engine.PromptOrderRequest))
	}
	rules := p.sectionRules(tenantID, personalZalo)
	for _, rule := range rules {
		// On demand, a rule about tools is a guide (Plan.Guides).
		if onDemand && p.sectionRuleIsGuide(rule) {
			continue
		}
		parts = append(parts, PromptPart{Key: "rule:" + rule.ID, Title: rule.Title, Source: "custom", Tools: rule.Tools, Text: rule.Text()})
	}
	guides := p.guidesOf(tenantID, rules)
	if index := GuideIndex(guides); index != "" {
		parts = append(parts, PromptPart{Key: GuideIndexKey, Title: "Mục lục hướng dẫn nghiệp vụ (đọc khi cần qua MCP)", Source: "guide", Text: index, rules: ruleGuides(guides)})
	}
	return slices.DeleteFunc(parts, func(part PromptPart) bool { return part.Text == "" })
}

// GuideIndexKey is the reply guide part that lists the agent's guides.
const GuideIndexKey = "agent_guides"

// ReplyGuide is ReplyGuideParts as prompt text (JoinReplyGuide).
func (p Plan) ReplyGuide(tenantID string, allowQuiet, personalZalo bool) string {
	return JoinReplyGuide(p.ReplyGuideParts(tenantID, allowQuiet, personalZalo))
}

// JoinReplyGuide joins reply guide parts into prompt text. The follow-up
// rule and its ending stay one block, as before they became editable.
func JoinReplyGuide(parts []PromptPart) string {
	var b strings.Builder
	for i, part := range parts {
		if i > 0 {
			if strings.HasPrefix(part.Key, "chatbot_zalo_") {
				b.WriteString("\n")
			} else {
				b.WriteString("\n\n")
			}
		}
		b.WriteString(part.Text)
	}
	return b.String()
}

// sectionRules are the tenant's section rules that apply to this bot: rules
// of the personal Zalo section only on personal Zalo, and a rule gated by
// tools only when the agent has one of them.
func (p Plan) sectionRules(tenantID string, personalZalo bool) []engine.TaskPromptRule {
	rules, err := engine.SectionRules(context.Background(), tenantID)
	if err != nil {
		log.Printf("[agents] load section rules tenant=%s: %v", tenantID, err)
		return nil
	}
	return slices.DeleteFunc(rules, func(r engine.TaskPromptRule) bool {
		return (r.Group == SectionPersonalZalo && !personalZalo) || !p.HasAnyTool(r.Tools)
	})
}

// HasAnyTool reports whether the answering agent has one of tools; an empty
// list is every agent.
func (p Plan) HasAnyTool(tools []string) bool {
	return p.Mode == ModeAgent && (len(tools) == 0 || slices.ContainsFunc(tools, p.Selection.Agent.HasTool))
}

// SectionPersonalZalo is the AI Engine section of the personal Zalo prompts:
// its section rules apply only to personal Zalo turns.
const SectionPersonalZalo = "personal_zalo"

// sectionRuleGroups are the AI Engine sections that take section rules: the
// sections of the bot rules (a test keeps them in step with the rule table).
var sectionRuleGroups = []string{"chatbot", SectionPersonalZalo, "complaints", "sales"}

// SectionRuleGroups lists the AI Engine sections that take section rules.
func SectionRuleGroups() []string { return slices.Clone(sectionRuleGroups) }

func validSectionRule(group string, tools []string) bool {
	if !slices.Contains(sectionRuleGroups, group) {
		return false
	}
	for _, t := range tools {
		if _, ok := LookupTool(t); !ok {
			return false
		}
	}
	return true
}

func init() { engine.SectionRuleValidator = validSectionRule }

// ruleTools lists the tools that unlock a rule: the named tools, then the
// visible tools of the named groups.
func ruleTools(need ruleNeed) []string {
	out := slices.Clone(need.tools)
	for _, g := range need.groups {
		for _, info := range Catalog() {
			if info.Group == g && !info.Hidden && !slices.Contains(out, info.Name) {
				out = append(out, info.Name)
			}
		}
	}
	return out
}

// TaskPromptScope says how a task prompt reaches the AI, for the AI Engine
// page: "shared" (added to every answering bot), "tool" (added when the
// agent has one of tools), "standalone" (its own AI call) or "message"
// (text sent to people as is).
func TaskPromptScope(key string) (scope string, tools []string) {
	prompt, _ := engine.LookupTaskPrompt(key)
	if need, ok := toolNeed(prompt); ok {
		return "tool", ruleTools(need)
	}
	switch {
	case slices.Contains(sharedRules, key):
		return "shared", nil
	case slices.Contains(messageTemplates, key):
		return "message", nil
	}
	return "standalone", nil
}

// ToolRules maps each tool to the AI Engine rules it adds to an agent's
// prompt, for the agent editor. The texts that word the tool itself are not
// among them.
func ToolRules() map[string][]string {
	out := map[string][]string{}
	for _, prompt := range engine.TaskPrompts() {
		if need, ok := toolRules[prompt.Key]; ok {
			for _, t := range ruleTools(need) {
				out[t] = append(out[t], prompt.Key)
			}
		}
	}
	for t := range out {
		slices.Sort(out[t])
	}
	return out
}

// KeepCandidates narrows the agents the coordinator may pick to those keep
// accepts, for a turn only some of them can serve (an unverified guest can
// only be answered from documents). The agent the plan holds stays when
// kept, else the team default when kept, else the first kept candidate. When
// no candidate is kept the plan is left as it was and false is returned.
func (p *Plan) KeepCandidates(keep func(Agent) bool) bool {
	if p.Mode != ModeAgent {
		return false
	}
	var kept []Agent
	for _, a := range p.Selection.Candidates {
		if keep(a) {
			kept = append(kept, a)
		}
	}
	if len(kept) == 0 {
		return false
	}
	p.Selection.Candidates = kept
	if keep(p.Selection.Agent) {
		return true
	}
	p.Selection.Agent, p.Selection.Reason = kept[0], "first_member"
	for _, a := range kept {
		if a.ID == p.Selection.Team.DefaultAgentID {
			p.Selection.Agent, p.Selection.Reason = a, "team_default"
			break
		}
	}
	return true
}

// AnswersFromDocuments reports whether an agent can answer from the
// knowledge base (search_knowledge).
func AnswersFromDocuments(a Agent) bool {
	return a.HasTool(toolSearchKnowledge)
}

// KeepGuestCandidates limits a guest turn to document search and, when enabled
// for Personal Zalo, complaint recording.
func (p *Plan) KeepGuestCandidates(complaints bool) bool {
	return p.KeepCandidates(func(a Agent) bool {
		return AnswersFromDocuments(a) || (complaints && a.HasTool(ToolComplaintRecord))
	})
}

// GuestTurn is what a plan gives the turn of an unverified guest.
type GuestTurn struct {
	// Rules are the guest rules around Prompt.
	Rules engine.GuestKnowledgeRules
	// Prompt is what the answering agent adds to them: its own prompt, then
	// the shared reply rules every chat reads (ReplyGuideParts), led by the
	// line that keeps all of it inside the guest rules above. "" without an
	// agent.
	Prompt string
	// Setup is all of the above, for the run to record (WithSetup).
	Setup Setup
}

// GuestTurn is the turn of an unverified guest signed with g. Zalo OA,
// personal Zalo (live and Internbot drafts) and the document test console all
// build a guest turn here; each channel adds its own blocks after it.
func (p Plan) GuestTurn(g *engine.GroupPermissionContext, allowQuiet bool) GuestTurn {
	p = p.ForGrant(g)
	out := GuestTurn{Rules: engine.GuestKnowledgeRules{Knowledge: p.UsesRule(engine.PromptGuestKnowledge)}}
	var rules []PromptPart
	read := func(key string) string {
		rules = append(rules, taskPromptPart(g.TenantID, key))
		return rules[len(rules)-1].Text
	}
	switch {
	case out.Rules.Knowledge:
		out.Rules.Prompt = read(engine.PromptGuestKnowledge)
		if p.UsesRule(engine.PromptProductAdvice) {
			out.Rules.Prompt += "\n\n" + read(engine.PromptProductAdvice)
		}
	case g.Complaints:
		out.Rules.Prompt = engine.GuestComplaintOnlyPrompt(g.TenantID)
		rules = append(rules, PromptPart{Key: "guest_complaint_only", Title: "Chỉ tiếp nhận khiếu nại (agent không có tài liệu)", Source: "shared", Text: out.Rules.Prompt})
	}
	if g.Complaints {
		out.Rules.Complaint = read(engine.PromptPZGuestComplaint)
	}
	reply := p.ReplyGuideParts(g.TenantID, allowQuiet, g.PersonalZalo)
	if prompt := joinGuide(p.BasePrompt(), JoinReplyGuide(reply)); prompt != "" {
		out.Prompt = read(engine.PromptPZGuestChannelLead) + "\n" + prompt
	}
	rules = append(rules, reply...)
	if out.Rules.Knowledge {
		images := engine.PromptKnowledgeImages
		if g.PersonalZalo {
			images = engine.PromptPZKnowledgeImages
		}
		out.Rules.Images = read(images)
		rules = append(rules, PromptPart{Key: "b2b_promotion_fallback", Title: "Khi chưa tra được khuyến mãi B2B", Source: "shared", Text: engine.GuestPromotionGuide(g.TenantID)})
	}
	out.Setup = p.Setup(g.AgentType, allowQuiet, g.PersonalZalo, rules)
	out.Setup.Guest = true
	return out
}
