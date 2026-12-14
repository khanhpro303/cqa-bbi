package handlers

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestCloudifyDeliveryCompletionSettingsMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.AppSetting{}, &models.CloudifyOrderWatch{}, &models.CloudifyOrderEvent{}, &models.ActivityLog{}); err != nil {
		t.Fatal(err)
	}
	const tenant = "cloudify-delivery-completed"
	enabled := true
	template := "Đơn {ma_don} đã giao theo bảng kê {so_bang_ke}."
	w, result := agentsTestRequest(t, SaveCloudifyOrderWatch, http.MethodPut, "", tenant, "owner", cloudifyOrderSettingsBody{
		DeliveryNotifyEnabled: &enabled,
		DeliveryNotifyKinds:   []string{cloudifyorders.KindDeliveryCompleted},
		TplDeliveryCompleted:  &template,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("save completion settings: %d %s", w.Code, w.Body.String())
	}
	settings := result["settings"].(map[string]any)
	kinds := settings["delivery_notify_kinds"].([]any)
	if len(kinds) != 1 || kinds[0] != cloudifyorders.KindDeliveryCompleted || settings["template_delivery_completed"] != template {
		t.Fatalf("completion settings response = %v", settings)
	}
	loaded, err := cloudifyorders.LoadSettings(database, tenant)
	if err != nil || !loaded.Notifies(cloudifyorders.KindDeliveryCompleted) || loaded.Notifies(cloudifyorders.KindDeliveryStarted) ||
		loaded.Templates[cloudifyorders.KindDeliveryCompleted] != template {
		t.Fatalf("persisted completion settings = %+v, err = %v", loaded, err)
	}
}

func TestCloudifyOrderMilestoneSettingsMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.AppSetting{}, &models.CloudifyOrderWatch{}, &models.CloudifyOrderEvent{}, &models.ActivityLog{}); err != nil {
		t.Fatal(err)
	}
	const tenant = "cloudify-order-milestones"
	approved := "Đơn {ma_don} đang được soạn"
	packed := "Đơn {ma_don} đã đóng gói theo {phieu_xuat}"
	w, result := agentsTestRequest(t, SaveCloudifyOrderWatch, http.MethodPut, "", tenant, "owner", cloudifyOrderSettingsBody{
		NotifyKinds:      []string{cloudifyorders.KindOrderApproved, cloudifyorders.KindOrderPacked},
		TplOrderApproved: &approved,
		TplOrderPacked:   &packed,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("save milestone settings: %d %s", w.Code, w.Body.String())
	}
	settings := result["settings"].(map[string]any)
	kinds := settings["notify_kinds"].([]any)
	if len(kinds) != 2 || kinds[0] != cloudifyorders.KindOrderApproved || kinds[1] != cloudifyorders.KindOrderPacked ||
		settings["template_order_approved"] != approved || settings["template_order_packed"] != packed {
		t.Fatalf("milestone settings response = %v", settings)
	}
	loaded, err := cloudifyorders.LoadSettings(database, tenant)
	if err != nil || !loaded.NotifyKinds[cloudifyorders.KindOrderApproved] || !loaded.NotifyKinds[cloudifyorders.KindOrderPacked] ||
		loaded.Templates[cloudifyorders.KindOrderApproved] != approved || loaded.Templates[cloudifyorders.KindOrderPacked] != packed {
		t.Fatalf("persisted milestone settings = %+v, err = %v", loaded, err)
	}
}

