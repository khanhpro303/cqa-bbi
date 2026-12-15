package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
)

type agentConsoleToolCall struct {
	Name   string   `json:"name"`
	Status string   `json:"status"`
	SKUs   []string `json:"skus,omitempty"`
}

type agentConsoleToolTraceKey struct{ tenantID, turnID string }

type agentConsoleToolTrace struct {
	key         agentConsoleToolTraceKey
	mu          sync.Mutex
	items       []agentConsoleToolCall
	receiptRead atomic.Bool // dry runs have no live Redis evidence
}

// Native and Langflow invoke the same MCP handler in cqa-app. Join their tool
// calls to the console request by the turn ID from the signed MCP scope.
var activeAgentConsoleToolTraces sync.Map

func beginAgentConsoleToolTrace(tenantID, turnID string) *agentConsoleToolTrace {
	trace := &agentConsoleToolTrace{key: agentConsoleToolTraceKey{tenantID, turnID}}
	activeAgentConsoleToolTraces.Store(trace.key, trace)
	return trace
}

func (trace *agentConsoleToolTrace) close() {
	activeAgentConsoleToolTraces.Delete(trace.key)
}

func (trace *agentConsoleToolTrace) calls() []agentConsoleToolCall {
	trace.mu.Lock()
	defer trace.mu.Unlock()
	return append([]agentConsoleToolCall{}, trace.items...)
}

func isAgentConsoleERPTurn(permissions *engine.GroupPermissionContext) bool {
	return permissions != nil && permissions.DryRun && strings.HasPrefix(permissions.TurnID, agentConsoleERPTurnPrefix)
}

func agentConsoleTraceForTurn(permissions *engine.GroupPermissionContext) *agentConsoleToolTrace {
	if !isAgentConsoleERPTurn(permissions) {
		return nil
	}
	key := agentConsoleToolTraceKey{permissions.TenantID, permissions.TurnID}
	trace, _ := activeAgentConsoleToolTraces.Load(key)
	result, _ := trace.(*agentConsoleToolTrace)
	return result
}

func (trace *agentConsoleToolTrace) record(name, status string, result gin.H) {
	if trace == nil {
		return
	}
	if _, known := agents.LookupTool(name); !known {
		name = "unknown_tool"
	}
	if status == "" {
		status = "ok"
		if failed, _ := result["isError"].(bool); failed {
			status = "error"
		}
	}
	call := agentConsoleToolCall{Name: name, Status: status}
	switch name {
	case "search_products", "search_product_variants", "inventory_by_sku", "inventory_by_line", engine.ToolLookupIncomingStock:
		if status == "ok" {
			call.SKUs = agentConsoleResultSKUs(result)
		}
	}
	trace.mu.Lock()
	defer trace.mu.Unlock()
	const maxCalls = 64
	if len(trace.items) < maxCalls {
		trace.items = append(trace.items, call)
	}
}

// Extract only variant identities actually present in the scoped response.
// A product group or warehouse sum can return parent codes without SKUs.
func agentConsoleResultSKUs(result gin.H) []string {
	content, _ := result["content"].([]gin.H)
	if len(content) == 0 {
		return nil
	}
	body, _ := content[0]["text"].(string)
	type identity struct {
		SKU    string `json:"sku"`
		MA     string `json:"ma"`
		MAHang string `json:"ma_hang"`
	}
	var payload struct {
		Data     []identity `json:"data"`
		Received []identity `json:"recently_received"`
		Planned  []identity `json:"planned"`
		Variants []identity `json:"variants"`
	}
	if json.Unmarshal([]byte(body), &payload) != nil {
		return nil
	}
	var skus []string
	for _, row := range slices.Concat(payload.Data, payload.Received, payload.Planned, payload.Variants) {
		for _, value := range []string{row.SKU, row.MA, row.MAHang} {
			if sku := strings.TrimSpace(value); sku != "" {
				if !slices.Contains(skus, sku) {
					skus = append(skus, sku)
				}
				break
			}
		}
	}
	return skus
}

const agentConsoleStockChoiceOutcome = "stock_choice_needed"

func agentConsoleStockChoice(line string) gin.H {
	return gin.H{
		"status": "success", "resource": "inventory", "data": []gin.H{}, "count": 0,
		"lookup_outcome":   agentConsoleStockChoiceOutcome,
		"customer_message": fmt.Sprintf("Anh/chị muốn tra tồn cả dòng %q hay một biến thể? Nếu tra biến thể, anh/chị cho em mã SKU hoặc tên dòng, màu và size ạ.", line),
	}
}

// Preview reads honor an exhausted group quota without consuming a live call.
func agentConsoleERPGroupLimitReached(ctx context.Context, tenantID, groupID string) (bool, error) {
	var rateLimit models.ERPGroupRateLimit
	err := db.DB.WithContext(ctx).
		Where("tenant_id = ? AND group_id = ? AND date_key = ?", tenantID, groupID, time.Now().Format("2006-01-02")).
		First(&rateLimit).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return err == nil && rateLimit.CallCount >= rateLimit.DayLimit, err
}
