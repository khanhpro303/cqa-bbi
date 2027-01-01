package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/caselink"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// ---------------------------------------------------------------------------
// Permission Context — resolved per-group ERP permissions for a customer
// ---------------------------------------------------------------------------

// GroupPermissionContext holds the full resolved permissions for a customer
// across all their CRM groups. This is encoded into a signed JWT and passed
// through Langflow tweaks to the ERP Gateway for server-side enforcement.
type GroupPermissionContext struct {
	TenantID     string `json:"tenant_id"`
	ZaloUserID   string `json:"zalo_user_id"`
	CustomerCode string `json:"customer_code"`
	// CustomerCodes carries the FULL set of mã KH bound to the caller when they
	// own multiple shops (the worker signs it into the token). CustomerCode stays
	// the primary for backward-compat; readers prefer CustomerCodes and fall back
	// to [CustomerCode]. Omitted from old tokens → still decodes.
	CustomerCodes []string `json:"customer_codes,omitempty"`
	// VerifiedZaloCustomerID binds customer-specific integrations to the CRM
	// identity verified for this exact 1:1 turn. Integrations must re-check the
	// live record and channel binding before and after every upstream read.
	VerifiedZaloCustomerID string `json:"verified_zalo_customer_id,omitempty"`
	AgentType              string `json:"agent_type"` // "public" | "private"
	// ChannelID / ZaloGroupID pin the exact chat the question came from (set by
	// the worker before signing). The ERP handler uses them to push prompts
	// through the same OA and into the same chat (ZaloGroupID "" = 1:1).
	// Omitted from old tokens → handlers fall back to legacy guessing.
	ChannelID   string `json:"channel_id,omitempty"`
	ZaloGroupID string `json:"zalo_group_id,omitempty"`
	// GroupChat: the turn is in a Zalo group (OA or personal Zalo); sales
	// missions limited to 1:1 chats leave it alone.
	GroupChat bool `json:"group_chat,omitempty"`
	// PersonalZalo keeps ERP prompts on the personal gateway and identifies
	// which transport authorizes draft tools.
	PersonalZalo        bool `json:"personal_zalo,omitempty"`
	VerifiedZaloOAInbox bool `json:"verified_zalo_oa_inbox,omitempty"`
	// WebDealerPromotionOAStaffID binds this signed OA 1:1 turn to the active whitelist record for its sender.
	WebDealerPromotionOAStaffID string `json:"web_dealer_promotion_oa_staff_id,omitempty"`
	// PersonalZaloOrderScope opts an eligible Personal Zalo chat into draft tools and
	// identifies its current chatbot mode. The gateway handles confirmation.
	PersonalZaloOrderScope string `json:"personal_zalo_order_scope,omitempty"`
	// PersonalZaloSessionID binds continuation state to the verified identity,
	// account, effective permissions and personal chat session.
	PersonalZaloSessionID string `json:"personal_zalo_session_id,omitempty"`
	// TurnID identifies the chat turn the token was signed for; complaint
	// reports carry it so the worker can tell what this turn recorded.
	TurnID string `json:"turn_id,omitempty"`
	// CartReplyModel is the model code from the verified question this turn answers.
	// The agent cannot set it through tool arguments. Old tokens omit it.
	CartReplyModel string `json:"cart_reply_model,omitempty"`
	// CartTurn binds checkout evidence to this gateway-observed customer message.
	CartTurn *CartTurn `json:"cart_turn,omitempty"`
	// ReconciliationTurnID points to a live, single-message grant on Zalo.
	ReconciliationTurnID string `json:"reconciliation_turn_id,omitempty"`
	// ComplaintTurnID is the stable gateway message ID for cases. Personal
	// Zalo ERP prompts use a separate, unique TurnID for each execution.
	ComplaintTurnID string `json:"complaint_turn_id,omitempty"`
	// ComplaintMentions come from the authenticated source message, not tool arguments.
	ComplaintMentions []InternalWorkMention `json:"complaint_mentions,omitempty"`
	// ComplaintEvidence is source metadata collected before invoking the model.
	ComplaintEvidence *caselink.Evidence `json:"complaint_evidence,omitempty"`
	// Staff reporting in personal Zalo 1:1 uses a verified customer target
	// independent of the code and permissions used for ERP lookups. In a
	// Zalo group it is the group's primary mã KH when the turn arrived.
	ComplaintCustomerCode string `json:"complaint_customer_code,omitempty"`
	// ComplaintCRMGroupID pins a Zalo group complaint, on every surface (OA,
	// personal Zalo Chatbot reply or Internbot simulation), to the CRM group
	// the chat was linked to when the turn arrived.
	ComplaintCRMGroupID string `json:"complaint_crm_group_id,omitempty"`
	ComplaintStaffID    string `json:"complaint_staff_id,omitempty"`
	// InternalWorkTurnID is the stable ID of the verified staff message this
	// turn answers. internal_work_commit only runs on a later message than
	// the one internal_work_plan drafted on, so the assigner always sees the
	// summary before work is sent. Old tokens omit it and cannot commit.
	InternalWorkTurnID string `json:"internal_work_turn_id,omitempty"`
	// InternalWorkTurnAt is when the first message of that turn was sent, in
	// Unix milliseconds. An answer typed before a group notice was drafted
	// does not confirm it. Old tokens omit it and cannot send a notice.
	InternalWorkTurnAt int64 `json:"internal_work_turn_at,omitempty"`
	// GroupWorkID is the CRM group whose work a staff member's turn in that
	// group may read and update, with internal_work_find and
	// internal_work_progress alone (casework.WorkGroup). Each call checks the
	// group, its switch and the sender again. Every other group turn omits it.
	GroupWorkID string `json:"group_work_id,omitempty"`
	// GroupWorkRefs are the codes of the works that the message of that turn is
	// about: the only ones it may update.
	GroupWorkRefs []string `json:"group_work_refs,omitempty"`
	// StaffMessage names the staff member and the message an Internbot answers
	// them for in their own chat, for the tools that act in their name there:
	// email_customer, which waits for a yes in a later message, and
	// internal_work_find and internal_work_progress. What these do is real even
	// when Simulate marks the rest of the draft. So are message_customer and the
	// pages of the app (agents.StaffAppTools), which come with a linked staff
	// member, whatever the agent: it is signed for them, and for an agent with
	// one of the other tools. Elsewhere the fields
	// above and StaffUserID say the same.
	StaffMessage *StaffMessage `json:"staff_message,omitempty"`
	// UnansweredLookupID is unique to the current signed chatbot attempt.
	UnansweredLookupID string `json:"unanswered_lookup_id,omitempty"`
	// ArrivalAttemptID isolates OA image candidates even when handover tracking is disabled.
	ArrivalAttemptID string `json:"arrival_attempt_id,omitempty"`
	// ERPReadAttemptID opts this signed chatbot attempt into ERP refusal tracking.
	ERPReadAttemptID string `json:"erp_read_attempt_id,omitempty"`
	// Complaints: complaint handling is on for this turn (channel switch and
	// a system prompt carrying the complaint guide). complaint_record refuses
	// tokens without it.
	Complaints bool `json:"complaints,omitempty"`
	// Retry: the worker is processing this message again (an earlier attempt
	// failed after the bot may have recorded complaints).
	Retry bool `json:"retry,omitempty"`
	// AgentKey names the specialist agent this turn runs as (backend/agents).
	// When it is set, AgentTools is the complete list of MCP tools the turn
	// may call: the ERP MCP server lists and serves no others. Empty keeps
	// the single-bot behaviour where the tier's tools are all available.
	AgentKey   string   `json:"agent_key,omitempty"`
	AgentTools []string `json:"agent_tools,omitempty"`
	// AgentGuideID is set when the agent reads its guides on demand
	// (read_agent_playbook). It binds them to this exact agent, even if the
	// original agent is deleted and its key is later reused.
	AgentGuideID string `json:"agent_guide_id,omitempty"`
	// SePayLangflow fields are set only for the live verified staff turn that
	// owns the Langflow execution. No model argument can set them.
	SePayLangflowTurnID  string `json:"sepay_langflow_turn_id,omitempty"`
	SePayLangflowAgentID string `json:"sepay_langflow_agent_id,omitempty"`
	// AgentTaskID marks a run of an agent on a task given on the app
	// (package agenttask): the ERP MCP server serves the task tools for it
	// and, of the agent's other tools, only those that work without a chat.
	AgentTaskID string `json:"agent_task_id,omitempty"`
	// AppChatTurnID marks a turn of the in-app chat (handlers/app_chat.go):
	// the signed-in member in StaffUserID asks on the app, so there is no
	// Zalo chat. The ERP MCP server serves the tools of agents.AppChatTools
	// and refuses the ones that write, unless AppChatActionID names the
	// action this person has just confirmed on screen.
	AppChatTurnID   string `json:"app_chat_turn_id,omitempty"`
	AppChatActionID string `json:"app_chat_action_id,omitempty"`
	// StaffID / StaffUserID name the verified staff member of a private
	// (staff) turn: their Zalo staff record and, when linked, their app
	// user. The long-term memory tools (package agentmemory) read and write
	// that person's memories with them; no tool argument can set them.
	StaffID     string `json:"staff_id,omitempty"`
	StaffUserID string `json:"staff_user_id,omitempty"`
	// MemoryStaff names them in a turn that an Internbot answers in their own
	// chat, for the long-term memory alone: the fields above also open what
	// that chat does not have (the app's data, the internal groups).
	MemoryStaff *MemoryStaff `json:"memory_staff,omitempty"`
	// Assistants is set when the sender may run their personal assistants
	// from this chat (agents.OwnAssistants). Turns without it are unchanged.
	Assistants *AssistantsGrant `json:"assistants,omitempty"`
	// SecondBrain is set when the sender may train the company's vault of
	// notes from this chat (agents.TurnSecondBrain).
	SecondBrain *SecondBrainGrant `json:"second_brain,omitempty"`
	// KnowledgeTags limits search_knowledge to documents with one of these
	// tags. Empty searches every document the tier may read.
	KnowledgeTags []string `json:"knowledge_tags,omitempty"`
	// DryRun marks a test-console turn: no tool that writes data or
	// messages the customer may run.
	DryRun bool `json:"dry_run,omitempty"`
	// SalesSandboxMissionID marks a sales test-console turn (a DryRun
	// turn): the sales mission tools run, on this sandbox mission only,
	// and nothing reaches a customer or the person in charge.
	SalesSandboxMissionID string `json:"sales_sandbox_mission_id,omitempty"`
	// Simulate marks an Internbot draft turn: complaint_record runs its
	// decision but writes nothing and alerts no one; what it would have
	// recorded goes to the supervisor group with the draft.
	Simulate bool              `json:"simulate,omitempty"`
	Groups   []GroupPermission `json:"groups"`
}

