package orderactions

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

type numberedOrderERP struct {
	orders      map[string]map[string]any
	written     []string
	customerID  int64
	unknownNext bool
	// apiStatus is what the order API returns for a code whose model row has
	// another TRANG_THAI.
	apiStatus map[string]string
}

func (erp *numberedOrderERP) SearchCustomEndpointWithBodyContext(_ context.Context, endpoint string, body any) ([]map[string]any, error) {
	code, _ := body.(map[string]any)["SO_DON_HANG"].(string)
	row, ok := erp.orders[code]
	if endpoint != cloudifyorders.DefaultOrdersEndpoint {
		return nil, errors.New("unexpected ERP search")
	}
	if !ok {
		return []map[string]any{}, nil
	}
	return []map[string]any{{"id": row["id"], "SO_DON_HANG": code, "TRANG_THAI": erp.apiStatus[code]}}, nil
}

func (erp *numberedOrderERP) CallKW(_ context.Context, model, method string, args []any, _ map[string]any) (json.RawMessage, error) {
	if model != "account.ex.don.dat.hang" || method != "search_read" {
		return nil, errors.New("unexpected ERP lookup")
	}
	parent := args[0].([]any)[1].([]any)[2].(string)
	rows := []map[string]any{}
	for code, row := range erp.orders {
		if code == parent || strings.HasPrefix(code, parent+"-") {
			rows = append(rows, row)
		}
	}
	return json.Marshal(rows)
}

func (erp *numberedOrderERP) WriteJSON(_ context.Context, method, endpoint string, body any) (json.RawMessage, error) {
	payload := body.(map[string]any)
	code, ok := payload["MA_HOA_DON"].(string)
	if _, leaked := payload[SupplementOrderParentField]; leaked || !ok || method != "POST" || endpoint != createEndpoint {
		return nil, errors.New("invalid ERP write")
	}
	erp.written = append(erp.written, code)
	if erp.unknownNext {
		erp.unknownNext = false
		return nil, context.DeadlineExceeded
	}
	if _, exists := erp.orders[code]; exists {
		return nil, errors.New("duplicate ERP order")
	}
	erp.orders[code] = map[string]any{"id": len(erp.written), "SO_DON_HANG": code, "KHACH_HANG_ID": []any{erp.customerID, "S062"}, "TRANG_THAI": "1", "TRANG_THAI_DUYET": "1"}
	return json.Marshal(map[string]any{"data": map[string]any{"MA_HOA_DON": code}})
}

func TestDailyOrderParentSequence(t *testing.T) {
	testDatabase(t)
	if err := db.DB.AutoMigrate(&models.ChatOrderFamily{}, &models.ChatOrderNumber{}); err != nil {
		t.Fatal(err)
	}
	erp := &numberedOrderERP{}
	beforeMidnight := time.Date(2026, 12, 10, 16, 59, 59, 0, time.UTC)
	afterMidnight := beforeMidnight.Add(time.Second)
	allocate := func(tenant string, customer int64, now time.Time, want string) {
		t.Helper()
		if got, err := dailyOrderParent(t.Context(), db.DB, erp, tenant, customer, now); err != nil || got != want {
			t.Errorf("customer %d at %v got %q, %v; want %s", customer, now, got, err, want)
		}
	}
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() { allocate("tenant", 62, beforeMidnight, "DH0001") })
	}
	wg.Wait()
	allocate("tenant", 84, beforeMidnight, "DH0002")
	allocate("tenant", 120, afterMidnight, "DH0003")
	allocate("tenant", 62, afterMidnight, "DH0004")
	allocate("tenant", 62, beforeMidnight, "DH0001")
	allocate("another-tenant", 62, afterMidnight, "DH0001")
	erp.orders = map[string]map[string]any{"DH0005-2": {"SO_DON_HANG": "DH0005-2"}}
	allocate("tenant", 72, afterMidnight, "DH0006")
}

