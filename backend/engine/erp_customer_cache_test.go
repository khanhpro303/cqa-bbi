package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestParseCustomerLocations(t *testing.T) {
	result, err := parseCustomerLocations(`{"locations":[
		{"id":3,"province_code":0,"lat":11,"long":108},
		{"id":1,"province_code":79,"lat":10.76256,"long":106.66017},
		{"id":4,"province_code":1,"lat":105,"long":21},
		{"id":2,"province_code":48,"lat":16,"long":null}]}`, 4)
	if err != nil {
		t.Fatal(err)
	}
	for index, expected := range []struct{ province, region string }{
		{"Hồ Chí Minh", regionSouth}, {"Đà Nẵng", regionCentral}, {"", ""}, {"Hà Nội", regionNorth},
	} {
		location := result[index]
		if location.province == nil || *location.province != expected.province || location.region != expected.region {
			t.Fatalf("unexpected province or region at index %d: %+v", index, location)
		}
	}
	if first := result[0]; first.lat == nil || first.long == nil || *first.lat != 10.763 || *first.long != 106.66 {
		t.Fatalf("missing or incorrect estimated coordinates: %+v", first)
	}
	for _, location := range result[1:] {
		if location.lat != nil || location.long != nil {
			t.Fatalf("invalid coordinate pair was accepted: %+v", location)
		}
	}
}

func TestParseCustomerLocationsRejectsBadResponse(t *testing.T) {
	for _, input := range []string{
		`{"locations":[{"id":1,"province_code":99}]}`,
		`{"locations":[{"id":1}]}`,
		`{"locations":[{"id":2,"province_code":79}]}`,
		`{"locations":[{"id":1,"province_code":79},{"id":1,"province_code":1}]}`,
		`{"locations":[]}`,
	} {
		t.Run(input, func(t *testing.T) {
			if _, err := parseCustomerLocations(input, 1); err == nil {
				t.Fatal("expected error")
			}
		})
	}
	if _, err := parseCustomerLocations(`{"locations":[{"id":1,"province_code":79},{"id":1,"province_code":1}]}`, 2); err == nil {
		t.Fatal("duplicate ID was accepted")
	}
}

type customerLocationTestProvider struct{}

func (customerLocationTestProvider) AnalyzeChat(_ context.Context, prompt, input string) (ai.AIResponse, error) {
	if !strings.Contains(prompt, "Bình Dương") || !strings.Contains(prompt, "lat") {
		return ai.AIResponse{}, fmt.Errorf("location prompt is missing consolidation or coordinate instructions")
	}
	var batch []struct {
		ID      int    `json:"id"`
		Address string `json:"address"`
	}
	if err := json.Unmarshal([]byte(input), &batch); err != nil {
		return ai.AIResponse{}, err
	}
	var outputs []string
	for _, item := range batch {
		code := 1
		if item.Address == "Địa chỉ không rõ" {
			code = 0
		} else if _, err := strconv.Atoi(item.Address); err != nil {
			return ai.AIResponse{}, err
		}
		outputs = append(outputs, fmt.Sprintf(`{"id":%d,"province_code":%d}`, item.ID, code))
	}
	return ai.AIResponse{Content: `{"locations":[` + strings.Join(outputs, ",") + `]}`}, nil
}

func (customerLocationTestProvider) AnalyzeChatBatch(context.Context, string, []ai.BatchItem) (ai.AIResponse, error) {
	return ai.AIResponse{}, fmt.Errorf("unexpected call to AnalyzeChatBatch")
}

func TestResolveCustomerCacheLocationsAcrossBatches(t *testing.T) {
	addresses := make([]string, customerLocationBatchSize+2)
	for i := range addresses {
		addresses[i] = strconv.Itoa(i)
	}
	addresses[customerLocationBatchSize] = "Địa chỉ không rõ"
	locations, err := resolveCustomerCacheLocations(t.Context(), "test-tenant", TenantAIProvider{Client: customerLocationTestProvider{}}, addresses)
	if err != nil {
		t.Fatal(err)
	}
	for i, location := range locations {
		want := "Hà Nội"
		if i == customerLocationBatchSize {
			want = ""
		}
		if location.province == nil || *location.province != want {
			t.Fatalf("wrong result at index %d: %+v", i, location)
		}
	}
}

