// Package agents runs the chatbot as specialist agents behind a coordinator
// ("Bộ điều phối"). A channel points at a team; the team holds the agents
// that answer through it. Each agent has its own prompt, model, MCP tools and
// knowledge. Who is chatting still decides the security tier (public or
// private) and the data scope, which stay in the signed permission token: an
// agent only narrows the tools its tier already has.
package agents

import (
	"slices"
	"sort"
	"strings"

	"github.com/vietbui/chat-quality-agent/sepay"
)

// Tool groups shown in the configuration UI.
const (
	ToolGroupProducts       = "products"
	ToolGroupOrders         = "orders"
	ToolGroupDebt           = "debt"
	ToolGroupCustomers      = "customers"
	ToolGroupKiotViet       = "kiotviet"
	ToolGroupKnowledge      = "knowledge"
	ToolGroupComplaints     = "complaints"
	ToolGroupReconciliation = "reconciliation"
	ToolGroupSales          = "sales"
	ToolGroupInternalWork   = "internal_work"
	// ToolGroupInternalFinance holds the SePay lookups, which come from the
	// company's SePay connection and not from toolCatalog.
	ToolGroupInternalFinance = "internal_finance"
	// Teamwork: tools of tasks given on the app (package agenttask).
	ToolGroupTeamwork = "teamwork"
	// Memory: the long-term memory every agent has with a staff member
	// (package agentmemory); not ticked, it comes with the staff identity.
	ToolGroupMemory = "memory"
	// ToolGroupAssistants run the sender's personal assistants from chat.
	// Like memory, they come with the turn.
	ToolGroupAssistants = "assistants"
	// ToolGroupApp reads the app's own modules (numbers and lists) for the
	// staff member in the chat, draws charts and gives the company's agents
	// work in the in-app chat. Like memory, it comes with the turn.
	ToolGroupApp = "app"
)

// ToolInfo describes one MCP tool of /mcp/erp/:tenantId for agent settings.
// Writes marks tools that change data or message the customer; a dry-run
// turn (the test console) may not call them.
type ToolInfo struct {
	Name   string   `json:"name"`
	Group  string   `json:"group"`
	Tiers  []string `json:"tiers"`
	Writes bool     `json:"writes"`
	// Hidden tools are not ticked on an agent. Comes says when the harness
	// brings one by itself: a hidden tool with none is a gap, and a test
	// refuses it.
	Hidden bool     `json:"hidden,omitempty"`
	Comes  []string `json:"comes,omitempty"`
	// Tasks marks tools that work in a task given on the app (no chat to
	// ask back in): an agent running a task is offered only these.
	Tasks bool `json:"tasks,omitempty"`
	// TasksOnly marks the ones that answer on a task and in no chat of an
	// agent, so the settings page can say so before one is ticked.
	TasksOnly bool `json:"tasks_only,omitempty"`
	// Suggested marks the ones a suggestion of the day may be done with
	// (package worksuggest): what colleagues wrote led to it, so the tool may
	// reach nobody outside, and the in-app chat puts a card before it.
	Suggested bool `json:"-"`
}

// When the harness brings a tool that nobody ticks (ToolInfo.Comes).
const (
	// ComesTask: every task of an agent; the delegation tools when it has
	// teammates.
	ComesTask = "task"
	// ComesOwnTask: a task of a personal assistant.
	ComesOwnTask = "own_task"
	// ComesStaffChat: the private chat of a verified staff member, each with
	// the rights it takes (Selection.ApplyTo).
	ComesStaffChat = "staff_chat"
	// ComesAppChat: the in-app chat (appChatRules).
	ComesAppChat = "app_chat"
	// ComesGuides: every turn of an agent with guides it opens when needed.
	ComesGuides = "guides"
)

// PermAdmin stands among the permissions a tool takes for being the owner or
// an admin of the workspace, as the page with the same data asks. No member
// can be granted it (models.MemberPermissionGroups).
const PermAdmin = "admin"

var bothTiers = []string{TierPublic, TierPrivate}

