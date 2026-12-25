package orderactions

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestNotifyOrderDebtHoldUsesStaffDestinationWithoutAmount(t *testing.T) {
	raw := `{"mode":"staff_only","blocked":true,"overdue_amount":150000000}`
	action := models.OrderAction{ID: "draft-1", TenantID: "tenant-1", OrderCode: "DH001", DebtHold: &raw}
	var receivedGroup, receivedBody string
	oldResolve, oldSender, oldSent, oldRecord := resolveDebtHoldAlertDestination, sendDebtHoldNotice, debtHoldAlertAlreadySent, recordDebtHoldAlert
	t.Cleanup(func() {
		resolveDebtHoldAlertDestination, sendDebtHoldNotice = oldResolve, oldSender
		debtHoldAlertAlreadySent, recordDebtHoldAlert = oldSent, oldRecord
	})
	resolveDebtHoldAlertDestination = func(context.Context, models.OrderAction) (debtHoldAlertDestination, error) {
		return debtHoldAlertDestination{recipientID: "staff-crm", zaloGroupID: "staff-zalo"}, nil
	}
	sendDebtHoldNotice = func(_ context.Context, _ models.Channel, group, key, body string) error {
		receivedGroup, receivedBody = group, body
		if key != orderDebtHoldAlertSource+":"+action.ID {
			t.Fatal("missing delivery key")
		}
		return nil
	}
	debtHoldAlertAlreadySent = func(context.Context, models.OrderAction, string) (bool, error) { return false, nil }
	var status string
	recordDebtHoldAlert = func(_ context.Context, _ models.OrderAction, _ debtHoldAlertDestination, _, _, _ string, got string, _ string) {
		status = got
	}

	notifyOrderDebtHold(t.Context(), action)
	if receivedGroup != "staff-zalo" || status != "sent" || receivedBody == "" {
		t.Fatalf("unexpected staff alert: group=%q status=%q body=%q", receivedGroup, status, receivedBody)
	}
	if strings.Contains(receivedBody, "150.000.000") || strings.Contains(receivedBody, "150000000") {
		t.Fatalf("staff group without a debt permission context received amount: %q", receivedBody)
	}
}

func TestNotifyOrderDebtHoldSkipsDuplicateAndUnavailableDestination(t *testing.T) {
	raw := `{"mode":"on","blocked":true}`
	action := models.OrderAction{ID: "draft-2", TenantID: "tenant-1", DebtHold: &raw}
	oldResolve, oldSender, oldSent, oldRecord := resolveDebtHoldAlertDestination, sendDebtHoldNotice, debtHoldAlertAlreadySent, recordDebtHoldAlert
	t.Cleanup(func() {
		resolveDebtHoldAlertDestination, sendDebtHoldNotice = oldResolve, oldSender
		debtHoldAlertAlreadySent, recordDebtHoldAlert = oldSent, oldRecord
	})
	resolveCalls, sendCalls, records := 0, 0, 0
	resolveDebtHoldAlertDestination = func(context.Context, models.OrderAction) (debtHoldAlertDestination, error) {
		resolveCalls++
		return debtHoldAlertDestination{}, errors.New("unsafe destination")
	}
	sendDebtHoldNotice = func(context.Context, models.Channel, string, string, string) error { sendCalls++; return nil }
	recordDebtHoldAlert = func(context.Context, models.OrderAction, debtHoldAlertDestination, string, string, string, string, string) {
		records++
	}
	debtHoldAlertAlreadySent = func(context.Context, models.OrderAction, string) (bool, error) { return true, nil }
	notifyOrderDebtHold(t.Context(), action)
	if resolveCalls != 0 || sendCalls != 0 || records != 0 {
		t.Fatalf("duplicate alert performed work: resolve=%d send=%d record=%d", resolveCalls, sendCalls, records)
	}

	debtHoldAlertAlreadySent = func(context.Context, models.OrderAction, string) (bool, error) { return false, nil }
	notifyOrderDebtHold(t.Context(), action)
	if resolveCalls != 1 || sendCalls != 0 || records != 0 {
		t.Fatalf("unsafe destination reached sender: resolve=%d send=%d record=%d", resolveCalls, sendCalls, records)
	}
}

