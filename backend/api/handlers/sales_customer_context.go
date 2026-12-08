package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/salesmissions"
)

// The sales agent's customer context: when a customer with a mission writes,
// the agent's own read tools (purchase history, recommendations, debt when
// the sales coordinator turns it on) are called once, through the ERP MCP
// server with the turn's signed scope, and their answers join the prompt
// under the AI Engine prompt "Hồ sơ khách nạp sẵn cho Sales agent". So the
// data is exactly what the agent could read itself: a tool it does not have,
// or one the chat's ERP permissions refuse, adds nothing. Answers are kept
// 10 minutes per customer and scope, so a chat does not call the ERP on
// every message.

const (
	salesContextTTL      = 10 * time.Minute
	salesContextEmptyTTL = 2 * time.Minute
	salesContextTimeout  = 20 * time.Second
	// salesContextMaxChars caps one tool's answer in the prompt (about a
	// thousand tokens); the agent calls the tool for more.
	salesContextMaxChars = 3500
)

func init() {
	salesmissions.CustomerContext = func(ctx context.Context, tenantID string, p *engine.GroupPermissionContext) string {
		return salesCustomerContext(ctx, tenantID, p).Block
	}
	salesmissions.OpeningContext = func(ctx context.Context, m models.SalesMission, crmGroupID string) string {
		return openingCustomerContext(ctx, m, crmGroupID).Block
	}
}

// openingCustomerContext is the customer context for a mission's opening
// message, read in the chat where it goes (crmGroupID: a CRM group's chat,
// "" = the customer's 1:1 chat) as the mission's sales agent would read it
// there. The scope is a dry run: only the read tools are ever called.
func openingCustomerContext(ctx context.Context, m models.SalesMission, crmGroupID string) salesContextResult {
	if m.TenantID == "" || m.AgentKey == "" {
		return salesContextResult{}
	}
	plan, err := agents.SalesConsolePlan(ctx, m.TenantID, m.AgentKey)
	if err != nil {
		return salesContextResult{}
	}
	scope, _, err := salesConsoleScope(ctx, m.TenantID, m, "sales-opening:"+m.ID, crmGroupID)
	if err != nil {
		return salesContextResult{}
	}
	if !m.Sandbox {
		scope.SalesSandboxMissionID = ""
	}
	scope.TurnID = "sales-opening:" + m.ID
	plan.Sign(&scope)
	return salesCustomerContext(ctx, m.TenantID, &scope)
}

// salesContextResult is the block for the prompt and the tools whose
// answers it holds.
type salesContextResult struct {
	Block string   `json:"block"`
	Tools []string `json:"tools"`
}

// salesContextArgs are the arguments each pre-loaded tool is called with:
// the customer's own data (no customer_code: the signed scope names them).
var salesContextArgs = map[string]string{
	agents.ToolPurchaseHistory:   `{}`,
	agents.ToolRecommendProducts: `{"goal":"top","limit":5}`,
	agents.ToolLookupDebt:        `{"limit":3}`,
}

var (
	salesContextServerOnce sync.Once
	salesContextServer     http.Handler
)

// salesContextTools are the tools to pre-load for this turn: the sales
// coordinator's choice that the answering agent has.
func salesContextTools(ctx context.Context, tenantID string, p *engine.GroupPermissionContext) []string {
	if p == nil || p.TenantID != tenantID || p.AgentType != agents.TierPublic || p.AgentKey == "" {
		return nil
	}
	settings := agents.SalesSettings(ctx, tenantID)
	if settings.ContextOff {
		return nil
	}
	var out []string
	for _, name := range settings.ContextTools {
		if p.ToolAllowed(name) {
			out = append(out, name)
		}
	}
	return out
}

// salesCustomerContext pre-loads the customer context of a sales turn.
func salesCustomerContext(ctx context.Context, tenantID string, p *engine.GroupPermissionContext) salesContextResult {
	tools := salesContextTools(ctx, tenantID, p)
	if len(tools) == 0 {
		return salesContextResult{}
	}
	agentToken := tenantERPToken(ctx, tenantID, agents.TierPublic)
	cfg, err := config.Load()
	if err != nil || cfg.EncryptionKey == "" || agentToken == "" {
		return salesContextResult{}
	}
	// A read made ahead of the conversation is not the bot answering: it
	// must not count as this turn's ERP answer (unanswered handover).
	scope := *p
	scope.UnansweredLookupID, scope.ERPReadAttemptID, scope.Retry = "", "", false
	key := salesContextCacheKey(tenantID, scope, tools)
	if cached, ok := loadSalesContext(ctx, key); ok {
		return cached
	}
	permission, err := engine.SignPermissionToken(scope, cfg.EncryptionKey)
	if err != nil {
		return salesContextResult{}
	}
	salesContextServerOnce.Do(func() { salesContextServer = ERPMCPHandler() })
	client := native.MCPClient{Handler: salesContextServer}
	auth := native.Auth{AgentToken: agentToken, PermissionToken: permission}
	callCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), salesContextTimeout)
	defer cancel()

	var sections []string
	var used []string
	for _, name := range tools {
		res, err := client.CallTool(callCtx, tenantID, auth, name, json.RawMessage(salesContextArgs[name]))
		if err != nil {
			log.Printf("[sales-context] tenant=%s agent=%s tool=%s: %v", tenantID, scope.AgentKey, name, err)
			continue
		}
		text, ok := salesContextAnswer(res)
		if !ok {
			continue
		}
		sections = append(sections, "["+name+"]\n"+text)
		used = append(used, name)
	}
	out := salesContextResult{Tools: used}
	if len(sections) > 0 {
		out.Block = engine.BuildTaskPrompt(tenantID, engine.PromptSalesCustomerContext,
			map[string]string{"context": strings.Join(sections, "\n\n")})
	}
	storeSalesContext(ctx, key, out)
	return out
}

