package reconciliation

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
)

// BeginSkill binds tool access to the inbound event while preserving the active
// agent and its tool allowlist. Call this only from authenticated Zalo ingress.
func BeginSkill(ctx context.Context, target Target, messageID string, sentAt time.Time, p *engine.GroupPermissionContext) string {
	age := time.Since(sentAt)
	if p == nil || target.GroupID != "" || p.GroupChat || p.ZaloGroupID != "" || p.DryRun || p.Simulate || p.Retry || p.AgentType != "public" ||
		p.TenantID != target.TenantID || p.ChannelID != target.ChannelID || p.ZaloUserID != target.SenderID ||
		(!p.ToolAllowed(SummaryToolName) && !p.ToolAllowed(ToolName)) ||
		!readSettings().allows(target) || db.DB == nil || db.RedisClient == nil ||
		messageID == "" || len(messageID) > 128 || strings.ContainsRune(messageID, 0) ||
		age < -30*time.Second || age > requestMaxAge {
		return ""
	}
	target.RequestedCode = ""
	access, err := Authorize(ctx, db.DB, target)
	if err != nil && !errors.Is(err, ErrCustomerCodeRequired) {
		return ""
	}
	grant := turnGrant{Target: target, MessageID: messageID, CustomerID: access.CustomerID,
		CRMGroupID: access.CRMGroupID, ChannelPolicy: sha256.Sum256([]byte(access.Channel.Metadata))}
	rateKey := "zalo:statement:rate:" + reconciliationHash(target.TenantID, target.AccountExternalID, target.SenderID)
	allowed, err := reconciliationRateLimit.Run(ctx, db.RedisClient, []string{rateKey}, maxRequestsPerMinute).Bool()
	if err != nil || !allowed {
		return ""
	}
	id := uuid.NewString()
	data, err := json.Marshal(grant)
	if err != nil || db.RedisClient.Set(ctx, grantKey(id), data, turnTTL).Err() != nil {
		return ""
	}
	p.ReconciliationTurnID = id
	return id
}

// SkillGuide is appended to the active assistant's instructions for this turn.
func SkillGuide(ctx context.Context, id string) string {
	g, err := readGrantByID(ctx, id)
	if err != nil {
		return ""
	}
	guide := engine.TaskPromptText(g.Target.TenantID, engine.PromptReconciliationSkill) +
		"\nNgày Việt Nam: " + time.Now().In(vietnamTime).Format("2006-01-02") + "."
	prior, err := db.RedisClient.Get(ctx, g.contextKey()).Result()
	if err == nil && periodPattern.MatchString(prior) {
		guide += " Kỳ đối soát gần nhất: " + prior + ". Chỉ dùng lại khi câu mới thực sự nối tiếp kỳ đó."
	}
	return guide
}

// FinishSkill uses the existing channel authorization and receipts to avoid
// leaking financial values into the assistant's shared conversation memory.
func FinishSkill(ctx context.Context, cfg *config.Config, id string) TurnResult {
	if id == "" {
		return TurnResult{}
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	g, err := readGrantByID(ctx, id)
	if err != nil {
		return TurnResult{}
	}
	if state, err := db.RedisClient.Get(ctx, g.key()).Result(); err == nil &&
		(state == deliverySent || state == "processing" || state == deliveryUnconfirmed) {
		return TurnResult{Handled: true}
	}
	raw, err := db.RedisClient.Get(ctx, grantKey(id)+":summary-display").Bytes()
	if err != nil {
		return TurnResult{}
	}
	var summary Summary
	if json.Unmarshal(raw, &summary) != nil || len(summary.Fields) == 0 || !periodPattern.MatchString(summary.Period) {
		return TurnResult{Handled: true}
	}
	code, err := db.RedisClient.Get(ctx, grantKey(id)+":summary").Result()
	if err != nil {
		return TurnResult{Handled: true}
	}
	access, err := g.recheck(ctx, code)
	if err != nil || access.CustomerCode != code {
		return TurnResult{Handled: true}
	}
	reply := formatSkillSummary(summary)
	if g.Target.Mode == ModeOA {
		return TurnResult{Handled: true, Reply: reply, SenderID: g.Target.SenderID, GroupID: g.Target.GroupID}
	}
	if cfg != nil {
		sendPersonalReply(ctx, cfg, id, g, code, reply)
	}
	return TurnResult{Handled: true}
}

func formatSkillSummary(summary Summary) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Dạ, đối soát kỳ %s gồm:", summary.Period)
	for _, field := range summary.Fields {
		fmt.Fprintf(&out, "\n- %s: %s", field.Label, formatSkillAmount(field.Value.String()))
		if field.Unit != "" {
			fmt.Fprintf(&out, " %s", field.Unit)
		}
	}
	return out.String()
}

func formatSkillAmount(amount string) string {
	if strings.ContainsAny(amount, "eE") {
		return amount
	}
	integer, fraction, decimal := strings.Cut(amount, ".")
	negative := strings.HasPrefix(integer, "-")
	integer = strings.TrimPrefix(integer, "-")
	var out strings.Builder
	if negative {
		out.WriteByte('-')
	}
	for i := range integer {
		if i > 0 && (len(integer)-i)%3 == 0 {
			out.WriteByte('.')
		}
		out.WriteByte(integer[i])
	}
	if decimal {
		out.WriteByte(',')
		out.WriteString(fraction)
	}
	return out.String()
}

func EndSkill(ctx context.Context, id string) {
	if id == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_ = db.RedisClient.Del(ctx, grantKey(id), grantKey(id)+":summary", grantKey(id)+":summary-display",
		grantKey(id)+":read-limit", grantKey(id)+":delivery", grantKey(id)+":customer").Err()
}
