package cloudifyorders

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

const fixtureOrdersForExport = `[
	{"id":17,"SO_DON_HANG":"ĐH000017","MA_KHACH_HANG":[395,"S084 - Dealer"],"NGAY_LAP":"2025-12-01","TRANG_THAI":"4","DON_DAT_HANG_CHI_TIET":[]},
	{"id":18,"SO_DON_HANG":"ĐH000018","MA_KHACH_HANG":"S084 - Dealer","NGAY_LAP":"2025-12-02","TRANG_THAI":"4","DON_DAT_HANG_CHI_TIET":[]}
]`

const fixtureExportSlips = `[
	{"id":2,"SO_CHUNG_TU":"PXK002","MA_DOI_TUONG":"S084","LOAI_XUAT_KHO":"BAN_HANG",
		"TRANG_THAI_GHI_SO":"da_ghi_so","XUAT_TAI_KHO":"TONG","NGAY_CHUNG_TU":"2025-12-03",
		"XUAT_KHO_CHI_TIET":[
			{"DON_DAT_HANG":"ĐH000017","MA_HANG":"SKU-2","TEN_HANG":"Sản phẩm 2","DVT":"Cái","KHO":"TONG","SO_LUONG":2,"TIEN_VON":1000},
			{"DON_DAT_HANG":"ĐH000017-A","MA_HANG":"WRONG-ORDER","SO_LUONG":30},
			{"DON_DAT_HANG":[777,"ĐH000017"],"MA_HANG":"WRONG-ID","SO_LUONG":30}
		]},
	{"id":1,"SO_CHUNG_TU":"PXK001","MA_DOI_TUONG":"S084 - Dealer","XUAT_KHO_CHI_TIET":[
		{"DON_DAT_HANG":[17,"ĐH000017"],"MA_HANG":"SKU-1","SO_LUONG":"1.5"}]},
	{"id":3,"SO_CHUNG_TU":"PXK003","MA_DOI_TUONG":"S085","XUAT_KHO_CHI_TIET":[
		{"DON_DAT_HANG":"ĐH000017","MA_HANG":"WRONG-CUSTOMER","SO_LUONG":22}]},
	{"id":4,"SO_CHUNG_TU":"PXK004","MA_DOI_TUONG":"S084 - Other Dealer","XUAT_KHO_CHI_TIET":[
		{"DON_DAT_HANG":"ĐH000017","MA_HANG":"WRONG-CUSTOMER-LABEL","SO_LUONG":22}]}
]`

