package cloudifyorders

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestRenderCarrierPickupNotice(t *testing.T) {
	data, _ := json.Marshal([]persistedDeliveryLine{{DeliveryLine: DeliveryLine{
		OrderCode: "DHWS060343", Customer: "KH1", Carrier: "Viettel Post", Status: carrierPickupStatus,
		TrackingCode: "VTP99", TrackingURL: "https://track.example/VTP99",
	}}})
	event := models.CloudifyOrderEvent{Kind: KindDeliveryCarrier, OrderCode: "DHWS060343", Status: carrierPickupStatus, DeliveryData: string(data)}
	settings := ParseSettings(map[string]string{})
	want := "GIAO HÀNG DHWS060343\nĐơn hàng DHWS060343 của anh/chị đang trên đường vận chuyển.\nAnh/chị theo dõi Mã vận đơn: VTP99 của ĐVVC: Viettel Post để nắm thông tin ngày nhận hàng."
	if got := Render(settings.Templates[KindDeliveryCarrier], event); got != want {
		t.Fatalf("default TB3.2 = %q", got)
	}
	if got := Render("{link_theo_doi} · {trang_thai_giao} · {so_bang_ke}", event); got != "https://track.example/VTP99 · Đang giao ·" {
		t.Fatalf("placeholders = %q", got)
	}
	// A group with an owner gets the same text: TB3.2 carries no money.
	if got, err := RenderForPricelessGroup(context.Background(), settings, event, time.Now()); err != nil || got != want {
		t.Fatalf("priceless TB3.2 = %q, %v", got, err)
	}
	if !IsDeliveryKind(KindDeliveryCarrier) || !ParseSettings(map[string]string{KeyDeliveryNotifyKinds: "delivery_carrier"}).Delivery.NotifyKinds[KindDeliveryCarrier] {
		t.Fatal("TB3.2 is not a delivery notice kind")
	}
	if heading := personalDeliveryDraftHeading(event, "KH1", ""); heading != "[Internbot] BẢN NHÁP BÁO GIAO QUA ĐƠN VỊ VẬN CHUYỂN · KH KH1" {
		t.Fatalf("Internbot heading = %q", heading)
	}
}

func TestDropshipPaymentPurpose(t *testing.T) {
	receipt := PaymentProfile{ID: "receipt", Name: "Tiền hàng", Description: "Thu tiền đơn hàng", PaymentAccount: PaymentAccount{BankBIN: "970436", AccountNo: "0011", AccountName: "CONG TY BBI"}}
	fees := PaymentProfile{ID: "fees", Name: "Phí dropship", Description: "Thu phí giao hàng chi hộ", PaymentAccount: PaymentAccount{BankBIN: "970436", AccountNo: "0022", AccountName: "CONG TY BBI"}}
	config, err := NewPaymentProfileConfig([]PaymentProfile{receipt, fees}, "receipt", " fees ")
	if err != nil || config.DropshipAccount().AccountNo != "0022" || config.ReceiptAccount().AccountNo != "0011" {
		t.Fatalf("dropship purpose = %+v, %v", config, err)
	}
	config.DropshipProfileID = ""
	if config.DropshipAccount().AccountNo != "0011" {
		t.Fatal("no dropship profile must fall back to the receipt account")
	}
	if _, err := NewPaymentProfileConfig([]PaymentProfile{receipt}, "receipt", "missing"); err == nil {
		t.Fatal("accepted a dropship profile outside the list")
	}
}