// MemoryStaff is a verified staff member, as StaffID and StaffUserID name one.
type MemoryStaff struct {
	StaffID string `json:"staff_id,omitempty"`
	UserID  string `json:"user_id,omitempty"`
}

// StaffMessage is a verified staff member's message (see InternalWorkTurnID and
// InternalWorkTurnAt).
type StaffMessage struct {
	UserID string `json:"user_id"`
	TurnID string `json:"turn_id"`
	TurnAt int64  `json:"turn_at"`
}

// ToolAllowed reports whether the turn's agent may call the MCP tool name.
// Work the server runs itself, as no agent, may call every tool; a chat turn
// always carries its agent (see agents.Plan.ApplyTo).
func (p GroupPermissionContext) ToolAllowed(name string) bool {
	if p.AgentKey == "" {
		return true
	}
	for _, t := range p.AgentTools {
		if t == name {
			return true
		}
	}
	return false
}

// NoChat reports a turn with no Zalo chat behind it (a task given on the app,
// the in-app chat): a tool that would ask something in the chat gives the
// question to the agent instead, and nothing is ever sent.
func (p GroupPermissionContext) NoChat() bool {
	return p.AgentTaskID != "" || p.AppChatTurnID != ""
}

// Asker names who asked, for the audit log: their Zalo ID, or "app:" and the
// member's ID in the in-app chat.
func (p GroupPermissionContext) Asker() string {
	if p.AppChatTurnID != "" {
		return "app:" + p.StaffUserID
	}
	return p.ZaloUserID
}

