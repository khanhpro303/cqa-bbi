package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

func TestCustomerDebtMCPRequiresExplicitScope(t *testing.T) {
	setupWarehouseFixture(t)
	ctx := context.Background()
	client := native.MCPClient{Handler: ERPMCPHandler()}
	grant := engine.GroupPermissionContext{
		TenantID: stockFixtureTenant, AgentType: agents.TierPrivate,
		AgentKey: "debt", AgentTools: []string{agents.ToolLookupCustomerDebt, agents.ToolDraftDebtReminder},
	}
	auth := func(p engine.GroupPermissionContext) native.Auth {
		t.Helper()
		token, err := engine.SignPermissionToken(p, stockFixtureSigningKey)
		if err != nil {
			t.Fatal(err)
		}
		return native.Auth{AgentToken: "fixture-agent-token", PermissionToken: token}
	}

	for _, a := range []native.Auth{{AgentToken: "fixture-agent-token"}, auth(grant)} {
		result, err := client.CallTool(ctx, stockFixtureTenant, a, agents.ToolLookupCustomerDebt, json.RawMessage(`{"customer_code":"S001"}`))
		if err != nil || !result.IsError || !strings.Contains(result.Text, "forbidden_scope") {
			t.Fatalf("ungranted lookup = %+v, %v", result, err)
		}
	}
	grant.Groups = []engine.GroupPermission{{GroupID: "private_bot", Resources: []engine.ResourcePermission{
		{Resource: "debt", IsEnabled: true, ScopeType: "own"},
	}}}
	grant.CustomerCodes = []string{"S001 - Cửa hàng mẫu"}
	listed, err := client.ListTools(ctx, stockFixtureTenant, auth(grant))
	if err != nil || len(listed) != 2 {
		t.Fatalf("staff tools = %+v, %v", listed, err)
	}
	result, err := client.CallTool(ctx, stockFixtureTenant, auth(grant), agents.ToolDraftDebtReminder, json.RawMessage(`{"customer_code":"S002"}`))
	if err != nil || !result.IsError || !strings.Contains(result.Text, "no_visible_customer") {
		t.Fatalf("cross-account reminder = %+v, %v", result, err)
	}

	grant.AgentType = agents.TierPublic
	a := auth(grant)
	a.AgentToken = "fixture-public-token"
	listed, err = client.ListTools(ctx, stockFixtureTenant, a)
	if err != nil || len(listed) != 1 || listed[0].Name != agents.ToolLookupCustomerDebt {
		t.Fatalf("public tools = %+v, %v", listed, err)
	}
	for _, name := range []string{agents.ToolLookupCustomerDebt, agents.ToolDraftDebtReminder} {
		result, err = client.CallTool(ctx, stockFixtureTenant, a, name, json.RawMessage(`{"customer_code":"S002"}`))
		if err != nil || !result.IsError || strings.Contains(result.Text, "S002") {
			t.Fatalf("public override %s = %+v, %v", name, result, err)
		}
	}
}