// toolCatalog lists every tool the ERP MCP server serves. A test in
// api/handlers keeps it in step with the server's tool list.
var toolCatalog = []ToolInfo{
	{Name: "search_products", Group: ToolGroupProducts, Tiers: bothTiers, Tasks: true},
	{Name: ToolSearchProductByImage, Group: ToolGroupProducts, Tiers: bothTiers},
	{Name: "search_product_variants", Group: ToolGroupProducts, Tiers: bothTiers, Tasks: true},
	{Name: "inventory_by_sku", Group: ToolGroupProducts, Tiers: bothTiers, Tasks: true},
	{Name: "inventory_by_line", Group: ToolGroupProducts, Tiers: bothTiers, Tasks: true},
	{Name: "lookup_incoming_stock", Group: ToolGroupProducts, Tiers: bothTiers, Tasks: true},
	{Name: "lookup_b2b_promotions", Group: ToolGroupProducts, Tiers: bothTiers, Tasks: true},
	{Name: "find_customer", Group: ToolGroupCustomers, Tiers: bothTiers, Tasks: true},
	{Name: "lookup_order", Group: ToolGroupOrders, Tiers: bothTiers, Tasks: true},
	{Name: ToolLookupDelivery, Group: ToolGroupOrders, Tiers: bothTiers, Tasks: true},
	{Name: ToolLookupShipment, Group: ToolGroupOrders, Tiers: bothTiers, Tasks: true},
	{Name: ToolAssignShipment, Group: ToolGroupOrders, Tiers: []string{TierPrivate}, Writes: true},
	{Name: ToolDraftShipment, Group: ToolGroupOrders, Tiers: []string{TierPrivate}, Tasks: true},
	{Name: ToolLookupPaymentAccount, Group: ToolGroupOrders, Tiers: bothTiers, Tasks: true},
	// Not for tasks: a period with no customer reads every customer's ledger.
	{Name: "lookup_debt", Group: ToolGroupDebt, Tiers: bothTiers},
	{Name: ToolLookupCustomerDebt, Group: ToolGroupDebt, Tiers: bothTiers, Tasks: true},
	{Name: ToolDraftDebtReminder, Group: ToolGroupDebt, Tiers: []string{TierPrivate}, Tasks: true},
	{Name: "order_cart_update", Group: ToolGroupOrders, Tiers: bothTiers, Writes: true},
	{Name: "order_cart_view", Group: ToolGroupOrders, Tiers: bothTiers},
	{Name: "order_cart_checkout", Group: ToolGroupOrders, Tiers: bothTiers, Writes: true},
	{Name: "order_cart_clear", Group: ToolGroupOrders, Tiers: bothTiers, Writes: true},
	{Name: "draft_order_create", Group: ToolGroupOrders, Tiers: bothTiers, Writes: true, Hidden: true, Comes: []string{ComesAppChat}},
	{Name: "draft_order_update", Group: ToolGroupOrders, Tiers: bothTiers, Writes: true},
	{Name: "draft_order_cancel", Group: ToolGroupOrders, Tiers: bothTiers, Writes: true},
	{Name: ToolDraftOrderApprove, Group: ToolGroupOrders, Tiers: []string{TierPrivate}, Writes: true},
	{Name: ToolDraftOrderUnapprove, Group: ToolGroupOrders, Tiers: []string{TierPrivate}, Writes: true},
	{Name: "search_knowledge", Group: ToolGroupKnowledge, Tiers: bothTiers, Tasks: true},
	// The company's Google Drive notes (package drivekb). On a task it reads
	// what the person who gave the task may; in a staff member's own Zalo chat
	// with a staff agent of the company, what is open to everyone who works here.
	{Name: ToolSearchDrive, Group: ToolGroupKnowledge, Tiers: []string{TierPrivate}, Tasks: true},
	// Training that vault by chat (second_brain.go): comes with a turn signed
	// for it (Selection.ApplyTo) and with the in-app chat, never ticked.
	{Name: ToolSecondBrainRead, Group: ToolGroupKnowledge, Tiers: []string{TierPrivate}, Hidden: true, Comes: []string{ComesStaffChat, ComesAppChat}},
	{Name: ToolSecondBrainDraft, Group: ToolGroupKnowledge, Tiers: []string{TierPrivate}, Writes: true, Hidden: true, Comes: []string{ComesStaffChat, ComesAppChat}},
	{Name: ToolSecondBrainSave, Group: ToolGroupKnowledge, Tiers: []string{TierPrivate}, Writes: true, Hidden: true, Comes: []string{ComesStaffChat}},
	// Vietnamese law, from the company's own store (package legalrag), for
	// staff: on a task, in the in-app chat and in their own Zalo chats.
	{Name: ToolSearchLaw, Group: ToolGroupKnowledge, Tiers: []string{TierPrivate}, Tasks: true},
	// The web, through the company's Firecrawl account, when its owner lets
	// tasks use it.
	{Name: ToolSearchWeb, Group: ToolGroupKnowledge, Tiers: []string{TierPrivate}, Tasks: true, TasksOnly: true},
	{Name: ToolReadAgentPlaybook, Group: ToolGroupKnowledge, Tiers: bothTiers, Hidden: true, Comes: []string{ComesGuides, ComesAppChat}, Tasks: true},
	// What an agent on a task only prepares: nothing is written or sent until
	// the person who gave the task approves it on the app (agenttask.Proposer).
	{Name: ToolProposeOrder, Group: ToolGroupOrders, Tiers: []string{TierPrivate}, Writes: true, Tasks: true, TasksOnly: true},
	{Name: ToolProposeComplaint, Group: ToolGroupComplaints, Tiers: []string{TierPrivate}, Writes: true, Tasks: true, TasksOnly: true},
	{Name: ToolProposeCustomerMessage, Group: ToolGroupCustomers, Tiers: []string{TierPrivate}, Writes: true, Tasks: true, TasksOnly: true},
	// An email to a customer, at the address the ERP has for them. Ticked per
	// agent, never given by default; it is always a draft until a person agrees:
	// in the staff member's own Zalo chat, or on the page for a given task.
	{Name: ToolEmailCustomer, Group: ToolGroupCustomers, Tiers: []string{TierPrivate}, Writes: true, Tasks: true},
	// A chat message from the Messages page, now or at a set time: what app_do
	// (message_send, message_cancel) is in the in-app chat, in the staff member's
	// own Zalo chat. It comes with their right to answer there, never ticked.
	{Name: ToolMessageCustomer, Group: ToolGroupCustomers, Tiers: []string{TierPrivate}, Writes: true, Hidden: true, Comes: []string{ComesStaffChat}},
	// The Messages page for an agent on a task: every channel's conversations,
	// and answers to them, which go out in the name of the person who gave the
	// task once they approve. An agent it is not ticked on still has both for
	// the one conversation its task is about (agenttask.Runner).
	{Name: ToolReadConversations, Group: ToolGroupCustomers, Tiers: []string{TierPrivate}, Tasks: true, TasksOnly: true},
	{Name: ToolProposeReply, Group: ToolGroupCustomers, Tiers: []string{TierPrivate}, Writes: true, Tasks: true, TasksOnly: true},
	{Name: "complaint_record", Group: ToolGroupComplaints, Tiers: bothTiers, Writes: true},
	{Name: "recommend_products", Group: ToolGroupProducts, Tiers: bothTiers, Tasks: true},
	{Name: "customer_purchase_history", Group: ToolGroupOrders, Tiers: bothTiers, Tasks: true},
	// Staff/all agents may be reused by a public channel. The live MCP scope,
	// rather than the editable agent audience, enforces verified customer-only use.
	{Name: "lookup_reconciliation_summary", Group: ToolGroupReconciliation, Tiers: bothTiers},
	{Name: "send_reconciliation_statement", Group: ToolGroupReconciliation, Tiers: bothTiers, Writes: true},
	{Name: ToolReconcileKiotVietInvoices, Group: ToolGroupKiotViet, Tiers: bothTiers},
	// Sales missions (package salesmissions): listed only on a verified
	// customer turn whose mã KH has a mission, whatever the agent audience.
	{Name: ToolSalesMissionOffer, Group: ToolGroupSales, Tiers: bothTiers, Writes: true},
	{Name: ToolSalesMissionClose, Group: ToolGroupSales, Tiers: bothTiers, Writes: true},
	{Name: ToolSalesMissionAsk, Group: ToolGroupSales, Tiers: bothTiers, Writes: true},
	{Name: ToolInternalWorkFind, Group: ToolGroupInternalWork, Tiers: []string{TierPrivate}},
	{Name: ToolInternalWorkPlan, Group: ToolGroupInternalWork, Tiers: []string{TierPrivate}, Writes: true, Suggested: true},
	{Name: ToolInternalWorkCommit, Group: ToolGroupInternalWork, Tiers: []string{TierPrivate}, Writes: true},
	{Name: ToolInternalWorkProgress, Group: ToolGroupInternalWork, Tiers: []string{TierPrivate}, Writes: true},
	{Name: ToolInternalWorkReminder, Group: ToolGroupInternalWork, Tiers: []string{TierPrivate}, Writes: true},
	// What the bot knows of the staff's own Zalo groups, and one notice to a
	// whole group: they come with the turn (Selection.ApplyTo), never ticked.
	{Name: ToolInternalGroups, Group: ToolGroupInternalWork, Tiers: []string{TierPrivate}, Hidden: true, Comes: []string{ComesStaffChat}},
	{Name: ToolInternalNoticeDraft, Group: ToolGroupInternalWork, Tiers: []string{TierPrivate}, Writes: true, Hidden: true, Comes: []string{ComesStaffChat}},
	{Name: ToolInternalNoticeSend, Group: ToolGroupInternalWork, Tiers: []string{TierPrivate}, Writes: true, Hidden: true, Comes: []string{ComesStaffChat}},
	// Teamwork (package agenttask): served only on a task run. find_people
	// and send_email are ticked per agent; the task tools, create_file
	// included (a task's result is often a sheet or a report: its artifact),
	// come with every task run (TaskTools), the delegation tools with the
	// agent's teammates.
	{Name: ToolCreateFile, Group: ToolGroupTeamwork, Tiers: []string{TierPrivate}, Writes: true, Hidden: true, Comes: []string{ComesTask}, Tasks: true},
	{Name: ToolFindPeople, Group: ToolGroupTeamwork, Tiers: []string{TierPrivate}, Tasks: true, TasksOnly: true},
	{Name: ToolSendEmail, Group: ToolGroupTeamwork, Tiers: []string{TierPrivate}, Writes: true, Tasks: true, TasksOnly: true},
	{Name: ToolFinishTask, Group: ToolGroupTeamwork, Tiers: []string{TierPrivate}, Writes: true, Hidden: true, Comes: []string{ComesTask}, Tasks: true},
	{Name: ToolAskAssigner, Group: ToolGroupTeamwork, Tiers: []string{TierPrivate}, Writes: true, Hidden: true, Comes: []string{ComesTask}, Tasks: true},
	{Name: ToolCheckTask, Group: ToolGroupTeamwork, Tiers: []string{TierPrivate}, Hidden: true, Comes: []string{ComesTask}, Tasks: true},
	{Name: ToolWaitForTasks, Group: ToolGroupTeamwork, Tiers: []string{TierPrivate}, Writes: true, Hidden: true, Comes: []string{ComesTask}, Tasks: true},
	{Name: ToolListTeammates, Group: ToolGroupTeamwork, Tiers: []string{TierPrivate}, Hidden: true, Comes: []string{ComesTask}, Tasks: true},
	{Name: ToolDelegateTask, Group: ToolGroupTeamwork, Tiers: []string{TierPrivate}, Writes: true, Hidden: true, Comes: []string{ComesTask}, Tasks: true},
	{Name: ToolReadFile, Group: ToolGroupTeamwork, Tiers: []string{TierPrivate}, Hidden: true, Comes: []string{ComesOwnTask, ComesAppChat}, Tasks: true},
	{Name: ToolPastWork, Group: ToolGroupTeamwork, Tiers: []string{TierPrivate}, Hidden: true, Comes: []string{ComesOwnTask}, Tasks: true},
	// Long-term memory (package agentmemory): a default capability of every
	// staff turn (Selection.ApplyTo), never ticked on an agent.
	{Name: ToolRemember, Group: ToolGroupMemory, Tiers: []string{TierPrivate}, Writes: true, Hidden: true, Comes: []string{ComesStaffChat, ComesAppChat}},
	{Name: ToolRecallMemory, Group: ToolGroupMemory, Tiers: []string{TierPrivate}, Hidden: true, Comes: []string{ComesStaffChat, ComesAppChat}},
	{Name: ToolForgetMemory, Group: ToolGroupMemory, Tiers: []string{TierPrivate}, Writes: true, Hidden: true, Comes: []string{ComesStaffChat, ComesAppChat}},
	// The sender's personal assistants (personal.go), run by chat: they come
	// with a turn signed for it (Selection.ApplyTo), never ticked either.
	{Name: ToolMyAssistants, Group: ToolGroupAssistants, Tiers: []string{TierPrivate}, Hidden: true, Comes: []string{ComesStaffChat, ComesAppChat}},
	{Name: ToolSaveMyAssistant, Group: ToolGroupAssistants, Tiers: []string{TierPrivate}, Writes: true, Hidden: true, Comes: []string{ComesStaffChat, ComesAppChat}},
	{Name: ToolMyAssistantWork, Group: ToolGroupAssistants, Tiers: []string{TierPrivate}, Writes: true, Hidden: true, Comes: []string{ComesStaffChat, ComesAppChat}},
	{Name: ToolSaveMyAssistantSchedule, Group: ToolGroupAssistants, Tiers: []string{TierPrivate}, Writes: true, Hidden: true, Comes: []string{ComesStaffChat}},
	// The app's modules, read for a staff member with an app account: comes
	// with their turn (Selection.ApplyTo) and with every task, which reads
	// what the person who gave it may open; never ticked.
	{Name: ToolAppRead, Group: ToolGroupApp, Tiers: []string{TierPrivate}, Hidden: true, Comes: []string{ComesTask, ComesStaffChat, ComesAppChat}, Tasks: true},
	// Draws in the answer of the in-app chat, which every member has: the
	// server serves it to those turns alone, and it is never ticked.
	{Name: ToolDrawChart, Group: ToolGroupApp, Tiers: []string{TierPrivate}, Hidden: true, Comes: []string{ComesAppChat}},
	// Gives one of the company's agents work, as the "Giao việc" page does: in
	// the in-app chat, which serves it itself, and in a staff member's own Zalo
	// chat, with their right to give it.
	{Name: ToolGiveAgentWork, Group: ToolGroupApp, Tiers: []string{TierPrivate}, Writes: true, Hidden: true, Comes: []string{ComesStaffChat, ComesAppChat}},
	// The pages of the app, for the member of the in-app chat, which serves
	// both itself, and for a staff member in their own Zalo chat: what is on a
	// page, and its buttons.
	{Name: ToolAppFind, Group: ToolGroupApp, Tiers: []string{TierPrivate}, Hidden: true, Comes: []string{ComesStaffChat, ComesAppChat}},
	{Name: ToolAppDo, Group: ToolGroupApp, Tiers: []string{TierPrivate}, Writes: true, Hidden: true, Comes: []string{ComesStaffChat, ComesAppChat}},
	// What the two above drafted in a Zalo chat, carried out after a yes: the
	// in-app chat has a card for that.
	{Name: ToolAppCommit, Group: ToolGroupApp, Tiers: []string{TierPrivate}, Writes: true, Hidden: true, Comes: []string{ComesStaffChat}},
}

