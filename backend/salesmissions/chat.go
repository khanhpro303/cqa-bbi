package salesmissions

import (
	"context"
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
// the CRM group's codes), labels stripped. Staff turns and the AI Engine bot
// get none.
func TurnCodes(tenantID string, p *engine.GroupPermissionContext) []string {
	if p == nil || p.AgentType != agents.TierPublic || p.AgentKey == "" || p.TenantID != tenantID {
		return nil
	}
	var codes []string
	switch {
	case len(p.CustomerCodes) > 0:
		codes = p.CustomerCodes
	case strings.TrimSpace(p.CustomerCode) != "":
		codes = []string{p.CustomerCode}
	case p.PersonalZalo:
		return nil
	default:
		groupIDs := make([]string, 0, len(p.Groups))
		for _, g := range p.Groups {
			groupIDs = append(groupIDs, g.GroupID)
		}
		if len(groupIDs) == 0 || db.DB == nil {
			return nil
		}
		codes = db.GetGroupCustomerCodes(tenantID, groupIDs)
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
	return out
}

// ForTurn returns the missions the turn's agent works on in this chat.
//
// A sales test-console turn works only on its sandbox mission.
func ForTurn(ctx context.Context, tenantID string, p *engine.GroupPermissionContext) []models.SalesMission {
	codes := TurnCodes(tenantID, p)
	if len(codes) == 0 {
		return nil
	}
	if p.SalesSandboxMissionID != "" {
		return sandboxForTurn(ctx, tenantID, codes, p)
	}
	return ForChat(ctx, tenantID, codes, p.AgentKey)
}

// PromptBlock is the negotiation guide with the chat's missions, for the
// answering agent's system prompt, or "" when the chat has none. The caller
// checks that the agent has the mission tools (agents.Plan.UsesRule).
func PromptBlock(ctx context.Context, tenantID string, p *engine.GroupPermissionContext) string {
	if p == nil || (p.DryRun && p.SalesSandboxMissionID == "") {
		return ""
	}
	missions := ForTurn(ctx, tenantID, p)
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
	return engine.BuildTaskPrompt(tenantID, engine.PromptSalesMissionGuide, map[string]string{"missions": strings.Join(briefs, "\n\n")})
}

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
	conn(ctx).Where("tenant_id = ? AND mission_id = ? AND status = ? AND expires_at > ?", m.TenantID, m.ID, QuestionPending, now()).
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

// PlanForCustomer hands a verified customer's turn to the sales coordinator
// when the customer has an open mission: the mission's sales agent answers,
// on whatever channel the customer writes. ok is false when the customer has
// none, or agents, the coordinator or the agent are off; the channel's own
// coordinator answers then.
func PlanForCustomer(ctx context.Context, tenantID string, codes []string) (agents.Plan, bool) {
	codes = CustomerCodes(codes)
	if db.DB == nil || tenantID == "" || len(codes) == 0 {
		return agents.Plan{}, false
	}
	var missions []models.SalesMission
	if err := conn(ctx).Select("id", "agent_key", "deadline", "status").
		Where("tenant_id = ? AND customer_code IN ? AND status IN ? AND sandbox = ?", tenantID, codes, []string{StatusActive, StatusAwaitingConfirm, StatusNeedsManager}, false).
		Where("deadline IS NULL OR deadline > ?", now()).Order("created_at").Limit(10).Find(&missions).Error; err != nil || len(missions) == 0 {
		return agents.Plan{}, false
	}
	for _, m := range missions {
		plan, ok, err := salesPlan(ctx, tenantID, m.AgentKey)
		if err != nil {
			log.Printf("[sales-missions] sales coordinator for mission %s: %v", m.ID, err)
			return agents.Plan{}, false
		}
		if ok {
			return plan, true
		}
	}
	return agents.Plan{}, false
}

// salesPlan is replaced in tests.
var salesPlan = agents.SalesPlan