func TestExportSlipsWatchAndTrackedOrder(t *testing.T) {
	database := testDatabase(t)
	if err := database.AutoMigrate(&models.CloudifyOrderExportSnapshot{}); err != nil {
		t.Fatal(err)
	}
	var mode, requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/web/session/authenticate":
			http.SetCookie(w, &http.Cookie{Name: "session_id", Value: "fixture"})
			fmt.Fprint(w, `{"result":{"uid":1,"session_id":"fixture"}}`)
		case "/rest_api/private/saorders/search":
			fmt.Fprintf(w, `{"code":200,"data":%s}`, fixtureOrdersForExport)
		case "/rest_api/private/" + pkg.CloudifyExportSlipEndpoint:
			requests.Add(1)
			var input map[string]string
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
				t.Errorf("decode export search: %v", err)
			}
			if r.Method != http.MethodPost || input["TU_NGAY"] != "2025-12-01" || len(input) != 2 || r.Header.Get("Cookie") == "" {
				t.Errorf("unexpected export request %s %v", r.Method, input)
			}
			if _, err := time.Parse(time.DateOnly, input["DEN_NGAY"]); err != nil {
				t.Errorf("invalid end date: %v", input)
			}
			switch mode.Load() {
			case 1:
				fmt.Fprintf(w, `{"code":200,"data":%s}`, fixtureExportSlips)
			case 2:
				fmt.Fprint(w, `{"code":500,"data":[]}`)
			case 3:
				fmt.Fprintf(w, `{"code":200,"data":%s}`, strings.ReplaceAll(fixtureExportSlips, "da_ghi_so", "chua_ghi_so"))
			default:
				fmt.Fprint(w, `{"code":200,"data":[]}`)
			}
		default:
			t.Errorf("unexpected Cloudify path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	const tenant = "export-test"
	for key, value := range map[string]string{
		"erp_api_url": server.URL, "erp_api_db": "fixture", "erp_api_username": "fixture", "erp_api_password": "fixture",
	} {
		setSetting(t, database, tenant, key, value)
	}
	ctx := context.Background()
	watcher := NewWatcher(database, "")
	now := time.Date(2025, time.December, 3, 10, 0, 0, 0, vietnamTime)
	watch, err := LoadWatch(database, tenant)
	if err != nil {
		t.Fatal(err)
	}
	watcher.poll(ctx, tenant, watch, Settings{WindowDays: 7}, now)

	saved := func(id int64) models.CloudifyOrderExportSnapshot {
		t.Helper()
		var row models.CloudifyOrderExportSnapshot
		if err := database.Take(&row, "tenant_id = ? AND order_id = ?", tenant, id).Error; err != nil {
			t.Fatal(err)
		}
		return row
	}
	if row := saved(17); row.ExportSlips != "[]" {
		t.Fatalf("successful empty search must be saved as []: %+v", row)
	}
	mode.Store(3)
	watch, err = LoadWatch(database, tenant)
	if err != nil {
		t.Fatal(err)
	}
	watcher.poll(ctx, tenant, watch, Settings{WindowDays: 7}, now.Add(30*time.Second))
	if got := events(t, database, tenant); len(got) != 0 {
		t.Fatalf("unposted PXK must not create a packed event: %+v", got)
	}
	mode.Store(1)
	watch, err = LoadWatch(database, tenant)
	if err != nil {
		t.Fatal(err)
	}
	watcher.poll(ctx, tenant, watch, Settings{WindowDays: 7}, now.Add(time.Minute))
	row := saved(17)
	var slips []ExportSlip
	if err := json.Unmarshal([]byte(row.ExportSlips), &slips); err != nil {
		t.Fatal(err)
	}
	if len(slips) != 2 || slips[0].Code != "PXK001" || slips[1].Code != "PXK002" ||
		len(slips[1].Lines) != 1 || slips[1].Lines[0].SKU != "SKU-2" || slips[0].Lines[0].Quantity != 1.5 ||
		strings.Contains(row.ExportSlips, "TIEN_VON") {
		t.Fatalf("unexpected export snapshot: %s", row.ExportSlips)
	}
	watcher.poll(ctx, tenant, watch, Settings{WindowDays: 7}, now.Add(2*time.Minute))
	gotEvents := events(t, database, tenant)
	if saved(18).ExportSlips != "[]" || len(gotEvents) != 1 || gotEvents[0].Kind != KindOrderPacked ||
		gotEvents[0].OrderID != 17 || gotEvents[0].ExportSlipCodes != "PXK002" ||
		gotEvents[0].InternbotDraftStatus != DeliveryPending {
		t.Fatalf("expected one packed event for the posted PXK: %+v", gotEvents)
	}
	mode.Store(0)
	fetcher, err := newCloudifyFetcher(database, tenant, "")
	if err != nil {
		t.Fatal(err)
	}
	var rawOrders []map[string]any
	if err := json.Unmarshal([]byte(fixtureOrdersForExport), &rawOrders); err != nil {
		t.Fatal(err)
	}
	target, ok := parseExportTarget(rawOrders[0])
	if !ok {
		t.Fatal("fixture order did not parse")
	}
	if _, err := syncOrderExportSlips(ctx, database, fetcher.client, tenant, []exportTarget{target}, now); err != nil {
		t.Fatal(err)
	}
	if got := saved(17); got.ExportSlips != row.ExportSlips {
		t.Fatalf("older empty result overwrote a newer snapshot: %s", got.ExportSlips)
	}

	mode.Store(2)
	tracked := models.CloudifyOrderConfirmation{TenantID: tenant, OrderID: 17, OrderCode: "ĐH000017", CustomerCode: "S084", CustomerERPID: 395}
	details, err := LookupTrackedOrder(ctx, database, tracked, "")
	if err != nil || !details.ExportSlipsUnavailable || len(details.ExportSlips) != 2 || saved(17).ExportSlips != row.ExportSlips {
		t.Fatalf("ERP error should return the previous snapshot: %+v, %v", details, err)
	}
	before := requests.Load()
	tracked.CustomerERPID = 396
	if _, err := LookupTrackedOrder(ctx, database, tracked, ""); !errors.Is(err, ErrTrackedOrderNotFound) || requests.Load() != before {
		t.Fatalf("unverified order triggered an export search: %v", err)
	}
	mode.Store(0)
	tracked.CustomerERPID = 395
	details, err = LookupTrackedOrder(ctx, database, tracked, "")
	if err != nil || details.ExportSlipsUnavailable || details.ExportSlips == nil || len(details.ExportSlips) != 0 || saved(17).ExportSlips != "[]" {
		t.Fatalf("confirmed empty search did not replace old snapshot: %+v, %v", details, err)
	}
}