// AssistantsGrant names whose personal assistants a turn may run. Unlike
// StaffUserID, which a looser whitelist lookup fills, it is signed only for a
// message proven to come from this member, in their own chat with the bot.
type AssistantsGrant struct {
	UserID string `json:"user_id"`
	// TurnID is the message being answered, the same when it is processed
	// again: work given in it is given once.
	TurnID string `json:"turn_id"`
	// ChatID is the chat (models.AssistantChat) the member said on the app is
	// theirs. While it is empty the turn learns nothing of the assistants but
	// how to confirm.
	ChatID string `json:"chat_id,omitempty"`
	// SentAt is when the last message of the turn was sent: the turn is not
	// told of files sent after it.
	SentAt time.Time `json:"-"`
}

// SecondBrainGrant names who trains the vault in this turn. Like
// AssistantsGrant it is signed only for a message proven to be theirs.
type SecondBrainGrant struct {
	UserID string `json:"user_id"`
	// Codes are of the drafts that they typed the order to save, in the very
	// messages this turn answers. The model cannot add to them.
	Codes []string `json:"codes,omitempty"`
	// Answered is that they typed such an order, taken back or not: the agent
	// has to tell what became of it.
	Answered bool `json:"answered,omitempty"`
	// OnlyNote is that they typed nothing else: it is no yes to anything but
	// the drafts.
	OnlyNote bool `json:"only_note,omitempty"`
	// Turn finds the draft that this turn made, to put it under the reply.
	Turn string `json:"turn"`
	// At is when the first message of this turn was sent (agents.Told).
	At time.Time `json:"at,omitzero"`
	// Last is when the last one was: the turn does not read files sent after it.
	Last time.Time `json:"last,omitzero"`
}

// HasStaffIdentity reports whether the turn is a verified staff member's
// private turn.
func (p GroupPermissionContext) HasStaffIdentity() bool {
	return p.AgentType == "private" && (p.StaffID != "" || p.StaffUserID != "")
}

