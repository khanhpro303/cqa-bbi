package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/engine"
)

// agentPlaybookMCPTool is the guide tool of an agent that reads its business
// rules on demand (agents.Plan.Guides). The prompt lists only the topics.
func agentPlaybookMCPTool() erpMCPTool {
	return worded(toolWords(engine.PromptToolPlaybook, nil), erpMCPTool{
		Name: agents.ToolReadAgentPlaybook,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"topic": gin.H{"type": "string", "description": "Mã chủ đề đúng như mục HƯỚNG DẪN NGHIỆP VỤ liệt kê, ví dụ san-pham."},
			},
			"required": []string{"topic"}, "additionalProperties": false,
		},
	})
}

// turnGuides are the guides of a signed agent turn and what they render for.
func turnGuides(ctx context.Context, tenantID, agentType string, p *engine.GroupPermissionContext) ([]agents.Guide, agents.GuideTurn, bool) {
	if p == nil || p.TenantID != tenantID || p.AgentType != agentType || !p.ToolAllowed(agents.ToolReadAgentPlaybook) {
		return nil, agents.GuideTurn{}, false
	}
	plan, ok := agents.TurnPlan(ctx, tenantID, p)
	if !ok {
		return nil, agents.GuideTurn{}, false
	}
	turn := agents.GuideTurn{TenantID: tenantID, Permissions: p, Draft: strings.HasPrefix(p.TurnID, internbotERPReadPrefix)}
	return plan.Guides(tenantID, p.PersonalZalo), turn, true
}

func handleAgentPlaybookTool(ctx context.Context, tenantID, agentType, permissionToken string,
	permissions *engine.GroupPermissionContext, args map[string]json.RawMessage) gin.H {
	result := func(body any, failed bool) gin.H {
		data, _ := json.Marshal(body)
		return erpMCPResult(data, failed)
	}
	guides, turn, ok := turnGuides(ctx, tenantID, agentType, permissions)
	if !ok {
		return result(gin.H{"error": "forbidden_scope"}, true)
	}
	if len(args) != 1 {
		return result(gin.H{"error": "invalid_arguments", "message": "Công cụ chỉ nhận một topic.", "topics": guideKeys(guides)}, true)
	}
	var topic string
	raw, found := args["topic"]
	if !found || json.Unmarshal(raw, &topic) != nil || strings.TrimSpace(topic) == "" {
		return result(gin.H{"error": "invalid_argument", "field": "topic", "topics": guideKeys(guides)}, true)
	}
	topic = strings.TrimSpace(topic)
	i := slices.IndexFunc(guides, func(g agents.Guide) bool { return g.Key == topic })
	if i < 0 {
		return result(gin.H{"error": "unknown_topic", "topic": topic, "topics": guideKeys(guides)}, true)
	}
	text := guides[i].Render(turn)
	if text != "" {
		text = withTopicMemories(ctx, permissions, topic, text)
	}
	if text == "" {
		return result(gin.H{"topic": topic, "content": "", "message": "Chủ đề này không áp dụng cho phạm vi quyền của lượt chat hiện tại."}, false)
	}
	guideDeliveries.mark(permissionToken, topic)
	return result(gin.H{"topic": topic, "content": text}, false)
}

// withJITGuides adds to a tool result the guides about that tool that the
// turn has not read yet, once per turn: the agent gets the rules of a kind
// of work at its first step in it, even when it did not read them first.
func withJITGuides(ctx context.Context, tenantID, agentType, permissionToken string,
	permissions *engine.GroupPermissionContext, tool string, result gin.H) gin.H {
	if permissions == nil || permissions.AgentGuideID == "" || tool == agents.ToolReadAgentPlaybook {
		return result
	}
	guides, turn, ok := turnGuides(ctx, tenantID, agentType, permissions)
	if !ok {
		return result
	}
	content, _ := result["content"].([]gin.H)
	added := false
	for _, g := range guides {
		if !slices.Contains(g.JITTools, tool) || !guideDeliveries.mark(permissionToken, g.Key) {
			continue
		}
		if text := g.Render(turn); text != "" {
			text = withTopicMemories(ctx, permissions, g.Key, text)
			content = append(content, gin.H{"type": "text", "text": "<huong_dan_nghiep_vu topic=\"" + g.Key + "\">\n" +
				"Hướng dẫn cho công việc này, làm theo khi đọc kết quả ở trên và ở các bước tiếp theo.\n" + text + "\n</huong_dan_nghiep_vu>"})
			added = true
		}
	}
	if !added {
		return result
	}
	out := gin.H{}
	for k, v := range result {
		out[k] = v
	}
	out["content"] = content
	return out
}

func guideKeys(guides []agents.Guide) []string {
	keys := make([]string, len(guides))
	for i, g := range guides {
		keys[i] = g.Key
	}
	return keys
}

// guideDeliveries remembers which guides each signed turn already has, so a
// guide reaches the model once per turn. It is per process: a turn served
// by two processes may see a guide twice, which costs tokens, not safety.
var guideDeliveries = &deliveredGuides{seen: map[string]time.Time{}}

type deliveredGuides struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

const guideDeliveryTTL = 30 * time.Minute

func guideDeliveryKey(permissionToken, topic string) string {
	sum := sha256.Sum256([]byte(permissionToken))
	return hex.EncodeToString(sum[:]) + "\x00" + topic
}

// has reports whether the turn already has topic.
func (d *deliveredGuides) has(permissionToken, topic string) bool {
	if permissionToken == "" {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	at, ok := d.seen[guideDeliveryKey(permissionToken, topic)]
	return ok && time.Since(at) < guideDeliveryTTL
}

// mark records topic for the turn and reports whether it is new.
func (d *deliveredGuides) mark(permissionToken, topic string) bool {
	if permissionToken == "" {
		return true
	}
	key := guideDeliveryKey(permissionToken, topic)
	now := time.Now()
	d.mu.Lock()
	defer d.mu.Unlock()
	if at, ok := d.seen[key]; ok && now.Sub(at) < guideDeliveryTTL {
		return false
	}
	if len(d.seen) > 10000 {
		for k, at := range d.seen {
			if now.Sub(at) >= guideDeliveryTTL {
				delete(d.seen, k)
			}
		}
		if len(d.seen) > 50000 {
			d.seen = map[string]time.Time{}
		}
	}
	d.seen[key] = now
	return true
}
