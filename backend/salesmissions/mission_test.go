package salesmissions

import (
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

// The user's example: 100 FF800 2205 for S062, wholesale 2,030k, open at
// 1,700k, never below 1,500k, whole lot.
func ff800() models.SalesMission {
	return models.SalesMission{
		ID: "m1", TenantID: "t", Title: "Xả lô FF800 2205", CustomerCode: "S062", CustomerName: "Minh Anh",
		SKU: "FF800-2205", ProductName: "LS2 FF800 Storm 2205", Unit: "Cái", Quantity: 100, WholeLot: true,
		ListPrice: 2_030_000, OpeningPrice: 1_700_000, FloorPrice: 1_500_000, MaxStep: 70_000,
		CurrentOffer: 1_700_000, Status: StatusActive, CloseMode: CloseCustomerConfirm,
		Brief: "Hàng tồn cuối mùa, tem đẹp.",
	}
}

func TestBriefNeverHoldsFloorOrStep(t *testing.T) {
	brief := Brief(ff800(), time.UTC)
	for _, secret := range []string{"1.500.000", "1500000", "1,500,000", "70.000"} {
		if strings.Contains(brief, secret) {
			t.Fatalf("brief leaks %s:\n%s", secret, brief)
		}
	}
	for _, want := range []string{`mission_id="m1"`, "1.700.000", "2.030.000", "phải bán nguyên lô", "Hàng tồn cuối mùa", "S062 - Minh Anh"} {
		if !strings.Contains(brief, want) {
			t.Errorf("brief lacks %q:\n%s", want, brief)
		}
	}
	if MentionsPrice(brief, 1_500_000) {
		t.Errorf("brief mentions the floor in some form:\n%s", brief)
	}
}

func TestDecideOffer(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	m := ff800()
	cases := []struct {
		name       string
		mutate     func(*models.SalesMission)
		price      float64
		turn       string
		allowed    bool
		code       string
		concession bool
	}{
		{name: "opening price", price: 1_700_000, allowed: true, code: "ok"},
		{name: "small concession", price: 1_650_000, turn: "t1", allowed: true, code: "ok", concession: true},
		{name: "below floor", price: 1_450_000, allowed: false, code: "below_limit"},
		{name: "step too large", price: 1_600_000, turn: "t1", allowed: false, code: "step_too_large"},
		{name: "second concession same message", mutate: func(m *models.SalesMission) { m.CurrentOffer, m.LastConcessionTurn = 1_650_000, "t1" },
			price: 1_620_000, turn: "t1", allowed: false, code: "one_concession_per_message"},
		{name: "next message may concede", mutate: func(m *models.SalesMission) { m.CurrentOffer, m.LastConcessionTurn = 1_650_000, "t1" },
			price: 1_620_000, turn: "t2", allowed: true, code: "ok", concession: true},
		{name: "exactly the floor", mutate: func(m *models.SalesMission) { m.CurrentOffer = 1_520_000 }, price: 1_500_000, turn: "t3", allowed: true, code: "ok", concession: true},
		{name: "paused", mutate: func(m *models.SalesMission) { m.Status = StatusPaused }, price: 1_700_000, allowed: false, code: "not_active"},
		{name: "expired", mutate: func(m *models.SalesMission) { d := now.Add(-time.Hour); m.Deadline = &d }, price: 1_700_000, allowed: false, code: "expired"},
		{name: "no step limit", mutate: func(m *models.SalesMission) { m.MaxStep = 0 }, price: 1_500_000, turn: "t1", allowed: true, code: "ok", concession: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mm := m
			if c.mutate != nil {
				c.mutate(&mm)
			}
			d := DecideOffer(mm, c.price, c.turn, now)
			if d.Allowed != c.allowed || d.Code != c.code || d.Concession != c.concession {
				t.Fatalf("got %+v, want allowed=%t code=%s concession=%t", d, c.allowed, c.code, c.concession)
			}
			if MentionsPrice(d.Message, mm.FloorPrice) && mm.CurrentOffer-mm.MaxStep < mm.FloorPrice {
				t.Errorf("message leaks the floor: %s", d.Message)
			}
		})
	}
}

