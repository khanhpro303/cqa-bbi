package cloudifyorders

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

func TestDeliveryGeographyDefaultsAndValidation(t *testing.T) {
	defaults := DefaultDeliveryGeography()
	if _, err := defaults.Normalize(); err != nil {
		t.Fatal(err)
	}
	for code, want := range map[string]int{"01": 7, "46": 7, "48": 5, "66": 5, "56": 3, "96": 3, "79": 0, "": 0} {
		if got := defaults.extraDays(code); got != want {
			t.Errorf("province %q: got %d days, want %d", code, got, want)
		}
	}

	invalid := DefaultDeliveryGeography()
	invalid.Zones[1].ProvinceCodes = append(invalid.Zones[1].ProvinceCodes, "01")
	if _, err := invalid.Normalize(); err == nil {
		t.Fatal("accepted a province shared by two zones")
	}
	invalid = DefaultDeliveryGeography()
	invalid.Zones[3].ExtraDays = 2
	if _, err := invalid.Normalize(); err == nil {
		t.Fatal("accepted a nonzero Ho Chi Minh City offset")
	}
}

func TestDeliveryGeographyUnknownProvinceUsesLongestAllowance(t *testing.T) {
	g := DefaultDeliveryGeography()
	for _, tc := range []struct {
		event models.CloudifyOrderEvent
		want  int
	}{
		{models.CloudifyOrderEvent{DeliveryProvinceCode: "48", DeliveryProvinceSource: DeliveryProvinceFromOrder}, 5},
		{models.CloudifyOrderEvent{DeliveryProvinceCode: "79", DeliveryProvinceSource: DeliveryProvinceFromCustomer}, 0},
		{models.CloudifyOrderEvent{DeliveryProvinceSource: DeliveryProvinceUnknown}, 7},
		// Events from before the province source existed keep their old result.
		{models.CloudifyOrderEvent{}, 0},
	} {
		if got := g.eventExtraDays(tc.event); got != tc.want {
			t.Errorf("%+v: got %d days, want %d", tc.event, got, tc.want)
		}
	}
}

func TestOrderDeliveryTextCombinesProvinceFieldAndAddress(t *testing.T) {
	row := map[string]any{"TINH_THANH_GIAO_HANG": []any{5, "Hà Nội"}, "DIA_CHI_GIAO_HANG": " Đường A,  Cà Mau "}
	if got := orderDeliveryText(row); got != "Tỉnh/thành giao hàng: Hà Nội. Địa chỉ giao hàng: Đường A,  Cà Mau" {
		t.Fatalf("text = %q", got)
	}
	if deliveryTextHash("Địa chỉ  A") != deliveryTextHash("địa chỉ a") {
		t.Fatal("hash must ignore case and spacing")
	}
	if got := orderDeliveryText(map[string]any{"DIA_CHI_GIAO_HANG": false}); got != "" {
		t.Fatalf("empty ERP value gave %q", got)
	}
	code, source := resolveDeliveryProvince(nil, models.CloudifyOrderEvent{}, row, map[string]string{deliveryTextHash(orderDeliveryText(row)): "01"})
	if code != "01" || source != DeliveryProvinceFromOrder {
		t.Fatalf("got %q from %q", code, source)
	}
	if code, source := resolveDeliveryProvince(nil, models.CloudifyOrderEvent{}, row, nil); code != "" || source != DeliveryProvinceUnknown {
		t.Fatalf("got %q from %q without an AI decision", code, source)
	}
}

// fakeAddressLocator stands in for the AI: a text containing a province
// name gets its code, "Không Rõ" gets "no province", "Treo" no answer.
type fakeAddressLocator struct{ calls *[]string }

func (f fakeAddressLocator) Resolve(_ context.Context, addresses []string) ([]engine.AddressProvince, error) {
	out := make([]engine.AddressProvince, len(addresses))
	for i, address := range addresses {
		*f.calls = append(*f.calls, address)
		switch {
		case strings.Contains(address, "Treo"):
		case strings.Contains(address, "Không Rõ"):
			out[i] = engine.AddressProvince{Decided: true}
		case strings.Contains(address, "Cà Mau"):
			out[i] = engine.AddressProvince{Decided: true, Code: "96"}
		case strings.Contains(address, "Huế"):
			out[i] = engine.AddressProvince{Decided: true, Code: "46"}
		}
	}
	return out, nil
}