// Tool names the prompt composer and the worker look for.
const (
	ToolComplaintRecord           = "complaint_record"
	ToolLookupOrder               = "lookup_order"
	ToolLookupDelivery            = "lookup_delivery"        // Cloudify delivery lists (bảng kê giao hàng)
	ToolLookupShipment            = "lookup_shipment"        // carrier shipments and their journey (package dropship)
	ToolAssignShipment            = "assign_shipment"        // staff: give an imported shipment its customer (package dropship)
	ToolDraftShipment             = "draft_shipment"         // staff: a booking form link filled for staff to book
	ToolLookupPaymentAccount      = "lookup_payment_account" // company bank account for transfers
	ToolLookupDebt                = "lookup_debt"
	ToolLookupCustomerDebt        = "lookup_customer_debt"
	ToolDraftDebtReminder         = "draft_debt_reminder"
	ToolDraftOrderApprove         = "draft_order_approve"
	ToolDraftOrderUnapprove       = "draft_order_unapprove"
	ToolB2BPromotions             = "lookup_b2b_promotions"
	ToolSearchProductByImage      = "search_product_by_image"
	ToolReadAgentPlaybook         = "read_agent_playbook"
	ToolReconcileKiotVietInvoices = "reconcile_kiotviet_invoices"
	// Product recommendations (package recommend).
	ToolRecommendProducts = "recommend_products"
	ToolPurchaseHistory   = "customer_purchase_history"
	toolCartPrefix        = "order_cart_"
	// Sales missions (package salesmissions).
	ToolSalesMissionOffer    = "sales_mission_offer"
	ToolSalesMissionClose    = "sales_mission_close"
	ToolSalesMissionAsk      = "sales_mission_ask_manager"
	ToolInternalWorkFind     = "internal_work_find"
	ToolInternalWorkPlan     = "internal_work_plan"
	ToolInternalWorkCommit   = "internal_work_commit"
	ToolInternalWorkProgress = "internal_work_progress"
	ToolInternalWorkReminder = "internal_work_reminder"
	ToolInternalGroups       = "internal_work_groups"
	ToolInternalNoticeDraft  = "internal_work_notice_draft"
	ToolInternalNoticeSend   = "internal_work_notice_send"
	// Teamwork (package agenttask).
	ToolCreateFile    = "create_file"
	ToolFindPeople    = "find_people"
	ToolSendEmail     = "send_email"
	ToolFinishTask    = "finish_task"
	ToolAskAssigner   = "ask_assigner"
	ToolCheckTask     = "check_task"
	ToolWaitForTasks  = "wait_for_tasks"
	ToolListTeammates = "list_teammates"
	ToolDelegateTask  = "delegate_task"
	ToolReadFile      = "read_file"
	ToolSearchDrive   = "search_drive"
	ToolSearchWeb     = "search_web"
	ToolSearchLaw     = "search_law"
	ToolPastWork      = "past_work"
	// The company's vault of notes, trained by chat.
	ToolSecondBrainRead  = "second_brain_read"
	ToolSecondBrainDraft = "second_brain_draft"
	ToolSecondBrainSave  = "second_brain_save"
	// Changes an agent on a task proposes (agenttask.Proposer).
	ToolProposeOrder           = "propose_order"
	ToolProposeComplaint       = "propose_complaint"
	ToolProposeCustomerMessage = "propose_customer_message"
	// ToolEmailCustomer drafts an email to a customer and sends it once agreed.
	ToolEmailCustomer = "email_customer"
	// ToolMessageCustomer sends or schedules a message to a conversation of the
	// Messages page, once agreed.
	ToolMessageCustomer = "message_customer"
	// ToolReadConversations reads the conversations of every channel, and
	// ToolProposeReply drafts answers to them.
	ToolReadConversations = "read_conversations"
	ToolProposeReply      = "propose_reply"
	// Long-term memory (package agentmemory).
	ToolRemember     = "remember"
	ToolRecallMemory = "recall_memory"
	ToolForgetMemory = "forget_memory"
	// The sender's personal assistants.
	ToolMyAssistants            = "my_assistants"
	ToolSaveMyAssistant         = "save_my_assistant"
	ToolMyAssistantWork         = "my_assistant_work"
	ToolSaveMyAssistantSchedule = "save_my_assistant_schedule"
	// The app's modules: one tool, the module is an argument.
	ToolAppRead = "app_read"
	// A chart in an answer of the in-app chat (appchat.Chart).
	ToolDrawChart = "draw_chart"
	// Work for an agent of the company, given in a chat of a staff member.
	ToolGiveAgentWork = "give_agent_work"
	// ToolAppFind and ToolAppDo are the pages of the app in a chat of a staff
	// member. ToolAppCommit does what they agreed to, where there are no cards.
	ToolAppFind   = "app_find"
	ToolAppDo     = "app_do"
	ToolAppCommit = "app_commit"
)

