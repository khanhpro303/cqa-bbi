package handlers

import (
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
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
	// The ERP and the CRM can carry the name in the code: one customer, once.
	labelled := []memoryCustomerRow{{Code: "S310 - Shop Phát", Name: "Trần Văn Thuần Phát"}}
	linked := []memoryGroupRow{{ID: "g3", Name: "Nhóm Phát", Codes: []string{"S310 - Shop Phát"}, Yours: true}}
	for _, hint := range []string{"s310", "S310 - Shop Phát", "Phát"} {
		if got := matchMemoryCustomers(parseMemoryHints([]string{hint}), labelled, linked); len(got) != 1 || got[0].Code != "S310" || !got[0].Yours {
			t.Fatalf("labelled code by %q = %+v", hint, got)
		}
	}
	// Nothing to match on.
	if got := matchMemoryCustomers(parseMemoryHints([]string{"", "shop", "Hoa"}), customers, groups); len(got) != 0 {
		t.Fatalf("no match = %+v", got)
	}
	if n := len(parseMemoryHints([]string{"a1", "b2", "c3", "d4", "e5", "f6"})); n != memoryCustomerHints {
		t.Fatalf("hints kept = %d", n)
	}
}

// What staff teach an Internbot in their own chat is kept, although the orders
// and complaints of its draft are simulated.
func TestOnlyTrying(t *testing.T) {
	staff := &engine.MemoryStaff{StaffID: "staff-1"}
	for name, c := range map[string]struct {
		p    engine.GroupPermissionContext
		want bool
	}{
		"staff chat":                    {engine.GroupPermissionContext{StaffID: "staff-1"}, false},
		"test console":                  {engine.GroupPermissionContext{StaffID: "staff-1", DryRun: true}, true},
		"simulated turn":                {engine.GroupPermissionContext{StaffID: "staff-1", Simulate: true}, true},
		"staff on an Internbot":         {engine.GroupPermissionContext{MemoryStaff: staff, Simulate: true}, false},
		"staff on an Internbot, trying": {engine.GroupPermissionContext{MemoryStaff: staff, DryRun: true}, true},
	} {
		if got := onlyTrying(&c.p); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

// Editing a campaign keeps the customers the AI holds waiting, unless the edit
// moves the send to another group or hour.
func TestEditKeepsHeldCustomers(t *testing.T) {
	at := time.Date(2026, 12, 31, 2, 0, 0, 0, time.UTC)
	later := at.Add(time.Hour)
	previous := []models.CampaignSegment{{ID: "old", GroupID: "g1", ScheduleKind: "once", RunAt: &at, HeldCount: 1, HeldCodes: models.JSONStringSlice{"S084"}}}
	for name, c := range map[string]struct {
		next models.CampaignSegment
		want int
	}{
		"same group and hour": {models.CampaignSegment{GroupID: "g1", ScheduleKind: "once", RunAt: &at, NextRunAt: &at}, 1},
		"another hour":        {models.CampaignSegment{GroupID: "g1", ScheduleKind: "once", RunAt: &later, NextRunAt: &later}, 0},
		"another group":       {models.CampaignSegment{GroupID: "g2", ScheduleKind: "once", RunAt: &at, NextRunAt: &at}, 0},
	} {
		next := []models.CampaignSegment{c.next}
		preserveConsumedOfferSchedules(next, []campaignFormSegment{{ID: "old"}}, previous)
		if next[0].HeldCount != c.want || len(next[0].HeldCodes) != c.want || (next[0].NextRunAt == nil) != (c.want > 0) {
			t.Errorf("%s: %+v", name, next[0])
		}
	}
}