// MemoryOwner is the verified staff member whose long-term memory the turn
// reads and writes; ok is false in every other turn.
func (p GroupPermissionContext) MemoryOwner() (staffID, userID string, ok bool) {
	switch {
	case p.HasStaffIdentity():
		return p.StaffID, p.StaffUserID, true
	case p.AgentType == "private" && p.MemoryStaff != nil && (p.MemoryStaff.StaffID != "" || p.MemoryStaff.UserID != ""):
		return p.MemoryStaff.StaffID, p.MemoryStaff.UserID, true
	}
	return "", "", false
}

// InStaffInbox reports whether the turn is a staff member's own verified chat
// with a bot: personal Zalo, or an OA message with a checked signature.
func (p GroupPermissionContext) InStaffInbox() bool {
	return p.HasStaffIdentity() && !p.GroupChat && p.ZaloGroupID == "" && p.PersonalZalo != p.VerifiedZaloOAInbox
}

// GroupPermission holds the permissions for a single CRM group.
type GroupPermission struct {
	GroupID   string               `json:"group_id"`
	GroupName string               `json:"group_name"`
	Resources []ResourcePermission `json:"resources"`
}

// ResourcePermission holds the access config for a single ERP resource within a group.
type ResourcePermission struct {
	Resource      string   `json:"resource"` // products|inventory|orders|customers|debt
	IsEnabled     bool     `json:"is_enabled"`
	ScopeType     string   `json:"scope_type"`     // all|own|assigned
	ProductGroups []string `json:"product_groups"` // filtered VTHH groups
	Brands        []string `json:"brands"`         // filtered brand (nhãn hiệu) names, lowercase, exact-match
	AllBrands     bool     `json:"all_brands"`     // true = no brand filter for this resource
}

// resourcePermissionFromEndpoint converts a stored ERPEndpoint row into the
// runtime ResourcePermission, parsing the comma-separated ProductGroups and
// Brands filters identically (trim + lowercase). Centralizing this keeps the
// three resolution branches below from drifting apart.
func resourcePermissionFromEndpoint(ep models.ERPEndpoint) ResourcePermission {
	return ResourcePermission{
		Resource:      ep.Resource,
		IsEnabled:     ep.IsEnabled,
		ScopeType:     ep.ScopeType,
		ProductGroups: splitCSVLower(ep.ProductGroups),
		Brands:        splitCSVLower(ep.Brands),
		AllBrands:     ep.AllBrands,
	}
}

// customerGroupPermission is resourcePermissionFromEndpoint for a CRM (GMF)
// group, the permissions the public bot runs with. The CRM page already saves
// every group resource as scope "own"; forcing it here too means an older row
// or a direct DB edit with "all" or "assigned" can never let a customer read
// another customer's orders, debt or contact details.
func customerGroupPermission(ep models.ERPEndpoint) ResourcePermission {
	rp := resourcePermissionFromEndpoint(ep)
	rp.ScopeType = "own"
	return rp
}

// splitCSVLower splits a comma-separated string into trimmed, lowercased,
// non-empty tokens.
func splitCSVLower(csv string) []string {
	if csv == "" {
		return nil
	}
	var out []string
	for _, t := range strings.Split(csv, ",") {
		if v := strings.TrimSpace(t); v != "" {
			out = append(out, strings.ToLower(v))
		}
	}
	return out
}

// permissionClaims wraps GroupPermissionContext as JWT claims.
type permissionClaims struct {
	jwt.RegisteredClaims
	Permissions GroupPermissionContext `json:"permissions"`
}

// ---------------------------------------------------------------------------
// ResolvePermissions — queries DB for customer's group permissions
// ---------------------------------------------------------------------------

