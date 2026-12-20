package engine

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestSignAndVerifyPermissionToken(t *testing.T) {
	signingKey := "my-secret-test-key-12345"

	permCtx := GroupPermissionContext{
		TenantID:     "tenant-abc",
		ZaloUserID:   "zalo-123",
		CustomerCode: "CUST-001",
		AgentType:    "public",
		Groups: []GroupPermission{
			{
				GroupID:   "group-1",
				GroupName: "Nhóm Hàng Bò Mỹ",
				Resources: []ResourcePermission{
					{
						Resource:      "products",
						IsEnabled:     true,
						ScopeType:     "own",
						ProductGroups: []string{"bò mỹ", "bò úc"},
					},
				},
			},
		},
	}

	// 1. Sign token
	token, err := SignPermissionToken(permCtx, signingKey)
	if err != nil {
		t.Fatalf("failed to sign token: %v", err)
	}

	if token == "" {
		t.Fatalf("expected non-empty token")
	}

	// 2. Verify token
	decoded, err := VerifyPermissionToken(token, signingKey)
	if err != nil {
		t.Fatalf("failed to verify token: %v", err)
	}

	if decoded.TenantID != permCtx.TenantID || decoded.ZaloUserID != permCtx.ZaloUserID || decoded.CustomerCode != permCtx.CustomerCode {
		t.Errorf("decoded token fields do not match")
	}

	if len(decoded.Groups) != 1 || decoded.Groups[0].GroupID != "group-1" {
		t.Errorf("decoded groups do not match")
	}

	if len(decoded.ComplaintMentions) != 0 {
		t.Fatal("tokens without complaint mentions must decode without assignee candidates")
	}
	mention := InternalWorkMention{UserID: "20003", DisplayName: "Bbi - Châu"}
	permCtx.Complaints = true
	permCtx.ComplaintMentions = []InternalWorkMention{mention}
	complaintToken, err := SignPermissionToken(permCtx, signingKey)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err = VerifyPermissionToken(complaintToken, signingKey)
	if err != nil || len(decoded.ComplaintMentions) != 1 || decoded.ComplaintMentions[0] != mention {
		t.Fatalf("verified complaint token lost its source mention: %v, %v", decoded, err)
	}

	// 3. Verify with wrong key
	_, err = VerifyPermissionToken(token, "wrong-key")
	if err == nil {
		t.Errorf("expected verification failure with wrong key")
	}
}

func TestVerifyExpiredPermissionToken(t *testing.T) {
	signingKey := "my-secret-test-key-12345"

	// Sign a token that's already expired
	claims := permissionClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(time.Now().Add(-10 * time.Minute)),
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(-5 * time.Minute)),
			Issuer:    "cqa-gateway",
		},
		Permissions: GroupPermissionContext{
			TenantID:   "tenant-abc",
			ZaloUserID: "zalo-123",
			AgentType:  "public",
		},
	}

	tokenObj := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	token, err := tokenObj.SignedString([]byte(signingKey))
	if err != nil {
		t.Fatalf("failed to sign expired token: %v", err)
	}

	_, err = VerifyPermissionToken(token, signingKey)
	if err == nil {
		t.Errorf("expected verification failure for expired token")
	}
}

func TestIsResourceAllowed(t *testing.T) {
	// A. Whitelisted Internal Staff (private agent) -> full access when not configured
	privateCtx := GroupPermissionContext{
		AgentType: "private",
	}

	allowed, scope, products := privateCtx.IsResourceAllowed("orders")
	if !allowed || scope != "all" || len(products) != 0 {
		t.Errorf("private agent should have full access when not configured")
	}

	// A2. Whitelisted Internal Staff (private agent) -> restricted access when configured
	privateConfigCtx := GroupPermissionContext{
		AgentType: "private",
		Groups: []GroupPermission{
			{
				GroupID: "private_bot",
				Resources: []ResourcePermission{
					{
						Resource:      "products",
						IsEnabled:     true,
						ScopeType:     "assigned",
						ProductGroups: []string{"bò úc"},
					},
					{
						Resource:  "orders",
						IsEnabled: false,
						ScopeType: "all",
					},
				},
			},
		},
	}

	allowed, scope, products = privateConfigCtx.IsResourceAllowed("products")
	if !allowed || scope != "assigned" || len(products) != 1 || products[0] != "bò úc" {
		t.Errorf("private agent products should be restricted to bò úc, scope assigned")
	}

	allowed, _, _ = privateConfigCtx.IsResourceAllowed("orders")
	if allowed {
		t.Errorf("private agent orders should be disabled")
	}

	// B. Customer (public agent) with single group permission
	publicCtx := GroupPermissionContext{
		AgentType: "public",
		Groups: []GroupPermission{
			{
				GroupID: "group-1",
				Resources: []ResourcePermission{
					{
						Resource:      "products",
						IsEnabled:     true,
						ScopeType:     "own",
						ProductGroups: []string{"bò mỹ"},
					},
					{
						Resource:  "orders",
						IsEnabled: false,
						ScopeType: "all",
					},
				},
			},
		},
	}

	// products is allowed, own scope, bò mỹ filter
	allowed, scope, products = publicCtx.IsResourceAllowed("products")
	if !allowed || scope != "own" || len(products) != 1 || products[0] != "bò mỹ" {
		t.Errorf("invalid permission for products: allowed=%v, scope=%s, products=%v", allowed, scope, products)
	}

	// orders is disabled (IsEnabled is false)
	allowed, _, _ = publicCtx.IsResourceAllowed("orders")
	if allowed {
		t.Errorf("orders should be disabled")
	}

	// C. Customer with multiple groups (merge check)
	multiCtx := GroupPermissionContext{
		AgentType: "public",
		Groups: []GroupPermission{
			{
				GroupID: "group-1",
				Resources: []ResourcePermission{
					{
						Resource:      "products",
						IsEnabled:     true,
						ScopeType:     "own",
						ProductGroups: []string{"bò mỹ"},
					},
				},
			},
			{
				GroupID: "group-2",
				Resources: []ResourcePermission{
					{
						Resource:      "products",
						IsEnabled:     true,
						ScopeType:     "assigned",
						ProductGroups: []string{"bò úc", "bò mỹ"},
					},
				},
			},
		},
	}

	// products merge: best scope is "assigned" (higher priority than "own"), product groups union is ["bò mỹ", "bò úc"]
	allowed, scope, products = multiCtx.IsResourceAllowed("products")
	if !allowed || scope != "assigned" {
		t.Errorf("expected scope assigned, got %s", scope)
	}

	if len(products) != 2 {
		t.Errorf("expected 2 product groups, got %d", len(products))
	}
}

