package promotions

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestNormalizeApprovals(t *testing.T) {
	input := []Approval{
		{ProgramCode: " km2 ", CustomerCodes: []string{"s081", " s052 ", "S081"}},
		{ProgramCode: "km1", AllCustomers: true, RepeatGifts: true},
	}
	got, err := normalizeApprovals(input)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].ProgramCode != "KM1" || !got[0].AllCustomers || !got[0].RepeatGifts || got[1].ProgramCode != "KM2" ||
		!reflect.DeepEqual(got[1].CustomerCodes, []string{"S052", "S081"}) {
		t.Fatalf("approvals = %+v", got)
	}
	invalid := [][]Approval{
		{{ProgramCode: "km1"}},
		{{ProgramCode: "km1", AllCustomers: true, CustomerCodes: []string{"S052"}}},
		{{ProgramCode: "km1", AllCustomers: true}, {ProgramCode: " kM1 ", AllCustomers: true}},
		{{ProgramCode: "km1", CustomerCodes: []string{" "}}},
	}
	for _, input := range invalid {
		if _, err := normalizeApprovals(input); !errors.Is(err, ErrInvalidApprovals) {
			t.Errorf("input %+v returned %v", input, err)
		}
	}
}

func TestProgramVisibilityBoundariesAndPrivacy(t *testing.T) {
	now := time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC)
	programs := []Program{
		{ProgramCode: "MATCH", ProgramName: "Mũ tặng kèm", StartsAt: now, EndsAt: now.Add(time.Hour),
			Conditions: []Condition{{BuySKUs: []string{"X"}}}, SKUNames: map[string]string{"X": "Đồ bảo hộ"}},
		{ProgramCode: "END", ProgramName: "Mũ tặng kèm", StartsAt: now.Add(-time.Hour), EndsAt: now, Conditions: []Condition{{BuyQuantity: 1}}},
		{ProgramCode: "OTHER", StartsAt: now.Add(-time.Hour), EndsAt: now.Add(time.Hour), Conditions: []Condition{{BuyQuantity: 1}}},
		{ProgramCode: "FUTURE", StartsAt: now.Add(time.Second), EndsAt: now.Add(time.Hour), Conditions: []Condition{{BuyQuantity: 1}}},
		{ProgramCode: "EXPIRED", StartsAt: now.Add(-time.Hour), EndsAt: now.Add(-time.Second), Conditions: []Condition{{BuyQuantity: 1}}},
		{ProgramCode: "UNAPPROVED", StartsAt: now.Add(-time.Hour), EndsAt: now.Add(time.Hour), Conditions: []Condition{{BuyQuantity: 1}}},
	}
	approvals := []Approval{
		{ProgramCode: "MATCH", CustomerCodes: []string{"S052", "S081"}},
		{ProgramCode: "END", AllCustomers: true},
		{ProgramCode: "OTHER", CustomerCodes: []string{"S232"}},
		{ProgramCode: "FUTURE", AllCustomers: true},
		{ProgramCode: "EXPIRED", AllCustomers: true},
	}
	got := selectPrograms(programs, approvals, LookupRequest{CustomerCode: " s052 "}, now, true)
	if len(got) != 2 || got[0].ProgramCode != "MATCH" || got[1].ProgramCode != "END" || got[0].Audience != nil || got[1].Audience != nil {
		t.Fatalf("customer lookup = %+v", got)
	}
	got = selectPrograms(programs, approvals, LookupRequest{Search: "do bao ho"}, now, true)
	if len(got) != 1 || got[0].ProgramCode != "MATCH" || !reflect.DeepEqual(got[0].Audience.CustomerCodes, []string{"S052", "S081"}) {
		t.Fatalf("CRM lookup = %+v", got)
	}
	got = selectPrograms(programs, approvals, LookupRequest{CustomerCode: "S000", Search: "do bao ho"}, now, true)
	if len(got) != 0 {
		t.Fatalf("different customer lookup = %+v", got)
	}
}

func TestPendingProgramsOnlyIncludeUndecidedUnexpired(t *testing.T) {
	now := time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC)
	draft := Program{ProgramCode: "DRAFT", ProgramName: "Mũ tặng kèm", SourceStatus: "inactive",
		StartsAt: now.Add(time.Hour), EndsAt: now.Add(24 * time.Hour), Conditions: []Condition{{BuyQuantity: 1}},
		Audience: &Approval{ProgramCode: "DRAFT", CustomerCodes: []string{"S052"}},
	}
	approved := draft
	approved.ProgramCode = "APPROVED"
	expired := draft
	expired.ProgramCode, expired.StartsAt, expired.EndsAt = "EXPIRED", now.Add(-time.Hour), now.Add(-time.Second)
	other := draft
	other.ProgramCode, other.ProgramName = "OTHER", "Không khớp"
	got := selectPendingPrograms([]Program{draft, approved, expired, other},
		[]Approval{{ProgramCode: "APPROVED", AllCustomers: true}}, "mu tang kem", now)
	if len(got) != 1 || got[0].ProgramCode != "DRAFT" || got[0].Audience != nil || len(got[0].Conditions) != 1 {
		t.Fatalf("pending programs = %+v", got)
	}
}