// ResolvePermissionsWithGroup loads CRM group permissions. If a specific groupID is provided,
// it resolves permissions exclusively for that group. Otherwise, it resolves based on agentType.
// A sender with no grant gets an empty context and no error; an error means
// the grant could not be read, so callers retry instead of refusing.
func ResolvePermissionsWithGroup(ctx context.Context, tenantID, zaloUserID, customerCode, agentType, groupID string) (GroupPermissionContext, error) {
	out := GroupPermissionContext{
		TenantID:     tenantID,
		ZaloUserID:   zaloUserID,
		CustomerCode: customerCode,
		AgentType:    agentType,
	}
	tx := db.DB.WithContext(ctx)

	// 1. If a specific group context is provided, resolve permissions only for this group.
	if groupID != "" {
		var groups []models.CRMGroup
		if err := tx.Where("id = ? AND tenant_id = ?", groupID, tenantID).Find(&groups).Error; err != nil {
			return GroupPermissionContext{}, fmt.Errorf("read the CRM group: %w", err)
		}
		if len(groups) == 0 {
			return out, nil
		}

		var endpoints []models.ERPEndpoint
		if err := tx.Where("tenant_id = ? AND group_id = ?", tenantID, groupID).Find(&endpoints).Error; err != nil {
			return GroupPermissionContext{}, fmt.Errorf("read the CRM group's ERP grant: %w", err)
		}

		var resources []ResourcePermission
		for _, ep := range endpoints {
			resources = append(resources, customerGroupPermission(ep))
		}

		out.Groups = []GroupPermission{
			{
				GroupID:   groups[0].ID,
				GroupName: groups[0].Name,
				Resources: resources,
			},
		}
		return out, nil
	}

	// 2. Private agents load their permissions configured for the "private_bot" group
	if agentType == "private" {
		var endpoints []models.ERPEndpoint
		if err := tx.Where("tenant_id = ? AND group_id = ?", tenantID, "private_bot").Find(&endpoints).Error; err != nil {
			return GroupPermissionContext{}, fmt.Errorf("read the private ERP grant: %w", err)
		}

		var resources []ResourcePermission
		for _, ep := range endpoints {
			resources = append(resources, resourcePermissionFromEndpoint(ep))
		}

		out.Groups = []GroupPermission{
			{
				GroupID:   "private_bot",
				GroupName: "Private Chatbot",
				Resources: resources,
			},
		}
		return out, nil
	}

	if zaloUserID == "" {
		return out, nil
	}

	// 3. Fallback to normal customer (public agent) resolution
	var customer models.ZaloCustomer
	err := tx.Where("tenant_id = ? AND zalo_user_id = ? AND status = ?",
		tenantID, zaloUserID, "approved").First(&customer).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return out, nil
	}
	if err != nil {
		return GroupPermissionContext{}, fmt.Errorf("read the verified customer: %w", err)
	}

	var groupLinks []models.CRMGroupCustomer
	if err := tx.Where("zalo_customer_id = ? AND group_id IN (?)", customer.ID, db.ActiveCRMGroupIDs()).Find(&groupLinks).Error; err != nil {
		return GroupPermissionContext{}, fmt.Errorf("read the customer's CRM groups: %w", err)
	}
	if len(groupLinks) == 0 {
		return out, nil
	}

	groupIDs := make([]string, len(groupLinks))
	for i, link := range groupLinks {
		groupIDs[i] = link.GroupID
	}

	var groups []models.CRMGroup
	if err := tx.Where("id IN (?)", groupIDs).Find(&groups).Error; err != nil {
		return GroupPermissionContext{}, fmt.Errorf("read the customer's CRM group names: %w", err)
	}
	groupNameMap := make(map[string]string)
	for _, g := range groups {
		groupNameMap[g.ID] = g.Name
	}

	var endpoints []models.ERPEndpoint
	if err := tx.Where("tenant_id = ? AND group_id IN (?)", tenantID, groupIDs).Find(&endpoints).Error; err != nil {
		return GroupPermissionContext{}, fmt.Errorf("read the customer's ERP grant: %w", err)
	}

	groupEndpointMap := make(map[string][]ResourcePermission)
	for _, ep := range endpoints {
		groupEndpointMap[ep.GroupID] = append(groupEndpointMap[ep.GroupID], customerGroupPermission(ep))
	}

	for _, gid := range groupIDs {
		gp := GroupPermission{
			GroupID:   gid,
			GroupName: groupNameMap[gid],
			Resources: groupEndpointMap[gid],
		}
		out.Groups = append(out.Groups, gp)
	}

	return out, nil
}

// ResolvePermissions loads all CRM groups a customer belongs to and their
// ERPEndpoint configs. For private agents, returns an empty groups list
// (private = full access, enforced at gateway level).
func ResolvePermissions(ctx context.Context, tenantID, zaloUserID, customerCode, agentType string) (GroupPermissionContext, error) {
	return ResolvePermissionsWithGroup(ctx, tenantID, zaloUserID, customerCode, agentType, "")
}

// ResolvePrivateERPPermissions loads the tenant's configured private ERP grant.
func ResolvePrivateERPPermissions(ctx context.Context, tenantID string) (GroupPermissionContext, error) {
	permission := GroupPermissionContext{TenantID: tenantID, AgentType: "private"}
	if db.DB == nil || tenantID == "" {
		return permission, errors.New("ERP permission context is unavailable")
	}
	var endpoints []models.ERPEndpoint
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND group_id = ?", tenantID, "private_bot").Order("resource").
		Find(&endpoints).Error; err != nil {
		return permission, fmt.Errorf("load private ERP permissions: %w", err)
	}
	group := GroupPermission{GroupID: "private_bot", GroupName: "Private Chatbot"}
	for _, endpoint := range endpoints {
		group.Resources = append(group.Resources, resourcePermissionFromEndpoint(endpoint))
	}
	permission.Groups = []GroupPermission{group}
	return permission, nil
}

