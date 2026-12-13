package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/geo"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestParseCustomerLocations(t *testing.T) {
	result, err := parseCustomerLocations(`{"locations":[
		{"id":3,"province_code":0,"province":"","precision":"none","lat":null,"long":null},
		{"id":1,"province_code":79,"province":"Hồ Chí Minh","precision":"street","lat":10.776912,"long":106.700912},
		{"id":4,"province_code":1,"province":"Thành phố Hà Nội","precision":"street","lat":10.7769,"long":106.7009},
		{"id":2,"province_code":48,"province":"Đà Nẵng","precision":"province","lat":null,"long":null},
		{"id":5,"province_code":74,"province":"Bình Dương","precision":"ward","lat":10.98,"long":106.65},
		{"id":6,"province_code":79,"province":"Hà Nội","precision":"street","lat":21.03,"long":105.85},
		{"id":7,"province_code":31,"province":"Hải Phòng"},
		{"id":7,"province_code":31,"province":"Hải Phòng"},
		{"id":99,"province_code":31,"province":"Hải Phòng"}]}`, 8)
	if err != nil {
		t.Fatal(err)
	}
	for index, want := range []struct {
		decided           bool
		province, code    string
		region, precision string
		lat, long         float64
	}{
		{true, "Hồ Chí Minh", "79", regionSouth, LocationPrecisionStreet, 10.7769, 106.7009},
		{true, "Đà Nẵng", "48", regionCentral, LocationPrecisionProvince, 0, 0},
		{true, "", "", "", "", 0, 0},
		// Coordinates outside the chosen province fall back to its point.
		{true, "Hà Nội", "01", regionNorth, LocationPrecisionProvince, 0, 0},
		// An old province code is resolved through the merged name.
		{true, "Hồ Chí Minh", "79", regionSouth, LocationPrecisionWard, 10.98, 106.65},
		// Code and name disagree: undecided, asked again.
		{false, "", "", "", "", 0, 0},
		// Two answers for one address: undecided.
		{false, "", "", "", "", 0, 0},
		// Missing from the answer: undecided.
		{false, "", "", "", "", 0, 0},
	} {
		got := result[index]
		if got.decided() != want.decided {
			t.Fatalf("index %d: decided = %v, want %v (%+v)", index, got.decided(), want.decided, got)
		}
		if !want.decided {
			continue
		}
		if *got.province != want.province || got.provinceCode != want.code || got.region != want.region || got.precision != want.precision {
			t.Fatalf("index %d: got %q %q %q %q, want %+v", index, *got.province, got.provinceCode, got.region, got.precision, want)
		}
		switch {
		case want.province == "":
			if got.lat != nil || got.long != nil {
				t.Fatalf("index %d: unknown province must have no coordinates", index)
			}
		case want.precision == LocationPrecisionProvince:
			code, _ := strconv.Atoi(want.code)
			lat, long, _ := geo.RepresentativePoint(code)
			if got.lat == nil || *got.lat != roundCoordinate(lat) || *got.long != roundCoordinate(long) {
				t.Fatalf("index %d: want the province's representative point, got %v,%v", index, got.lat, got.long)
			}
		default:
			if got.lat == nil || *got.lat != want.lat || *got.long != want.long {
				t.Fatalf("index %d: coordinates %v,%v, want %v,%v", index, got.lat, got.long, want.lat, want.long)
			}
		}
	}
}

func TestParseCustomerLocationsRejectsNonJSON(t *testing.T) {
	if _, err := parseCustomerLocations(`Xin lỗi, tôi không thể`, 1); err == nil {
		t.Fatal("expected error")
	}
	result, err := parseCustomerLocations(`{"locations":[{"id":1,"province_code":99,"province":"Không có"}]}`, 1)
	if err != nil || result[0].decided() {
		t.Fatalf("unknown province must stay undecided without failing the batch: %+v, %v", result, err)
	}
}

func TestParseCustomerLocationsRejectsDuplicateIDWithMalformedDecision(t *testing.T) {
	valid := `{"id":1,"province_code":79,"province":"Hồ Chí Minh"}`
	malformed := `{"id":1,"province_code":"invalid","province":"Hà Nội"}`
	for _, rows := range []string{valid + "," + malformed, malformed + "," + valid} {
		result, err := parseCustomerLocations(`{"locations":[`+rows+`,{"id":2,"province_code":1,"province":"Hà Nội"}]}`, 2)
		if err != nil || result[0].decided() || result[1].provinceCode != "01" {
			t.Fatalf("malformed duplicate must invalidate only its own address: %+v, %v", result, err)
		}
	}
}

