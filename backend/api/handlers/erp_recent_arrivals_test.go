package handlers

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
)

func TestRecentArrivalsSharedMCP(t *testing.T) {
	setupWarehouseFixture(t)
	previous := http.DefaultTransport
	var receipts, plans int
	http.DefaultTransport = warehouseFixtureTransport(func(r *http.Request) (*http.Response, error) {
		var report string
		switch r.URL.Path {
		case "/rest_api/private/nhapkho/search":
			receipts++
			var window map[string]string
			if err := json.NewDecoder(r.Body).Decode(&window); err != nil {
				t.Fatal(err)
			}
			today := time.Now().In(time.FixedZone("ICT", 7*3600))
			if window["TU_NGAY"] != today.AddDate(0, 0, -13).Format(time.DateOnly) || window["DEN_NGAY"] != today.Format(time.DateOnly) {
				t.Fatalf("non-inclusive window %v", window)
			}
			report = `{"code":200,"data":[{"TRANG_THAI_GHI_SO":"da_ghi_so","LOAI_NHAP_KHO":"MUA_HANG","NGAY_CHUNG_TU":"` + window["DEN_NGAY"] + `","TEN_DOI_TUONG":"secret","NHAP_KHO_CHI_TIET":[{"MA_HANG":"TAIDAT-RED-3XL","KHO":"KHOTONG","SO_LUONG":3},{"MA_HANG":"TAIDAT-BLACK-XXXL","KHO":"KHOTONG","SO_LUONG":2},{"MA_HANG":"SP457996","KHO":"KHOTONG","SO_LUONG":1},{"MA_HANG":"ZERO-STOCK","KHO":"KHOTONG","SO_LUONG":1}]}]}`
		case "/rest_api/private/thth_don_mua_hang/search":
			plans++
			report = `{"code":200,"success":true,"count":1,"total":1,"data":[{"MA_HANG":"TAIDAT-RED-3XL","TRANG_THAI":"Chưa thực hiện","SL_DAT":2,"CON_LAI":2}]}`
		default:
			return previous.RoundTrip(r)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(report))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = previous })
	client := native.MCPClient{Handler: ERPMCPHandler()}
	p := engine.GroupPermissionContext{TenantID: stockFixtureTenant, AgentType: "public", AgentKey: "kho", AgentTools: []string{engine.ToolLookupIncomingStock}, Groups: []engine.GroupPermission{{GroupID: "public-group", Resources: []engine.ResourcePermission{{Resource: "inventory", IsEnabled: true, ProductGroups: []string{"túi"}, Brands: []string{"ls2"}}}}}}
	token, err := engine.SignPermissionToken(p, stockFixtureSigningKey)
	if err != nil {
		t.Fatal(err)
	}
	auth := native.Auth{AgentToken: "fixture-public-token", PermissionToken: token}
	for _, args := range []string{`{"category":"túi"}`, `{"category":"túi","mode":"all","sku":"A"}`, `{"category":"túi","mode":"recently_received","days":32}`, `{"category":"túi","mode":"all","days":0}`, `{"mode":"wrong","sku":"A"}`, `{"mode":"planned","days":1,"sku":"A"}`} {
		result, err := client.CallTool(t.Context(), stockFixtureTenant, auth, engine.ToolLookupIncomingStock, json.RawMessage(args))
		if err != nil || !result.IsError || receipts+plans != 0 {
			t.Fatalf("invalid %s: %+v %v", args, result, err)
		}
	}
	for _, mode := range []string{"recently_received", "all"} {
		result, err := client.CallTool(t.Context(), stockFixtureTenant, auth, engine.ToolLookupIncomingStock, json.RawMessage(`{"mode":"`+mode+`","category":"túi"}`))
		if err != nil || result.IsError {
			t.Fatalf("%s: %+v %v", mode, result, err)
		}
		for _, want := range []string{`"days":14`, `"recently_received":[`, `"in_stock":true`, `"in_stock":false`, "Túi A", "Túi B"} {
			if !strings.Contains(result.Text, want) {
				t.Errorf("%s missing %s", result.Text, want)
			}
		}
		for _, hidden := range []string{"secret", "ZERO-STOCK", "_DK", "SO_LUONG", "1250000", "NGAY_CHUNG_TU"} {
			if strings.Contains(result.Text, hidden) {
				t.Errorf("leak: %s", result.Text)
			}
		}
		if strings.Contains(result.Text, `"planned":[{`) != (mode == "all") {
			t.Errorf("wrong plan: %s", result.Text)
		}
	}
	p.Groups[0].Resources[0].ProductGroups = []string{"Mũ"}
	p.Groups[0].Resources[0].Brands = []string{"Bulldog"}
	auth.PermissionToken, err = engine.SignPermissionToken(p, stockFixtureSigningKey)
	if err != nil {
		t.Fatal(err)
	}
	exact, err := client.CallTool(t.Context(), stockFixtureTenant, auth, engine.ToolLookupIncomingStock, json.RawMessage(`{"mode":"recently_received","sku":"SP457996"}`))
	if err != nil || exact.IsError || !strings.Contains(exact.Text, `"sku":"SP457996"`) || strings.Contains(exact.Text, "TAIDAT") {
		t.Fatalf("exact SKU lookup: %s %v", exact.Text, err)
	}
	if receipts != 3 || plans != 1 {
		t.Fatalf("receipts=%d plans=%d", receipts, plans)
	}
}

