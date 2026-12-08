package handlers

import (
	"testing"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
)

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