func TestDeliveryGeographyOffsetsApprovalNoticeAfterWorkCalendar(t *testing.T) {
	// Friday approval uses Saturday as the base. The regional offset counts
	// calendar days, even with a Sunday and a scheduled holiday in between.
	approved := time.Date(2026, 12, 11, 10, 0, 0, 0, vietnamTime)
	settings := ParseSettings(map[string]string{
		KeyWorkCalendar: `{"dt":"15:00","ws":"08:00","we":"16:00","lt_bbi":8,"holiday_dates":["2026-12-14"]}`,
	})
	for _, tc := range []struct{ code, want string }{
		{"79", "12/12/2026"}, {"", "12/12/2026"}, {"01", "19/12/2026"},
		{"48", "17/12/2026"}, {"56", "15/12/2026"},
	} {
		event := models.CloudifyOrderEvent{Kind: KindOrderApproved, ApprovalConfirmedAt: &approved, DeliveryProvinceCode: tc.code}
		got, err := settings.renderNotice(context.Background(), event, approved)
		if err != nil || !strings.Contains(got, tc.want) {
			t.Errorf("code %q notice = %q (%v), want %s", tc.code, got, err, tc.want)
		}
	}

	config := DefaultDeliveryGeography()
	config.Zones[0].ProvinceCodes = config.Zones[0].ProvinceCodes[1:]
	config.Zones[2].ProvinceCodes = append(config.Zones[2].ProvinceCodes, "01")
	config.Zones[2].ExtraDays = 2
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	configured := ParseSettings(map[string]string{KeyDeliveryGeography: string(raw)})
	if got := configured.DeliveryGeography.extraDays("01"); got != 2 {
		t.Errorf("overridden offset = %d, want 2", got)
	}
}

func TestDeliveryGeographyCapturedAtApprovalMySQL(t *testing.T) {
	database := testDatabase(t)
	if err := database.AutoMigrate(&models.CachedCustomer{}); err != nil {
		t.Fatal(err)
	}
	var calls []string
	previous := NewAddressLocator
	NewAddressLocator = func(string) (AddressLocator, string, error) { return fakeAddressLocator{&calls}, "v1", nil }
	t.Cleanup(func() { NewAddressLocator = previous })

	haNoi, daNang, vinhLong, unknown := "Hà Nội", "Đà Nẵng", "Vĩnh Long", ""
	cached := []models.CachedCustomer{
		{ID: "local", TenantID: "dealer", ERP_ID: 395, MA: "KH125", DIA_CHI: "Ba Đình, Hà Nội", Province: &haNoi, ProvinceCode: "01"},
		// Cached before province codes existed: the name is enough.
		{ID: "enriched", TenantID: "dealer", ERP_ID: 396, MA: "KH126", DIA_CHI: "Số 17 Quốc lộ 1A", Province: &daNang},
		{ID: "other", TenantID: "other", ERP_ID: 395, MA: "KH125", DIA_CHI: "Đà Nẵng", Province: &daNang, ProvinceCode: "48"},
		{ID: "coded", TenantID: "dealer", ERP_ID: 397, MA: "KH127", DIA_CHI: "Ấp 3, xã Long Hòa", Province: &vinhLong, ProvinceCode: "86"},
		{ID: "unknown", TenantID: "dealer", ERP_ID: 398, MA: "KH128", DIA_CHI: "Đường A", Province: &unknown},
		// A customer with stores in two provinces.
		{ID: "two-a", TenantID: "dealer", ERP_ID: 399, MA: "KH129", DIA_CHI: "Cửa hàng 1", Province: &haNoi, ProvinceCode: "01", UpdatedAt: time.Now()},
		{ID: "two-b", TenantID: "dealer", ERP_ID: 399, MA: "KH129-2", DIA_CHI: "Cửa hàng 2", Province: &daNang, ProvinceCode: "48", UpdatedAt: time.Now().Add(-time.Hour)},
	}
	if err := database.Create(&cached).Error; err != nil {
		t.Fatal(err)
	}
	approved := time.Date(2026, 12, 11, 10, 0, 0, 0, vietnamTime)
	options := DiffOptions{CreatedCutoff: approved.AddDate(0, -1, 0)}
	for _, tc := range []struct {
		id, erpID             int
		address, code, source string
		newCalls              int
	}{
		{51, 395, "Đường A, Cà Mau", "96", DeliveryProvinceFromOrder, 1},
		{52, 395, "", "01", DeliveryProvinceFromCustomer, 0},
		// AI found no province in the order: fall back to the customer.
		{53, 395, "Đường A, phường Không Rõ", "01", DeliveryProvinceFromCustomer, 1},
		{54, 396, "", "48", DeliveryProvinceFromCustomer, 0},
		{55, 397, "", "86", DeliveryProvinceFromCustomer, 0},
		{56, 398, "", "", DeliveryProvinceUnknown, 0},
		// Same text as order 51: answered from the cache, no AI call.
		{57, 398, "đường a,  cà mau", "96", DeliveryProvinceFromOrder, 0},
		// AI gave no answer: customer's province, unknown here.
		{58, 398, "Xóm Treo", "", DeliveryProvinceUnknown, 1},
		// Two stores: newest cache row until an order names one of them.
		{59, 399, "", "01", DeliveryProvinceFromCustomer, 0},
		{60, 399, "Nhà sách, TP Huế", "46", DeliveryProvinceFromOrder, 1},
		{61, 399, "", "01", DeliveryProvinceFromCustomer, 0},
	} {
		if tc.id == 61 {
			// The customer's latest order shipped to their Đà Nẵng store.
			if err := database.Model(&models.CloudifyOrderEvent{}).Where("order_id = ?", 60).
				Update("delivery_province_code", "48").Error; err != nil {
				t.Fatal(err)
			}
			tc.code = "48"
		}
		before := len(calls)
		row := sampleRow(tc.id, "DH"+itoa(tc.id), "1")
		row["MA_KHACH_HANG"] = []any{tc.erpID, "Mã KH"}
		row["TRANG_THAI_DUYET"] = approvalApproved
		row["DIA_CHI_GIAO_HANG"] = tc.address
		if _, err := Ingest(t.Context(), database, "dealer", []map[string]any{row}, SourcePoll, options, approved); err != nil {
			t.Fatal(err)
		}
		var event models.CloudifyOrderEvent
		if err := database.Where("tenant_id = ? AND order_id = ? AND kind = ?", "dealer", tc.id, KindOrderApproved).First(&event).Error; err != nil {
			t.Fatal(err)
		}
		if event.DeliveryProvinceCode != tc.code || event.DeliveryProvinceSource != tc.source || len(calls)-before != tc.newCalls {
			t.Errorf("order %d: province %q from %q after %d AI reads, want %q from %q after %d",
				tc.id, event.DeliveryProvinceCode, event.DeliveryProvinceSource, len(calls)-before, tc.code, tc.source, tc.newCalls)
		}
	}
	var stored []models.DeliveryAddressProvince
	database.Where("tenant_id = ?", "dealer").Find(&stored)
	if len(stored) != 3 {
		t.Fatalf("want 3 cached shipping texts (Cà Mau, Không Rõ, Huế), got %+v", stored)
	}
	for _, row := range stored {
		if strings.Contains(row.AddressHash, " ") || len(row.AddressHash) != 64 {
			t.Fatalf("only a hash of the address may be stored: %+v", row)
		}
	}
	// Re-polling an approved order asks nothing again.
	before := len(calls)
	row := sampleRow(51, "DH51", "1")
	row["MA_KHACH_HANG"] = []any{395, "Mã KH"}
	row["TRANG_THAI_DUYET"] = approvalApproved
	row["DIA_CHI_GIAO_HANG"] = "Xóm Treo 2"
	if _, err := Ingest(t.Context(), database, "dealer", []map[string]any{row}, SourcePoll, options, approved); err != nil {
		t.Fatal(err)
	}
	if len(calls) != before {
		t.Fatalf("an already approved order was sent to AI: %v", calls[before:])
	}
}

