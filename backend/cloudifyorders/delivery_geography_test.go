package cloudifyorders

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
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

func TestDeliveryGeographyProvinceFromAddress(t *testing.T) {
	for _, tc := range []struct{ address, want string }{
		{"10 Đường A, P. X, TP. HCM, Việt Nam", "79"},
		{"Xã Thái Hòa - Huyện Ba Vì - Hà Nội", "01"},
		{"Ngô Quyền, Hải Phòng", "31"},
		{"Phường X, Thành phố Đà Nẵng", "48"},
		{"Xã X, tỉnh Khánh Hoà", "56"},
		{"Tuy Hòa, Phú Yên", "66"},
		{"Thủ Dầu Một, Bình Dương", "79"},
		{"Đường Đà Nẵng, phường X", ""},
		{"12 đường Cà Mau", ""},
		{"", ""},
	} {
		if got := provinceFromAddress(tc.address); got != tc.want {
			t.Errorf("address %q: got %q, want %q", tc.address, got, tc.want)
		}
	}
	withShipping := map[string]any{"DIA_CHI_GIAO_HANG": "Đường A, Cà Mau"}
	if got := resolveDeliveryProvince(nil, models.CloudifyOrderEvent{}, withShipping); got != "96" {
		t.Fatalf("order shipping address resolved to %q", got)
	}
	withProvince := map[string]any{"TINH_THANH_GIAO_HANG": []any{5, "Hà Nội"}, "DIA_CHI_GIAO_HANG": "Đường A, Cà Mau"}
	if got := resolveDeliveryProvince(nil, models.CloudifyOrderEvent{}, withProvince); got != "01" {
		t.Fatalf("structured shipping province resolved to %q", got)
	}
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
	enrichedProvince, vinhLong, unknown := "Đà Nẵng", "Vĩnh Long", ""
	cached := []models.CachedCustomer{
		{ID: "local", TenantID: "dealer", ERP_ID: 395, MA: "KH125", DIA_CHI: "Ba Đình, Hà Nội"},
		{ID: "enriched", TenantID: "dealer", ERP_ID: 396, MA: "KH126", DIA_CHI: "Số 17 Quốc lộ 1A", Province: &enrichedProvince},
		{ID: "other", TenantID: "other", ERP_ID: 395, MA: "KH125", DIA_CHI: "Đà Nẵng"},
		// AI placed an address without a province name; its code is used as is.
		{ID: "coded", TenantID: "dealer", ERP_ID: 397, MA: "KH127", DIA_CHI: "Ấp 3, xã Long Hòa", Province: &vinhLong, ProvinceCode: "86"},
		{ID: "unknown", TenantID: "dealer", ERP_ID: 398, MA: "KH128", DIA_CHI: "Đường A, Cà Mau", Province: &unknown},
	}
	if err := database.Create(&cached).Error; err != nil {
		t.Fatal(err)
	}
	approved := time.Date(2026, 12, 11, 10, 0, 0, 0, vietnamTime)
	options := DiffOptions{CreatedCutoff: approved.AddDate(0, -1, 0)}
	for _, tc := range []struct {
		id, erpID     int
		address, want string
	}{
		{51, 395, "Đường A, Cà Mau", "96"},
		{52, 395, "", "01"},
		{53, 395, "Đường A, phường Không Rõ", ""},
		{54, 396, "", "48"},
		{55, 397, "", "86"},
		{56, 398, "", ""},
		{57, 398, "Đường A, Cà Mau", "96"},
	} {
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
		if event.DeliveryProvinceCode != tc.want {
			t.Errorf("order %d province = %q, want %q", tc.id, event.DeliveryProvinceCode, tc.want)
		}
	}
}