// ResolvePersonalZaloERPPermissions builds the grant for an already verified
// personal Zalo sender. Public grants resolve by the bound CRM record ID.
func ResolvePersonalZaloERPPermissions(ctx context.Context, tenantID, channelID, senderID, agentType string, customer models.ZaloCustomer) (GroupPermissionContext, error) {
	permissions := GroupPermissionContext{
		TenantID: tenantID, ChannelID: channelID, ZaloUserID: senderID, AgentType: agentType, PersonalZalo: true,
	}
	if db.DB == nil || tenantID == "" || channelID == "" || senderID == "" {
		return permissions, errors.New("ERP permission context is unavailable")
	}
	if agentType == "private" {
		privateGrant, err := ResolvePrivateERPPermissions(ctx, tenantID)
		permissions.Groups = privateGrant.Groups
		return permissions, err
	}
	if agentType != "public" || customer.ID == "" {
		return permissions, errors.New("verified customer is required for public ERP permissions")
	}
	grant, err := ResolveCustomerRecordERPPermissions(ctx, tenantID, customer.ID)
	if err != nil {
		return permissions, err
	}
	permissions.CustomerCodes, permissions.CustomerCode, permissions.Groups = grant.CustomerCodes, grant.CustomerCode, grant.Groups
	return permissions, nil
}

// ResolveCustomerRecordERPPermissions is the public grant of one approved
// Zalo customer record: its mã KH (primary first) and the ERP permissions of
// the CRM groups it belongs to. Personal Zalo turns of a verified sender and
// the sales test console (role-playing that customer in a 1:1 chat) use it.
func ResolveCustomerRecordERPPermissions(ctx context.Context, tenantID, customerID string) (GroupPermissionContext, error) {
	permissions := GroupPermissionContext{TenantID: tenantID, AgentType: "public"}
	if db.DB == nil || tenantID == "" || customerID == "" {
		return permissions, errors.New("ERP permission context is unavailable")
	}
	database := db.DB.WithContext(ctx)
	var verified models.ZaloCustomer
	if err := database.Where("id = ? AND tenant_id = ? AND status = ?", customerID, tenantID, "approved").Take(&verified).Error; err != nil {
		return permissions, fmt.Errorf("load verified ERP customer: %w", err)
	}
	if err := database.Model(&models.ZaloCustomerCode{}).
		Where("tenant_id = ? AND zalo_customer_id = ? AND TRIM(customer_code) <> ''", tenantID, verified.ID).
		Order("is_primary DESC, customer_code ASC").Pluck("customer_code", &permissions.CustomerCodes).Error; err != nil {
		return permissions, fmt.Errorf("load verified ERP customer codes: %w", err)
	}
	if len(permissions.CustomerCodes) == 0 && strings.TrimSpace(verified.CustomerCode) != "" {
		permissions.CustomerCodes = []string{strings.TrimSpace(verified.CustomerCode)}
	}
	if len(permissions.CustomerCodes) == 0 {
		return permissions, nil
	}
	permissions.CustomerCode = permissions.CustomerCodes[0]

	linkedGroups := database.Model(&models.CRMGroupCustomer{}).
		Select("group_id").Where("zalo_customer_id = ?", verified.ID)
	var groups []models.CRMGroup
	if err := database.Select("id", "name").Where("tenant_id = ? AND id IN (?)", tenantID, linkedGroups).Order("id").Find(&groups).Error; err != nil {
		return permissions, fmt.Errorf("load verified ERP customer groups: %w", err)
	}
	if len(groups) == 0 {
		return permissions, nil
	}
	groupIDs := make([]string, 0, len(groups))
	byGroup := make(map[string]int, len(groups))
	for index, group := range groups {
		groupIDs = append(groupIDs, group.ID)
		byGroup[group.ID] = index
		permissions.Groups = append(permissions.Groups, GroupPermission{GroupID: group.ID, GroupName: group.Name})
	}
	var endpoints []models.ERPEndpoint
	if err := database.Where("tenant_id = ? AND group_id IN ?", tenantID, groupIDs).Order("group_id, resource").
		Find(&endpoints).Error; err != nil {
		return permissions, fmt.Errorf("load public ERP permissions: %w", err)
	}
	for _, endpoint := range endpoints {
		group := &permissions.Groups[byGroup[endpoint.GroupID]]
		group.Resources = append(group.Resources, customerGroupPermission(endpoint))
	}
	return permissions, nil
}

// ResolvePersonalZaloGroupERPPermissions scopes a personal Zalo group chat to
// the CRM group linked to it (CRM → Nhóm Zalo): the group's mã KH and the
// group's ERP permissions, as a Zalo OA group chat gets them. senderID is who
// asked; their own customer link plays no part. A group with no mã KH or no
// ERP permissions returns no Groups: the turn then reads documents only.
func ResolvePersonalZaloGroupERPPermissions(ctx context.Context, tenantID, channelID, senderID, zaloGroupID, crmGroupID string) (GroupPermissionContext, error) {
	permissions := GroupPermissionContext{
		TenantID: tenantID, ChannelID: channelID, ZaloUserID: senderID, ZaloGroupID: zaloGroupID,
		AgentType: "public", PersonalZalo: true,
	}
	if db.DB == nil || tenantID == "" || channelID == "" || senderID == "" || zaloGroupID == "" || crmGroupID == "" {
		return permissions, errors.New("ERP permission context is unavailable")
	}
	// The normal (non-archived) scope: an archived CRM group grants nothing.
	var group models.CRMGroup
	if err := db.DB.WithContext(ctx).Select("id").
		Where("id = ? AND tenant_id = ? AND zalo_group_id = ? AND channel_id = ?", crmGroupID, tenantID, zaloGroupID, channelID).
		Take(&group).Error; err != nil {
		return permissions, fmt.Errorf("load CRM group: %w", err)
	}
	grant, err := ResolveCRMGroupERPPermissions(ctx, tenantID, group.ID)
	if err != nil {
		return permissions, err
	}
	permissions.CustomerCodes, permissions.CustomerCode, permissions.Groups = grant.CustomerCodes, grant.CustomerCode, grant.Groups
	return permissions, nil
}

