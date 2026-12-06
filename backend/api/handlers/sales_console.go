package handlers

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/salesmissions"
	"github.com/vietbui/chat-quality-agent/workers"
)

// Sales test console (Agents AI › Thử Sales agent): the tester picks a sales
// agent and a mã KH to role-play, gives the chat a sandbox mission and chats
// as the customer. The agent runs on its real prompt, runtime and tools; ERP
// reads are live (read only), the mission tools run on the sandbox mission,
// and every other write is refused (DryRun). The tester also plays the person
// in charge: the bot's questions wait in the console. Nothing is sent to a
// customer or to staff, and the mission never shows in real chats or lists.

type salesConsoleState struct {
	Mission   salesMissionView              `json:"mission"`
	Events    []models.SalesMissionEvent    `json:"events"`
	Questions []models.SalesMissionQuestion `json:"questions"`
}

// salesConsoleMission loads the sandbox mission of the route for the caller:
// its tester, or an owner or admin.
func salesConsoleMission(c *gin.Context) (*salesConsoleState, bool) {
	tenantID, userID := middleware.GetTenantID(c), middleware.GetUserID(c)
	state, err := loadSalesConsoleState(c.Request.Context(), tenantID, c.Param("missionId"))
	if err != nil {
		salesMissionError(c, err)
		return nil, false
	}
	role := middleware.GetTenantRole(c)
	if state.Mission.CreatedBy != userID && role != "owner" && role != "admin" {
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
		return nil, false
	}
	return state, true
}

func loadSalesConsoleState(ctx context.Context, tenantID, id string) (*salesConsoleState, error) {
	m, events, questions, err := salesmissions.Sandbox(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	var waiting []models.SalesMissionQuestion
	for _, q := range questions {
		if q.Status == salesmissions.QuestionPending && q.ExpiresAt.After(time.Now()) {
			waiting = append(waiting, q)
			break
		}
	}
	return &salesConsoleState{
		Mission: salesMissionView{SalesMission: *m, StatusLabel: salesmissions.StatusLabel(m.Status),
			BotBrief: salesmissions.Brief(*m, salesMissionLocation(tenantID), waiting...)},
		Events: events, Questions: questions,
	}, nil
}

// CreateSalesConsoleSession starts a test chat with a sandbox mission.
//
// POST /tenants/:tenantId/sales-console/sessions  (body: a mission's fields;
// agent_key is required)
func CreateSalesConsoleSession(c *gin.Context) {
	var in salesmissions.Input
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_json"})
		return
	}
	tenantID, userID := middleware.GetTenantID(c), middleware.GetUserID(c)
	ctx := c.Request.Context()
	m, err := salesmissions.CreateSandbox(ctx, tenantID, userID, in)
	if err != nil {
		salesMissionError(c, err)
		return
	}
	state, err := loadSalesConsoleState(ctx, tenantID, m.ID)
	if err != nil {
		salesMissionError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"state": state, "session_id": uuid.NewString()})
}

// GetSalesConsoleSession returns a test chat's mission state.
func GetSalesConsoleSession(c *gin.Context) {
	state, ok := salesConsoleMission(c)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"state": state})
}

