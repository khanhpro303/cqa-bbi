package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agentmemory"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/workers"
)

const personalZaloERPUnavailable = "Dạ em chưa thể thực hiện tra cứu này trên kênh Zalo này. Anh/chị vui lòng thử lại hoặc liên hệ nhân viên phụ trách ạ."

func personalZaloDirectGreeting(agentType string) string {
	if agentType == "private" {
		return "Chào anh/chị, em là trợ lý nội bộ. Anh/chị cần em hỗ trợ tra cứu gì ạ?"
	}
	return "Dạ em chào anh/chị. Anh/chị cần em hỗ trợ thông tin gì ạ?"
}

type personalZaloDirectGrant struct {
	flow           engine.LangflowConfig
	flowID         string
	flowScope      string
	permission     string
	customer       string
	agentToken     string
	grantHash      string
	turnID         string
	prompt         string
	complaintGuide string
	draftGuide     string
	handoverGuide  string
	// appGuide goes with the tools of the app in a staff member's own chat.
	appGuide   string
	replyGuide string
	// guidesOnDemand: the agent reads its ERP rules with read_agent_playbook.
	guidesOnDemand bool
	// memory is the chat's profile card and last session summary, added to
	// the prompt (never in place of it).
	memory string
	// staffMemory is a verified staff member's long-term memory block
	// (agentmemory.PromptBlock), added to the reply guide.
	staffMemory string
	// assistants is the block on their personal assistants
	// (agenttask.AssistantsPrompt), added after it; assistantsGrant is what
	// the turn runs them with.
	assistants      string
	assistantsGrant *engine.AssistantsGrant
	// secondBrain finds the note draft that the reply has to show
	// (agents.ShowNoteDraft).
	secondBrain *engine.SecondBrainGrant
	// simulate signs the complaint grant for an Internbot draft: the
	// complaint is previewed, not recorded.
	simulate         bool
	complaintCRMCode string
	showImages       bool
	// productAdvice adds the product advice rule (the agent has product
	// tools).
	kiotViet              bool
	productAdvice         bool
	skipStockPick         bool
	advicePermissions     *engine.GroupPermissionContext
	erpPermissions        *engine.GroupPermissionContext
	missingDealerCode     bool
	reconciliationID      string
	reconciliationGuide   string
	reconciliationCurrent string
	reconciliationConfig  *config.Config
	sepayAgent            agents.Agent
	sepaySigningKey       string
}