func TestCustomerDebtMCPUsesDocumentBalancesAndConfiguredReminder(t *testing.T) {
	setupWarehouseFixture(t)
	const fullCode = "S001 - Cửa hàng mẫu"
	fakeERP := pkg.CloudifyClient{BaseURL: "https://debt-mcp.test", Login: "debt-fixture", Password: "fixture"}
	t.Cleanup(fakeERP.InvalidateSession)
	if err := db.DB.Callback().Query().After("gorm:query").Register("fixture:customer_debt", func(q *gorm.DB) {
		switch result := q.Statement.Dest.(type) {
		case *models.Job:
			result.RulesConfig = `{"start_date":"2020-01-01","reminder_template":"{{customer_code}}: {{overdue_amount}} {{currency}}"}`
			q.RowsAffected = 1
		case *[]models.AppSetting:
			if !strings.Contains(q.Statement.SQL.String(), "setting_key IN") {
				return
			}
			*result = []models.AppSetting{
				{SettingKey: "erp_api_url", ValuePlain: fakeERP.BaseURL},
				{SettingKey: "erp_api_username", ValuePlain: fakeERP.Login},
				{SettingKey: "erp_api_password", ValuePlain: fakeERP.Password},
				{SettingKey: "erp_branch_name", ValuePlain: "Fixture branch"},
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	var reads int
	http.DefaultTransport = warehouseFixtureTransport(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.Path {
		case "/web/session/authenticate":
			body = `{"result":{"uid":1,"session_id":"fixture-debt"}}`
		case "/rest_api/private/th_cong_no_phai_thu/search":
			reads++
			var input pkg.CloudifyCustomerDebtRequest
			if req.Method != http.MethodGet || json.NewDecoder(req.Body).Decode(&input) != nil ||
				input.CustomerCodes != fullCode || input.StartDate != "2020-01-01" {
				t.Errorf("wrong debt request method or customer scope: %s %+v", req.Method, input)
				return nil, fmt.Errorf("incorrect fixture request")
			}
			body = `{"code":200,"success":true,"count":2,"data":[
				{"MA_KHACH_HANG":"S001 - Cửa hàng mẫu","SO_CHUNG_TU":"INV123","TIEN_NO":2000,"TIEN_THANH_TOAN":750,"SO_DU":1250,"HAN_TT":"2021-01-01","DIEN_GIAI":"nội bộ"},
				{"MA_KHACH_HANG":"S001 - Cửa hàng mẫu","SO_CHUNG_TU":"INV124","TIEN_NO":1750,"TIEN_THANH_TOAN":1750,"SO_DU":0,"HAN_TT":"2021-01-01"}
			]}`
		default:
			return nil, fmt.Errorf("unexpected fixture route %s", req.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	token, err := engine.SignPermissionToken(engine.GroupPermissionContext{
		TenantID: stockFixtureTenant, AgentType: agents.TierPrivate, CustomerCodes: []string{fullCode},
		AgentKey: "debt", AgentTools: []string{agents.ToolLookupCustomerDebt, agents.ToolDraftDebtReminder},
		Groups: []engine.GroupPermission{{GroupID: "private_bot", Resources: []engine.ResourcePermission{
			{Resource: "debt", IsEnabled: true, ScopeType: "own"},
		}}},
	}, stockFixtureSigningKey)
	if err != nil {
		t.Fatal(err)
	}
	client := native.MCPClient{Handler: ERPMCPHandler()}
	auth := native.Auth{AgentToken: "fixture-agent-token", PermissionToken: token}
	ctx := context.Background()
	args := json.RawMessage(`{"customer_code":"S001"}`)
	result, err := client.CallTool(ctx, stockFixtureTenant, auth, agents.ToolLookupCustomerDebt, args)
	if err != nil || result.IsError || !strings.Contains(result.Text, `"due_amount":1250`) ||
		strings.Contains(result.Text, "nội bộ") || strings.Contains(result.Text, "INV123") {
		t.Fatalf("debt summary = %+v, %v", result, err)
	}
	result, err = client.CallTool(ctx, stockFixtureTenant, auth, agents.ToolDraftDebtReminder, args)
	if err != nil || result.IsError || !strings.Contains(result.Text, `"status":"draft"`) ||
		!strings.Contains(result.Text, fullCode+": 1.250 VND") || reads != 2 {
		t.Fatalf("debt draft = %+v, %v (reads %d)", result, err, reads)
	}
}

func TestCustomerDebtExactAccountScope(t *testing.T) {
	codes := []string{"S001 - Shop A", "S001_1 - Shop B"}
	if got := selectCustomerDebtCode("S001", codes); got != codes[0] {
		t.Errorf("resolved %q, want %q", got, codes[0])
	}
	if got := selectCustomerDebtCode("S001 - Different Shop", codes); got != "" {
		t.Errorf("resolved ungranted full account %q", got)
	}
	if got := selectCustomerDebtCode("S001", append(codes, "S001 - Shop C")); got != "" {
		t.Errorf("selected an ambiguous code %q", got)
	}
}

func TestCustomerDebtPreviewTokenBoundToTenantJobAndActor(t *testing.T) {
	job := models.Job{ID: "job-1", TenantID: "tenant-1"}
	claims := customerDebtPreviewClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer: "cqa", Subject: "staff-1", Audience: jwt.ClaimStrings{customerDebtPreviewAudience},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute)),
		},
		TenantID: job.TenantID, JobID: job.ID, Customer: "S001 - Shop A", ReportHash: "preview-state",
		Recipients: map[string]string{"group-1": "destination"},
	}
	sign := func(claims customerDebtPreviewClaims) string {
		t.Helper()
		token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(stockFixtureSigningKey))
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	token := sign(claims)
	verified, ok := verifyCustomerDebtPreview(token, stockFixtureSigningKey, job, "staff-1")
	if !ok || verified.Recipients["group-1"] != "destination" {
		t.Fatalf("verified preview = %+v, %v", verified, ok)
	}
	for _, test := range []struct {
		job  models.Job
		user string
	}{
		{job, ""},
		{job, "staff-2"},
		{models.Job{ID: "job-2", TenantID: "tenant-1"}, "staff-1"},
		{models.Job{ID: "job-1", TenantID: "tenant-2"}, "staff-1"},
	} {
		if _, ok := verifyCustomerDebtPreview(token, stockFixtureSigningKey, test.job, test.user); ok {
			t.Errorf("preview reused: %+v", test)
		}
	}
	claims.ExpiresAt = jwt.NewNumericDate(time.Now().Add(-time.Minute))
	if _, ok := verifyCustomerDebtPreview(sign(claims), stockFixtureSigningKey, job, "staff-1"); ok {
		t.Error("accepted expired preview")
	}
}