// DeleteSalesConsoleSession ends a test chat and removes its sandbox mission.
func DeleteSalesConsoleSession(c *gin.Context) {
	state, ok := salesConsoleMission(c)
	if !ok {
		return
	}
	if err := salesmissions.DeleteSandbox(c.Request.Context(), middleware.GetTenantID(c), state.Mission.ID); err != nil {
		salesMissionError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// salesConsoleTurn is a message already in the test chat.
type salesConsoleTurn struct {
	Role string `json:"role"` // customer | bot
	Text string `json:"text"`
}

const salesConsoleMaxHistory = 30

// SalesConsoleMessage lets the sales agent answer the role-played customer.
//
// POST /tenants/:tenantId/sales-console/sessions/:missionId/message
//
//	{"message", "session_id": uuid from the session, "history": [{role, text}]}
//
// history is the chat so far (the native runtime keeps no memory of its own).
// "XÁC NHẬN" while the order confirmation waits plays the customer confirming
// it: the mission is won as if the order were written, Cloudify is not called.
func NewSalesConsoleMessage(cfg *config.Config) gin.HandlerFunc {
	client := engine.NewLangflowPreviewClient(cfg)
	return func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 128<<10)
		var req struct {
			Message   string             `json:"message"`
			SessionID string             `json:"session_id"`
			History   []salesConsoleTurn `json:"history"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
			return
		}
		message := strings.TrimSpace(req.Message)
		if message == "" || utf8.RuneCountInString(message) > 2000 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
			return
		}
		state, ok := salesConsoleMission(c)
		if !ok {
			return
		}
		tenantID, userID := middleware.GetTenantID(c), middleware.GetUserID(c)
		ctx, cancel := context.WithTimeout(c.Request.Context(), 90*time.Second)
		defer cancel()
		m := state.Mission.SalesMission
		salesmissions.Touch(ctx, m)

		if m.Status == salesmissions.StatusAwaitingConfirm && orderactions.ParseShortReply(message) == orderactions.ReplyConfirm {
			if _, ok := salesmissions.SandboxConfirmed(ctx, m); ok {
				next, err := loadSalesConsoleState(ctx, tenantID, m.ID)
				if err != nil {
					salesMissionError(c, err)
					return
				}
				c.JSON(http.StatusOK, gin.H{"confirmed": true, "state": next})
				return
			}
		}

		plan, err := agents.SalesConsolePlan(ctx, tenantID, m.AgentKey)
		if err != nil {
			if errors.Is(err, agents.ErrNotFound) {
				c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "agent_not_sales"})
				return
			}
			agentServerError(c, "sales console plan", err)
			return
		}
		session, err := knowledgePreviewSession(tenantID, userID, "sales-console:"+m.ID, req.SessionID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_console_session"})
			return
		}
		scope := salesConsoleScope(ctx, tenantID, m, session.flowSessionID)
		input, prompt := salesConsolePrompt(ctx, tenantID, plan, scope, message)
		result, runtimeName, err := runConsoleTurn(ctx, cfg, client, consoleTurn{
			tenantID: tenantID, tier: agents.TierPublic, plan: plan, sessionID: session.flowSessionID, message: message,
			input: input, scope: scope, systemPrompt: prompt, history: salesConsoleHistory(req.History),
		})
		switch {
		case errors.Is(err, errAgentConsoleFlow):
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "console_flow_not_configured"})
			return
		case err != nil:
			log.Printf("[sales-console] tenant=%s agent=%s runtime=%s failed: %v", tenantID, m.AgentKey, runtimeName, err)
			c.JSON(http.StatusBadGateway, gin.H{"error": "console_reply_failed"})
			return
		}
		answer, _ := engine.ParseKnowledgeImageReply(result.Text, engine.MaxKnowledgeReplyImages)
		usage := agentConsoleUsage{
			Provider: result.Usage.Provider, Model: result.Usage.Model,
			InputTokens: result.Usage.InputTokens, OutputTokens: result.Usage.OutputTokens,
			Estimated: !result.Usage.HasUsage,
		}
		if usage.Estimated {
			usage.InputTokens = ai.EstimateTokens(prompt + message)
			usage.OutputTokens = ai.EstimateTokens(result.Text)
		}
		usage.CostUSD = (ai.AIResponse{Provider: usage.Provider, Model: usage.Model, InputTokens: usage.InputTokens,
			OutputTokens: usage.OutputTokens, ReportedCostUSD: result.Usage.ReportedCostUSD}).UsageCostUSD()
		next, err := loadSalesConsoleState(ctx, tenantID, m.ID)
		if err != nil {
			salesMissionError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"reply": strings.TrimSpace(answer), "runtime": runtimeName, "usage": usage,
			"tool_messages": drainConsoleOutbox(ctx, scope.TurnID),
			"session_id":    session.id, "agent": briefAgent(plan.Selection.Agent), "state": next,
		})
	}
}

// salesConsolePrompt builds the test turn's input and system prompt the way a
// real customer turn on Zalo OA builds them (workers: agent prompt, mission
// block, ERP lookup rules, product advice, knowledge images, Plan.ReplyGuide,
// B2B fallback), so the agent is tested on the prompt it will really read.
// The rules are chosen as for a real turn (DryRun off on a copy of the
// scope): the copy only decides which rules apply, it is never signed.
// Chat memory, group, complaint and reconciliation context are left out: a
// console chat has none.
func salesConsolePrompt(ctx context.Context, tenantID string, plan agents.Plan, scope engine.GroupPermissionContext, message string) (string, string) {
	input, prompt := message, strings.TrimSpace(plan.BasePrompt(""))
	if block := salesmissions.PromptBlock(ctx, tenantID, &scope); strings.TrimSpace(block) != "" {
		prompt = strings.TrimSpace(prompt + "\n\n" + block)
	}
	live := scope
	plan.Sign(&live)
	live.DryRun, live.SalesSandboxMissionID = false, ""
	promotion := PromotionPromptForTurn(ctx, &live)
	input, prompt = engine.AddERPLookupInstructions(input, prompt, &live, false, promotion.Lookup)
	if plan.UsesRule(engine.PromptProductAdvice) {
		input, prompt = engine.AddProductAdviceInstruction(tenantID, input, prompt)
		advice, _, err := workers.PersonalZaloProductAdvice(ctx, &live, message)
		switch {
		case err != nil:
			log.Printf("[sales-console] product advice lookup for tenant %s failed: %v", tenantID, err)
		case advice != "" && prompt != "":
			prompt += "\n\n" + advice
		case advice != "":
			input += "\n\n" + advice
		}
	}
	if plan.UsesRule(engine.PromptKnowledgeImages) {
		input, prompt = engine.AddKnowledgeImageInstruction(tenantID, input, prompt)
	}
	input, prompt = engine.AddZaloReplyGuide(input, prompt, plan.ReplyGuide(tenantID, false))
	return promotion.AddFallback(input, prompt)
}

// salesConsoleScope is the signed scope of a test turn: the role-played
// customer's ERP read grant (from a Zalo customer approved with that mã KH,
// when there is one), but never their chat: the chat is the console session.
func salesConsoleScope(ctx context.Context, tenantID string, m models.SalesMission, sessionID string) engine.GroupPermissionContext {
	scope := engine.GroupPermissionContext{TenantID: tenantID, AgentType: agents.TierPublic}
	var customer models.ZaloCustomer
	err := db.DB.WithContext(ctx).Where("tenant_id = ? AND status = ? AND (customer_code = ? OR customer_code LIKE ?)",
		tenantID, "approved", m.CustomerCode, m.CustomerCode+" - %").Order("created_at").Take(&customer).Error
	if err == nil && customer.ZaloUserID != "" {
		scope = engine.ResolvePermissions(tenantID, customer.ZaloUserID, m.CustomerCode, agents.TierPublic)
	}
	scope.ZaloUserID, scope.ZaloGroupID, scope.ChannelID = sessionID, "", ""
	scope.VerifiedZaloCustomerID, scope.PersonalZalo = "", false
	scope.CustomerCode, scope.CustomerCodes = m.CustomerCode, []string{m.CustomerCode}
	scope.DryRun, scope.SalesSandboxMissionID = true, m.ID
	scope.TurnID = "sales-console:" + uuid.NewString()
	return scope
}

func salesConsoleHistory(turns []salesConsoleTurn) []chatmemory.RecentTurn {
	if len(turns) > salesConsoleMaxHistory {
		turns = turns[len(turns)-salesConsoleMaxHistory:]
	}
	out := make([]chatmemory.RecentTurn, 0, len(turns))
	for _, t := range turns {
		text := strings.TrimSpace(t.Text)
		if r := []rune(text); len(r) > 2000 {
			text = string(r[:2000])
		}
		if text == "" {
			continue
		}
		speaker := "Khách"
		if t.Role == "bot" {
			speaker = "Bot"
		}
		out = append(out, chatmemory.RecentTurn{Speaker: speaker, Text: text})
	}
	return out
}

// SalesConsoleAnswer plays the person in charge answering the bot's waiting
// question; the bot's follow-up to the customer is returned, not sent.
//
// POST /tenants/:tenantId/sales-console/sessions/:missionId/answer  {"text"}
func SalesConsoleAnswer(c *gin.Context) {
	var req struct {
		Text string `json:"text"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	text := strings.TrimSpace(req.Text)
	if text == "" || utf8.RuneCountInString(text) > 2000 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	state, ok := salesConsoleMission(c)
	if !ok {
		return
	}
	tenantID, userID := middleware.GetTenantID(c), middleware.GetUserID(c)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 90*time.Second)
	defer cancel()
	salesmissions.Touch(ctx, state.Mission.SalesMission)
	out, answered, err := salesmissions.AnswerSandbox(ctx, tenantID, state.Mission.ID, userID, text)
	if err != nil {
		salesMissionError(c, err)
		return
	}
	if !answered {
		c.JSON(http.StatusConflict, gin.H{"error": "no_question"})
		return
	}
	next, err := loadSalesConsoleState(ctx, tenantID, state.Mission.ID)
	if err != nil {
		salesMissionError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"answer": out, "state": next})
}