// StaffAppTools are the app's pages and agents in a staff member's own Zalo
// chat. They come with their app account; what each may do is checked against
// their rights at each call.
var StaffAppTools = []string{ToolAppFind, ToolAppDo, ToolGiveAgentWork, ToolAppCommit}

// MemoryTools are the long-term memory tools a staff turn gets by default.
var MemoryTools = []string{ToolRecallMemory, ToolRemember, ToolForgetMemory}

// InternalNoticeTools post one notice to a whole internal group. They come
// with the agent that may already assign work by chat.
var InternalNoticeTools = []string{ToolInternalNoticeDraft, ToolInternalNoticeSend}

// IsMemoryTool reports whether name is a long-term memory tool.
func IsMemoryTool(name string) bool { return slices.Contains(MemoryTools, name) }

// AssistantTools run the sender's personal assistants from chat.
var AssistantTools = []string{ToolMyAssistants, ToolSaveMyAssistant, ToolMyAssistantWork, ToolSaveMyAssistantSchedule}

// IsAssistantTool reports whether name is one of them.
func IsAssistantTool(name string) bool { return slices.Contains(AssistantTools, name) }

// taskCoreTools come with every task run; delegationTools with an agent
// that has teammates (Options.Delegates). create_file writes only into the
// task's own files (bounded per tree), so every task run may deliver its
// result as an artifact. app_read reads what the person who gave the task may
// open in the app. personalTaskTools come with every task run of a
// personal assistant and with no other agent's.
var (
	taskCoreTools     = []string{ToolFinishTask, ToolAskAssigner, ToolCheckTask, ToolWaitForTasks, ToolCreateFile, ToolAppRead}
	delegationTools   = []string{ToolListTeammates, ToolDelegateTask}
	personalTaskTools = []string{ToolReadFile, ToolPastWork}
)