// ResolveCRMGroupERPPermissions is the public grant of a chat in a CRM
// group: the group's mã KH (primary first) and the group's ERP permissions.
// A group with no mã KH grants nothing; an archived group is not found.
// Personal Zalo group chats and the sales test console (role-playing a
// customer inside that group) use it.
func ResolveCRMGroupERPPermissions(ctx context.Context, tenantID, crmGroupID string) (GroupPermissionContext, error) {
	permissions := GroupPermissionContext{TenantID: tenantID, AgentType: "public"}
	if db.DB == nil || tenantID == "" || crmGroupID == "" {
		return permissions, errors.New("ERP permission context is unavailable")
	}
	database := db.DB.WithContext(ctx)
	var group models.CRMGroup
	if err := database.Select("id", "name", "customer_code").
		Where("id = ? AND tenant_id = ?", crmGroupID, tenantID).Take(&group).Error; err != nil {
		return permissions, fmt.Errorf("load CRM group: %w", err)
	}
	var rows []models.CRMGroupCustomerCode
	if err := database.Where("tenant_id = ? AND group_id = ? AND TRIM(customer_code) <> ''", tenantID, group.ID).
		Order("is_primary DESC, customer_code ASC").Find(&rows).Error; err != nil {
		return permissions, fmt.Errorf("load CRM group customer codes: %w", err)
	}
	for _, row := range rows {
		permissions.CustomerCodes = append(permissions.CustomerCodes, strings.TrimSpace(row.CustomerCode))
	}
	if len(permissions.CustomerCodes) == 0 && strings.TrimSpace(group.CustomerCode) != "" {
		permissions.CustomerCodes = []string{strings.TrimSpace(group.CustomerCode)}
	}
	if len(permissions.CustomerCodes) == 0 {
		return permissions, nil
	}
	permissions.CustomerCode = permissions.CustomerCodes[0]
	var endpoints []models.ERPEndpoint
	if err := database.Where("tenant_id = ? AND group_id = ?", tenantID, group.ID).Order("resource").Find(&endpoints).Error; err != nil {
		return permissions, fmt.Errorf("load CRM group ERP permissions: %w", err)
	}
	grant := GroupPermission{GroupID: group.ID, GroupName: group.Name}
	for _, endpoint := range endpoints {
		grant.Resources = append(grant.Resources, customerGroupPermission(endpoint))
	}
	permissions.Groups = []GroupPermission{grant}
	return permissions, nil
}

// ---------------------------------------------------------------------------
// SignPermissionToken — creates HMAC-SHA256 signed JWT from permissions
// ---------------------------------------------------------------------------

// SignPermissionToken encodes the permission context into a signed JWT token.
// The token is valid for 5 minutes (covers the Langflow execution window).
func SignPermissionToken(permCtx GroupPermissionContext, signingKey string) (string, error) {
	if signingKey == "" {
		return "", fmt.Errorf("signing key is empty")
	}

	now := time.Now()
	claims := permissionClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			// A unique id per token: two turns signed in the same second with
			// the same scope (OA guests) stay two turns (agent session key).
			ID:        uuid.NewString(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(5 * time.Minute)),
			Issuer:    "cqa-gateway",
		},
		Permissions: permCtx,
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(signingKey))
}

// ---------------------------------------------------------------------------
// VerifyPermissionToken — verifies and decodes the signed JWT
// ---------------------------------------------------------------------------

// VerifyPermissionToken validates the JWT signature and expiry, then returns
// the decoded GroupPermissionContext. Returns error if tampered or expired.
func VerifyPermissionToken(tokenString, signingKey string) (*GroupPermissionContext, error) {
	if tokenString == "" {
		return nil, fmt.Errorf("empty permission token")
	}

	token, err := jwt.ParseWithClaims(tokenString, &permissionClaims{}, func(t *jwt.Token) (interface{}, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
		}
		return []byte(signingKey), nil
	})

	if err != nil {
		return nil, fmt.Errorf("invalid permission token: %w", err)
	}

	claims, ok := token.Claims.(*permissionClaims)
	if !ok || !token.Valid {
		return nil, fmt.Errorf("invalid permission token claims")
	}

	return &claims.Permissions, nil
}

