package workers

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/engine"
)

// Wired once before workers start. Recovery can only call the scoped MCP read.
var arrivalMCP native.MCPClient

func RegisterArrivalMCP(client native.MCPClient) { arrivalMCP = client }

type arrivalAsk func(context.Context, string, string) (string, error)

// EnforceArrivalHandover runs after either runtime proposes escalation, before
// the channel sends a message or creates work. Never replay a write-capable
// agent turn. The corrective pass has no tools except one signed receipt read.
func EnforceArrivalHandover(ctx context.Context, message, reply string, p *engine.GroupPermissionContext, permission, agentToken string) string {
	if !engine.IncomingStockToolAllowed(p) || permission == "" || agentToken == "" || strings.TrimSpace(message) == "" ||
		!(strings.Contains(reply, engine.HumanReviewMarker) || isUnansweredHandoverAction(reply) || engine.IsZaloScopeWaitReply(reply)) ||
		engine.ZaloERPReadBlocked(ctx, p) {
		return reply
	}
	if engine.HasRecentArrivalLookup(ctx, p) {
		return arrivalHandoverReply(ctx, p, reply)
	}
	model, err := engine.ResolveTaskClient(p.TenantID, engine.PromptIntentClassifier)
	if err != nil {
		log.Printf("[arrivals] handover review model unavailable")
		return reply
	}
	analyze := model.Client.AnalyzeChat
	if structured, ok := model.Client.(ai.JSONProvider); ok {
		analyze = structured.AnalyzeJSON
	}
	ask := func(ctx context.Context, prompt, input string) (string, error) {
		result, err := analyze(ctx, prompt, input)
		engine.RecordAITask(ctx, p.TenantID, engine.PromptIntentClassifier, model, result, err)
		return result.Content, err
	}
	reviewed := reviewArrivalHandover(ctx, message, reply, p.TenantID, native.Auth{PermissionToken: permission, AgentToken: agentToken}, ask, arrivalMCP)
	if reviewed == reply && engine.HasRecentArrivalLookup(ctx, p) {
		return arrivalHandoverReply(ctx, p, reply)
	}
	return reviewed
}

// A receipt search alone cannot confirm a catalog miss. OA expects a bare
// marker. Personal Zalo can also carry a staff note or a customer draft.
func arrivalHandoverReply(ctx context.Context, p *engine.GroupPermissionContext, reply string) string {
	if isUnansweredHandoverAction(reply) {
		return engine.HumanReviewMarker
	}
	first, details, _ := strings.Cut(strings.TrimSpace(reply), "\n")
	if strings.Trim(strings.TrimSpace(first), "*`") == engine.HumanReviewMarker &&
		(!p.PersonalZalo || strings.Contains(details, engine.ZaloProductRequestPrefix)) && !engine.HasZaloProductLookupMiss(ctx, p) {
		return engine.HumanReviewMarker
	}
	return reply
}

func reviewArrivalHandover(ctx context.Context, message, reply, tenant string, auth native.Auth, ask arrivalAsk, mcp native.MCPClient) string {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	input := "<tin_khach>" + engine.UntrustedText(message) + "</tin_khach>"
	texts := engine.LoadToolTexts(ctx, tenant)
	raw, err := ask(ctx, texts.Text(engine.PromptToolArrivalReview, nil), input)
	var decision struct {
		Lookup json.RawMessage `json:"lookup"`
		Photos bool            `json:"photos"`
	}
	if err != nil || json.Unmarshal([]byte(engine.ExtractJSONObject(raw)), &decision) != nil || len(decision.Lookup) == 0 {
		return reply
	}
	var args struct {
		Mode string `json:"mode"`
	}
	if json.Unmarshal(decision.Lookup, &args) != nil || (args.Mode != "recently_received" && args.Mode != "all") {
		return reply
	}
	result, err := mcp.CallTool(ctx, tenant, auth, engine.ToolLookupIncomingStock, decision.Lookup)
	var receipts struct {
		Received []json.RawMessage `json:"recently_received"`
		Photos   int               `json:"photo_count"`
	}
	if err != nil || result.IsError || json.Unmarshal([]byte(result.Text), &receipts) != nil || len(receipts.Received) == 0 || (decision.Photos && receipts.Photos < 1) {
		return reply
	}
	raw, err = ask(ctx, texts.Text(engine.PromptToolArrivalAnswer, nil), input+"\n<ket_qua_nhap_kho>"+engine.UntrustedText(result.Text)+"</ket_qua_nhap_kho>")
	var answer struct {
		Handover bool   `json:"handover"`
		Answer   string `json:"answer"`
	}
	if err != nil || json.Unmarshal([]byte(engine.ExtractJSONObject(raw)), &answer) != nil || answer.Handover {
		return reply
	}
	text := strings.TrimSpace(answer.Answer)
	if text == "" || strings.ContainsAny(text, "[]") || !engine.ValidZaloScopeWaitMessageLength(text) {
		return reply
	}
	if decision.Photos {
		text += "\n[RECENT_ARRIVAL_IMAGES]"
	}
	return text
}

// ArrivalAnswered prevents the work and complaint classifiers from replacing
// an ordinary answer backed by a nonempty receipt in this turn.
func ArrivalAnswered(ctx context.Context, p *engine.GroupPermissionContext, reply string) bool {
	return strings.TrimSpace(reply) != "" && !strings.Contains(reply, engine.HumanReviewMarker) && !engine.IsZaloQuietReply(reply) && !engine.IsZaloScopeWaitReply(reply) && engine.RecentArrivalMatched(ctx, p)
}