func TestCommitNumberedOrderFamily(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	testDatabase(t)
	if err := db.DB.AutoMigrate(&models.CachedCustomer{}, &models.ChatOrderFamily{}, &models.ChatOrderNumber{}); err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Create(&models.CachedCustomer{ID: "customer", TenantID: "tenant", ERP_ID: 62, MA: "S062"}).Error; err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	previous := db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = previous; client.Close() })
	erp := &numberedOrderERP{orders: make(map[string]map[string]any), customerID: 62}
	confirm := func(parent, status, code string, writes int) {
		t.Helper()
		payload, _ := json.Marshal(map[string]any{SupplementOrderParentField: parent})
		action := &models.OrderAction{TenantID: "tenant", Kind: KindCreate, WorkKey: "test-chat", ZaloUserID: "customer", CustomerCode: "S062", CustomerERPMA: "S062", OrderCode: parent, Payload: string(payload)}
		if err := Save(t.Context(), action); err != nil {
			t.Fatal(err)
		}
		got, err := Commit(t.Context(), action.ID, action.ZaloUserID, erp, allowCommit)
		if err != nil || got.Status != status || (code != "" && got.OrderCode != code) || len(erp.written) != writes {
			t.Fatalf("commit=%+v, err=%v, written=%v; want %s %s, %d writes", got, err, erp.written, status, code, writes)
		}
	}
	confirm("", StatusDone, "DH0001", 1)
	confirm("", StatusFamilyPending, "", 1)
	erp.orders["DH0001"]["TRANG_THAI_DUYET"] = "2"
	confirm("", StatusDone, "DH0001-2", 2)
	confirm("DH0001", StatusFamilyPending, "", 2)
	erp.orders["DH0001-2"]["TRANG_THAI_DUYET"] = "2"
	confirm("DH0001", StatusDone, "DH0001-3", 3)
	erp.orders["DH0001-3"]["TRANG_THAI_DUYET"] = "2"
	erp.unknownNext = true
	confirm("", StatusUnknown, "DH0001-4", 4)
	confirm("", StatusFamilyChanged, "", 4)
}

// An order cancelled by hand on Cloudify whose model row has no known status
// must not stop the customer's next order of the day.
func TestCommitAfterCancelledOrderWithoutModelStatus(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	previous := db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = previous; client.Close() })
	for _, tc := range []struct {
		name      string
		model     any
		api, want string
	}{
		{"empty in the model", false, "3", StatusDone},
		{"other spelling in the model", "Huỷ bỏ", "3", StatusDone},
		{"still pending in the order API", false, "1", StatusFamilyPending},
		{"unknown in both", false, "", StatusFamilyChanged},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testDatabase(t)
			if err := db.DB.AutoMigrate(&models.CachedCustomer{}, &models.ChatOrderFamily{}, &models.ChatOrderNumber{}); err != nil {
				t.Fatal(err)
			}
			if err := db.DB.Create(&models.CachedCustomer{ID: "customer", TenantID: "tenant", ERP_ID: 62, MA: "S062"}).Error; err != nil {
				t.Fatal(err)
			}
			erp := &numberedOrderERP{orders: map[string]map[string]any{}, customerID: 62, apiStatus: map[string]string{"DH0001": tc.api}}
			order := func() (Outcome, models.OrderAction) {
				t.Helper()
				payload, _ := json.Marshal(map[string]any{SupplementOrderParentField: ""})
				action := &models.OrderAction{TenantID: "tenant", Kind: KindCreate, WorkKey: "test-chat", ZaloUserID: "customer", CustomerCode: "S062", CustomerERPMA: "S062", Payload: string(payload)}
				if err := Save(t.Context(), action); err != nil {
					t.Fatal(err)
				}
				got, err := Commit(t.Context(), action.ID, action.ZaloUserID, erp, allowCommit)
				if err != nil {
					t.Fatal(err)
				}
				var row models.OrderAction
				if err := db.DB.Take(&row, "id = ?", action.ID).Error; err != nil {
					t.Fatal(err)
				}
				return got, row
			}
			if got, _ := order(); got.OrderCode != "DH0001" {
				t.Fatalf("first order = %+v", got)
			}
			erp.orders["DH0001"]["TRANG_THAI"] = tc.model
			got, row := order()
			if got.Status != tc.want || (tc.want == StatusDone && got.OrderCode != "DH0001-2") {
				t.Fatalf("next order = %+v, stored error %q; want %s", got, row.Error, tc.want)
			}
			if tc.want == StatusFamilyChanged && !strings.Contains(row.Error, "order DH0001: false") {
				t.Errorf("stored error %q does not name the status Cloudify returned", row.Error)
			}
		})
	}
}