// preparePersonalZaloDirectGrant builds a verified 1:1 turn. plan says who
// answers it, with its prompt, flow and tools.
func preparePersonalZaloDirectGrant(ctx context.Context, cfg *config.Config, req personalZaloChatbotRequest, identity personalZaloERPIdentity, flow engine.LangflowConfig, sessionScope string, settings map[string]models.AppSetting, plan agents.Plan, draft bool) (personalZaloDirectGrant, error) {
	// An agent that reads its guides on demand gets the product advice and
	// ERP rules from read_agent_playbook, not in its prompt.
	grant := personalZaloDirectGrant{flow: flow, skipStockPick: !plan.Allows("inventory_by_line"),
		productAdvice: plan.UsesRule(engine.PromptProductAdvice) && !plan.GuidesOnDemand(), guidesOnDemand: plan.GuidesOnDemand()}
	// A native agent answers with its own model: the tenant's Langflow
	// flows are not needed, and their checks do not apply.
	_, native := plan.NativeRuntime()
	if !native && identity.AgentType != "private" && flow.PublicFlowID == "" {
		return grant, nil
	}
	flowID, flowSource := flow.FlowFor(identity.AgentType)
	flowID, _ = plan.Flow(flowID)
	if native {
		flowID = agents.RuntimeNative
	} else if flow.APIURL == "" || flowID == "" || canonicalAIFlowID(flow.PublicFlowID) == canonicalAIFlowID(flow.FlowID) ||
		(identity.AgentType != "private" && canonicalAIFlowID(flowID) == canonicalAIFlowID(flow.FlowID)) {
		return grant, nil
	}
	grant.flowID = flowID
	grant.prompt = strings.TrimSpace(plan.BasePrompt())
	permissions := engine.GroupPermissionContext{
		TenantID: req.TenantID, ChannelID: req.ChannelID, ZaloUserID: req.SenderID,
		AgentType: identity.AgentType, PersonalZalo: true,
	}
	erpAgentToken := ""
	if agentToken := personalZaloERPAgentToken(settings, identity.AgentType); agentToken != "" {
		var err error
		permissions, err = resolvePersonalZaloIdentityPermissions(ctx, req, identity)
		if err != nil {
			return grant, err
		}
		grant.grantHash = personalZaloPermissionsHash(permissions)
		if identity.CRMGroupID != "" {
			engine.LimitZaloGroupResources(&permissions)
		}
		grant.missingDealerCode = identity.AgentType == agents.TierPublic && !hasLinkedPromotionDealerCode(&permissions)
		erpAgentToken = agentToken
	}
	if !draft && identity.AgentType == agents.TierPublic && req.ThreadType == personalZaloThreadUser &&
		identity.Customer.ID != "" && identity.Customer.KiotVietBranchID > 0 &&
		req.SenderID == req.ThreadID && (native || (flow.APIURLSource == engine.LangflowSourceTenant &&
		flow.APIKeySource == engine.LangflowSourceTenant)) && plan.Allows(agents.ToolReconcileKiotVietInvoices) {
		permissions.VerifiedZaloCustomerID = identity.Customer.ID
	}
	digest := sha256.Sum256([]byte(strings.Join([]string{sessionScope, identity.ID, identity.AgentType, flowID, grant.grantHash}, "\x00")))
	grant.flowScope = "personal-zalo-" + hex.EncodeToString(digest[:])
	hasERPGrant := len(permissions.Groups) > 0
	grant.kiotViet = permissions.VerifiedZaloCustomerID != ""
	if hasERPGrant || grant.kiotViet || plan.Mode == agents.ModeAgent {
		if cfg.EncryptionKey == "" {
			return grant, errors.New("specialist permission signing is unavailable")
		}
		permissions.PersonalZaloSessionID = grant.flowScope
		permissions.GroupChat = req.ThreadType == personalZaloThreadGroup
		if permissions.GroupChat {
			permissions.ZaloGroupID, permissions.Simulate = req.ThreadID, draft
		}
		if !draft && identity.AgentType == agents.TierPrivate && req.ThreadType == personalZaloThreadUser {
			// Đồng nghiệp tools tell this staff message from the one a plan
			// was drafted on.
			permissions.InternalWorkTurnID, permissions.InternalWorkTurnAt = dongNghiepTurnID(req), personalZaloTurnStart(req)
			// Their own chat with the bot: the long-term memory is theirs.
			permissions.StaffID, permissions.StaffUserID = identity.ID, identity.StaffUserID
		}
		if draft && identity.AgentType == agents.TierPrivate && req.ThreadType == personalZaloThreadUser {
			// An Internbot answers them in their own chat: so is it there.
			permissions.MemoryStaff = &engine.MemoryStaff{StaffID: identity.ID, UserID: identity.StaffUserID}
		}
		if draft && identity.AgentType == agents.TierPrivate && req.ThreadType == personalZaloThreadUser && (identity.StaffUserID != "" || slices.ContainsFunc(internbotStaffTools, plan.Allows)) {
			permissions.StaffMessage = &engine.StaffMessage{UserID: identity.StaffUserID, TurnID: dongNghiepTurnID(req), TurnAt: personalZaloTurnStart(req)}
		}
		permissions.Assistants = personalZaloAssistants(ctx, req, identity)
		permissions.SecondBrain = identity.SecondBrain
		grant.secondBrain = permissions.SecondBrain
		// After grantHash: stillAuthorized compares it with freshly resolved
		// ERP permissions, which carry no agent.
		plan.Sign(&permissions)
		if permissions.ToolAllowed(agents.ToolAppFind) {
			grant.appGuide = engine.TaskPromptText(req.TenantID, engine.PromptStaffAppTurn)
		}
		if hasERPGrant {
			prefix := "personal-zalo-erp:"
			if draft {
				prefix = internbotERPReadPrefix
			}
			grant.turnID = prefix + uuid.NewString()
			permissions.TurnID = grant.turnID
			permissions.UnansweredLookupID = grant.turnID
			if identity.AgentType == agents.TierPublic {
				permissions.ERPReadAttemptID = grant.turnID
			}
			permissions.PersonalZaloOrderScope = identity.OrderScope
		}
		var err error
		grant.permission, err = engine.SignPermissionToken(permissions, cfg.EncryptionKey)
		if err != nil {
			return grant, err
		}
		if _, _, ok := permissions.MemoryOwner(); ok {
			grant.staffMemory = agentmemory.PromptBlock(ctx, &permissions, agentmemory.TurnScope{
				CustomerCodes:  permissions.CustomerCodes,
				GuidesOnDemand: plan.GuidesOnDemand() && permissions.AgentGuideID != "",
			})
		}
		grant.assistants, grant.assistantsGrant = agenttask.AssistantsPrompt(ctx, &permissions), permissions.Assistants
		grant.agentToken = erpAgentToken
		if hasERPGrant {
			grant.customer = permissions.CustomerCode
			grant.erpPermissions = &permissions
		}
		if hasERPGrant && plan.AllowsGroup(agents.ToolGroupProducts) {
			grant.advicePermissions = &permissions
		}
	}
	if grant.kiotViet && grant.agentToken == "" {
		token, err := signKnowledgePreviewToken(cfg.EncryptionKey, req.TenantID, identity.AgentType)
		if err != nil {
			return grant, err
		}
		grant.agentToken = token
	}
	if cfg.EncryptionKey != "" && (native || (flowSource == engine.LangflowSourceTenant && flow.APIKeySource == engine.LangflowSourceTenant)) {
		if grant.agentToken == "" {
			token, err := signKnowledgePreviewToken(cfg.EncryptionKey, req.TenantID, identity.AgentType)
			if err != nil {
				return grant, err
			}
			grant.agentToken = token
		}
		grant.showImages = plan.UsesRule(engine.PromptPZKnowledgeImages)
	}
	if !draft && !native && plan.Mode == agents.ModeAgent && identity.AgentType == agents.TierPrivate &&
		req.SchemaVersion == personalZaloDirectProtocol && req.ThreadType == personalZaloThreadUser &&
		req.SenderID != "" && req.SenderID == req.ThreadID && req.SenderID != req.AccountExternalID && plan.Selection.Agent.SePayLookupEnabled() {
		grant.sepayAgent = plan.Selection.Agent
		grant.sepaySigningKey = cfg.EncryptionKey
	}
	if plan.Mode == agents.ModeAgent && grant.agentToken == "" {
		return grant, errors.New("specialist scoped agent token is unavailable")
	}
	return grant, nil
}

