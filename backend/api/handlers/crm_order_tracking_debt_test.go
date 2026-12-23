package handlers

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestCRMOrderTrackingRelabelsAllZaloSourcesAfterPayment(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.CRMGroup{}, &models.CloudifyOrderConfirmation{}, &models.CloudifyOrderEvent{},
		&models.CloudifyOrderSnapshot{}, &models.OrderAction{}, &models.Job{}, &models.AppSetting{}, &models.CachedCustomer{}); err != nil {
		t.Fatal(err)
	}
	create := func(record any) {
		t.Helper()
		if err := database.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}

	const tenant = "crm-debt-tenant"
	createFacebookOAuthTenant(t, database, tenant)
	var paid atomic.Bool
	var checks atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/web/session/authenticate":
			fmt.Fprint(w, `{"result":{"uid":1,"session_id":"fixture"}}`)
		case "/web/dataset/call_kw/account.ex.don.dat.hang/read":
			fmt.Fprint(w, `{"result":[{"id":4,"TRANG_THAI_DUYET":"1"}]}`)
		case "/rest_api/private/th_cong_no_phai_thu/search":
			checks.Add(1)
			var request pkg.CloudifyCustomerDebtRequest
			if err := json.NewDecoder(req.Body).Decode(&request); err != nil {
				t.Error(err)
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			balance := 1500
			if paid.Load() {
				balance = 0
			}
			codes := strings.Split(request.CustomerCodes, ",")
			if len(codes) != 4 {
				t.Errorf("wanted four visible debt customers, got %q", request.CustomerCodes)
			}
			var data []map[string]any
			for _, code := range codes {
				if !strings.HasSuffix(code, " - Exact Shop") {
					t.Errorf("report requested a non-exact MA: %q", code)
				}
				data = append(data, map[string]any{"MA_KHACH_HANG": code, "HAN_TT": "2020-01-01", "SO_DU": balance})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 200, "success": true, "count": len(data), "data": data})
		default:
			t.Errorf("unexpected Cloudify call %s", req.URL.Path)
			http.NotFound(w, req)
		}
	}))
	defer server.Close()
	for key, value := range map[string]string{"erp_api_url": server.URL, "erp_api_username": "user", "erp_api_password": "fixture"} {
		create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: key, ValuePlain: value})
	}
	if err := customerdebt.SaveHoldSettings(t.Context(), database, tenant, customerdebt.HoldSettings{Mode: customerdebt.HoldModeOn}); err != nil {
		t.Fatal(err)
	}
	create(&models.Job{
		ID: "debt-job", TenantID: tenant, JobType: customerdebt.JobType, Name: "Debt", InputChannelIDs: "[]", Outputs: "[]",
		RulesConfig: `{"start_date":"2019-01-01","branch":"Fixture"}`,
	})
	for id, kind := range map[string]string{"oa-channel": "zalo_oa", "personal-channel": "personal_zalo_import"} {
		create(&models.Channel{ID: id, TenantID: tenant, ChannelType: kind, ExternalID: id, CredentialsEncrypted: []byte("fixture"), Metadata: "{}"})
	}
	now := time.Now().UTC().Truncate(time.Second)
	for id := int64(1); id <= 5; id++ {
		code := fmt.Sprintf("KH%d", id)
		create(&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: tenant, ERP_ID: 100 + id, MA: code + " - Exact Shop"})
		if id != 4 {
			approval := "1"
			if id == 5 {
				approval = "2"
			}
			create(&models.CloudifyOrderSnapshot{
				TenantID: tenant, OrderID: id, OrderCode: fmt.Sprintf("ORDER%d", id), CustomerCode: code, CustomerERPID: 100 + id,
				ApprovalStatus: approval, Status: "0", OrderDate: "2026-12-08", Total: float64(id) * 1000, FirstSeenAt: now,
			})
		}
	}
	for _, id := range []int64{1, 5} {
		code := fmt.Sprintf("KH%d", id)
		create(&models.CloudifyOrderConfirmation{
			ID: fmt.Sprintf("notice-%d", id), TenantID: tenant, EventID: fmt.Sprintf("oa-event-%d", id), GroupID: "oa-group",
			OrderID: id, OrderCode: fmt.Sprintf("ORDER%d", id), CustomerCode: code, CustomerMA: code + " - Exact Shop",
			CustomerERPID: 100 + id, DeliveredAt: &now,
		})
	}
	create(&models.CloudifyOrderEvent{
		ID: "personal-event", TenantID: tenant, DedupKey: "personal-fixture", Kind: cloudifyorders.KindCreated, OrderID: 2,
		OrderCode: "ORDER2", CustomerCode: "KH2", CustomerERPID: 102, InternbotDraftStatus: cloudifyorders.DeliverySent,
		InternbotDraftProgress: `{"Targets":[{"Recipient":{"GroupID":"personal-group","CustomerDelivery":true},"NextPage":1},{"Recipient":{"GroupID":"supervisors","CustomerDelivery":false},"NextPage":1}]}`,
	})
	create(&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: tenant, ERP_ID: 204, MA: "KH4 - Different Shop"})
	for _, action := range []struct {
		id      int
		channel string
		erpMA   string
	}{
		{3, "oa-channel", ""}, {4, "personal-channel", "KH4 - Exact Shop"},
	} {
		create(&models.OrderAction{
			ID: fmt.Sprintf("direct-%d", action.id), TenantID: tenant, Kind: "create", Status: "done", AgentType: "public",
			ChannelID: action.channel, OrderCode: fmt.Sprintf("ORDER%d", action.id), CustomerCode: fmt.Sprintf("KH%d", action.id),
			CustomerERPMA: action.erpMA,
			ConfirmedAt:   &now, Result: fmt.Sprintf(`{"data":{"id":%d}}`, action.id), ExpiresAt: now,
		})
	}

	readList := func() map[string]bool {
		t.Helper()
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Set("tenant_id", tenant)
		c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
		ListCRMOrderTracking(c)
		var body struct {
			Data []crmTrackedOrder `json:"data"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil || recorder.Code != http.StatusOK || len(body.Data) != 5 {
			t.Fatalf("list status %d body %s, error %v", recorder.Code, recorder.Body, err)
		}
		result := make(map[string]bool)
		for _, row := range body.Data {
			// Order 4 has no snapshot and no event yet: its total is unknown, not zero.
			if known := row.OrderCode != "ORDER4"; known != (row.Total != nil) || known && *row.Total == 0 {
				t.Errorf("total of %s = %v", row.OrderCode, row.Total)
			}
			result[row.ID] = row.DebtHold != nil && *row.DebtHold
		}
		return result
	}
	before := readList()
	for _, id := range []string{"notice-1", "personal-event~personal-group", "direct-3", "direct-4"} {
		if !before[id] {
			t.Errorf("missing debt hold for %s: %+v", id, before)
		}
	}
	if before["notice-5"] {
		t.Error("approved order rendered the pending label")
	}
	paid.Store(true)
	for id, held := range readList() {
		if held {
			t.Errorf("%s kept its label after Cloudify showed payment", id)
		}
	}
	if checks.Load() != 2 {
		t.Errorf("expected one fresh scoped report per list read, got %d", checks.Load())
	}
	if err := customerdebt.SaveHoldSettings(t.Context(), database, tenant, customerdebt.HoldSettings{Mode: customerdebt.HoldModeOff}); err != nil {
		t.Fatal(err)
	}
	// The counts follow the search and not the chosen confirmation; the total follows both.
	for query, want := range map[string]struct {
		total, rows int
		counts      map[string]int
	}{
		"":                           {5, 5, map[string]int{"all": 5, "pending": 3, "confirmed": 2}},
		"confirmation=confirmed":     {2, 2, map[string]int{"all": 5, "pending": 3, "confirmed": 2}},
		"confirmation=pending":       {3, 3, map[string]int{"all": 5, "pending": 3, "confirmed": 2}},
		"confirmation=pending&q=R3":  {0, 0, map[string]int{"all": 1, "pending": 0, "confirmed": 1}},
		"confirmation=pending&q=no!": {0, 0, map[string]int{"all": 0, "pending": 0, "confirmed": 0}},
	} {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Set("tenant_id", tenant)
		c.Request = httptest.NewRequest(http.MethodGet, "/?"+query, nil)
		ListCRMOrderTracking(c)
		var body struct {
			Data   []crmTrackedOrder `json:"data"`
			Total  int               `json:"total"`
			Counts map[string]int    `json:"counts"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil || recorder.Code != http.StatusOK {
			t.Fatalf("list %q status %d body %s, error %v", query, recorder.Code, recorder.Body, err)
		}
		if body.Total != want.total || len(body.Data) != want.rows || !maps.Equal(body.Counts, want.counts) {
			t.Errorf("list %q: total %d, %d rows, counts %v; wanted %+v", query, body.Total, len(body.Data), body.Counts, want)
		}
	}
	for id, orderID := range map[string]int64{"notice-1": 1, "personal-event~personal-group": 2, "direct-3": 3, "direct-4": 4} {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		var tracked models.CloudifyOrderConfirmation
		query := crmOrderTrackingSource(database, tenant).Where("tracking.id = ?", id).
			Select("tenant_id", "order_id", "order_code", "customer_code", "customer_ma", "customer_erp_id")
		if !readCRMTrackedOrder(c, query, &tracked) || tracked.OrderID != orderID || tracked.TenantID != tenant {
			t.Errorf("could not select detail source %q: %+v, response %s", id, tracked, recorder.Body)
		}
	}
}