// When the next step would cross the floor, the refusal must not name the
// step's bottom (which would be at or below the floor).
func TestStepRefusalNearFloorNamesNoPrice(t *testing.T) {
	m := ff800()
	m.CurrentOffer = 1_540_000
	d := DecideOffer(m, 1_460_000, "t9", time.Now())
	if d.Allowed || d.Code != "below_limit" {
		t.Fatalf("got %+v", d)
	}
	m.MaxStep = 20_000
	d = DecideOffer(m, 1_505_000, "t9", time.Now())
	if d.Allowed || d.Code != "step_too_large" || !strings.Contains(d.Message, "1.520.000") {
		t.Fatalf("step refusal above the floor should name the lowest allowed price: %+v", d)
	}
	m.CurrentOffer, m.MaxStep = 1_510_000, 30_000
	d = DecideOffer(m, 1_500_000, "t9", time.Now())
	if !d.Allowed {
		t.Fatalf("10k concession within the step should pass: %+v", d)
	}
}

func TestDecideAgreement(t *testing.T) {
	now := time.Now()
	m := ff800()
	if d := DecideAgreement(m, 1_700_000, 100, "t1", now); !d.Allowed {
		t.Fatalf("whole lot at opening price refused: %+v", d)
	}
	if d := DecideAgreement(m, 1_700_000, 60, "t1", now); d.Allowed || d.Code != "whole_lot" {
		t.Fatalf("partial lot on a whole-lot mission: %+v", d)
	}
	if d := DecideAgreement(m, 1_490_000, 100, "t1", now); d.Allowed || d.Code != "below_limit" || MentionsPrice(d.Message, m.FloorPrice) {
		t.Fatalf("below floor close: %+v", d)
	}
	if d := DecideAgreement(m, 1_700_000, 120, "t1", now); d.Allowed || d.Code != "over_lot" {
		t.Fatalf("over lot: %+v", d)
	}
	m.WholeLot = false
	if d := DecideAgreement(m, 1_700_000, 60, "t1", now); !d.Allowed {
		t.Fatalf("partial lot allowed when not whole-lot: %+v", d)
	}
	m.Status = StatusAwaitingConfirm
	if d := DecideAgreement(m, 1_700_000, 100, "t1", now); d.Allowed || d.Code != "awaiting_confirm" {
		t.Fatalf("second close while awaiting confirmation: %+v", d)
	}
}

func TestNormalize(t *testing.T) {
	base := Input{CustomerCode: " s062 ", SKU: "FF800-2205", Quantity: 100, ListPrice: 2_030_000, OpeningPrice: 1_700_000, FloorPrice: 1_500_000}
	got, err := Normalize(base)
	if err != nil {
		t.Fatal(err)
	}
	if got.CustomerCode != "S062" || got.WholeLot == nil || !*got.WholeLot || got.CloseMode != CloseCustomerConfirm {
		t.Fatalf("defaults: %+v", got)
	}
	bad := func(mut func(*Input), field string) {
		t.Helper()
		in := base
		mut(&in)
		_, err := Normalize(in)
		fe, ok := err.(*FieldError)
		if !ok || fe.Field != field {
			t.Errorf("want %s error, got %v", field, err)
		}
	}
	bad(func(in *Input) { in.OpeningPrice = 1_400_000 }, "opening_price")
	bad(func(in *Input) { in.FloorPrice = 0 }, "floor_price")
	bad(func(in *Input) { in.Quantity = 0 }, "quantity")
	bad(func(in *Input) { in.CustomerCode = "" }, "customer_code")
	bad(func(in *Input) { in.CloseMode = "auto" }, "close_mode")
	for _, leak := range []string{"đừng xuống dưới 1500k", "sàn 1.500.000", "thấp nhất 1tr5", "min 1,5 triệu", "1500"} {
		bad(func(in *Input) { in.Brief = leak }, "brief")
	}
	in := base
	in.MaxStep = 900_000
	if got, _ := Normalize(in); got.MaxStep != 200_000 {
		t.Errorf("step capped at the opening-floor gap, got %v", got.MaxStep)
	}
}

func TestPriceCandidates(t *testing.T) {
	cases := map[string]float64{
		"1650k":        1_650_000,
		"1.650k":       1_650_000,
		"1,650,000đ":   1_650_000,
		"1.650.000":    1_650_000,
		"1tr65":        1_650_000,
		"1tr650":       1_650_000,
		"1.65 triệu":   1_650_000,
		"1,65tr":       1_650_000,
		"giá 1650 nhé": 1_650_000,
		"1 củ 65":      1_650_000,
	}
	for text, want := range cases {
		if !MentionsPrice(text, want) {
			t.Errorf("%q: %v not among %v", text, want, PriceCandidates(text))
		}
	}
	if MentionsPrice("lấy 100 cái giá 1.700.000", 1_500_000) {
		t.Error("false positive")
	}
}

func TestPriceCandidatesKeepsSeparateNumbers(t *testing.T) {
	if !MentionsPrice("1700000 100", 100) {
		t.Errorf("second number swallowed: %v", PriceCandidates("1700000 100"))
	}
}
