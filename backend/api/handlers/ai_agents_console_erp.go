package handlers

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
)

const agentConsoleERPTokenPrefix = "agent-console-erp:"
const agentConsoleERPTurnPrefix = "agent-console:"

var errAgentConsoleCustomerCode = errors.New("ERP customer code is not in the selected context")

type agentConsoleContext struct {
	Type          string   `json:"type"`
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	CustomerCodes []string `json:"customer_codes,omitempty"`
}

func canUseAgentConsoleERP(role string) bool {
	return role == "owner" || role == "admin"
}

// ListAIAgentTestContexts lists approved Zalo customers and CRM groups linked
// to a Zalo chat. The signed permission grant is rebuilt on each test turn.
func ListAIAgentTestContexts(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	if tenantID == "" || middleware.GetUserID(c) == "" || !canUseAgentConsoleERP(middleware.GetTenantRole(c)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "console_context_forbidden"})
		return
	}
	search := strings.TrimSpace(c.Query("search"))
	if utf8.RuneCountInString(search) > 100 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "console_context_invalid"})
		return
	}
	if db.DB == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "console_context_unavailable"})
		return
	}
	items, err := listAgentConsoleContexts(db.DB.WithContext(c.Request.Context()), tenantID, search)
	if err != nil {
		agentError(c, "list test console contexts", err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func listAgentConsoleContexts(database *gorm.DB, tenantID, search string) ([]agentConsoleContext, error) {
	const listLimit = 25
	match := "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(search) + "%"
	customerCodes := database.Model(&models.ZaloCustomerCode{}).Where("tenant_id = ? AND TRIM(customer_code) <> ''", tenantID)
	groupCodes := database.Model(&models.CRMGroupCustomerCode{}).Where("tenant_id = ? AND TRIM(customer_code) <> ''", tenantID)

	var customers []models.ZaloCustomer
	customerQuery := database.Select("id", "name", "customer_code").Where("tenant_id = ? AND status = ?", tenantID, "approved").
		Where("TRIM(customer_code) <> '' OR id IN (?)", customerCodes.Session(&gorm.Session{}).Select("zalo_customer_id"))
	if search != "" {
		customerQuery = customerQuery.Where("name LIKE ? ESCAPE '!' OR customer_code LIKE ? ESCAPE '!' OR id IN (?)", match, match,
			customerCodes.Session(&gorm.Session{}).Select("zalo_customer_id").Where("customer_code LIKE ? ESCAPE '!'", match))
	}
	if err := customerQuery.Order("name, id").Limit(listLimit).Find(&customers).Error; err != nil {
		return nil, err
	}

	var groups []models.CRMGroup
	groupQuery := database.Select("id", "name", "customer_code").Where("tenant_id = ? AND TRIM(zalo_group_id) <> '' AND TRIM(channel_id) <> ''", tenantID).
		Where("TRIM(customer_code) <> '' OR id IN (?)", groupCodes.Session(&gorm.Session{}).Select("group_id"))
	if search != "" {
		groupQuery = groupQuery.Where("name LIKE ? ESCAPE '!' OR customer_code LIKE ? ESCAPE '!' OR id IN (?)", match, match,
			groupCodes.Session(&gorm.Session{}).Select("group_id").Where("customer_code LIKE ? ESCAPE '!'", match))
	}
	if err := groupQuery.Order("name, id").Limit(listLimit).Find(&groups).Error; err != nil {
		return nil, err
	}

	items := make([]agentConsoleContext, 0, len(customers)+len(groups))
	customerIDs, groupIDs := make([]string, 0, len(customers)), make([]string, 0, len(groups))
	customerIndex, groupIndex := make(map[string]int, len(customers)), make(map[string]int, len(groups))
	for _, customer := range customers {
		customerIDs = append(customerIDs, customer.ID)
		customerIndex[customer.ID] = len(items)
		items = append(items, agentConsoleContext{Type: "customer", ID: customer.ID, Name: customer.Name})
	}
	for _, group := range groups {
		groupIDs = append(groupIDs, group.ID)
		groupIndex[group.ID] = len(items)
		items = append(items, agentConsoleContext{Type: "group", ID: group.ID, Name: group.Name})
	}
	var customerRows []models.ZaloCustomerCode
	if len(customerIDs) > 0 {
		if err := customerCodes.Where("zalo_customer_id IN ?", customerIDs).Order("is_primary DESC, customer_code").Find(&customerRows).Error; err != nil {
			return nil, err
		}
	}
	for _, row := range customerRows {
		item := &items[customerIndex[row.ZaloCustomerID]]
		item.CustomerCodes = append(item.CustomerCodes, row.CustomerCode)
	}
	var groupRows []models.CRMGroupCustomerCode
	if len(groupIDs) > 0 {
		if err := groupCodes.Where("group_id IN ?", groupIDs).Order("is_primary DESC, customer_code").Find(&groupRows).Error; err != nil {
			return nil, err
		}
	}
	for _, row := range groupRows {
		item := &items[groupIndex[row.GroupID]]
		item.CustomerCodes = append(item.CustomerCodes, row.CustomerCode)
	}
	for _, customer := range customers {
		item := &items[customerIndex[customer.ID]]
		if len(item.CustomerCodes) == 0 && strings.TrimSpace(customer.CustomerCode) != "" {
			item.CustomerCodes = []string{strings.TrimSpace(customer.CustomerCode)}
		}
	}
	for _, group := range groups {
		item := &items[groupIndex[group.ID]]
		if len(item.CustomerCodes) == 0 && strings.TrimSpace(group.CustomerCode) != "" {
			item.CustomerCodes = []string{strings.TrimSpace(group.CustomerCode)}
		}
	}
	return items, nil
}

func resolveAgentConsoleERP(ctx context.Context, tenantID, contextType, contextID, requestedCode string) (engine.GroupPermissionContext, error) {
	var scope engine.GroupPermissionContext
	if db.DB == nil {
		return scope, gorm.ErrInvalidDB
	}
	var err error
	if contextType == "customer" {
		scope, err = engine.ResolveCustomerRecordERPPermissions(ctx, tenantID, contextID)
	} else {
		var group models.CRMGroup
		err = db.DB.WithContext(ctx).Select("id").Where("tenant_id = ? AND id = ? AND TRIM(zalo_group_id) <> '' AND TRIM(channel_id) <> ''", tenantID, contextID).Take(&group).Error
		if err == nil {
			scope, err = engine.ResolveCRMGroupERPPermissions(ctx, tenantID, group.ID)
		}
		scope.GroupChat = true
	}
	if err != nil {
		return scope, err
	}
	if scope.CustomerCode == "" {
		return scope, gorm.ErrRecordNotFound
	}
	if requestedCode != "" {
		bareCode := leadingCustomerCode(requestedCode)
		index := slices.IndexFunc(scope.CustomerCodes, func(code string) bool {
			return bareCode != "" && strings.EqualFold(leadingCustomerCode(code), bareCode)
		})
		if index < 0 {
			return scope, errAgentConsoleCustomerCode
		}
		scope.CustomerCode = scope.CustomerCodes[index]
	}
	scope.DryRun = true
	return scope, nil
}

func agentConsoleCatalogTool(name string) bool {
	switch name {
	case agents.ToolReadAgentPlaybook, "search_knowledge", "search_products", "search_product_variants", "inventory_by_sku", "inventory_by_line", engine.ToolLookupIncomingStock:
		return true
	default:
		return false
	}
}

func agentConsoleCatalogTools(names []string) []string {
	return slices.DeleteFunc(slices.Clone(names), func(name string) bool { return !agentConsoleCatalogTool(name) })
}

func agentConsolePublicERPToken(ctx context.Context, tenantID string) string {
	settings, err := loadPersonalZaloChatbotSettings(ctx, tenantID, append(slices.Clone(erpActivationKeys), "ai_agent_erp_token_public")...)
	if err != nil {
		return ""
	}
	return personalZaloERPAgentToken(settings, agents.TierPublic)
}

func agentConsoleERPCredential(permissionToken string) string {
	digest := sha256.Sum256([]byte(permissionToken))
	return agentConsoleERPTokenPrefix + hex.EncodeToString(digest[:])
}

// The flow receives a credential tied to this exact signed preview grant.
// The tenant's normal ERP agent token stays inside the MCP server.
func authorizeAgentConsoleERP(ctx context.Context, tenantID, wrapped, permissionToken string) string {
	if permissionToken == "" || subtle.ConstantTimeCompare([]byte(wrapped), []byte(agentConsoleERPCredential(permissionToken))) != 1 {
		return ""
	}
	cfg, err := config.Load()
	if err != nil {
		return ""
	}
	scope, err := engine.VerifyPermissionToken(permissionToken, cfg.EncryptionKey)
	if err != nil || scope.TenantID != tenantID || scope.AgentType != agents.TierPublic || scope.AgentKey == "" ||
		scope.ChannelID != "" || scope.ZaloGroupID != "" || scope.SalesSandboxMissionID != "" || !isAgentConsoleERPTurn(scope) ||
		agentConsoleTraceForTurn(scope) == nil ||
		slices.ContainsFunc(scope.AgentTools, func(name string) bool { return !agentConsoleCatalogTool(name) }) {
		return ""
	}
	return agentConsolePublicERPToken(ctx, tenantID)
}