func TestCustomerLocationPromptIsEditableTaskPrompt(t *testing.T) {
	p, ok := LookupTaskPrompt(AITaskCustomerLocation)
	if !ok || p.Group != "erp" || !p.AllowsCustomRules() {
		t.Fatalf("customer location prompt must be an editable ERP task prompt: %+v", p)
	}
	prompt := customerLocationPrompt("")
	for _, want := range []string{"Bình Dương", "precision", "79 | Hồ Chí Minh", p.Instructions} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt lacks %q", want)
		}
	}
	if strings.Contains(prompt, "{{provinces}}") {
		t.Fatal("province directory was not filled in")
	}
}

// customerLocationTestProvider answers "1" style addresses with Hà Nội and
// misbehaves on purpose: the first time it sees a batch with "Bỏ qua" it
// leaves that address out, "Lỗi" makes the whole call fail once, and
// "Không rõ" gets province code 0.
type customerLocationTestProvider struct {
	mu     *sync.Mutex
	failed map[string]bool
}

func (p customerLocationTestProvider) AnalyzeChat(_ context.Context, prompt, input string) (ai.AIResponse, error) {
	var batch []struct {
		ID      int    `json:"id"`
		Address string `json:"address"`
	}
	if err := json.Unmarshal([]byte(input), &batch); err != nil {
		return ai.AIResponse{}, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	var outputs []string
	for _, item := range batch {
		switch {
		case item.Address == "Lỗi" && !p.failed[item.Address]:
			p.failed[item.Address] = true
			return ai.AIResponse{}, fmt.Errorf("provider timeout")
		case item.Address == "Bỏ qua" && !p.failed[item.Address]:
			p.failed[item.Address] = true
			continue
		case item.Address == "Không rõ":
			outputs = append(outputs, fmt.Sprintf(`{"id":%d,"province_code":0,"province":"","precision":"none"}`, item.ID))
		default:
			outputs = append(outputs, fmt.Sprintf(`{"id":%d,"province_code":1,"province":"Hà Nội","precision":"district","lat":21.03,"long":105.85}`, item.ID))
		}
	}
	return ai.AIResponse{Content: `{"locations":[` + strings.Join(outputs, ",") + `]}`}, nil
}

func (customerLocationTestProvider) AnalyzeChatBatch(context.Context, string, []ai.BatchItem) (ai.AIResponse, error) {
	return ai.AIResponse{}, fmt.Errorf("unexpected call to AnalyzeChatBatch")
}

func TestResolveCustomerCacheLocationsRetriesOnlyFailedAddresses(t *testing.T) {
	addresses := make([]string, customerLocationBatchSize*3)
	for i := range addresses {
		addresses[i] = strconv.Itoa(i)
	}
	addresses[3] = "Bỏ qua"
	addresses[customerLocationBatchSize+1] = "Lỗi"
	addresses[2*customerLocationBatchSize] = "Không rõ"
	provider := customerLocationTestProvider{mu: &sync.Mutex{}, failed: map[string]bool{}}
	locations, err := resolveCustomerCacheLocations(t.Context(), "", TenantAIProvider{Client: provider}, "prompt", addresses)
	if err != nil {
		t.Fatal(err)
	}
	for i, location := range locations {
		want := "Hà Nội"
		if addresses[i] == "Không rõ" {
			want = ""
		}
		if location.province == nil || *location.province != want {
			t.Fatalf("wrong result at index %d (%s): %+v", i, addresses[i], location)
		}
	}
}

func TestResolveCustomerCacheLocationsReportsAddressesLeftUndecided(t *testing.T) {
	locations, err := resolveCustomerCacheLocations(t.Context(), "", TenantAIProvider{Client: stubAIProvider{content: "không phải JSON"}}, "prompt", []string{"a", "b"})
	if err == nil || !strings.Contains(err.Error(), "2 addresses") {
		t.Fatalf("want an error naming the undecided addresses, got %v", err)
	}
	for _, location := range locations {
		if location.decided() {
			t.Fatalf("nothing should be decided: %+v", location)
		}
	}
}

type customerLocationCallbackProvider struct {
	stubAIProvider
	analyze func(context.Context, string, string) (ai.AIResponse, error)
}

func (p customerLocationCallbackProvider) AnalyzeChat(ctx context.Context, prompt, input string) (ai.AIResponse, error) {
	return p.analyze(ctx, prompt, input)
}

func TestResolveCustomerCacheLocationsStopsOnPermanentProviderFailure(t *testing.T) {
	addresses := make([]string, 100)
	var calls atomic.Int64
	var denyOnce sync.Once
	denied := make(chan struct{})
	unauthorized := errors.New("provider HTTP 401: unauthorized")
	provider := customerLocationCallbackProvider{analyze: func(ctx context.Context, prompt, input string) (ai.AIResponse, error) {
		if calls.Add(1) == 1 {
			select {
			case <-denied:
			case <-ctx.Done():
				return ai.AIResponse{}, ctx.Err()
			}
			return (customerLocationTestProvider{mu: &sync.Mutex{}}).AnalyzeChat(ctx, prompt, input)
		}
		denyOnce.Do(func() { close(denied) })
		return ai.AIResponse{}, unauthorized
	}}
	locations, err := resolveCustomerCacheLocations(t.Context(), "", TenantAIProvider{Client: provider}, "prompt", addresses)
	if !errors.Is(err, unauthorized) {
		t.Fatalf("expected permanent provider failure, got %v", err)
	}
	if got := calls.Load(); got > customerLocationWorkers+1 {
		t.Errorf("expected only the successful call and at most %d failed calls, got %d total", customerLocationWorkers, got)
	}
	var decided int
	for _, location := range locations {
		if location.provinceCode == "01" {
			decided++
		}
	}
	if decided != customerLocationBatchSize {
		t.Errorf("expected the successful in-flight batch to be kept, got %d addresses", decided)
	}
}

func TestResolveCustomerCacheLocationsRetriesTransientFallbackFailure(t *testing.T) {
	for _, transient := range []error{
		context.DeadlineExceeded,
		errors.New("provider HTTP 429: rate quota exceeded"),
	} {
		t.Run(transient.Error(), func(t *testing.T) {
			var calls atomic.Int64
			provider := customerLocationCallbackProvider{analyze: func(ctx context.Context, prompt, input string) (ai.AIResponse, error) {
				if calls.Add(1) == 1 {
					return ai.AIResponse{}, errors.Join(errors.New("primary HTTP 401: unauthorized"), transient)
				}
				return (customerLocationTestProvider{mu: &sync.Mutex{}}).AnalyzeChat(ctx, prompt, input)
			}}
			locations, err := resolveCustomerCacheLocations(t.Context(), "", TenantAIProvider{Client: provider}, "prompt", []string{"address"})
			if err != nil || locations[0].provinceCode != "01" || calls.Load() != 2 {
				t.Fatalf("expected the transient fallback error to be retried: %+v, %v, %d calls", locations, err, calls.Load())
			}
		})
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
	var wantModel atomic.Value
	wantModel.Store("vendor/location-decision")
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
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.Model != wantModel.Load().(string) || len(request.Messages) != 2 {
				http.Error(w, "unexpected model request", http.StatusBadRequest)
				return
			}
			content := `{"locations":[{"id":1,"province_code":79,"province":"Hồ Chí Minh","precision":"ward","lat":10.98,"long":106.65}]}`
			address := "Thủ Dầu Một, Bình Dương"
			if addressChanged.Load() {
				address = "Hải Dương"
				content = `{"locations":[{"id":1,"province_code":31,"province":"Hải Phòng","precision":"province","lat":null,"long":null}]}`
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
	haiPhongLat, haiPhongLong, _ := geo.RepresentativePoint(31)
	// Runs: 0 asks the model; 1 reuses the ward-level decision; 2 sees a
	// changed address; 3 reuses the weak (province-level) decision under the
	// same prompt and model; 4 switches model, so the weak decision is asked again.
	for i, step := range []struct {
		calls     int32
		province  string
		region    string
		code      string
		precision string
		lat, long float64
	}{
		{1, "Hồ Chí Minh", regionSouth, "79", LocationPrecisionWard, 10.98, 106.65},
		{1, "Hồ Chí Minh", regionSouth, "79", LocationPrecisionWard, 10.98, 106.65},
		{2, "Hải Phòng", regionNorth, "31", LocationPrecisionProvince, roundCoordinate(haiPhongLat), roundCoordinate(haiPhongLong)},
		{2, "Hải Phòng", regionNorth, "31", LocationPrecisionProvince, roundCoordinate(haiPhongLat), roundCoordinate(haiPhongLong)},
		{3, "Hải Phòng", regionNorth, "31", LocationPrecisionProvince, roundCoordinate(haiPhongLat), roundCoordinate(haiPhongLong)},
	} {
		if i == 2 {
			addressChanged.Store(true)
		}
		if i == 4 {
			if err := db.DB.Model(&models.AppSetting{}).Where("tenant_id = ? AND setting_key = ?", tenantID, AITaskModelSettingPrefix+AITaskCustomerLocation).
				Update("value_plain", `{"provider":"openrouter","model":"vendor/location-decision-2"}`).Error; err != nil {
				t.Fatal(err)
			}
			wantModel.Store("vendor/location-decision-2")
		}
		if _, err := analyzer.RunJob(t.Context(), job); err != nil {
			t.Fatal(err)
		}
		var cached models.CachedCustomer
		if err := db.DB.First(&cached, "tenant_id = ?", tenantID).Error; err != nil {
			t.Fatal(err)
		}
		if cached.Province == nil || *cached.Province != step.province || cached.REGION != step.region || cached.ProvinceCode != step.code ||
			cached.LocationPrecision != step.precision || cached.LocationVersion == "" || modelCalls.Load() != step.calls {
			t.Fatalf("run %d: unexpected saved location or number of model calls: %+v, calls=%d", i, cached, modelCalls.Load())
		}
		if cached.Lat == nil || cached.Long == nil || *cached.Lat != step.lat || *cached.Long != step.long {
			t.Fatalf("run %d: coordinates %v,%v, want %v,%v", i, cached.Lat, cached.Long, step.lat, step.long)
		}
	}
	if rows := usageRows(t, tenantID); len(rows) != 3 || rows[0].Task != AITaskCustomerLocation || rows[0].Source != "job" {
		t.Fatalf("unexpected model usage: %+v", rows)
	}
}

// The old Miền copied from the external Postgres is not carried over: region
// only comes from a province decided by AI. Earlier AI decisions are reused
// even when the model is unavailable.
func TestMySQLCustomerCacheDropsLegacyRegionAndReusesDecisions(t *testing.T) {
	tenantID := connectAIUsageMySQL(t)
	haiPhong := "Hải Phòng"
	farLat, farLong := 10.77, 106.70 // TP.HCM, not Hải Phòng
	previous := []models.CachedCustomer{
		{ID: pkg.NewUUID(), TenantID: tenantID, MA: "LEGACY", DIA_CHI: "Ngõ 5, Lê Chân", REGION: regionNorth},
		{ID: pkg.NewUUID(), TenantID: tenantID, MA: "DECIDED", DIA_CHI: "Hải Phòng", REGION: regionNorth, Province: &haiPhong, Lat: &farLat, Long: &farLong},
	}
	if err := db.DB.Create(&previous).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Where("tenant_id = ?", tenantID).Delete(&models.CachedCustomer{}) })

	customers := []models.CachedCustomer{
		{MA: "LEGACY", DIA_CHI: "Ngõ 5, Lê Chân"},
		{MA: "DECIDED", DIA_CHI: "Hải Phòng"},
		{MA: "NEW", DIA_CHI: "Hải Phòng"},
	}
	analyzer := NewAnalyzer(&config.Config{})
	if err := analyzer.enrichCustomerCacheLocations(t.Context(), tenantID, customers); err == nil {
		t.Fatal("expected AI enrichment to report missing credentials")
	}
	if got := customers[0]; got.REGION != "" || got.Province != nil || got.Lat != nil {
		t.Errorf("legacy region must be dropped while AI is pending: %+v", got)
	}
	lat, long, _ := geo.RepresentativePoint(31)
	for _, got := range customers[1:] {
		if got.Province == nil || *got.Province != haiPhong || got.REGION != regionNorth || got.ProvinceCode != "31" ||
			got.LocationPrecision != LocationPrecisionProvince || got.Lat == nil || *got.Lat != roundCoordinate(lat) || *got.Long != roundCoordinate(long) {
			t.Errorf("%s: want the earlier decision with the province point instead of coordinates outside it: %+v", got.MA, got)
		}
	}
}

type stubAIProvider struct{ content string }

func (s stubAIProvider) AnalyzeChat(context.Context, string, string) (ai.AIResponse, error) {
	return ai.AIResponse{Content: s.content}, nil
}

func (stubAIProvider) AnalyzeChatBatch(context.Context, string, []ai.BatchItem) (ai.AIResponse, error) {
	return ai.AIResponse{}, fmt.Errorf("unexpected call to AnalyzeChatBatch")
}