func TestMySQLCustomerCacheClassifiesAddressWithConfiguredModel(t *testing.T) {
	tenantID := connectAIUsageMySQL(t)
	tenant := models.Tenant{ID: tenantID, Name: "Customer cache fixture", Slug: tenantID, Settings: "{}"}
	if err := db.DB.Create(&tenant).Error; err != nil {
		t.Fatal(err)
	}
	job := models.Job{ID: pkg.NewUUID(), TenantID: tenantID, Name: "Cache khách hàng", JobType: "erp_customer_cache",
		InputChannelIDs: "[]", RulesConfig: "[]", Outputs: "[]"}
	var addressChanged atomic.Bool
	var modelCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/web/session/authenticate":
			_, _ = fmt.Fprint(w, `{"result":{"uid":1,"session_id":"customer-location-test"}}`)
		case "/rest_api/private/khach_hang/search":
			address := "Thủ Dầu Một, Bình Dương"
			if addressChanged.Load() {
				address = "Hải Dương"
			}
			_ = json.NewEncoder(w).Encode([]map[string]string{
				{"MA": "CUSTOMER-001", "HO_VA_TEN": "test-name", "EMAIL": "test-email", "DIEN_THOAI": "test-phone", "DIA_CHI": address},
			})
		case "/chat/completions":
			modelCalls.Add(1)
			var request struct {
				Model    string                           `json:"model"`
				Messages []struct{ Role, Content string } `json:"messages"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.Model != "vendor/location-decision" || len(request.Messages) != 2 {
				http.Error(w, "unexpected model request", http.StatusBadRequest)
				return
			}
			content := `{"locations":[{"id":1,"province_code":79,"lat":10.98,"long":106.65}]}`
			address := "Thủ Dầu Một, Bình Dương"
			if addressChanged.Load() {
				address = "Hải Dương"
				content = `{"locations":[{"id":1,"province_code":31,"lat":null,"long":null}]}`
			}
			expectedInput, _ := json.Marshal([]map[string]any{{"id": 1, "address": address}})
			var requestAddresses []map[string]any
			_ = json.Unmarshal([]byte(request.Messages[1].Content), &requestAddresses)
			actualInput, _ := json.Marshal(requestAddresses)
			if string(actualInput) != string(expectedInput) {
				http.Error(w, "unexpected address data", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model": request.Model, "choices": []any{map[string]any{"message": map[string]any{"content": content}}},
				"usage": map[string]int{"prompt_tokens": 20, "completion_tokens": 10},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() {
		for _, table := range []any{&models.CachedCustomer{}, &models.AppSetting{}, &models.JobRun{}, &models.ActivityLog{}, &models.AIUsageLog{}, &models.Job{}} {
			db.DB.Where("tenant_id = ?", tenantID).Delete(table)
		}
		db.DB.Delete(&tenant)
	})
	for key, value := range map[string]string{
		"erp_api_url": server.URL, "erp_api_username": "test-user", "erp_api_password": "test-password",
		AITaskModelSettingPrefix + AITaskCustomerLocation: `{"provider":"openrouter","model":"vendor/location-decision"}`,
		ai.ProviderBaseURLSettingKey("openrouter"):        server.URL, ai.ProviderAPIKeySettingKey("openrouter"): "test-key",
	} {
		if err := db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: key, ValuePlain: value}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.DB.Create(&job).Error; err != nil {
		t.Fatal(err)
	}
	analyzer := NewAnalyzer(&config.Config{})
	for i := 0; i < 3; i++ {
		wantProvince, wantRegion := "Hồ Chí Minh", regionSouth
		wantCalls := int32(1)
		if i == 2 {
			addressChanged.Store(true)
			wantProvince, wantRegion = "Hải Phòng", regionNorth
			wantCalls = 2
		}
		if _, err := analyzer.RunJob(t.Context(), job); err != nil {
			t.Fatal(err)
		}
		var cached models.CachedCustomer
		if err := db.DB.First(&cached, "tenant_id = ?", tenantID).Error; err != nil {
			t.Fatal(err)
		}
		if cached.Province == nil || *cached.Province != wantProvince || cached.REGION != wantRegion || modelCalls.Load() != wantCalls {
			t.Fatalf("run %d: unexpected saved province, region or number of model calls: %+v, calls=%d", i, cached, modelCalls.Load())
		}
		if i < 2 && (cached.Lat == nil || cached.Long == nil || *cached.Lat != 10.98 || *cached.Long != 106.65) {
			t.Fatalf("run %d: expected saved AI coordinates: %+v", i, cached)
		}
		if i == 2 && (cached.Lat != nil || cached.Long != nil) {
			t.Fatalf("expected no coordinates for the changed address: %+v", cached)
		}
	}
	if rows := usageRows(t, tenantID); len(rows) != 2 || rows[0].Task != AITaskCustomerLocation || rows[0].Source != "job" {
		t.Fatalf("unexpected model usage: %+v", rows)
	}
}

func TestMySQLCustomerCacheKeepsExistingRegionWhileAIIsPending(t *testing.T) {
	tenantID := connectAIUsageMySQL(t)
	previous := []models.CachedCustomer{
		{ID: pkg.NewUUID(), TenantID: tenantID, MA: "KEEP", DIA_CHI: "Hải Phòng", REGION: regionNorth},
		{ID: pkg.NewUUID(), TenantID: tenantID, MA: "MOVED", DIA_CHI: "Hải Phòng", REGION: regionNorth},
	}
	if err := db.DB.Create(&previous).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Where("tenant_id = ?", tenantID).Delete(&models.CachedCustomer{}) })

	customers := []models.CachedCustomer{
		{MA: "KEEP", DIA_CHI: "Hải Phòng"},
		{MA: "MOVED", DIA_CHI: "Đà Nẵng"},
		{MA: "NEW", DIA_CHI: "Hải Phòng"},
	}
	analyzer := NewAnalyzer(&config.Config{})
	if err := analyzer.enrichCustomerCacheLocations(t.Context(), tenantID, customers); err == nil {
		t.Fatal("expected AI enrichment to report missing credentials")
	}
	for i, want := range []string{regionNorth, "", ""} {
		if got := customers[i]; got.REGION != want || got.Province != nil {
			t.Errorf("%s: region = %q, province = %v; want region %q and pending province",
				got.MA, got.REGION, got.Province, want)
		}
	}
}
