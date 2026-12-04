package reconciliation

import (
	"context"
	"encoding/json"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
)

type SummaryResult struct {
	State   string   `json:"state"`
	Period  string   `json:"period,omitempty"`
	Metrics []string `json:"metrics,omitempty"`
}

// LookupSummary reads only the configured customer-facing measures for the
// current grant. A revocation during the Google call suppresses the result.
func LookupSummary(ctx context.Context, permission *engine.GroupPermissionContext, input ToolInput) SummaryResult {
	g, err := readGrant(ctx, permission, SummaryToolName)
	if err != nil {
		return SummaryResult{State: deliveryForbidden}
	}
	access, err := g.recheck(ctx, input.Code)
	if err != nil {
		return SummaryResult{State: accessState(err)}
	}
	id := permission.ReconciliationTurnID
	code := access.CustomerCode
	if !pinCustomer(ctx, id, code) {
		return SummaryResult{State: deliveryForbidden}
	}
	allowed, err := reconciliationRateLimit.Run(ctx, db.RedisClient, []string{grantKey(id) + ":read-limit"}, 3).Bool()
	if err != nil || !allowed {
		return SummaryResult{State: deliveryUnavailable}
	}
	fields, err := summaryFieldsFromEnv()
	if err != nil {
		return SummaryResult{State: "summary_unavailable"}
	}
	source, err := authenticatedSource()
	if err != nil {
		return SummaryResult{State: deliveryUnavailable}
	}
	summary, err := source.Summary(ctx, code, input.Year, input.Month, fields)
	if err != nil || len(summary.Fields) == 0 {
		return SummaryResult{State: "summary_unavailable"}
	}
	if _, err := readGrant(ctx, permission, SummaryToolName); err != nil {
		return SummaryResult{State: deliveryForbidden}
	}
	current, err := g.recheck(ctx, code)
	if err != nil || current.CustomerCode != code {
		return SummaryResult{State: deliveryForbidden}
	}
	if err := db.RedisClient.Set(ctx, grantKey(id)+":summary", code, turnTTL).Err(); err != nil {
		return SummaryResult{State: deliveryUnavailable}
	}
	raw, err := json.Marshal(summary)
	if err != nil || !storeSkillSummary(ctx, id, raw) {
		return SummaryResult{State: deliveryUnavailable}
	}
	g.rememberPeriod(ctx, summary.Period)
	metrics := make([]string, 0, len(summary.Fields))
	for _, field := range summary.Fields {
		metrics = append(metrics, field.Label)
	}
	return SummaryResult{State: "found", Period: summary.Period, Metrics: metrics}
}

func storeSkillSummary(ctx context.Context, id string, raw []byte) bool {
	// A later tool call should not silently replace the answer selected for this turn.
	ok, err := db.RedisClient.SetNX(ctx, grantKey(id)+":summary-display", raw, turnTTL).Result()
	return err == nil && ok
}
