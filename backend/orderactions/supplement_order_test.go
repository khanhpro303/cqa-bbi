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
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

type numberedOrderERP struct {
	orders      map[string]map[string]any
	written     []string
	customerID  int64
	unknownNext bool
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
	erp.orders[code] = map[string]any{"SO_DON_HANG": code, "KHACH_HANG_ID": []any{erp.customerID, "S062"}, "TRANG_THAI": "1", "TRANG_THAI_DUYET": "1"}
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
	// The first order is still waiting for approval.
	confirm("", StatusDone, "DH0001-2", 2)
	// Cancelled by hand, and Cloudify returns no status the app knows.
	erp.orders["DH0001-2"]["TRANG_THAI"] = false
	confirm("DH0001", StatusDone, "DH0001-3", 3)
	// Deleted on Cloudify: its code is never given again.
	delete(erp.orders, "DH0001-3")
	confirm("", StatusDone, "DH0001-4", 4)
	for code := range erp.orders {
		delete(erp.orders, code)
	}
	confirm("", StatusDone, "DH0001-5", 5)
	erp.unknownNext = true
	confirm("", StatusUnknown, "DH0001-6", 6)
	confirm("", StatusFamilyChanged, "", 6)
}