func TestCloudifyOrderTemplateDateVariablesMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.AppSetting{}, &models.CloudifyOrderWatch{}, &models.CloudifyOrderEvent{}, &models.ActivityLog{}); err != nil {
		t.Fatal(err)
	}
	const tenant = "cloudify-template-dates"
	legacy := "Đơn {ma_don} [today+2]"
	if err := upsertPlainSetting(tenant, cloudifyorders.KeyTplCreated, legacy); err != nil {
		t.Fatal(err)
	}
	approval := "Đơn {ma_don} [today+0] [today+2]"
	w, result := agentsTestRequest(t, SaveCloudifyOrderWatch, http.MethodPut, "", tenant, "owner", cloudifyOrderSettingsBody{
		TplCreated: &legacy, TplOrderApproved: &approval,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("save existing templates: %d %s", w.Code, w.Body.String())
	}
	settings := result["settings"].(map[string]any)
	if settings["template_created"] != legacy || settings["template_order_approved"] != "Đơn {ma_don} {ngay_gui} {ngay_giao_du_kien}" {
		t.Fatalf("saved date variables: %+v", settings)
	}
	changed := "Đơn mới {ma_don} [today+3]"
	w, _ = agentsTestRequest(t, SaveCloudifyOrderWatch, http.MethodPut, "", tenant, "owner", cloudifyOrderSettingsBody{TplCreated: &changed})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("save new date arithmetic: %d %s", w.Code, w.Body.String())
	}
	changed = "Đơn mới {ma_don} {ngay_gui}"
	w, _ = agentsTestRequest(t, SaveCloudifyOrderWatch, http.MethodPut, "", tenant, "owner", cloudifyOrderSettingsBody{TplCreated: &changed})
	if w.Code != http.StatusOK {
		t.Fatalf("save simple date variable: %d %s", w.Code, w.Body.String())
	}
}

func TestApplyCloudifyPaymentSettings(t *testing.T) {
	bin, number, name := "970415", " 0012345678 ", " Công ty mẫu "
	blank := ""
	tests := []struct {
		name string
		body cloudifyOrderSettingsBody
		want map[string]string
		fail bool
	}{
		{name: "omitted"},
		{name: "partial", body: cloudifyOrderSettingsBody{PaymentAccountNo: &number}, fail: true},
		{
			name: "configured",
			body: cloudifyOrderSettingsBody{PaymentBankBIN: &bin, PaymentAccountNo: &number, PaymentAccountName: &name},
			want: map[string]string{
				cloudifyorders.KeyPaymentBankBIN: bin, cloudifyorders.KeyPaymentAccountNo: "0012345678",
				cloudifyorders.KeyPaymentAccountName: "Công ty mẫu",
			},
		},
		{
			name: "clear all",
			body: cloudifyOrderSettingsBody{PaymentBankBIN: &blank, PaymentAccountNo: &blank, PaymentAccountName: &blank},
			want: map[string]string{
				cloudifyorders.KeyPaymentBankBIN: "", cloudifyorders.KeyPaymentAccountNo: "", cloudifyorders.KeyPaymentAccountName: "",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := map[string]string{}
			err := applyCloudifyPaymentSettings(tt.body, got)
			if (err != nil) != tt.fail || len(got) != len(tt.want) {
				t.Fatalf("settings = %v, error = %v", got, err)
			}
			for key, want := range tt.want {
				if value, ok := got[key]; !ok || value != want {
					t.Errorf("%s = %q, want %q", key, value, want)
				}
			}
		})
	}
}

func TestCloudifyOrderCodeFromBody(t *testing.T) {
	cases := map[string]string{
		``:                                    "",
		`not json`:                            "",
		`{"_id": 16, "_model": "sale.order"}`: "",
		`{"_id": 16, "name": "ĐH000016"}`:     "ĐH000016",
		`{"MA_HOA_DON": " ĐH000017 "}`:        "ĐH000017",
		`{"record": {"SO_DON_HANG": "ĐH9"}}`:  "ĐH9",
		`{"data": {"order_code": "ĐH10"}}`:    "ĐH10",
	}
	for body, want := range cases {
		if got := cloudifyOrderCodeFromBody([]byte(body)); got != want {
			t.Errorf("cloudifyOrderCodeFromBody(%q) = %q, want %q", body, got, want)
		}
	}
}

func TestHashWebhookSecretIsStable(t *testing.T) {
	if hashWebhookSecret("abc") != hashWebhookSecret("abc") || hashWebhookSecret("abc") == hashWebhookSecret("abd") {
		t.Fatal("hash must be deterministic and distinct")
	}
	if len(hashWebhookSecret("abc")) != 64 {
		t.Fatal("expected hex sha256")
	}
}

