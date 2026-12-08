package salesmissions

import (
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// The user's example: the whole FF818 Storm III line in two colours, sold
// to one customer between 1,700k and a 1,500k floor.
func ff818Line(whole bool) models.SalesMission {
	m := ff800()
	m.Title, m.LotMode, m.LineCode, m.SKU = "Đi lô FF818 Storm III", LotLine, "SP818", "SP818"
	m.ProductName, m.WholeLot, m.Quantity = "LS2 FF818 Storm III", whole, 30
	m.LotColors = []string{"Đen nhám", "Trắng"}
	m.LotItems = []LotItem{
		{SKU: "FF818-DN-M", Color: "Đen nhám", Size: "M", Quantity: 10, Price: 2_000_000},
		{SKU: "FF818-DN-L", Color: "Đen nhám", Size: "L", Quantity: 12, Price: 2_000_000},
		{SKU: "FF818-TR-L", Color: "Trắng", Size: "L", Quantity: 8, Price: 2_100_000},
	}
	return m
}

func TestLineBriefListsTheLotWithoutTheFloor(t *testing.T) {
	brief := Brief(ff818Line(false), time.UTC)
	for _, want := range []string{"cả dòng, mã dòng SP818", "Lô: 30 cái, được bán một phần lô", "Màu trong lô: Đen nhám, Trắng",
		"- FF818-DN-L: Đen nhám / L: 12 cái", "- FF818-TR-L: Trắng / L: 8 cái", "2.000.000đ đến 2.100.000đ", "items"} {
		if !strings.Contains(brief, want) {
			t.Errorf("brief lacks %q:\n%s", want, brief)
		}
	}
	if MentionsPrice(brief, 1_500_000) {
		t.Fatalf("brief mentions the floor:\n%s", brief)
	}
	if strings.Contains(Brief(ff818Line(true), time.UTC), "items") {
		t.Fatalf("a whole lot asks for items")
	}
}

func TestAgreedItems(t *testing.T) {
	// SKU lot: nothing to resolve.
	if items, qty, _, ok := AgreedItems(ff800(), 100, nil); !ok || qty != 100 || items != nil {
		t.Fatalf("sku lot: %v %d %v", items, qty, ok)
	}
	whole := ff818Line(true)
	if items, qty, _, ok := AgreedItems(whole, 30, nil); !ok || qty != 30 || len(items) != 3 {
		t.Fatalf("whole lot: %v %d", items, qty)
	}
	part := ff818Line(false)
	if _, _, d, ok := AgreedItems(part, 12, nil); ok || d.Code != "items_required" {
		t.Fatalf("partial without items: %+v", d)
	}
	// By SKU and by colour + size; the same SKU twice adds up.
	items, qty, _, ok := AgreedItems(part, 0, []ItemPick{{SKU: "ff818-dn-m", Quantity: 4}, {Color: "trắng", Size: "L", Quantity: 8}, {SKU: "FF818-DN-M", Quantity: 1}})
	if !ok || qty != 13 || len(items) != 2 || items[0].SKU != "FF818-DN-M" || items[0].Quantity != 5 || items[1].SKU != "FF818-TR-L" || items[1].Price != 2_100_000 {
		t.Fatalf("partial: %+v %d %v", items, qty, ok)
	}
	for name, c := range map[string]struct {
		qty   int
		picks []ItemPick
		code  string
	}{
		"not in lot":     {0, []ItemPick{{SKU: "FF818-XX", Quantity: 1}}, "item_not_in_lot"},
		"ambiguous":      {0, []ItemPick{{Color: "Đen nhám", Quantity: 1}}, "item_not_in_lot"},
		"over the lot":   {0, []ItemPick{{SKU: "FF818-TR-L", Quantity: 9}}, "item_over_lot"},
		"zero":           {0, []ItemPick{{SKU: "FF818-TR-L"}}, "invalid_quantity"},
		"total mismatch": {5, []ItemPick{{SKU: "FF818-TR-L", Quantity: 4}}, "items_total_mismatch"},
	} {
		if _, _, d, ok := AgreedItems(part, c.qty, c.picks); ok || d.Code != c.code {
			t.Errorf("%s: %+v", name, d)
		}
	}
	// A whole lot taken in part is refused by the usual rule.
	items, qty, _, ok = AgreedItems(whole, 0, []ItemPick{{SKU: "FF818-TR-L", Quantity: 8}})
	if !ok || qty != 8 {
		t.Fatalf("whole lot picks: %v %d", items, qty)
	}
	if d := DecideAgreement(whole, 1_700_000, qty, "t", time.Now()); d.Allowed || d.Code != "whole_lot" {
		t.Fatalf("whole lot split: %+v", d)
	}
}

func TestSizeAvailability(t *testing.T) {
	sizes := []LotOption{{Value: "M"}, {Value: "L"}, {Value: "XL"}}
	skus := map[string][]string{
		"m": {"A", "A_DK", "B"},
		"l": {"C"},
	}
	stock := map[string]pkg.SKUWarehouseStock{
		"A":    {Rows: []pkg.WarehouseQty{{Warehouse: "KHO-TONG", Available: 10}, {Warehouse: "Kho HN", Available: 4}}},
		"A_DK": {Rows: []pkg.WarehouseQty{{Warehouse: "Kho HN", Available: 3}}},
		"B":    {Rows: []pkg.WarehouseQty{{Warehouse: "Kho HN", Available: 2}, {Warehouse: "Kho NG", Available: 5}}},
	}
	setSizeAvailability(sizes, skus, stock, NewWarehouseRule([]string{"Kho HN"}))
	if sizes[0].Available == nil || *sizes[0].Available != 9 {
		t.Fatal("M must total the matching SKUs and copy stock in Kho HN")
	}
	if sizes[1].Available != nil {
		t.Fatal("L must be unknown when its stock was not read")
	}
	if sizes[2].Available == nil || *sizes[2].Available != 0 {
		t.Fatal("XL must show zero when no SKU matches the selected colors")
	}
}

func TestWarehouseRule(t *testing.T) {
	stock := map[string]pkg.SKUWarehouseStock{
		"A":    {Rows: []pkg.WarehouseQty{{Warehouse: "KHO-TONG", Available: 5}, {Warehouse: "Kho NG", Available: 7}, {Warehouse: "Kho HN", Available: -2}}},
		"A_DK": {Rows: []pkg.WarehouseQty{{Warehouse: "1.KHO-TONG", Available: 3}}},
	}
	if v, ok := UsableStock(stock, NewWarehouseRule(nil), "A", "A_DK"); !ok || v != 8 {
		t.Fatalf("main warehouse: %v %v", v, ok)
	}
	if v, ok := UsableStock(stock, NewWarehouseRule([]string{"kho ng", "Kho HN"}), "A", "A_DK"); !ok || v != 7 {
		t.Fatalf("chosen warehouses: %v %v", v, ok)
	}
	if _, ok := UsableStock(stock, NewWarehouseRule(nil), "A", "B"); ok {
		t.Fatalf("unknown SKU counted")
	}
}