// ToolServesTasks reports whether name works in a task run.
func ToolServesTasks(name string) bool {
	t, ok := LookupTool(name)
	return ok && t.Tasks
}

// TaskTools are the tools the agent may call on a task run: its own tools
// that work without a chat, the task tools, the delegation tools when it has
// teammates, and the personal ones when it is someone's assistant. The ERP
// MCP server serves no others on a task token.
func (a Agent) TaskTools() []string {
	out := make([]string, 0, len(a.Tools)+len(taskCoreTools)+len(delegationTools)+len(personalTaskTools))
	for _, name := range a.Tools {
		if ToolServesTasks(name) && !slices.Contains(taskCoreTools, name) && !slices.Contains(delegationTools, name) && !slices.Contains(personalTaskTools, name) {
			out = append(out, name)
		}
	}
	out = append(out, taskCoreTools...)
	if len(a.Options.Delegates) > 0 {
		out = append(out, delegationTools...)
	}
	if a.OwnerUserID != "" {
		out = append(out, personalTaskTools...)
	}
	return out
}

// ToolGroupPermission is the workspace permission (models.Perm*) a person
// needs before an agent uses a tool group on their behalf, as in a task they
// give on the app: the agent may never read for someone what the app would
// not show them. "" needs nothing more than giving the task. Every group
// has an entry (a test checks), so a new group decides this when it is
// added.
var ToolGroupPermission = map[string]string{
	ToolGroupProducts:       "",
	ToolGroupOrders:         "orders",
	ToolGroupDebt:           "crm",
	ToolGroupCustomers:      "crm",
	ToolGroupKiotViet:       "orders",
	ToolGroupKnowledge:      "knowledge",
	ToolGroupComplaints:     "cases",
	ToolGroupReconciliation: "jobs",
	ToolGroupSales:          "sales_missions",
	ToolGroupInternalWork:   "",
	ToolGroupTeamwork:       "",
	ToolGroupMemory:         "",
	ToolGroupAssistants:     "personal_assistants",
	// Each module checks the permission of its own page when it is read.
	ToolGroupApp: "",
}