func TestApplyCloudifyDeliverySettings(t *testing.T) {
	on, off := true, false
	endpoint := " /giao_hang_bang_ke/search/ "
	values := map[string]string{}
	err := applyCloudifyDeliverySettings(cloudifyOrderSettingsBody{
		DeliveryWatchEnabled: &on, DeliveryNotifyEnabled: &off,
		DeliveryNotifyKinds: []string{"delivery_started", "delivery_started"}, DeliveryEndpoint: &endpoint,
	}, values)
	if err != nil || values[cloudifyorders.KeyDeliveryWatchEnabled] != "true" || values[cloudifyorders.KeyDeliveryNotifyEnabled] != "false" ||
		values[cloudifyorders.KeyDeliveryNotifyKinds] != "delivery_started" || values[cloudifyorders.KeyDeliveryEndpoint] != "giao_hang_bang_ke/search" {
		t.Fatalf("values = %v, err = %v", values, err)
	}
	values = map[string]string{}
	if err := applyCloudifyDeliverySettings(cloudifyOrderSettingsBody{DeliveryNotifyKinds: []string{}}, values); err != nil ||
		values[cloudifyorders.KeyDeliveryNotifyKinds] != "none" {
		t.Fatalf("no kinds = %v, %v", values, err)
	}
	for _, body := range []cloudifyOrderSettingsBody{
		{DeliveryNotifyKinds: []string{"created"}},
		{DeliveryEndpoint: deliveryEndpointText("https://evil.test/x")},
		{DeliveryEndpoint: deliveryEndpointText("../web/session")},
		{DeliveryEndpoint: deliveryEndpointText("a b")},
	} {
		if err := applyCloudifyDeliverySettings(body, map[string]string{}); err == nil {
			t.Errorf("accepted %+v", body)
		}
	}
	values = map[string]string{}
	empty := ""
	if err := applyCloudifyDeliverySettings(cloudifyOrderSettingsBody{DeliveryEndpoint: &empty}, values); err != nil ||
		values[cloudifyorders.KeyDeliveryEndpoint] != "" {
		t.Fatalf("clearing the endpoint = %v, %v", values, err)
	}
}

func deliveryEndpointText(s string) *string { return &s }

func TestCloudifyWatchHistoryIncludesCompleteDeliveryOrderCodes(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.AppSetting{}, &models.CloudifyOrderWatch{}, &models.CloudifyOrderEvent{}); err != nil {
		t.Fatal(err)
	}
	const tenant = "cloudify-history-codes"
	const savedCodes = "DH0566033, DH0566062, DH0566067, DH0566070, DH0566071, DH0566072"
	want := append(strings.Split(savedCodes, ", "), "DH0566088", "PXK008")
	var lines []cloudifyorders.DeliveryLine
	for _, code := range want[:len(want)-1] {
		lines = append(lines, cloudifyorders.DeliveryLine{OrderCode: code, Address: "fixture-private-address"})
	}
	lines = append(lines, lines[0], cloudifyorders.DeliveryLine{SlipCode: "PXK008"})
	data, err := json.Marshal(lines)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	events := []models.CloudifyOrderEvent{
		{ID: "history-full", TenantID: tenant, DedupKey: "full", Kind: cloudifyorders.KindDeliveryCompleted,
			OrderCode: savedCodes, DeliveryData: string(data), CreatedAt: now},
		{ID: "history-legacy", TenantID: tenant, DedupKey: "legacy", Kind: cloudifyorders.KindDeliveryCompleted,
			OrderCode: savedCodes, CreatedAt: now.Add(-time.Minute)},
	}
	if err := database.Create(&events).Error; err != nil {
		t.Fatal(err)
	}
	w, result := agentsTestRequest(t, GetCloudifyOrderWatch, http.MethodGet, "", tenant, "owner", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET history: %d %s", w.Code, w.Body.String())
	}
	var response struct {
		Events []struct {
			OrderCode  string
			OrderCodes []string
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Events) != 2 || !reflect.DeepEqual(response.Events[0].OrderCodes, want) || response.Events[1].OrderCodes != nil ||
		response.Events[1].OrderCode != savedCodes || strings.Contains(w.Body.String(), "fixture-private-address") {
		t.Fatalf("history should expose full order aliases and keep private delivery lines out: %v", result["events"])
	}
}