func TestEvaluateMixAndGiftMultiplier(t *testing.T) {
	condition := Condition{BuyQuantity: 5, BuySKUs: []string{"A1", "A2"}, GiftQuantity: 1, GiftSKUs: []string{"B"}}
	items := []Item{{SKU: "a1", Quantity: 2}, {SKU: "A2", Quantity: 2}, {SKU: "other", Quantity: 1}}
	got := evaluate(condition, itemQuantities(items), nil, false, true)
	if got.Eligible == nil || *got.Eligible || got.MissingQuantity == nil || *got.MissingQuantity != 1 || got.EarnedGiftQuantity != nil {
		t.Fatalf("missing item = %+v", got)
	}
	items = append(items, Item{SKU: " a1 ", Quantity: 6})
	for _, repeat := range []bool{true, false} {
		got = evaluate(condition, itemQuantities(items), nil, repeat, true)
		want := 1
		if repeat {
			want = 2
		}
		if got.Eligible == nil || !*got.Eligible || got.EarnedGiftQuantity == nil || *got.EarnedGiftQuantity != want {
			t.Errorf("repeat=%t = %+v, want %d gifts", repeat, got, want)
		}
	}
	if got := evaluate(condition, itemQuantities(items), nil, true, false); got.EarnedGiftQuantity != nil {
		t.Fatalf("ambiguous program awarded gift = %+v", got)
	}
}

func TestEvaluateInvoiceAndUnconfirmedRules(t *testing.T) {
	condition := Condition{MinInvoiceAmount: 500000, GiftQuantity: 1, GiftSKUs: []string{"B"}}
	if got := evaluate(condition, nil, nil, false, true); got.Eligible != nil || got.EarnedGiftQuantity != nil {
		t.Fatalf("unknown subtotal = %+v", got)
	}
	amount := int64(499999)
	if got := evaluate(condition, nil, &amount, false, true); got.Eligible == nil || *got.Eligible {
		t.Fatalf("insufficient subtotal = %+v", got)
	}
	amount++
	if got := evaluate(condition, nil, &amount, false, true); got.Eligible == nil || !*got.Eligible || got.EarnedGiftQuantity == nil || *got.EarnedGiftQuantity != 1 {
		t.Fatalf("sufficient subtotal = %+v", got)
	}
	condition.RequiresConfirmation = true
	if got := evaluate(condition, nil, &amount, false, true); got.Eligible != nil || got.EarnedGiftQuantity != nil {
		t.Fatalf("unconfirmed terms awarded a gift: %+v", got)
	}
}

func TestCatalogStateUsesFreshnessAndLastResult(t *testing.T) {
	for _, tt := range []struct {
		age             time.Duration
		success, failed bool
		want            string
	}{
		{0, false, false, StatePending}, {0, false, true, StateUnavailable},
		{10 * time.Minute, true, false, StateCurrent}, {26 * time.Minute, true, false, StateStale},
		{time.Minute, true, true, StateStale},
	} {
		if got := catalogState(tt.age, tt.success, tt.failed); got != tt.want {
			t.Errorf("case %+v returned %v", tt, got)
		}
	}
}

type countingSource struct{ calls int }

func (s *countingSource) Fetch(context.Context, []string) ([]Program, error) {
	s.calls++
	return nil, nil
}

func TestSourceScopedToConfiguredTenant(t *testing.T) {
	source := &countingSource{}
	svc := New(nil, source).ForTenant("allowed").WithDB(nil)
	if !svc.ConfiguredFor("allowed") || svc.ConfiguredFor("other") || svc.ConfiguredFor("") {
		t.Fatal("source escaped configured tenant")
	}
	if _, err := svc.Refresh(context.Background(), "other"); err != ErrSourceUnavailable || source.calls != 0 {
		t.Fatalf("other tenant refresh contacted the source: calls=%d, err=%v", source.calls, err)
	}
	catalog, err := svc.Lookup(context.Background(), "other", LookupRequest{CustomerCode: "S052"})
	if err != nil || catalog.State != StateUnconfigured || len(catalog.Programs) != 0 || source.calls != 0 {
		t.Fatalf("other tenant lookup = %+v, calls=%d, err=%v", catalog, source.calls, err)
	}
}

func TestMixedSKUQuantityRequiresExplicitPoolingApproval(t *testing.T) {
	now := time.Now()
	programs := []Program{{ProgramCode: "KM", StartsAt: now.Add(-time.Hour), EndsAt: now.Add(time.Hour),
		Conditions: []Condition{{BuyQuantity: 5, BuySKUs: []string{"A1", "A2"}, GiftQuantity: 1, GiftSKUs: []string{"B"}}}}}
	request := LookupRequest{CustomerCode: "S052", Items: []Item{{SKU: "A1", Quantity: 2}, {SKU: "A2", Quantity: 3}}}
	for _, pool := range []bool{false, true} {
		approvals := []Approval{{ProgramCode: "KM", AllCustomers: true, PoolBuySKUs: pool}}
		got := selectPrograms(programs, approvals, request, now, true)[0].Conditions[0]
		if got.BuyQuantityPooled != pool || got.RequiresConfirmation == pool || (got.EarnedGiftQuantity != nil) != pool {
			t.Errorf("pool=%t, condition=%+v", pool, got)
		}
	}
}