// ToolPermission overrides ToolGroupPermission for one tool: a person needs
// every permission listed.
var ToolPermission = map[string][]string{
	// The agent's own guides are its instructions, not knowledge documents.
	ToolReadAgentPlaybook: nil,
	// Every note has its own readers (drivekb.Rules), whatever pages of the
	// app they may open.
	ToolSearchDrive: nil,
	// Not the documents of the app: the vault has its own right.
	ToolSecondBrainRead:  {"second_brain"},
	ToolSecondBrainDraft: {"second_brain"},
	ToolSecondBrainSave:  {"second_brain"},
	// Anybody can read the web, and the law.
	ToolSearchWeb: nil,
	ToolSearchLaw: nil,
	// They answer with customers' codes and names (a code of several accounts
	// lists them), which the app shows on its CRM pages.
	ToolLookupOrder:    {"orders", "crm"},
	ToolLookupDelivery: {"orders", "crm"},
	// The Dropship page has a right of its own.
	ToolLookupShipment: {"dropship"},
	ToolAssignShipment: {"dropship", "crm"},
	ToolDraftShipment:  {"dropship"},
	// The app shows a customer's debt on the debt report, a job's page.
	ToolLookupCustomerDebt: {"jobs", "crm"},
	ToolDraftDebtReminder:  {"jobs", "crm"},
	// Dealers' promotions are on the CRM pages.
	ToolB2BPromotions: {"crm"},
	// What a customer bought, and what to offer them next, is on a page of
	// the owner and the admins.
	ToolRecommendProducts: {PermAdmin},
	ToolPurchaseHistory:   {PermAdmin},
	// They name the customer, and the groups to write to.
	ToolProposeOrder:     {"orders", "crm"},
	ToolProposeComplaint: {"cases", "crm"},
	// The app shows conversations on the Messages page. Customers' codes come
	// along only for someone who may see CRM.
	ToolReadConversations: {"messages"},
	ToolProposeReply:      {"messages"},
	ToolMessageCustomer:   {"messages"},
}

