package promotions

import (
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestNewWebDealerSourceBoundsConnectionAndPrefix(t *testing.T) {
	source, err := NewWebDealerSource("user:secret@tcp(127.0.0.1:3306)/dealer?timeout=30s&readTimeout=2s&writeTimeout=0s&multiStatements=true&interpolateParams=true", "wp_")
	if err != nil {
		t.Fatal(err)
	}
	configured := source.(*webDealerSource)
	if configured.config.Timeout != webDealerTimeout || configured.config.ReadTimeout != 2*time.Second ||
		configured.config.WriteTimeout != webDealerTimeout || configured.config.MultiStatements || configured.config.InterpolateParams || !configured.config.ParseTime {
		t.Fatalf("unsafe config: %+v", configured.config)
	}
	if source, err := NewWebDealerSource(" ", "wp_"); source != nil || err != nil {
		t.Fatalf("blank DSN = %T, %v", source, err)
	}
	if _, err := NewWebDealerSource("user@tcp(localhost)/dealer", "wp_; DROP TABLE users"); !errors.Is(err, ErrSourceUnavailable) {
		t.Fatalf("unsafe prefix error = %v", err)
	}
	if strings.Contains(configured.selectRulesSQL(), "secret") || !strings.Contains(configured.selectRulesSQL(), "`wp_flhcm_discount_rules`") {
		t.Fatal("query leaked DSN or omitted quoted prefix")
	}
}

func TestWebDealerCustomerAndTimeParsing(t *testing.T) {
	serialized := `a:2:{i:0;s:17:"S098_1 - Hebi One";i:1;s:17:"S098_2 - Hebi Two";}`
	if got := parsePHPSerializedStrings(serialized); !reflect.DeepEqual(got, []string{"S098_1 - Hebi One", "S098_2 - Hebi Two"}) {
		t.Fatalf("serialized strings = %#v", got)
	}
	if got := parsePHPSerializedStrings(`a:2:{i:4;s:2:"A1";s:3:"key";s:2:"A2";}`); !reflect.DeepEqual(got, []string{"A1", "A2"}) {
		t.Fatalf("serialized strings with preserved keys = %#v", got)
	}
	if got := parsePHPSerializedStrings(`a:1:{i:0;s:4:"A1";}`); got != nil {
		t.Fatalf("invalid byte length accepted = %#v", got)
	}
	if got := normalizedCustomerCode(" S098_1 - Hebi One "); got != "S098_1" {
		t.Fatalf("customer code = %q", got)
	}
	parsed, ok := parseDealerTime("2026-12-03T09:15")
	if !ok || parsed.Format(time.RFC3339) != "2026-12-03T09:15:00+07:00" {
		t.Fatalf("dealer time = %v, %t", parsed, ok)
	}
	if zero, ok := parseDealerTime(""); !ok || !zero.IsZero() {
		t.Fatalf("open time = %v, %t", zero, ok)
	}
	if _, ok := parseDealerTime("2026/12/03"); ok {
		t.Fatal("invalid time accepted")
	}
}

func TestWebDealerRuleMapsAudienceTargetsAndStock(t *testing.T) {
	rule := &webDealerRule{id: 60215, code: " km-60215 ", name: " Mua 5 tặng 1 ", scope: "product", kind: "buy_gift",
		status: "active", usage: "multiple", starts: "2026-12-01T00:00", ends: "2027-01-01T00:00", eligibleUsers: "demo-login"}
	rule.conditions = []*webDealerCondition{{order: 0, code: "KM-60215-1", kind: "buy_product_gift_product", buyMode: "mixed", buyQuantity: 5, giftQuantity: 1,
		targets: []webDealerTarget{
			{role: "buy", id: "11", postType: "product_variation", status: "publish", sku: "sp-a", title: "Sản phẩm A", stockStatus: "instock"},
			{role: "gift", id: "12", postType: "product_variation", status: "publish", sku: "gift-1", title: "Quà 1", stockStatus: "outofstock"},
		}}}
	program, ok := rule.program(nil, map[string][]string{"demo-login": {"S043"}})
	if !ok || program.Source != SourceWebDealer || program.SourceID != "60215" || program.ProgramCode != "KM-60215" ||
		program.Audience == nil || program.Audience.AllCustomers || !reflect.DeepEqual(program.Audience.CustomerCodes, []string{"S043"}) || program.AudienceUnmapped {
		t.Fatalf("program identity/audience = %+v, ok=%t", program, ok)
	}
	condition := program.Conditions[0]
	if !condition.BuyQuantityPooled || !reflect.DeepEqual(condition.BuySKUs, []string{"SP-A"}) ||
		!reflect.DeepEqual(condition.GiftSKUs, []string{"GIFT-1"}) || condition.GiftStockState != "unavailable" || !condition.RequiresConfirmation {
		t.Fatalf("condition = %+v", condition)
	}
	if program.SKUNames["GIFT-1"] != "Quà 1" {
		t.Fatalf("SKU names = %+v", program.SKUNames)
	}
}

func TestWebDealerComboExpandsVariableSlotsAndDiscounts(t *testing.T) {
	rule := &webDealerRule{id: 99, code: "COMBO", name: "Combo", scope: "product_combo", kind: "buy_discount", status: "active", usage: "multiple"}
	rule.conditions = []*webDealerCondition{{kind: "combo_buy_discount", targets: []webDealerTarget{
		{role: "buy", id: "20", postType: "product", status: "publish", title: "Màu"},
		{role: "buy", id: "21", postType: "product_variation", status: "publish", sku: "B", title: "B"},
		{role: "discount", id: "22", postType: "product_variation", status: "publish", sku: "C", title: "C", targetDiscount: 15},
	}}}
	variations := map[int64][]webDealerVariation{20: {
		{sku: "A2", title: "Màu 2", stockStatus: "instock"},
		{sku: "A1", title: "Màu 1", manageStock: "yes", stock: sql.NullFloat64{Float64: 2, Valid: true}},
	}}
	program, ok := rule.program(variations, nil)
	if !ok || !program.Audience.AllCustomers || len(program.Conditions) != 1 {
		t.Fatalf("combo = %+v, ok=%t", program, ok)
	}
	condition := program.Conditions[0]
	wantSlots := [][]string{{"A1", "A2"}, {"B"}}
	if !reflect.DeepEqual(condition.BuySlots, wantSlots) || condition.DiscountPercentBySKU["C"] != 15 || !condition.RequiresConfirmation {
		t.Fatalf("combo condition = %+v", condition)
	}
}

func TestWebDealerFailsClosedForAudienceAndPartialRules(t *testing.T) {
	rule := &webDealerRule{id: 1, code: "GIFT", name: "Gift", scope: "invoice", kind: "gift_product", status: "active",
		eligibleUsers: "unknown", conditions: []*webDealerCondition{{kind: "invoice_gift", minInvoice: 500000, giftQuantity: 1,
			targets: []webDealerTarget{{role: "gift", id: "2", postType: "product_variation", status: "publish", sku: "GIFT"}}}}}
	program, ok := rule.program(nil, nil)
	if !ok || !program.AudienceUnmapped || program.Audience.AllCustomers || len(program.Audience.CustomerCodes) != 0 {
		t.Fatalf("unmapped audience failed open: %+v, ok=%t", program.Audience, ok)
	}
	rule.conditions[0].targets[0].sku = ""
	if _, ok := rule.program(nil, nil); ok {
		t.Fatal("partial target rule was accepted")
	}
}

func TestWebDealerConditionKinds(t *testing.T) {
	target := func(role, id, sku string) webDealerTarget {
		return webDealerTarget{role: role, id: id, postType: "product", status: "publish", sku: sku, stockStatus: "instock", targetDiscount: 15}
	}
	buy, buyTwo := target("buy", "1", "A"), target("buy", "2", "B")
	gift, discount, discounted := target("gift", "3", "GIFT"), target("discount", "4", "DISC"), target("discounted", "4", "DISC")
	for _, test := range []struct {
		scope, kind string
		condition   webDealerCondition
	}{
		{"invoice", "invoice_discount", webDealerCondition{kind: "invoice_discount", minInvoice: 500, discountValue: 20, discountType: "percent"}},
		{"invoice", "gift_product", webDealerCondition{kind: "invoice_gift", minInvoice: 500, giftQuantity: 2, targets: []webDealerTarget{gift}}},
		{"invoice", "product_discount", webDealerCondition{kind: "invoice_product_discount", minInvoice: 500, discountValue: 20, discountType: "percent", targets: []webDealerTarget{discounted}}},
		{"product", "buy_discount", webDealerCondition{kind: "buy_product_discount_product", buyQuantity: 2, discountQuantity: 1, discountValue: 20, discountType: "percent", targets: []webDealerTarget{buy, discount}}},
		{"product", "buy_gift", webDealerCondition{kind: "buy_product_gift_product", buyQuantity: 2, giftQuantity: 1, targets: []webDealerTarget{buy, gift}}},
		{"product_combo", "buy_discount", webDealerCondition{kind: "combo_buy_discount", discountValue: 999, targets: []webDealerTarget{buy, buyTwo, discount}}},
		{"product_combo", "buy_gift", webDealerCondition{kind: "combo_buy_gift", targets: []webDealerTarget{buy, buyTwo, gift}}},
	} {
		t.Run(test.condition.kind, func(t *testing.T) {
			rule := &webDealerRule{id: 42, name: "Valid rule", scope: test.scope, kind: test.kind, status: "active",
				conditions: []*webDealerCondition{&test.condition}}
			program, ok := rule.program(nil, nil)
			if !ok || program.ProgramCode != "KM-00042" || program.Conditions[0].ConditionCode != "KM-00042" {
				t.Fatalf("expected valid rule: %+v, %t", program, ok)
			}
			if test.condition.kind == "combo_buy_discount" && (program.Conditions[0].DiscountValue != 0 || program.Conditions[0].DiscountPercentBySKU["DISC"] != 15) {
				t.Fatalf("combo used the condition-wide value: %+v", program.Conditions[0])
			}
			if test.condition.kind == "combo_buy_gift" && program.Conditions[0].GiftQuantity != 1 {
				t.Fatalf("combo did not default to one gift: %+v", program.Conditions[0])
			}
		})
	}
}

func TestWebDealerBuySetsAndComboAllocation(t *testing.T) {
	condition := Condition{BuyQuantity: 3, BuySKUs: []string{"A", "B"}}
	quantities := map[string]int{"A": 2, "B": 2}
	if sets, missing := webDealerBuySets(condition, quantities); sets != 0 || missing != 1 {
		t.Fatalf("same SKU: %d sets, missing %d", sets, missing)
	}
	condition.BuyQuantityPooled = true
	if sets, missing := webDealerBuySets(condition, quantities); sets != 1 || missing != 0 {
		t.Fatalf("mixed SKUs: %d sets, missing %d", sets, missing)
	}
	slots := [][]string{{"A", "B"}, {"A"}}
	if webDealerMatchesCombo(slots, map[string]int{"A": 1}) || !webDealerMatchesCombo(slots, map[string]int{"A": 1, "B": 1}) {
		t.Fatal("combo must allocate one purchased unit to each slot")
	}
}
