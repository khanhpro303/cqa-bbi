package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"slices"
	"strconv"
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
// every message. The tools run side by side; a stock read waits only
// salesContextStockWait (the read goes on and fills the cache for the
// agent's own calls), and each tool's time is logged. A long answer loses
// its last list items, never half an item, and that is logged too.

const (
	salesContextTTL      = 10 * time.Minute
	salesContextEmptyTTL = 2 * time.Minute
	salesContextTimeout  = 20 * time.Second
	// salesContextMaxChars caps one tool's answer in the prompt (about a
	// thousand tokens); the agent calls the tool for more.
	salesContextMaxChars = 3500
	// salesContextStockWait is how long the pre-load waits for Cloudify's
	// stock report before suggesting with the last one (or none).
	salesContextStockWait = 4 * time.Second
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
	// No one is waiting for the opening: let it read the AI summary, even
	// one the new mission is having written right now.
	ensureCustomerSummary(ctx, m.TenantID, m.CustomerCode)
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
	// must not count as this turn's ERP answer (unanswered handover), and
	// its results get no guides attached (they are parsed as data here).
	scope := *p
	scope.UnansweredLookupID, scope.ERPReadAttemptID, scope.Retry = "", "", false
	scope.AgentGuideID = ""
	stamp := ""
	if slices.Contains(tools, agents.ToolPurchaseHistory) {
		codes := scope.CustomerCodes
		if len(codes) == 0 && scope.CustomerCode != "" {
			codes = []string{scope.CustomerCode}
		}
		stamp = summaryStamp(ctx, tenantID, codes)
	}
	key := salesContextCacheKey(tenantID, scope, tools, stamp)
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
	callCtx, cancel := context.WithTimeout(withStockWait(context.WithoutCancel(ctx), salesContextStockWait), salesContextTimeout)
	defer cancel()

	type answer struct {
		text    string
		ok      bool
		took    time.Duration
		dropped int
	}
	answers := make([]answer, len(tools))
	started := time.Now()
	var wg sync.WaitGroup
	for i, name := range tools {
		wg.Add(1)
		go func(i int, name string) {
			defer wg.Done()
			t0 := time.Now()
			res, err := client.CallTool(callCtx, tenantID, auth, name, json.RawMessage(salesContextArgs[name]))
			a := answer{took: time.Since(t0)}
			if err != nil {
				log.Printf("[sales-context] tenant=%s agent=%s tool=%s failed after %s: %v", tenantID, scope.AgentKey, name, a.took.Round(time.Millisecond), err)
				answers[i] = a
				return
			}
			a.text, a.dropped, a.ok = salesContextAnswer(res)
			answers[i] = a
		}(i, name)
	}
	wg.Wait()

	var sections []string
	var used []string
	var timing []string
	for i, name := range tools {
		a := answers[i]
		timing = append(timing, name+"="+a.took.Round(time.Millisecond).String())
		if a.dropped > 0 {
			log.Printf("[sales-context] tenant=%s agent=%s tool=%s trimmed: dropped %d list items to stay under %d chars", tenantID, scope.AgentKey, name, a.dropped, salesContextMaxChars)
		}
		if !a.ok {
			continue
		}
		sections = append(sections, "["+name+"]\n"+a.text)
		used = append(used, name)
	}
	log.Printf("[sales-context] tenant=%s agent=%s loaded %d/%d tools in %s (%s)", tenantID, scope.AgentKey, len(used), len(tools),
		time.Since(started).Round(time.Millisecond), strings.Join(timing, " "))
	out := salesContextResult{Tools: used}
	if len(sections) > 0 {
		out.Block = engine.BuildTaskPrompt(tenantID, engine.PromptSalesCustomerContext,
			map[string]string{"context": strings.Join(sections, "\n\n")})
	}
	storeSalesContext(ctx, key, out)
	return out
}

// salesContextAnswer keeps a tool answer worth reading: a success with
// data, compacted (no image links, no ranking internals) and kept under
// salesContextMaxChars by dropping the last items of its longest lists. It
// returns how many items it dropped.
func salesContextAnswer(res native.ToolResult) (string, int, bool) {
	if res.IsError || strings.TrimSpace(res.Text) == "" {
		return "", 0, false
	}
	var body any
	if err := json.Unmarshal([]byte(res.Text), &body); err != nil {
		return "", 0, false
	}
	if m, ok := body.(map[string]any); ok {
		if status, _ := m["status"].(string); status != "" && status != "success" {
			return "", 0, false
		}
		if m["error"] != nil {
			return "", 0, false
		}
	}
	body = dropSalesContextNoise(body)
	text, dropped, ok := fitSalesContext(body, salesContextMaxChars)
	if !ok {
		return "", 0, false
	}
	return text, dropped, true
}

// fitSalesContext marshals body, dropping the last item of its longest list
// until it fits max characters. A body that still does not fit is cut, as a
// last resort.
func fitSalesContext(body any, max int) (string, int, bool) {
	dropped := 0
	for {
		data, err := json.Marshal(body)
		if err != nil {
			return "", dropped, false
		}
		text := string(data)
		if len([]rune(text)) <= max {
			if dropped > 0 {
				if m, ok := body.(map[string]any); ok {
					m["_rut_gon"] = "Đã bớt " + strconv.Itoa(dropped) + " mục cuối danh sách cho gọn: gọi công cụ để xem đủ."
					if data, err := json.Marshal(m); err == nil {
						text = string(data)
					}
				}
			}
			return text, dropped, true
		}
		if !dropLongestListItem(body) {
			r := []rune(text)
			return string(r[:max]) + " …(đã cắt bớt, gọi công cụ để xem đủ)", dropped, true
		}
		dropped++
	}
}

// dropLongestListItem removes the last item of the list with the most
// items anywhere in v (lists of one item are kept). It reports whether it
// removed one.
func dropLongestListItem(v any) bool {
	var best map[string]any
	var bestKey string
	var bestParent []any
	var bestIdx, bestLen int
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, val := range x {
				if list, ok := val.([]any); ok && len(list) > bestLen && len(list) > 1 {
					best, bestKey, bestParent, bestLen = x, k, nil, len(list)
				}
				walk(val)
			}
		case []any:
			for i, val := range x {
				if list, ok := val.([]any); ok && len(list) > bestLen && len(list) > 1 {
					best, bestParent, bestIdx, bestLen = nil, x, i, len(list)
				}
				walk(val)
			}
		}
	}
	walk(v)
	switch {
	case best != nil:
		list := best[bestKey].([]any)
		best[bestKey] = list[:len(list)-1]
	case bestParent != nil:
		list := bestParent[bestIdx].([]any)
		bestParent[bestIdx] = list[:len(list)-1]
	default:
		return false
	}
	return true
}

// dropSalesContextNoise removes fields that cost tokens and tell the agent
// nothing in a prompt: image links and empty values.
func dropSalesContextNoise(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			switch k {
			case "image_url", "image_urls", "images", "thumbnail",
				// ranking internals: they tell the agent nothing to say
				"score", "score_parts", "similarity", "anchor_similarity", "urgency", "cobuy_lift", "variation":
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
// customer, the chat's ERP permissions, the agent's tools and the choice,
// and a newly written AI summary.
func salesContextCacheKey(tenantID string, p engine.GroupPermissionContext, tools []string, summaries string) string {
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
		Summaries    string                   `json:"s"`
	}{p.CustomerCodes, p.CustomerCode, p.Groups, p.AgentKey, p.AgentTools, tools, p.PersonalZalo, p.GroupChat, p.ZaloGroupID, p.SalesSandboxMissionID, summaries})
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