// ---------------------------------------------------------------------------
// Helper: check if a resource is permitted for a given permission context
// ---------------------------------------------------------------------------

// IsResourceAllowed checks if a specific resource is enabled in any of the
// customer's groups. Returns the merged allowed product groups and the most
// permissive scope type across all groups that enable this resource.
func (ctx *GroupPermissionContext) IsResourceAllowed(resource string) (allowed bool, scopeType string, productGroups []string) {
	if ctx.AgentType == "private" {
		// Evaluate the "private_bot" group permissions if configured.
		// If private_bot is not configured yet (empty resources), fallback to full access.
		var hasAnyPrivateConfig = false
		for _, group := range ctx.Groups {
			if group.GroupID == "private_bot" && len(group.Resources) > 0 {
				hasAnyPrivateConfig = true
			}
		}

		if !hasAnyPrivateConfig {
			return true, "all", nil
		}

		for _, group := range ctx.Groups {
			if group.GroupID == "private_bot" {
				for _, res := range group.Resources {
					if res.Resource == resource {
						if res.IsEnabled {
							allowed = true
							scopeType = res.ScopeType
							productGroups = res.ProductGroups
							return
						}
					}
				}
			}
		}
		return false, "own", nil
	}

	// Per-group evaluation: each group's scope applies to that group's data
	// We return the union of all enabled groups' product filters
	// and the most permissive scope
	scopePriority := map[string]int{"all": 3, "assigned": 2, "own": 1}
	bestScope := ""
	bestPriority := 0

	seen := make(map[string]bool)

	for _, group := range ctx.Groups {
		for _, res := range group.Resources {
			if res.Resource == resource && res.IsEnabled {
				allowed = true

				// Merge product groups (union)
				for _, pg := range res.ProductGroups {
					if !seen[pg] {
						seen[pg] = true
						productGroups = append(productGroups, pg)
					}
				}

				// Keep most permissive scope
				priority := scopePriority[res.ScopeType]
				if priority > bestPriority {
					bestPriority = priority
					bestScope = res.ScopeType
				}
			}
		}
	}

	if bestScope == "" {
		bestScope = "own" // default to most restrictive
	}
	scopeType = bestScope

	return
}

// ResolveBrandFilter returns the brand (nhãn hiệu) boundary for a resource,
// parallel to the ProductGroups boundary in IsResourceAllowed but kept as a
// separate method so existing IsResourceAllowed callers are untouched.
//
// Returned semantics (safe by construction — an empty/"all" result never blocks):
//   - allBrands == true  → no brand restriction (the caller must NOT filter).
//   - allBrands == false && len(brands) > 0 → keep only products whose
//     lowercased nhan_hieu_name exactly equals one of brands.
//   - allBrands == false && len(brands) == 0 → coerced to allBrands=true
//     (no restriction) so a misconfigured/empty filter or a legacy JWT without
//     these fields can never silently hide every product.
func (ctx *GroupPermissionContext) ResolveBrandFilter(resource string) (brands []string, allBrands bool) {
	defer func() {
		if !allBrands && len(brands) == 0 {
			allBrands = true // empty list is never a restriction
		}
	}()

	if ctx.AgentType == "private" {
		hasAnyPrivateConfig := false
		for _, group := range ctx.Groups {
			if group.GroupID == "private_bot" && len(group.Resources) > 0 {
				hasAnyPrivateConfig = true
			}
		}
		if !hasAnyPrivateConfig {
			return nil, true // private_bot unconfigured → all brands
		}
		for _, group := range ctx.Groups {
			if group.GroupID != "private_bot" {
				continue
			}
			for _, res := range group.Resources {
				if res.Resource == resource && res.IsEnabled {
					return res.Brands, res.AllBrands
				}
			}
		}
		return nil, true
	}

	// Public/per-group: union brands across enabled groups; "all brands" in any
	// enabled group wins (most permissive), matching the scope-union semantics.
	seen := make(map[string]bool)
	anyEnabled := false
	for _, group := range ctx.Groups {
		for _, res := range group.Resources {
			if res.Resource != resource || !res.IsEnabled {
				continue
			}
			anyEnabled = true
			if res.AllBrands {
				return nil, true
			}
			for _, b := range res.Brands {
				if !seen[b] {
					seen[b] = true
					brands = append(brands, b)
				}
			}
		}
	}
	if !anyEnabled {
		return nil, true
	}
	return brands, false
}

// GetGroupSpecificPermission returns the permission for a specific resource
// within a specific group. Used when group context is known.
func (ctx *GroupPermissionContext) GetGroupSpecificPermission(groupID, resource string) *ResourcePermission {
	for _, group := range ctx.Groups {
		if group.GroupID == groupID {
			for _, res := range group.Resources {
				if res.Resource == resource {
					return &res
				}
			}
		}
	}
	return nil
}
