package handlers

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// Who the tester plays in the sales test console, and so whose ERP
// permissions the test turn reads with: the customer in a 1:1 chat (the
// approved Zalo customer holding the mã KH, among any of their codes), or
// the customer inside one of the CRM groups that hold the mã KH (the
// group's codes and ERP permissions, as a real group chat gets them).

// errSalesConsoleGroup: the CRM group chosen to play in does not hold the
// mission's mã KH (or no longer exists).
var errSalesConsoleGroup = errors.New("sales console group does not hold the customer code")

// salesConsoleGrant says whose ERP permissions a test turn uses.
type salesConsoleGrant struct {
	// Source is "customer" (1:1 chat of an approved Zalo customer), "group"
	// (a chat inside a CRM group) or "none" (no ERP permissions: the agent
	// still negotiates, its ERP read tools are refused).
	Source  string `json:"source"`
	GroupID string `json:"group_id,omitempty"`
	// Name is the customer's or the CRM group's name.
	Name  string   `json:"name,omitempty"`
	Codes []string `json:"codes,omitempty"`
	// Groups are the CRM groups whose ERP permissions apply.
	Groups []string `json:"groups,omitempty"`
	// Resources are the ERP data the permissions open (orders, products...).
	Resources []string `json:"resources,omitempty"`
	// ERPToken: the tenant has a customer ERP token, so the test turn can
	// reach the ERP tools at all.
	ERPToken bool `json:"erp_token"`
}

// consoleCustomerRecord is the approved Zalo customer holding code, as
// primary code or one of their codes; the oldest when several do.
func consoleCustomerRecord(ctx context.Context, tenantID, code string) (models.ZaloCustomer, bool) {
	var customer models.ZaloCustomer
	if db.DB == nil || code == "" {
		return customer, false
	}
	database := db.DB.WithContext(ctx)
	codes := database.Model(&models.ZaloCustomerCode{}).Select("zalo_customer_id").
		Where("tenant_id = ? AND (customer_code = ? OR customer_code LIKE ?)", tenantID, code, code+" - %")
	err := database.Where("tenant_id = ? AND status = ? AND (customer_code = ? OR customer_code LIKE ? OR id IN (?))",
		tenantID, "approved", code, code+" - %", codes).Order("created_at, id").Take(&customer).Error
	return customer, err == nil
}

// consoleCodeGroups are the active CRM groups holding code.
func consoleCodeGroups(ctx context.Context, tenantID, code string) []models.CRMGroup {
	var groups []models.CRMGroup
	if db.DB == nil || code == "" {
		return groups
	}
	database := db.DB.WithContext(ctx)
	held := database.Model(&models.CRMGroupCustomerCode{}).Select("group_id").
		Where("tenant_id = ? AND (customer_code = ? OR customer_code LIKE ?)", tenantID, code, code+" - %")
	database.Select("id", "name", "customer_code").
		Where("tenant_id = ? AND (customer_code = ? OR customer_code LIKE ? OR id IN (?))", tenantID, code, code+" - %", held).
		Order("name, id").Limit(50).Find(&groups)
	return groups
}

// salesConsoleScope is the signed scope of a test turn: the ERP grant of
// the role the tester plays (groupID "" = the customer's 1:1 chat), but
// never a real chat: the chat is the console session.
func salesConsoleScope(ctx context.Context, tenantID string, m models.SalesMission, sessionID, groupID string) (engine.GroupPermissionContext, salesConsoleGrant, error) {
	code := strings.ToUpper(leadingCustomerCode(m.CustomerCode))
	scope := engine.GroupPermissionContext{}
	grant := salesConsoleGrant{Source: "none"}
	if groupID != "" {
		g, err := engine.ResolveCRMGroupERPPermissions(ctx, tenantID, groupID)
		if err != nil || !codesContain(g.CustomerCodes, code) {
			return scope, grant, errSalesConsoleGroup
		}
		scope = g
		scope.GroupChat = true
		grant.Source, grant.GroupID = "group", groupID
		if len(g.Groups) > 0 {
			grant.Name = g.Groups[0].GroupName
		}
	} else if customer, ok := consoleCustomerRecord(ctx, tenantID, code); ok {
		if c, err := engine.ResolveCustomerRecordERPPermissions(ctx, tenantID, customer.ID); err == nil && codesContain(c.CustomerCodes, code) {
			scope = c
			grant.Source, grant.Name = "customer", customer.Name
		}
	}
	scope.TenantID, scope.AgentType = tenantID, agents.TierPublic
	if len(scope.CustomerCodes) == 0 {
		scope.CustomerCodes = []string{m.CustomerCode}
	}
	if scope.CustomerCode == "" {
		scope.CustomerCode = m.CustomerCode
	}
	scope.ZaloUserID, scope.ZaloGroupID, scope.ChannelID = sessionID, "", ""
	scope.VerifiedZaloCustomerID, scope.PersonalZalo = "", false
	scope.DryRun, scope.SalesSandboxMissionID = true, m.ID
	scope.TurnID = "sales-console:" + uuid.NewString()

	grant.Codes = append([]string(nil), scope.CustomerCodes...)
	for _, g := range scope.Groups {
		if g.GroupName != "" && !slices.Contains(grant.Groups, g.GroupName) {
			grant.Groups = append(grant.Groups, g.GroupName)
		}
		for _, r := range g.Resources {
			if r.IsEnabled && !slices.Contains(grant.Resources, r.Resource) {
				grant.Resources = append(grant.Resources, r.Resource)
			}
		}
	}
	slices.Sort(grant.Resources)
	grant.ERPToken = tenantERPToken(ctx, tenantID, agents.TierPublic) != ""
	return scope, grant, nil
}

// SalesConsoleRoles lists who the tester can play for a mã KH: the
// customer's 1:1 chat and each CRM group holding the code, with the ERP
// permissions each would read with.
//
// GET /tenants/:tenantId/sales-console/roles?customer_code=S084
func SalesConsoleRoles(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	code := strings.ToUpper(leadingCustomerCode(c.Query("customer_code")))
	if code == "" || len(code) > 50 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_customer_code"})
		return
	}
	ctx := c.Request.Context()
	m := models.SalesMission{CustomerCode: code}
	_, direct, _ := salesConsoleScope(ctx, tenantID, m, "", "")
	groups := make([]salesConsoleGrant, 0)
	for _, g := range consoleCodeGroups(ctx, tenantID, code) {
		_, grant, err := salesConsoleScope(ctx, tenantID, m, "", g.ID)
		if err != nil {
			continue
		}
		if grant.Name == "" {
			grant.Name = g.Name
		}
		groups = append(groups, grant)
	}
	c.JSON(http.StatusOK, gin.H{"direct": direct, "groups": groups})
}
