package salesmissions

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// TurnCodes is the verified customer of a chat turn that may run a mission:
// a signed customer-tier turn answered by a specialist agent. Its codes are
// the ones the ERP tools treat as the customer's own (the signed codes, else
// the CRM group's codes), labels stripped. Staff turns and work that
// runs as no agent get none. A database error reading the group's codes is returned as such,
// never as "no customer".
func TurnCodes(ctx context.Context, tenantID string, p *engine.GroupPermissionContext) ([]string, error) {
	if p == nil || p.AgentType != agents.TierPublic || p.AgentKey == "" || p.TenantID != tenantID {
		return nil, nil
	}
	var codes []string
	switch {
	case len(p.CustomerCodes) > 0:
		codes = p.CustomerCodes
	case strings.TrimSpace(p.CustomerCode) != "":
		codes = []string{p.CustomerCode}
	case p.PersonalZalo:
		return nil, nil
	default:
		groupIDs := make([]string, 0, len(p.Groups))
		for _, g := range p.Groups {
			groupIDs = append(groupIDs, g.GroupID)
		}
		if len(groupIDs) == 0 {
			return nil, nil
		}
		if db.DB == nil {
			return nil, errors.New("sales missions database unavailable")
		}
		var err error
		if codes, err = db.ReadGroupCustomerCodes(ctx, tenantID, groupIDs); err != nil {
			return nil, fmt.Errorf("read the turn's group customer codes: %w", err)
		}
	}
	out := make([]string, 0, len(codes))
	seen := map[string]bool{}
	for _, c := range codes {
		c = strings.TrimSpace(c)
		if i := strings.Index(c, " - "); i >= 0 {
			c = strings.TrimSpace(c[:i])
		}
		c = strings.ToUpper(c)
		if c != "" && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out, nil
}

// ForTurn returns the missions the turn's agent works on in this chat. err:
// the turn's customer could not be read, which is not "no missions".
//
// A sales test-console turn works only on its sandbox mission.
func ForTurn(ctx context.Context, tenantID string, p *engine.GroupPermissionContext) ([]models.SalesMission, error) {
	codes, err := TurnCodes(ctx, tenantID, p)
	if err != nil || len(codes) == 0 {
		return nil, err
	}
	if p.SalesSandboxMissionID != "" {
		return sandboxForTurn(ctx, tenantID, codes, p)
	}
	group := p.GroupChat || p.ZaloGroupID != ""
	missions, err := ForChat(ctx, tenantID, codes, p.AgentKey)
	if err != nil {
		return nil, err
	}
	out := missions[:0]
	for _, m := range missions {
		if ScopeAllows(m.ChatScope, group) {
			out = append(out, m)
		}
	}
	return out, nil
}

// PromptBlock is the negotiation guide with the chat's missions, for the
// answering agent's system prompt, or "" when the chat has none. The caller
// checks that the agent has the mission tools (agents.Plan.UsesRule).
func PromptBlock(ctx context.Context, tenantID string, p *engine.GroupPermissionContext) string {
	if p == nil || (p.DryRun && p.SalesSandboxMissionID == "") {
		return ""
	}
	missions, err := ForTurn(ctx, tenantID, p)
	if err != nil {
		// The guide is left out of this turn; the mission tools report the
		// same fault if the agent calls them.
		log.Printf("[sales-missions] prompt for tenant %s: %v", tenantID, err)
		return ""
	}
	if len(missions) == 0 {
		return ""
	}
	loc, err := time.LoadLocation(engine.TenantTimezone(tenantID))
	if err != nil || loc == nil {
		loc = time.Local
	}
	briefs := make([]string, 0, len(missions))
	for _, m := range missions {
		briefs = append(briefs, Brief(m, loc, WaitingQuestions(ctx, m)...))
	}
	block := engine.BuildTaskPrompt(tenantID, engine.PromptSalesMissionGuide, map[string]string{"missions": strings.Join(briefs, "\n\n")})
	if CustomerContext != nil {
		if extra := strings.TrimSpace(CustomerContext(ctx, tenantID, p)); extra != "" {
			block += "\n\n" + extra
		}
	}
	return block
}

// CustomerContext returns the customer's pre-loaded ERP data for a turn with
// a mission (purchase history, recommendations...: the answers of the
// agent's own read tools, within the chat's ERP permissions), or "". The
// ERP MCP server lives in package handlers, which sets it.
var CustomerContext func(ctx context.Context, tenantID string, p *engine.GroupPermissionContext) string

// AppendPrompt adds PromptBlock to a system prompt.
func AppendPrompt(ctx context.Context, tenantID string, p *engine.GroupPermissionContext, systemPrompt string) string {
	if strings.TrimSpace(systemPrompt) == "" {
		return systemPrompt
	}
	block := PromptBlock(ctx, tenantID, p)
	if strings.TrimSpace(block) == "" {
		return systemPrompt
	}
	return systemPrompt + "\n\n" + block
}

// Negotiating reports whether a customer with codes has a mission the agents
// are negotiating. The worker keeps such a chat with the bot when the intent
// classifier reads a short counter-offer ("1tr6 được không") as small talk.
func Negotiating(ctx context.Context, tenantID string, codes []string) bool {
	if db.DB == nil || tenantID == "" || len(codes) == 0 {
		return false
	}
	upper := make([]string, 0, len(codes))
	for _, c := range codes {
		c = strings.TrimSpace(c)
		if i := strings.Index(c, " - "); i >= 0 {
			c = strings.TrimSpace(c[:i])
		}
		if c != "" {
			upper = append(upper, strings.ToUpper(c))
		}
	}
	if len(upper) == 0 {
		return false
	}
	var n int64
	err := db.DB.WithContext(ctx).Model(&models.SalesMission{}).
		Where("tenant_id = ? AND customer_code IN ? AND status IN ? AND sandbox = ?", tenantID, upper, []string{StatusActive, StatusAwaitingConfirm}, false).
		Where("deadline IS NULL OR deadline > ?", now()).Count(&n).Error
	return err == nil && n > 0
}

// WaitingQuestions returns the mission's question still waiting for the
// person in charge, if any.
func WaitingQuestions(ctx context.Context, m models.SalesMission) []models.SalesMissionQuestion {
	if db.DB == nil {
		return nil
	}
	var out []models.SalesMissionQuestion
	// A question about where to write first is not the bot's to wait on.
	conn(ctx).Where("tenant_id = ? AND mission_id = ? AND status = ? AND expires_at > ? AND kind <> ?", m.TenantID, m.ID, QuestionPending, now(), KindOpening).
		Order("asked_at DESC").Limit(1).Find(&out)
	return out
}

// CustomerCodes normalizes mã KH values (labels after " - " dropped,
// upper case, no duplicates).
func CustomerCodes(codes []string) []string {
	out := make([]string, 0, len(codes))
	seen := map[string]bool{}
	for _, c := range codes {
		c = strings.TrimSpace(c)
		if i := strings.Index(c, " - "); i >= 0 {
			c = strings.TrimSpace(c[:i])
		}
		c = strings.ToUpper(c)
		if c != "" && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

// PlanForCustomer adds the sales agent of a verified customer's open
// mission to base, the plan of the channel's own coordinator, for a chat
// that is a group or 1:1 (group): the coordinator then picks, message by
// message, between its agents and the sales agent (agents.Plan.WithSales).
// A mission works only in the chats its ChatScope allows, and not before its
// start time. ok is false when the customer has no such mission, or agents,
// the sales coordinator or the agent are off: base answers as before.
func PlanForCustomer(ctx context.Context, tenantID string, codes []string, group bool, base agents.Plan) (agents.Plan, bool) {
	codes = CustomerCodes(codes)
	if db.DB == nil || tenantID == "" || len(codes) == 0 {
		return base, false
	}
	var missions []models.SalesMission
	if err := conn(ctx).Select("id", "tenant_id", "title", "sku", "product_name", "line_code", "lot_mode", "agent_key", "deadline", "status", "chat_scope",
		"offers", "customer_bid", "opening_status").
		Where("tenant_id = ? AND customer_code IN ? AND status IN ? AND sandbox = ?", tenantID, codes, []string{StatusActive, StatusAwaitingConfirm, StatusNeedsManager}, false).
		Where("deadline IS NULL OR deadline > ?", now()).Order("created_at").Limit(10).Find(&missions).Error; err != nil || len(missions) == 0 {
		return base, false
	}
	for _, m := range missions {
		if !ScopeAllows(m.ChatScope, group) {
			continue
		}
		plan, ok, err := salesPlan(ctx, tenantID, m.AgentKey)
		if err != nil {
			log.Printf("[sales-missions] sales coordinator for mission %s: %v", m.ID, err)
			return base, false
		}
		if ok {
			engaged := m.Status != StatusActive || m.Offers > 0 || m.CustomerBid > 0 || m.OpeningStatus == OpeningSent
			return base.WithSales(plan, engaged, routerHint(m)), true
		}
	}
	return base, false
}

// routerHint tells the channel's coordinator what the sales agent is for
// (AI Engine message template sales_router_hint).
func routerHint(m models.SalesMission) string {
	product := oneLine(m.ProductName)
	if product == "" {
		product = m.SKU
	}
	return engine.FillMessageTemplate(engine.TaskPromptInstructions(m.TenantID, engine.PromptSalesRouterHint),
		map[string]string{"nhiem_vu": oneLine(m.Title), "san_pham": product}, nil)
}

// salesPlan is replaced in tests.
var salesPlan = agents.SalesPlan