func TestDeliveryGeographyHistoryUsesExactERPLabelMySQL(t *testing.T) {
	database := testDatabase(t)
	if err := database.AutoMigrate(&models.CachedCustomer{}); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 11, 10, 0, 0, 0, vietnamTime)
	haNoi, daNang := "Hà Nội", "Đà Nẵng"
	customers := []models.CachedCustomer{
		{ID: "hanoi", TenantID: "dealer", MA: "S123", Province: &haNoi, ProvinceCode: "01", UpdatedAt: now},
		{ID: "danang", TenantID: "dealer", MA: "S123", Province: &daNang, ProvinceCode: "48", UpdatedAt: now.Add(-time.Hour)},
	}
	if err := database.Create(&customers).Error; err != nil {
		t.Fatal(err)
	}

	history := []models.CloudifyOrderEvent{
		{ID: "exact-label", TenantID: "dealer", DedupKey: "history-a", Kind: KindOrderApproved, CustomerERPLabel: " S123 ", DeliveryProvinceCode: "48", DeliveryProvinceSource: DeliveryProvinceFromOrder, CreatedAt: now.Add(-time.Hour)},
		{ID: "different-label", TenantID: "dealer", DedupKey: "history-b", Kind: KindOrderApproved, CustomerERPLabel: "s123", DeliveryProvinceCode: "01", DeliveryProvinceSource: DeliveryProvinceFromOrder, CreatedAt: now},
		{ID: "other-tenant", TenantID: "other", DedupKey: "history-c", Kind: KindOrderApproved, CustomerERPLabel: "S123", DeliveryProvinceCode: "01", DeliveryProvinceSource: DeliveryProvinceFromOrder, CreatedAt: now},
	}
	if err := database.Create(&history).Error; err != nil {
		t.Fatal(err)
	}

	event := models.CloudifyOrderEvent{TenantID: "dealer", CustomerERPLabel: "S123"}
	code, source := resolveDeliveryProvince(database, event, nil, nil)
	if code != "48" || source != DeliveryProvinceFromCustomer {
		t.Fatalf("ERP label S123: got province %q from %q, want Đà Nẵng from its own approval history", code, source)
	}
}