// ToolEditPermission is the one of a tool's permissions that the person must
// hold to change things ("w"), not only to read: they approve what the tool
// proposes. Training the vault is one right, reading its rules included.
var ToolEditPermission = map[string]string{
	ToolProposeOrder:           "orders",
	ToolAssignShipment:         "dropship",
	ToolDraftShipment:          "dropship",
	ToolDraftDebtReminder:      "jobs",
	ToolProposeComplaint:       "cases",
	ToolProposeCustomerMessage: "crm",
	ToolEmailCustomer:          "crm",
	ToolProposeReply:           "messages",
	ToolMessageCustomer:        "messages",
	ToolSecondBrainRead:        "second_brain",
	ToolSecondBrainDraft:       "second_brain",
	ToolSecondBrainSave:        "second_brain",
}

// toolPermissions lists what a person needs to have t used for them; false
// when nothing says so.
func toolPermissions(t ToolInfo) ([]string, bool) {
	if perms, ok := ToolPermission[t.Name]; ok {
		return perms, true
	}
	switch perm, ok := ToolGroupPermission[t.Group]; {
	case !ok:
		return nil, false
	case perm == "":
		return nil, true
	default:
		return []string{perm}, true
	}
}

// toolMissing lists which of t's permissions a person lacks (has reports what
// they hold); false when nothing says what t needs.
func toolMissing(t ToolInfo, has func(permission, action string) bool) ([]string, bool) {
	perms, known := toolPermissions(t)
	missing := []string{}
	for _, perm := range perms {
		action := "r"
		if perm == ToolEditPermission[t.Name] {
			action = "w"
		}
		if !has(perm, action) {
			missing = append(missing, perm)
		}
	}
	return missing, known
}

