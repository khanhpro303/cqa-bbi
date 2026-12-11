package handlers

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/engine"
)

// Legacy HTTP product queries bypass the MCP result handler. Observe only
// their signed turn's successful product response and forward the original body.
type legacyZaloProductLookupWriter struct {
	gin.ResponseWriter
	ctx         context.Context
	resource    string
	permissions *engine.GroupPermissionContext
}

func (w legacyZaloProductLookupWriter) Write(body []byte) (int, error) {
	n, err := w.ResponseWriter.Write(body)
	if err == nil && w.Status() == http.StatusOK && unresolvedERPProductResult(w.resource, describeERPProductLookup(w.resource, body)) {
		engine.RecordZaloProductLookupMiss(w.ctx, w.permissions)
	}
	return n, err
}

func recordUnansweredLookup(ctx context.Context, tenantID, agentType, token string) {
	if token == "" || agentType != "public" {
		return
	}
	cfg, err := config.Load()
	if err != nil {
		return
	}
	permissions, err := engine.VerifyPermissionToken(token, cfg.EncryptionKey)
	if err == nil && permissions.TenantID == tenantID && permissions.AgentType == agentType {
		engine.RecordUnansweredLookup(ctx, permissions)
	}
}

func unresolvedERPProductResult(resource string, body []byte) bool {
	switch resource {
	case "products", "product_variants", "inventory":
	default:
		return false
	}
	var result struct {
		Status  string `json:"status"`
		Outcome string `json:"lookup_outcome"`
	}
	return json.Unmarshal(body, &result) == nil && result.Status == "success" && result.Outcome == "no_visible_match"
}
