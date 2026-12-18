package handlers

import (
	"strings"
	"testing"
)

func TestMatchMemoryCustomers(t *testing.T) {
	customers := []memoryCustomerRow{
		{Code: "S084", Name: "Nguyễn Thị Thuần", Phone: "0909 123 456"},
		{Code: "S310", Name: "Trần Văn Thuần Phát"},
		{Code: "S500", Name: "Cửa hàng Thuận An"}, // "Thuận" folds like "Thuần": a name match too
		{Code: "S777", Name: "Lê Văn Minh", Phone: "+84 912 345 678"},
	}
	groups := []memoryGroupRow{
		{ID: "g1", Name: "Shop Chị Thuần 🛵", Codes: []string{"S084"}, Yours: true},
		{ID: "g2", Name: "Nhóm Minh Q7", Codes: []string{"S777"}},
	}
	codes := func(list []memoryCustomer) string {
		var out []string
		for _, m := range list {
			out = append(out, m.Code+":"+m.Match)
		}
		return strings.Join(out, ",")
	}

	// The staff member's own customer comes first, then the closest names.
	got := matchMemoryCustomers(parseMemoryHints([]string{" Thuần ", "thuan"}), customers, groups)
	if codes(got) != "S084:crm_group,S500:name,S310:name" || !got[0].Yours || got[0].Group != "Shop Chị Thuần 🛵" ||
		got[0].Name != "Nguyễn Thị Thuần" || got[0].Hint != "Thuần" {
		t.Fatalf("Thuần = %+v", got)
	}
	// "Shop" is not a name word: the group is found by its name.
	if got := matchMemoryCustomers(parseMemoryHints([]string{"Shop Chị Thuần"}), customers, groups); codes(got) != "S084:crm_group" {
		t.Fatalf("Shop Chị Thuần = %+v", got)
	}
	// A phone number and a code are exact.
	if got := matchMemoryCustomers(parseMemoryHints([]string{"0912.345.678"}), customers, groups); codes(got) != "S777:phone" {
		t.Fatalf("phone = %+v", got)
	}
	if got := matchMemoryCustomers(parseMemoryHints([]string{"s310"}), customers, groups); codes(got) != "S310:code" {
		t.Fatalf("code = %+v", got)
	}
	// Nothing to match on.
	if got := matchMemoryCustomers(parseMemoryHints([]string{"", "shop", "Hoa"}), customers, groups); len(got) != 0 {
		t.Fatalf("no match = %+v", got)
	}
	if n := len(parseMemoryHints([]string{"a1", "b2", "c3", "d4", "e5", "f6"})); n != memoryCustomerHints {
		t.Fatalf("hints kept = %d", n)
	}
}