// salesContextAnswer keeps a tool answer worth reading: a success with
// data, compacted (no image links) and capped.
func salesContextAnswer(res native.ToolResult) (string, bool) {
	if res.IsError || strings.TrimSpace(res.Text) == "" {
		return "", false
	}
	var body any
	if err := json.Unmarshal([]byte(res.Text), &body); err != nil {
		return "", false
	}
	if m, ok := body.(map[string]any); ok {
		if status, _ := m["status"].(string); status != "" && status != "success" {
			return "", false
		}
		if m["error"] != nil {
			return "", false
		}
	}
	body = dropSalesContextNoise(body)
	data, err := json.Marshal(body)
	if err != nil {
		return "", false
	}
	text := string(data)
	if r := []rune(text); len(r) > salesContextMaxChars {
		text = string(r[:salesContextMaxChars]) + " …(đã cắt bớt, gọi công cụ để xem đủ)"
	}
	return text, true
}

// dropSalesContextNoise removes fields that cost tokens and tell the agent
// nothing in a prompt: image links and empty values.
func dropSalesContextNoise(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			switch k {
			case "image_url", "image_urls", "images", "thumbnail":
				continue
			}
			val = dropSalesContextNoise(val)
			switch y := val.(type) {
			case nil:
				continue
			case string:
				if y == "" {
					continue
				}
			case []any:
				if len(y) == 0 {
					continue
				}
			case map[string]any:
				if len(y) == 0 {
					continue
				}
			}
			out[k] = val
		}
		return out
	case []any:
		out := make([]any, 0, len(x))
		for _, val := range x {
			out = append(out, dropSalesContextNoise(val))
		}
		return out
	}
	return v
}

// salesContextCacheKey changes with anything that changes the answers: the
// customer, the chat's ERP permissions, the agent's tools and the choice.
func salesContextCacheKey(tenantID string, p engine.GroupPermissionContext, tools []string) string {
	parts, _ := json.Marshal(struct {
		Codes        []string                 `json:"c"`
		Code         string                   `json:"cc"`
		Groups       []engine.GroupPermission `json:"g"`
		Agent        string                   `json:"a"`
		AgentTools   []string                 `json:"at"`
		Tools        []string                 `json:"t"`
		PersonalZalo bool                     `json:"pz"`
		Group        bool                     `json:"gc"`
		ZaloGroup    string                   `json:"zg"`
		Sandbox      string                   `json:"sb"`
	}{p.CustomerCodes, p.CustomerCode, p.Groups, p.AgentKey, p.AgentTools, tools, p.PersonalZalo, p.GroupChat, p.ZaloGroupID, p.SalesSandboxMissionID})
	sum := sha256.Sum256(append([]byte(tenantID+"\x00"), parts...))
	return "sales-context:" + tenantID + ":" + hex.EncodeToString(sum[:16])
}

func loadSalesContext(ctx context.Context, key string) (salesContextResult, bool) {
	if db.RedisClient == nil {
		return salesContextResult{}, false
	}
	raw, err := db.RedisClient.Get(ctx, key).Bytes()
	if err != nil {
		return salesContextResult{}, false
	}
	var out salesContextResult
	if json.Unmarshal(raw, &out) != nil {
		return salesContextResult{}, false
	}
	return out, true
}

func storeSalesContext(ctx context.Context, key string, out salesContextResult) {
	if db.RedisClient == nil {
		return
	}
	ttl := salesContextTTL
	if out.Block == "" {
		ttl = salesContextEmptyTTL
	}
	if data, err := json.Marshal(out); err == nil {
		_ = db.RedisClient.Set(context.WithoutCancel(ctx), key, data, ttl).Err()
	}
}

// tenantERPToken is the tenant's ERP MCP token for a tier, as the chat
// workers send it ("" when the tenant has none).
func tenantERPToken(ctx context.Context, tenantID, tier string) string {
	if db.DB == nil || tenantID == "" {
		return ""
	}
	keys := []string{"ai_agent_erp_token_" + tier}
	if tier == agents.TierPrivate {
		keys = append(keys, "ai_agent_erp_token")
	}
	for _, key := range keys {
		var setting models.AppSetting
		if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND setting_key = ?", tenantID, key).Take(&setting).Error; err == nil {
			if v := strings.TrimSpace(setting.ValuePlain); v != "" {
				return v
			}
		}
	}
	return ""
}