func TestRecentArrivalConsoleCatalogRead(t *testing.T) {
	if !agentConsoleCatalogTool(engine.ToolLookupIncomingStock) || agentConsoleCatalogTool("order_cart_checkout") {
		t.Fatal("console should permit only catalog reads")
	}
	body := []byte(`{"recently_received":[{"sku":"A"},{"sku":"B"}],"planned":[{"sku":"B"},{"sku":"C"}],"vendor":"private"}`)
	if got := strings.Join(agentConsoleResultSKUs(erpMCPResult(body, false)), ","); got != "A,B,C" {
		t.Fatalf("trace=%s", got)
	}
}

func TestRecentArrivalLookupEvidenceAndInvalidation(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	setupWarehouseFixture(t)
	cache := redis.NewClient(&redis.Options{Addr: addr})
	if err := cache.Ping(t.Context()).Err(); err != nil {
		t.Fatal(err)
	}
	oldRedis := db.RedisClient
	db.RedisClient = cache
	t.Cleanup(func() {
		db.RedisClient = oldRedis
		_ = cache.Close()
	})
	previous := http.DefaultTransport
	failUpstream := false
	http.DefaultTransport = warehouseFixtureTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/rest_api/private/nhapkho/search" {
			return previous.RoundTrip(r)
		}
		if failUpstream {
			return &http.Response{StatusCode: http.StatusBadGateway, Body: io.NopCloser(strings.NewReader("unavailable"))}, nil
		}
		var window map[string]string
		if err := json.NewDecoder(r.Body).Decode(&window); err != nil {
			return nil, err
		}
		body := `{"code":200,"data":[{"TRANG_THAI_GHI_SO":"da_ghi_so","LOAI_NHAP_KHO":"MUA_HANG","NGAY_CHUNG_TU":"` +
			window["DEN_NGAY"] + `","NHAP_KHO_CHI_TIET":[{"MA_HANG":"TAIDAT-RED-3XL","KHO":"KHOTONG","SO_LUONG":1}]}]}`
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = previous })

	p := engine.GroupPermissionContext{
		TenantID: stockFixtureTenant, ChannelID: "oa", ZaloUserID: "customer", AgentType: "public",
		AgentKey: "kho", AgentTools: []string{engine.ToolLookupIncomingStock}, TurnID: "turn",
		ArrivalAttemptID: uuid.NewString(), UnansweredLookupID: uuid.NewString(),
		Groups: []engine.GroupPermission{{GroupID: "public-group", Resources: []engine.ResourcePermission{{
			Resource: "inventory", IsEnabled: true, ProductGroups: []string{"túi"}, Brands: []string{"ls2"},
		}}}},
	}
	token, err := engine.SignPermissionToken(p, stockFixtureSigningKey)
	if err != nil {
		t.Fatal(err)
	}
	mcp := native.MCPClient{Handler: ERPMCPHandler()}
	auth := native.Auth{AgentToken: "fixture-public-token", PermissionToken: token}
	call := func(args string) native.ToolResult {
		result, err := mcp.CallTool(t.Context(), p.TenantID, auth, engine.ToolLookupIncomingStock, json.RawMessage(args))
		if err != nil {
			t.Fatal(err)
		}
		return result
	}

	if result := call(`{"mode":"recently_received","category":"túi"}`); result.IsError {
		t.Fatal(result.Text)
	}
	if !engine.HasRecentArrivalLookup(t.Context(), &p) || !engine.HasUnansweredLookup(t.Context(), &p) || !engine.RecentArrivalMatched(t.Context(), &p) {
		t.Fatal("valid lookup did not record handover evidence")
	}
	if got := engine.TakeRecentArrivalSKUs(t.Context(), &p); len(got) != 1 || got[0] != "TAIDAT-RED-3XL" {
		t.Fatalf("photo candidates=%v", got)
	}

	if result := call(`{"mode":"recently_received","category":"túi"}`); result.IsError {
		t.Fatal(result.Text)
	}
	if result := call(`{"mode":"recently_received","category":"túi","days":32}`); !result.IsError {
		t.Fatal("invalid request unexpectedly succeeded")
	}
	if engine.HasRecentArrivalLookup(t.Context(), &p) || len(engine.TakeRecentArrivalSKUs(t.Context(), &p)) != 0 {
		t.Fatal("invalid newer request retained earlier evidence or candidates")
	}
	if result := call(`{"mode":"recently_received","category":"túi"}`); result.IsError {
		t.Fatal(result.Text)
	}
	if result := call(`{"mode":"wrong","category":"túi"}`); !result.IsError {
		t.Fatal("malformed mode unexpectedly succeeded")
	}
	if engine.HasRecentArrivalLookup(t.Context(), &p) || len(engine.TakeRecentArrivalSKUs(t.Context(), &p)) != 0 {
		t.Fatal("malformed mode retained earlier evidence or candidates")
	}

	failUpstream = true
	if result := call(`{"mode":"recently_received","category":"túi"}`); !result.IsError {
		t.Fatal("unavailable ERP unexpectedly succeeded")
	}
	if !engine.HasRecentArrivalLookup(t.Context(), &p) || !engine.HasUnansweredLookup(t.Context(), &p) {
		t.Fatal("authorized unavailable lookup did not preserve handover evidence")
	}
	if len(engine.TakeRecentArrivalSKUs(t.Context(), &p)) != 0 {
		t.Fatal("failed lookup authorized photos")
	}
}