func TestResolvePermissionsWithGroup(t *testing.T) {
	dsn := os.Getenv("TEST_DB_DSN")
	if dsn == "" {
		dsn = "cqa:cqa_password@tcp(127.0.0.1:3306)/cqa?charset=utf8mb4&parseTime=True&loc=UTC"
	}

	if err := db.Connect(dsn, false); err != nil {
		t.Skip("Skipping TestResolvePermissionsWithGroup: database not available")
		return
	}
	defer db.Close()

	tenantID := "testperm-" + pkg.NewUUID()[:8]
	groupID := "grp-" + pkg.NewUUID()[:8]

	// 1. Seed tenant and group
	db.DB.Exec(`INSERT INTO tenants (id, name, slug, settings, created_at, updated_at) VALUES (?, ?, ?, '{}', NOW(), NOW())`,
		tenantID, "Test Tenant", "test-"+tenantID)
	defer db.DB.Exec("DELETE FROM tenants WHERE id = ?", tenantID)

	db.DB.Exec(`INSERT INTO crm_groups (id, tenant_id, name, description, customer_code, created_at, updated_at) VALUES (?, ?, ?, ?, ?, NOW(), NOW())`,
		groupID, tenantID, "GMF Test Group", "Description", "CUST-GMF")
	defer db.DB.Exec("DELETE FROM crm_groups WHERE tenant_id = ?", tenantID)

	// 2. Seed ERPEndpoint for this group
	db.DB.Exec(`INSERT INTO erp_endpoints (id, tenant_id, group_id, resource, is_enabled, scope_type, product_groups, created_at, updated_at) VALUES (?, ?, ?, 'products', true, 'own', 'bò mỹ', NOW(), NOW())`,
		pkg.NewUUID(), tenantID, groupID, groupID)
	defer db.DB.Exec("DELETE FROM erp_endpoints WHERE tenant_id = ?", tenantID)

	// 3. Resolve permissions passing the groupID context
	ctx, err := ResolvePermissionsWithGroup(t.Context(), tenantID, "some-zalo-user", "CUST-GMF", "public", groupID)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}

	if ctx.TenantID != tenantID {
		t.Errorf("expected tenant ID %s, got %s", tenantID, ctx.TenantID)
	}

	if len(ctx.Groups) != 1 {
		t.Fatalf("expected exactly 1 group in context, got %d", len(ctx.Groups))
	}

	if ctx.Groups[0].GroupID != groupID {
		t.Errorf("expected group ID %s, got %s", groupID, ctx.Groups[0].GroupID)
	}

	if len(ctx.Groups[0].Resources) != 1 || ctx.Groups[0].Resources[0].Resource != "products" {
		t.Errorf("expected products resource permission")
	}

	if ctx.Groups[0].Resources[0].ScopeType != "own" || len(ctx.Groups[0].Resources[0].ProductGroups) != 1 || ctx.Groups[0].Resources[0].ProductGroups[0] != "bò mỹ" {
		t.Errorf("unexpected product resource details: %+v", ctx.Groups[0].Resources[0])
	}
}