func TestWatcherReadsApprovalWhenRESTOmitsField(t *testing.T) {
	database := testDatabase(t)
	if err := database.AutoMigrate(&models.CloudifyOrderExportSnapshot{}); err != nil {
		t.Fatal(err)
	}
	var approval atomic.Int32
	approval.Store(1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/web/session/authenticate":
			http.SetCookie(w, &http.Cookie{Name: "session_id", Value: "fixture"})
			fmt.Fprint(w, `{"result":{"uid":1,"session_id":"fixture"}}`)
		case "/rest_api/private/saorders/search":
			fmt.Fprintf(w, `{"code":200,"data":%s}`, fixtureOrdersForExport)
		case "/rest_api/private/" + pkg.CloudifyExportSlipEndpoint:
			fmt.Fprint(w, `{"code":200,"data":[]}`)
		case "/web/dataset/call_kw/account.ex.don.dat.hang/read":
			fmt.Fprintf(w, `{"result":[{"id":17,"TRANG_THAI_DUYET":"%d"},{"id":18,"TRANG_THAI_DUYET":"2"}]}`, approval.Load())
		default:
			t.Errorf("unexpected Cloudify path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	const tenant = "approval-test"
	for key, value := range map[string]string{
		"erp_api_url": server.URL, "erp_api_db": "fixture", "erp_api_username": "fixture", "erp_api_password": "fixture",
	} {
		setSetting(t, database, tenant, key, value)
	}
	ctx := context.Background()
	watcher := NewWatcher(database, "")
	now := time.Date(2025, time.December, 3, 10, 0, 0, 0, vietnamTime)
	settings := ParseSettings(map[string]string{
		KeyWatchEnabled: "true", KeyNotifyEnabled: "true", KeyNotifyKinds: KindOrderApproved,
	})
	watch, err := LoadWatch(database, tenant)
	if err != nil {
		t.Fatal(err)
	}
	watcher.poll(ctx, tenant, watch, settings, now)
	if got := events(t, database, tenant); len(got) != 0 {
		t.Fatalf("seeding must not enqueue approvals: %+v", got)
	}
	approval.Store(2)
	confirmedAt := now.Add(time.Minute + time.Second).UTC()
	watcher.Now = func() time.Time { return confirmedAt }
	watch, err = LoadWatch(database, tenant)
	if err != nil {
		t.Fatal(err)
	}
	watcher.poll(ctx, tenant, watch, settings, now.Add(time.Minute))
	got := events(t, database, tenant)
	if len(got) != 1 || got[0].Kind != KindOrderApproved || got[0].OrderID != 17 {
		t.Fatalf("expected one approval with unchanged REST response: %+v", got)
	}
	if got[0].ApprovalConfirmedAt == nil || !got[0].ApprovalConfirmedAt.Equal(confirmedAt) {
		t.Fatalf("approval confirmation time = %v, want %s", got[0].ApprovalConfirmedAt, confirmedAt)
	}
}
