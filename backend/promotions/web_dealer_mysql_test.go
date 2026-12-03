package promotions

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestWebDealerReadOnlySourceAndSnapshotMySQL(t *testing.T) {
	store, tenant := setupPromotionTestDB(t)
	ctx := context.Background()
	if err := store.AutoMigrate(&models.WebDealerPromotionSync{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		store.Where("tenant_id = ?", tenant).Delete(&models.WebDealerPromotionSync{})
	})
	prefix := "wd_" + tenant[:8] + "_"
	source, err := NewWebDealerSource(os.Getenv("CQA_TEST_MYSQL_DSN"), prefix)
	if err != nil {
		t.Fatal(err)
	}
	service := NewWebDealer(store, source, tenant)
	if _, err := service.Refresh(ctx, tenant); !errors.Is(err, ErrWebDealerNotReady) {
		t.Fatalf("missing tables refresh: %v", err)
	}
	if lookup, err := service.Lookup(ctx, tenant, LookupRequest{}); err != nil || lookup.State != StateNotReady {
		t.Fatalf("missing tables lookup: %+v, %v", lookup, err)
	}

	tables := map[string]string{
		"posts": `ID BIGINT PRIMARY KEY, post_type VARCHAR(40), post_status VARCHAR(16), post_title TEXT,
			post_parent BIGINT DEFAULT 0, menu_order INT DEFAULT 0, post_date DATETIME DEFAULT CURRENT_TIMESTAMP`,
		"flhcm_discount_rules": `post_id BIGINT PRIMARY KEY, program_code TEXT, program_name TEXT, promotion_scope VARCHAR(32),
			promotion_type VARCHAR(32), status VARCHAR(16), starts_at VARCHAR(16), ends_at VARCHAR(16), usage_mode VARCHAR(16), warn_if_used TINYINT,
			multiply_discount_quantity TINYINT, multiply_gift_quantity TINYINT, exclude_other_promotions TINYINT, eligible_users TEXT, note TEXT`,
		"flhcm_discount_conditions": `post_id BIGINT, sort_order INT, condition_code TEXT, condition_type VARCHAR(64), min_invoice_amount DOUBLE,
			buy_quantity BIGINT, buy_quantity_mode VARCHAR(16), gift_quantity BIGINT, discount_quantity BIGINT, discount_value DOUBLE,
			discount_type VARCHAR(16), buy_target_type VARCHAR(32), gift_target_type VARCHAR(32), discount_target_type VARCHAR(32),
			discounted_target_type VARCHAR(32), PRIMARY KEY (post_id, sort_order)`,
		"flhcm_discount_targets": `post_id BIGINT, condition_order INT, target_role VARCHAR(16), sort_order INT, target_id TEXT, target_discount DOUBLE,
			PRIMARY KEY (post_id, condition_order, target_role, sort_order)`,
		"postmeta": `post_id BIGINT, meta_key VARCHAR(80), meta_value TEXT`,
		"users":    `ID BIGINT PRIMARY KEY, user_login VARCHAR(60)`,
		"usermeta": `user_id BIGINT, meta_key VARCHAR(80), meta_value TEXT`,
	}
	for table, definition := range tables {
		name := prefix + table
		if err := store.Exec("CREATE TABLE `" + name + "` (" + definition + ")").Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { store.Exec("DROP TABLE IF EXISTS `" + name + "`") })
	}
	for _, query := range []string{
		`INSERT INTO {wp}posts (ID, post_type, post_status, post_title, post_parent) VALUES
			(1,'flhcm_discount_rule','publish','Giảm theo hóa đơn',0), (2,'flhcm_discount_rule','publish','Mua tặng',0),
			(3,'flhcm_discount_rule','publish','Khách chưa ánh xạ',0), (4,'flhcm_discount_rule','publish','Chương trình sau',0),
			(5,'flhcm_discount_rule','draft','Bản nháp',0), (6,'flhcm_discount_rule','publish','Thiếu điều kiện',0),
			(10,'product','publish','Hàng mua',0),
			(11,'product_variation','publish','Hàng mua xanh',10), (12,'product_variation','draft','Hàng mua đỏ',10),
			(13,'product','publish','Quà ẩn khỏi danh mục',0)`,
		`INSERT INTO {wp}flhcm_discount_rules (post_id, program_code, program_name, promotion_scope, promotion_type, status, eligible_users, starts_at, multiply_gift_quantity) VALUES
			(1,'SAME','Giảm hóa đơn','invoice','invoice_discount','active',NULL,NULL,0),
			(2,'BUY','Mua tặng','product','buy_gift','active','phone-first; phone-second',NULL,1),
			(3,'UNMAPPED','Khách chưa ánh xạ','invoice','invoice_discount','active','; ;',NULL,0),
			(4,'NEXT','Chương trình sau','invoice','invoice_discount','active',NULL,'2099-01-01T10:00',0),
			(5,'DRAFT','Bản nháp','invoice','invoice_discount','active',NULL,NULL,0),
			(6,'MALFORMED','Thiếu điều kiện','product','buy_discount','active',NULL,NULL,0)`,
		`INSERT INTO {wp}flhcm_discount_conditions (post_id, sort_order, condition_code, condition_type,
			min_invoice_amount,buy_quantity,buy_quantity_mode,gift_quantity,discount_quantity,discount_value,discount_type,buy_target_type,gift_target_type) VALUES
			(1,0,'SAME-1','invoice_discount',500000,NULL,NULL,NULL,NULL,5,'percent',NULL,NULL),
			(1,1,'SAME-2','invoice_discount',1000000,NULL,NULL,NULL,NULL,10,'percent',NULL,NULL),
			(2,0,'BUY-1','buy_product_gift_product',NULL,5,'same_sku',1,NULL,NULL,NULL,'product','product'),
			(3,0,'UNMAPPED-1','invoice_discount',500000,NULL,NULL,NULL,NULL,10,'percent',NULL,NULL),
			(4,0,'NEXT-1','invoice_discount',500000,NULL,NULL,NULL,NULL,15,'percent',NULL,NULL),
			(5,0,'DRAFT-1','invoice_discount',500000,NULL,NULL,NULL,NULL,20,'percent',NULL,NULL),
			(6,0,'MALFORMED-1','buy_product_discount_product',NULL,1,NULL,NULL,1,0,'amount',NULL,NULL)`,
		`INSERT INTO {wp}flhcm_discount_targets VALUES (2,0,'buy',0,'10',NULL),(2,0,'gift',0,'13',NULL)`,
		`INSERT INTO {wp}postmeta VALUES (10,'_sku','PARENT'),(11,'_sku','BLUE'),(12,'_sku','RED'),
			(13,'_sku','GIFT'),(13,'_stock_status','instock'),(13,'_stock','25'),(13,'_manage_stock','yes'),
			(13,'_flhcm_discount_hide_storefront','yes')`,
		`INSERT INTO {wp}users VALUES (1,'phone-first'),(2,'phone-second')`,
		`INSERT INTO {wp}usermeta VALUES (1,'kv_customer_code','S052 - Hãng A'),
			(2,'kv_customer_code_list','a:2:{i:0;s:6:"S098_1";i:1;s:6:"S098_2";}')`,
	} {
		if err := store.Exec(strings.ReplaceAll(query, "{wp}", prefix)).Error; err != nil {
			t.Fatal(err)
		}
	}
	mini := New(store, fetchFunc(func(context.Context, []string) ([]Program, error) {
		return []Program{{ProgramCode: "SAME", StartsAt: time.Now().Add(-time.Hour), EndsAt: time.Now().Add(time.Hour),
			Conditions: []Condition{{GiftQuantity: 1}}}}, nil
	})).ForTenant(tenant)
	if _, err := mini.Refresh(ctx, tenant); err != nil {
		t.Fatal(err)
	}
	if err := mini.SaveApprovals(ctx, tenant, []Approval{{ProgramCode: "SAME", AllCustomers: true}}, nil); err != nil {
		t.Fatal(err)
	}
	if count, err := service.Refresh(ctx, tenant); err != nil || count != 4 {
		t.Fatalf("synced %d Web Dealer programs: %v", count, err)
	}
	subtotal := int64(1100000)
	lookup, err := service.Lookup(ctx, tenant, LookupRequest{CustomerCode: "S098_2", SubtotalVND: &subtotal, Items: []Item{{SKU: "BLUE", Quantity: 10}}})
	if err != nil || lookup.State != StateCurrent || len(lookup.Programs) != 2 || lookup.IncompleteCount != 0 {
		t.Fatalf("dealer lookup: %+v, %v", lookup, err)
	}
	invoice, gift := lookup.Programs[0], lookup.Programs[1]
	if invoice.Source != SourceWebDealer || *invoice.Conditions[0].ThresholdMet || !*invoice.Conditions[1].ThresholdMet {
		t.Fatalf("Web Dealer selected the wrong invoice tier: %+v", invoice)
	}
	if conditions := gift.Conditions; len(conditions) != 1 || conditions[0].EarnedGiftQuantity == nil || *conditions[0].EarnedGiftQuantity != 2 ||
		conditions[0].GiftSKUs[0] != "GIFT" || conditions[0].BuySKUs[0] != "BLUE" || gift.Audience != nil {
		t.Fatalf("Web Dealer gift lookup: %+v", gift)
	}
	if other, err := service.Lookup(ctx, tenant, LookupRequest{CustomerCode: "S098"}); err != nil || len(other.Programs) != 1 {
		t.Fatalf("partial customer code exposed private rule: %+v, %v", other, err)
	}
	if crm, err := service.Lookup(ctx, tenant, LookupRequest{IncludeUpcoming: true}); err != nil || len(crm.Programs) != 4 ||
		!crm.Programs[2].AudienceUnmapped || crm.IncompleteCount != 1 {
		t.Fatalf("CRM catalog: %+v, %v", crm, err)
	}
	if mainCatalog, err := mini.Lookup(ctx, tenant, LookupRequest{CustomerCode: "S098_2"}); err != nil || len(mainCatalog.Programs) != 1 ||
		mainCatalog.Programs[0].Source != SourceMiniApp {
		t.Fatalf("Mini App snapshot was overwritten: %+v, %v", mainCatalog, err)
	}
	if err := store.Exec("DROP TABLE `" + prefix + "flhcm_discount_targets`").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.Refresh(ctx, tenant); !errors.Is(err, ErrWebDealerNotReady) {
		t.Fatalf("missing schema: %v", err)
	}
	if latest, err := service.Lookup(ctx, tenant, LookupRequest{CustomerCode: "S098_2"}); err != nil || latest.State != StateNotReady || len(latest.Programs) != 0 {
		t.Fatalf("AI received stale programs: %+v, %v", latest, err)
	}
	if latest, err := service.Lookup(ctx, tenant, LookupRequest{IncludeUpcoming: true, IncludeStale: true}); err != nil || latest.State != StateNotReady || len(latest.Programs) != 4 {
		t.Fatalf("CRM did not retain prior programs: %+v, %v", latest, err)
	}
	if serialized, err := json.Marshal(invoice); err != nil || strings.Contains(string(serialized), "0001-01-01") {
		t.Fatalf("invalid open bounds in JSON: %s, %v", serialized, err)
	}
}