// CustomerDataPermissions lists what a person needs to see what the tool
// answers, when that is customers' data (orders, customers, debt, complaints,
// promotions and recommendations); none for any other tool.
func CustomerDataPermissions(tool string) []string {
	t, ok := LookupTool(tool)
	if !ok {
		return nil
	}
	switch t.Group {
	case ToolGroupProducts, ToolGroupOrders, ToolGroupDebt, ToolGroupCustomers, ToolGroupComplaints:
		perms, _ := toolPermissions(t)
		return perms
	}
	return nil
}

// ToolsFor keeps the tools a person may have an agent use for them: has
// reports whether they hold a workspace permission. A tool outside the
// catalog, or in a group without an entry, is dropped (fail closed).
func ToolsFor(tools []string, has func(permission, action string) bool) []string {
	out := make([]string, 0, len(tools))
	for _, name := range tools {
		t, ok := LookupTool(name)
		if !ok {
			continue
		}
		if missing, known := toolMissing(t, has); !known || len(missing) > 0 {
			continue
		}
		out = append(out, name)
	}
	return out
}

// SalesRequiredTools are ticked on every sales agent and on no other agent.
var SalesRequiredTools = []string{ToolSalesMissionAsk, ToolSalesMissionClose, ToolSalesMissionOffer}

// Catalog returns a copy of the tool catalog.
func Catalog() []ToolInfo {
	out := make([]ToolInfo, len(toolCatalog))
	for i, t := range toolCatalog {
		t.Tiers, t.Comes = slices.Clone(t.Tiers), slices.Clone(t.Comes)
		out[i] = t
	}
	return out
}

// LookupTool returns the catalog entry for name.
func LookupTool(name string) (ToolInfo, bool) {
	for _, t := range toolCatalog {
		if t.Name == name {
			return t, true
		}
	}
	return ToolInfo{}, false
}

// ToolTextGroup is the tool group a prompt that words tools is listed under:
// the one all of them are in, or none for a text about several groups. SePay
// lookups and the app data of the in-app chat are outside the catalog.
func ToolTextGroup(tools []string) string {
	group := ""
	for i, name := range tools {
		t, ok := LookupTool(name)
		switch {
		case ok:
		case strings.HasPrefix(name, "sepay_"), slices.Contains(sepay.ReplyToolNames, name):
			t.Group = ToolGroupInternalFinance
		case strings.HasPrefix(name, "cqa_"):
			t.Group = ToolGroupApp
		}
		if i > 0 && t.Group != group {
			return ""
		}
		group = t.Group
	}
	return group
}

// ToolResultShareable reports whether a run log may keep name's result: a
// tool the catalog offers to customers (public tier) answers with data a
// customer may see. Staff-only tools, and tools outside the catalog (SePay
// lookups, reports), keep only their name, arguments and status there.
func ToolResultShareable(name string) bool {
	t, ok := LookupTool(name)
	return ok && slices.Contains(t.Tiers, TierPublic)
}

// ToolWrites reports whether name changes data or messages the customer.
// Unknown names count as writes so a dry run never calls them.
func ToolWrites(name string) bool {
	t, ok := LookupTool(name)
	return !ok || t.Writes
}

// AllToolNames is the toolset of the tenant's first agents, for both tiers. It
// includes hidden tools and excludes tools reserved for a role or sales agents.
func AllToolNames() []string {
	names := make([]string, 0, len(toolCatalog))
	for _, t := range toolCatalog {
		if t.Name == ToolReadAgentPlaybook || t.Group == ToolGroupSales || t.Group == ToolGroupInternalWork || !toolServesTier(t, TierPublic) || !toolServesTier(t, TierPrivate) {
			continue
		}
		names = append(names, t.Name)
	}
	sort.Strings(names)
	return names
}

func toolServesTier(t ToolInfo, tier string) bool {
	for _, v := range t.Tiers {
		if v == tier {
			return true
		}
	}
	return false
}