func TestDebtHoldAlertGroupIsNeverTheCustomerChat(t *testing.T) {
	action := models.OrderAction{ZaloGroupID: " customer-group "}
	if debtHoldAlertGroupIsSafe(action, models.CRMGroup{ZaloGroupID: "customer-group"}) {
		t.Fatal("customer group accepted as a staff-alert destination")
	}
	if debtHoldAlertGroupIsSafe(action, models.CRMGroup{}) {
		t.Fatal("group without a Zalo destination accepted")
	}
	if !debtHoldAlertGroupIsSafe(action, models.CRMGroup{ZaloGroupID: "staff-group"}) {
		t.Fatal("separate staff group rejected")
	}
}

func TestResolveDebtHoldAlertDestinationRequiresInternalGroup(t *testing.T) {
	testDatabase(t)
	if err := db.DB.AutoMigrate(
		&models.Channel{}, &models.CRMGroup{}, &models.CRMGroupCustomerCode{},
		&models.CRMGroupCustomer{}, &models.NotificationLog{}, &models.CRMGroupOwner{}, &models.Conversation{},
	); err != nil {
		t.Fatal(err)
	}
	tenant, now := pkg.NewUUID(), time.Now()
	if err := db.DB.Create(&models.Tenant{ID: tenant, Name: "Fixture", Slug: tenant, Settings: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	oa := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "zalo_oa", Name: "OA", ExternalID: pkg.NewUUID(), IsActive: true, CredentialsEncrypted: []byte("x"), Metadata: `{}`, CreatedAt: now, UpdatedAt: now}
	source := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "personal_zalo_import", Name: "Personal", ExternalID: pkg.NewUUID(), IsActive: true, CredentialsEncrypted: []byte("x"), Metadata: `{}`, CreatedAt: now, UpdatedAt: now}
	if err := db.DB.Create(&oa).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Create(&source).Error; err != nil {
		t.Fatal(err)
	}
	group := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, Name: "Staff", ZaloGroupID: "staff-zalo", ChannelID: oa.ID, CreatedAt: now, UpdatedAt: now}
	if err := db.DB.Create(&group).Error; err != nil {
		t.Fatal(err)
	}
	action := models.OrderAction{TenantID: tenant, ChannelID: source.ID, ZaloGroupID: "customer-zalo"}
	selectGroup := func(id string) {
		source.Metadata = fmt.Sprintf(`{"handover_alert_group_id":%q}`, id)
		if err := db.DB.Model(&source).Update("metadata", source.Metadata).Error; err != nil {
			t.Fatal(err)
		}
	}
	selectGroup(group.ID)
	if destination, err := resolveDebtHoldAlertDestination(t.Context(), action); err != nil || destination.recipientID != group.ID {
		t.Fatalf("internal group rejected: destination=%+v err=%v", destination, err)
	}
	// An order made in the app's own chat has no channel: the company's first
	// channel with a staff group tells its staff.
	fromApp := models.OrderAction{TenantID: tenant, ChannelID: AppChannelID}
	if destination, err := resolveDebtHoldAlertDestination(t.Context(), fromApp); err != nil || destination.recipientID != group.ID {
		t.Fatalf("order from the app: destination=%+v err=%v", destination, err)
	}

	direct := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, Name: "Customer direct", ZaloGroupID: "customer-direct", ChannelID: oa.ID, CustomerCode: "S001", CreatedAt: now, UpdatedAt: now}
	linkedCode := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, Name: "Customer code link", ZaloGroupID: "customer-code", ChannelID: oa.ID, CreatedAt: now, UpdatedAt: now}
	linkedCustomer := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, Name: "Customer member link", ZaloGroupID: "customer-member", ChannelID: oa.ID, CreatedAt: now, UpdatedAt: now}
	for _, candidate := range []*models.CRMGroup{&direct, &linkedCode, &linkedCustomer} {
		if err := db.DB.Create(candidate).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.DB.Create(&models.CRMGroupCustomerCode{ID: pkg.NewUUID(), TenantID: tenant, GroupID: linkedCode.ID, CustomerCode: "S002", CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Create(&models.CRMGroupCustomer{GroupID: linkedCustomer.ID, ZaloCustomerID: pkg.NewUUID()}).Error; err != nil {
		t.Fatal(err)
	}
	for _, candidate := range []models.CRMGroup{direct, linkedCode, linkedCustomer} {
		selectGroup(candidate.ID)
		if destination, err := resolveDebtHoldAlertDestination(t.Context(), action); err == nil {
			t.Fatalf("customer group %q accepted: %+v", candidate.Name, destination)
		}
		if destination, err := resolveDebtHoldAlertDestination(t.Context(), fromApp); err == nil {
			t.Fatalf("customer group %q accepted for the app: %+v", candidate.Name, destination)
		}
	}
}
