package workers

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

func TestCurrentOAGroupOrderDraftAllowedMySQL(t *testing.T) {
	testDB := chatMemoryScopeTestDB(t)
	if err := testDB.AutoMigrate(&models.ZaloCustomer{}, &models.ZaloCustomerCode{}, &models.CRMGroupCustomer{},
		&models.ZaloWhitelist{}, &models.CRMGroupEmployee{}, &models.ERPEndpoint{}, &models.OrderAction{}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	tenant, code := pkg.NewUUID(), "ORD-"+pkg.NewUUID()[:8]
	channel := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "zalo_oa", ExternalID: "oa-" + tenant[:8],
		Name: "OA", IsActive: true, AutoReplyEnabled: true, Metadata: "{}", CredentialsEncrypted: []byte("x"), CreatedAt: now, UpdatedAt: now}
	group := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel.ID, ZaloGroupID: "group-" + tenant[:8],
		Name: "Customer", CustomerCode: code, CreatedAt: now, UpdatedAt: now}
	customer := models.ZaloCustomer{ID: pkg.NewUUID(), TenantID: tenant, ZaloUserID: "sender-" + tenant[:8],
		Status: "approved", Name: "Customer", CustomerCode: code, CreatedAt: now, UpdatedAt: now}
	rows := []any{
		&models.Tenant{ID: tenant, Name: "Tenant", Slug: "tenant-" + tenant[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now},
		&channel, &group, &customer,
		&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: "erp_integration_active", ValuePlain: "true"},
		&models.CRMGroupCustomerCode{ID: pkg.NewUUID(), TenantID: tenant, GroupID: group.ID, CustomerCode: code, IsPrimary: true, CreatedAt: now, UpdatedAt: now},
		&models.ZaloCustomerCode{ID: pkg.NewUUID(), TenantID: tenant, ZaloCustomerID: customer.ID, CustomerCode: code, CreatedAt: now, UpdatedAt: now},
		&models.CRMGroupCustomer{GroupID: group.ID, ZaloCustomerID: customer.ID},
	}
	for _, resource := range []string{orderactions.ResourceOrderCreate, orderactions.ResourceOrderUpdate, orderactions.ResourceOrderCancel} {
		rows = append(rows, &models.ERPEndpoint{ID: pkg.NewUUID(), TenantID: tenant, GroupID: group.ID,
			Resource: resource, IsEnabled: true, ScopeType: "own", CreatedAt: now, UpdatedAt: now})
	}
	for _, row := range rows {
		if err := testDB.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	draft := &models.OrderAction{ID: pkg.NewUUID(), Kind: orderactions.KindCreate, TenantID: tenant,
		ChannelID: channel.ID, ZaloUserID: customer.ZaloUserID, ZaloGroupID: group.ZaloGroupID, CustomerCode: code}
	// A confirmation arriving now carries the sender's access as it is now.
	assert := func(want bool, label string) {
		t.Helper()
		arrival, _ := engine.ResolveZaloGroupAccess(t.Context(), channel, group.ZaloGroupID, customer.ZaloUserID)
		if got, err := currentOAGroupOrderDraftAllowed(context.Background(), channel, draft, arrival); err != nil || got != want {
			t.Fatalf("%s: allowed=%t err=%v, want %t", label, got, err, want)
		}
	}
	timeout := func(want bool) {
		t.Helper()
		_, allowed, err := currentOAGroupTimeoutAccess(context.Background(), SessionTimeoutPayload{ChannelID: channel.ID, ZaloGroupID: group.ZaloGroupID, ZaloUserID: customer.ZaloUserID})
		if err != nil || allowed != want {
			t.Fatalf("group timeout allowed=%t want=%t err=%v", allowed, want, err)
		}
	}
	timeout(true)
	original, err := engine.ResolveZaloGroupAccess(t.Context(), channel, group.ZaloGroupID, customer.ZaloUserID)
	if err != nil {
		t.Fatal(err)
	}
	grant, err := engine.ResolveCRMGroupERPPermissions(t.Context(), tenant, group.ID)
	if err != nil {
		t.Fatal(err)
	}
	engine.LimitZaloGroupResources(&grant)
	grant.ZaloGroupID, grant.ZaloUserID = group.ZaloGroupID, customer.ZaloUserID
	if allowed, err := currentOAGroupReplyAllowed(t.Context(), channel, original, &grant); err != nil || !allowed {
		t.Fatalf("current reply denied: %v", err)
	}
	for _, kind := range []string{orderactions.KindCreate, orderactions.KindUpdate, orderactions.KindCancel, orderactions.KindApprove, orderactions.KindUnapprove} {
		draft.Kind = kind
		assert(kind == orderactions.KindCreate || kind == orderactions.KindUpdate, "current customer group "+kind)
	}
	draft.Kind = orderactions.KindCreate

	if err := testDB.Model(&models.ERPEndpoint{}).Where("tenant_id = ? AND group_id = ? AND resource = ?", tenant, group.ID, orderactions.ResourceOrderCreate).
		Update("is_enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	assert(false, "write permission revoked")
	if allowed, err := currentOAGroupReplyAllowed(t.Context(), channel, original, &grant); err != nil || allowed {
		t.Fatalf("reply retained revoked ERP permissions: %v", err)
	}
	draft.Kind = orderactions.KindUpdate
	assert(true, "unrelated write permission remains")
	draft.Kind = orderactions.KindCreate
	if err := testDB.Model(&models.ERPEndpoint{}).Where("tenant_id = ? AND group_id = ? AND resource = ?", tenant, group.ID, orderactions.ResourceOrderCreate).
		Update("is_enabled", true).Error; err != nil {
		t.Fatal(err)
	}

	// The group's codes change after the confirmation arrived and before the
	// write: the confirmation's authority is gone even if the draft's code
	// is still among them.
	arrival, err := engine.ResolveZaloGroupAccess(t.Context(), channel, group.ZaloGroupID, customer.ZaloUserID)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := currentOAGroupOrderDraftAllowed(t.Context(), channel, draft, arrival); err != nil || !ok {
		t.Fatalf("confirmation arriving now: %v", err)
	}
	if _, err := db.SetGroupCustomerCodes(testDB, tenant, group.ID, []string{"OTHER", code}, "OTHER"); err != nil {
		t.Fatal(err)
	}
	if ok, err := currentOAGroupOrderDraftAllowed(t.Context(), channel, draft, arrival); err != nil || ok {
		t.Fatalf("a confirmation kept the authority it arrived with across a CRM edit (err=%v)", err)
	}
	if _, err := db.SetGroupCustomerCodes(testDB, tenant, group.ID, []string{code}, code); err != nil {
		t.Fatal(err)
	}

	// The same sender owns both shops. The original draft still belongs to just one.
	if err := testDB.Create(&models.ZaloCustomerCode{ID: pkg.NewUUID(), TenantID: tenant, ZaloCustomerID: customer.ID, CustomerCode: "OTHER", CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetGroupCustomerCodes(testDB, tenant, group.ID, []string{"OTHER"}, "OTHER"); err != nil {
		t.Fatal(err)
	}
	assert(false, "group code changed")
	if _, err := db.SetGroupCustomerCodes(testDB, tenant, group.ID, []string{code}, code); err != nil {
		t.Fatal(err)
	}

	if err := testDB.Model(&group).Update("bot_internal", true).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetGroupCustomerCodes(testDB, tenant, group.ID, nil, ""); err != nil {
		t.Fatal(err)
	}
	assert(false, "group changed to internal")
	timeout(false)
	if err := testDB.Model(&group).Update("bot_internal", false).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetGroupCustomerCodes(testDB, tenant, group.ID, []string{code}, code); err != nil {
		t.Fatal(err)
	}

	// Verification is not the group role: whoever is not staff writes as the
	// group's customer, so a rejected customer's draft stays deliverable.
	if err := testDB.Model(&customer).Update("status", "rejected").Error; err != nil {
		t.Fatal(err)
	}
	assert(true, "sender verification does not change the group role")
	timeout(true)
	if err := testDB.Model(&customer).Update("status", "approved").Error; err != nil {
		t.Fatal(err)
	}
	// A sender who became staff no longer writes as the customer.
	staff := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel.ID, ZaloUserID: customer.ZaloUserID, Status: "active"}
	if err := testDB.Create(&staff).Error; err != nil {
		t.Fatal(err)
	}
	assert(false, "sender became staff")
	timeout(false)
	if err := testDB.Delete(&staff).Error; err != nil {
		t.Fatal(err)
	}

	// The ERP switch cannot be read (a database error): the draft check and
	// the payment report say so, never "ERP off", which would decline the
	// draft or drop the report.
	const failSwitch = "test:fail-erp-switch-read"
	var switchDown atomic.Bool
	if err := testDB.Callback().Query().After("gorm:query").Register(failSwitch, func(q *gorm.DB) {
		if switchDown.Load() && q.Statement.Table == "app_settings" && strings.Contains(fmt.Sprint(q.Statement.Vars), "erp_integration_active") {
			_ = q.AddError(errors.New("injected ERP switch read failure"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = testDB.Callback().Query().Remove(failSwitch) })
	arrival, err = engine.ResolveZaloGroupAccess(t.Context(), channel, group.ZaloGroupID, customer.ZaloUserID)
	if err != nil {
		t.Fatal(err)
	}
	switchDown.Store(true)
	if ok, err := currentOAGroupOrderDraftAllowed(t.Context(), channel, draft, arrival); err == nil || ok {
		t.Fatalf("an unreadable ERP switch answered allowed=%t err=%v", ok, err)
	}
	report := ZaloWebhookPayload{EventName: "user_send_group_text", Timestamp: strconv.FormatInt(time.Now().UnixMilli(), 10), SignatureVerified: true}
	report.Sender.ID, report.Recipient.ID = customer.ZaloUserID, group.ZaloGroupID
	report.Message.MsgID, report.Message.Text = "payment-report", "đã thanh toán"
	chat := orderactions.PaymentReportChat{TenantID: tenant, ChannelID: channel.ID, WorkKey: "work", SenderID: customer.ZaloUserID,
		GroupID: group.ZaloGroupID, CRMGroupID: group.ID, CustomerCodes: []string{code}}
	if reply, handled := readOAOrderPaymentReport(t.Context(), chat, report, code, ""); !handled || reply != orderactions.PaymentCheckUnavailable {
		t.Fatalf("payment report with an unreadable ERP switch: reply=%q handled=%t", reply, handled)
	}
	switchDown.Store(false)
	assert(true, "ERP switch readable again")

	if err := testDB.Model(&channel).Update("auto_reply_enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	assert(false, "channel replies disabled")
	timeout(false)
	if err := testDB.Model(&channel).Update("auto_reply_enabled", true).Error; err != nil {
		t.Fatal(err)
	}
	setting := models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: "chatbot_active", ValuePlain: "false", CreatedAt: now, UpdatedAt: now}
	if err := testDB.Create(&setting).Error; err != nil {
		t.Fatal(err)
	}
	assert(false, "tenant chatbot disabled")
	timeout(false)
}

func TestZaloOAGroupLegacyProductVariantsRequireCurrentGrant(t *testing.T) {
	legacy := agents.Plan{Mode: agents.ModeLegacy}
	permissions := engine.GroupPermissionContext{Groups: []engine.GroupPermission{{
		GroupID: "group", Resources: []engine.ResourcePermission{{Resource: "products", IsEnabled: false}},
	}}}
	if allowed, current := zaloOAProductVariantAccess(legacy, true, false, &permissions); allowed || current != &permissions {
		t.Fatalf("group legacy access = %t, %p", allowed, current)
	}
	if allowed, current := zaloOAProductVariantAccess(legacy, false, false, &permissions); !allowed || current != nil {
		t.Fatalf("direct legacy access = %t, %p", allowed, current)
	}
	permissions.Groups[0].Resources[0].IsEnabled = true
	if allowed, current := zaloOAProductVariantAccess(legacy, true, true, &permissions); !allowed || current != &permissions {
		t.Fatalf("enabled group legacy access = %t, %p", allowed, current)
	}
}