// personalZaloGroupChatResource reports whether a CRM group chat on personal
// Zalo may use an ERP resource, in Chatbot replies and Internbot drafts alike.
func personalZaloGroupChatResource(resource string) bool {
	return engine.ZaloGroupResource(resource)
}

// personalZaloERPAgentToken is the ERP MCP credential a verified 1:1 turn of
// agentType runs with, or "" when ERP is off for that role or has no token;
// the turn then reads documents only.
func personalZaloERPAgentToken(settings map[string]models.AppSetting, agentType string) string {
	token := strings.TrimSpace(settings["ai_agent_erp_token_"+agentType].ValuePlain)
	if agentType == "private" && token == "" {
		token = strings.TrimSpace(settings["ai_agent_erp_token"].ValuePlain)
	}
	if token == "" || !erpActiveForRole(settings, agentType) {
		return ""
	}
	return token
}

func personalZaloPermissionsHash(permissions engine.GroupPermissionContext) string {
	// The DTO holds only serializable fields. Hash the resolved grants without
	// the one-use turn identifier so conversation history follows the same scope.
	data, _ := json.Marshal(permissions)
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func (g personalZaloDirectGrant) stillAuthorized(ctx context.Context, req personalZaloChatbotRequest, identity personalZaloERPIdentity, settings map[string]models.AppSetting) bool {
	if g.grantHash == "" {
		return true
	}
	if !erpActiveForRole(settings, identity.AgentType) {
		return false
	}
	current, err := resolvePersonalZaloIdentityPermissions(ctx, req, identity)
	return err == nil && g.grantHash == personalZaloPermissionsHash(current)
}

type personalZaloImageSelection struct {
	knowledgeIDs   []string
	products       []models.ProductAdvisoryImage
	sepayReportPNG []byte
}

func (g personalZaloDirectGrant) run(ctx context.Context, langflow engine.FlowRunner, channel models.Channel, req personalZaloChatbotRequest) (string, personalZaloImageSelection, error) {
	defer endPersonalZaloReconciliation(context.WithoutCancel(ctx), g.reconciliationID)
	if g.flowID == "" {
		return personalZaloERPUnavailable, personalZaloImageSelection{}, nil
	}
	if !g.skipStockPick && len(req.quotedWorks) == 0 {
		if reply := g.answerPersonalZaloStockPick(ctx, req); reply != "" {
			return reply, personalZaloImageSelection{}, nil
		}
	}
	input, prompt := req.Text, g.prompt
	if prompt != "" {
		prompt += "\n\n" + engine.TaskPromptText(req.TenantID, engine.PromptPZDirectTurn)
		if g.turnID == "" {
			if g.kiotViet {
				prompt += " " + engine.TenantToolText(ctx, req.TenantID, engine.PromptToolKiotVietRule, nil)
			} else {
				prompt += " " + engine.TaskPromptText(req.TenantID, engine.PromptPZNoERP)
			}
		}
	}
	if g.memory != "" && prompt != "" {
		prompt += "\n\n" + g.memory
	}
	handoverGuide := g.handoverGuide
	if handoverGuide != "" && g.complaintGuide != "" {
		handoverGuide = engine.TaskPromptText(req.TenantID, engine.PromptPZHandoverComplaintLead) + " " + handoverGuide
	}
	input, prompt = addPersonalZaloHandoverGuide(input, prompt, strings.TrimSpace(handoverGuide+"\n\n"+g.appGuide))
	if g.complaintGuide != "" {
		prompt = strings.TrimSpace(prompt + "\n\n" + g.complaintGuide)
	}
	if g.draftGuide != "" {
		if prompt == "" {
			who := "khách"
			if req.staffSender {
				who = "nhân viên"
			}
			input = g.draftGuide + "\n\nTin nhắn của " + who + ":\n" + input
		} else {
			prompt += "\n\n" + g.draftGuide
		}
	}
	if g.agentToken != "" && g.productAdvice {
		input, prompt = engine.AddProductAdviceInstruction(req.TenantID, input, prompt)
	}
	var productCandidates []models.ProductAdvisoryImage
	if g.advicePermissions != nil {
		adviceContext, images, err := workers.PersonalZaloProductAdvice(ctx, g.advicePermissions, req.Text)
		productCandidates = images
		switch {
		case err != nil:
			log.Printf("[product-advisory] catalog lookup for personal Zalo channel %s failed: %v", channel.ID, err)
		case adviceContext != "" && prompt != "":
			prompt += "\n\n" + adviceContext
		case adviceContext != "":
			input += "\n\n" + adviceContext
		}
	}
	if g.showImages {
		input, prompt = engine.AddPersonalZaloKnowledgeImageInstruction(req.TenantID, input, prompt)
	}
	if g.replyGuide != "" {
		input, prompt = engine.AddZaloReplyGuide(input, prompt, g.replyGuide)
	}
	if g.reconciliationGuide != "" {
		input += "\n\nTin nhắn mới nhất đã xác thực: " + g.reconciliationCurrent
		input, prompt = engine.AddZaloReplyGuide(input, prompt, g.reconciliationGuide)
	}
	promotion := PromotionPromptForTurn(ctx, g.erpPermissions)
	if g.erpPermissions == nil {
		promotion.MissingDealerCode = g.missingDealerCode
	}
	if !g.guidesOnDemand {
		input, prompt = engine.AddERPLookupInstructions(input, prompt, g.erpPermissions, strings.HasPrefix(g.turnID, internbotERPReadPrefix), promotion.Lookup)
	}
	input, prompt = promotion.AddFallback(req.TenantID, input, prompt)
	result, err := agents.RunZaloSePayLangflow(ctx, langflow, g.flow, agents.RunInput{
		Agent: g.sepayAgent, Tier: agents.TierPrivate, SessionID: g.flowScope, SenderID: g.flowScope,
		Input: input, SystemPrompt: prompt, PermissionToken: g.permission, AgentToken: g.agentToken,
		CustomerCode: g.customer, FlowID: g.flowID,
	}, g.sepaySigningKey)
	if _, handled := finishPersonalZaloReconciliation(context.WithoutCancel(ctx), g.reconciliationConfig, g.reconciliationID); handled {
		return "", personalZaloImageSelection{}, errPersonalZaloReconciliationHandled
	}
	if err != nil {
		return "", personalZaloImageSelection{}, err
	}
	if menu := g.publishPersonalZaloStockMenu(ctx); menu != "" {
		return menu, personalZaloImageSelection{}, nil
	}
	if _, text, _ := engine.TakePromptDelivery(ctx, g.turnID); text != "" {
		return text, personalZaloImageSelection{}, nil
	}
	if strings.Contains(result.Text, "[RICH_MESSAGE_SENT]") {
		return personalZaloERPUnavailable, personalZaloImageSelection{}, nil
	}
	if len(result.SePayReportPNG) == 0 {
		result.Text = workers.EnforceArrivalHandover(ctx, req.Text, result.Text, g.erpPermissions, g.permission, g.agentToken)
	}
	text, productImages := workers.ParsePersonalZaloProductAdviceImages(result.Text, productCandidates)
	images := personalZaloImageSelection{products: productImages, sepayReportPNG: result.SePayReportPNG}
	if g.showImages {
		text, images.knowledgeIDs = engine.ParsePersonalZaloKnowledgeImageReply(text)
	} else {
		text, _ = engine.ParseKnowledgeImageReply(text, 0)
	}
	return text, images, nil
}