// Test-console outbox: what a turn's tools would have sent into the chat
// (an ERP question such as "xem đơn trong mấy ngày?") is kept here for the
// console to show, never sent. Keyed by the signed turn, so only that turn's
// console request reads it.
const consoleOutboxTTL = 10 * time.Minute

func consoleOutboxKey(turnID string) string { return "console-outbox:" + turnID }

func captureConsoleMessage(ctx context.Context, p *engine.GroupPermissionContext, text string) {
	text = strings.TrimSpace(text)
	if p == nil || p.TurnID == "" || text == "" || db.RedisClient == nil {
		return
	}
	key := consoleOutboxKey(p.TurnID)
	if err := db.RedisClient.RPush(ctx, key, truncateRunes(text, 4000)).Err(); err != nil {
		log.Printf("[console] capture message: %v", err)
		return
	}
	db.RedisClient.Expire(ctx, key, consoleOutboxTTL)
}

// drainConsoleOutbox returns and forgets a turn's captured messages.
func drainConsoleOutbox(ctx context.Context, turnID string) []string {
	if turnID == "" || db.RedisClient == nil {
		return nil
	}
	key := consoleOutboxKey(turnID)
	out, err := db.RedisClient.LRange(ctx, key, 0, 20).Result()
	if err != nil {
		return nil
	}
	db.RedisClient.Del(ctx, key)
	return out
}