func TestResourcePermissionFromEndpointParsesBrands(t *testing.T) {
	ep := models.ERPEndpoint{
		Resource:      "products",
		IsEnabled:     true,
		ScopeType:     "own",
		ProductGroups: "Nón, Áo",
		Brands:        " LS2 , Bulldog ,,",
		AllBrands:     false,
	}
	rp := resourcePermissionFromEndpoint(ep)

	if len(rp.ProductGroups) != 2 || rp.ProductGroups[0] != "nón" || rp.ProductGroups[1] != "áo" {
		t.Errorf("product groups parsed wrong: %+v", rp.ProductGroups)
	}
	if len(rp.Brands) != 2 || rp.Brands[0] != "ls2" || rp.Brands[1] != "bulldog" {
		t.Errorf("brands parsed wrong (want lowercased, trimmed, no empties): %+v", rp.Brands)
	}
	if rp.AllBrands {
		t.Errorf("AllBrands should be false")
	}
}

func TestResolveBrandFilter(t *testing.T) {
	tests := []struct {
		name          string
		ctx           GroupPermissionContext
		resource      string
		wantBrands    []string
		wantAllBrands bool
	}{
		{
			name: "specific brands restrict",
			ctx: GroupPermissionContext{
				AgentType: "public",
				Groups: []GroupPermission{{GroupID: "g1", Resources: []ResourcePermission{
					{Resource: "products", IsEnabled: true, Brands: []string{"ls2"}, AllBrands: false},
				}}},
			},
			resource:      "products",
			wantBrands:    []string{"ls2"},
			wantAllBrands: false,
		},
		{
			name: "empty list coerces to allBrands (never blocks everything)",
			ctx: GroupPermissionContext{
				AgentType: "public",
				Groups: []GroupPermission{{GroupID: "g1", Resources: []ResourcePermission{
					{Resource: "products", IsEnabled: true, Brands: nil, AllBrands: false},
				}}},
			},
			resource:      "products",
			wantAllBrands: true,
		},
		{
			name: "any all-brands group wins the union (most permissive)",
			ctx: GroupPermissionContext{
				AgentType: "public",
				Groups: []GroupPermission{
					{GroupID: "g1", Resources: []ResourcePermission{{Resource: "products", IsEnabled: true, Brands: []string{"ls2"}}}},
					{GroupID: "g2", Resources: []ResourcePermission{{Resource: "products", IsEnabled: true, AllBrands: true}}},
				},
			},
			resource:      "products",
			wantAllBrands: true,
		},
		{
			name: "union across enabled groups",
			ctx: GroupPermissionContext{
				AgentType: "public",
				Groups: []GroupPermission{
					{GroupID: "g1", Resources: []ResourcePermission{{Resource: "products", IsEnabled: true, Brands: []string{"ls2"}}}},
					{GroupID: "g2", Resources: []ResourcePermission{{Resource: "products", IsEnabled: true, Brands: []string{"ego"}}}},
				},
			},
			resource:      "products",
			wantBrands:    []string{"ls2", "ego"},
			wantAllBrands: false,
		},
		{
			name: "private_bot unconfigured = all brands",
			ctx: GroupPermissionContext{
				AgentType: "private",
				Groups:    nil,
			},
			resource:      "inventory",
			wantAllBrands: true,
		},
		{
			name: "private_bot configured with brand restriction",
			ctx: GroupPermissionContext{
				AgentType: "private",
				Groups: []GroupPermission{{GroupID: "private_bot", Resources: []ResourcePermission{
					{Resource: "inventory", IsEnabled: true, Brands: []string{"bulldog"}, AllBrands: false},
				}}},
			},
			resource:      "inventory",
			wantBrands:    []string{"bulldog"},
			wantAllBrands: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			brands, allBrands := tc.ctx.ResolveBrandFilter(tc.resource)
			if allBrands != tc.wantAllBrands {
				t.Fatalf("allBrands = %v; want %v", allBrands, tc.wantAllBrands)
			}
			if tc.wantAllBrands {
				return // brands irrelevant when unrestricted
			}
			if len(brands) != len(tc.wantBrands) {
				t.Fatalf("brands = %v; want %v", brands, tc.wantBrands)
			}
			for i, want := range tc.wantBrands {
				if brands[i] != want {
					t.Errorf("brands[%d] = %q; want %q", i, brands[i], want)
				}
			}
		})
	}
}

// A CRM group row saved with "all" (older rows, direct DB edits) must still
// run as "own" for the customer-facing bot.
func TestCustomerGroupPermissionForcesOwnScope(t *testing.T) {
	for _, scope := range []string{"all", "assigned", "own", ""} {
		rp := customerGroupPermission(models.ERPEndpoint{Resource: "debt", IsEnabled: true, ScopeType: scope})
		if rp.ScopeType != "own" || !rp.IsEnabled || rp.Resource != "debt" {
			t.Errorf("scope %q → %+v, want enabled debt with scope own", scope, rp)
		}
	}
}

// An unread grant is an error, never an empty ("no access") context.
func TestResolvePermissionsWithGroupReportsUnreadGrant(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	if err := db.Connect(dsn, false); err != nil {
		t.Skipf("database not available: %v", err)
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct{ agentType, groupID string }{{"public", "g1"}, {"private", ""}, {"public", ""}} {
		if _, err := ResolvePermissionsWithGroup(ctx, "tenant", "zalo-user", "S1", tc.agentType, tc.groupID); err == nil {
			t.Fatalf("%s/%q: a failed read must return an error", tc.agentType, tc.groupID)
		}
	}
}
