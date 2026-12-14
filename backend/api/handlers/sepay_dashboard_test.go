package handlers

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestSePayCashflowBuckets(t *testing.T) {
	loc := pkg.VNLocation
	from, to, err := dashboardDateRange(time.Now(), "2026-12-08", "2026-12-14", loc)
	if err != nil {
		t.Fatal(err)
	}
	daily := sepayCashflowBuckets(from, to, loc)
	if len(daily) != 7 || daily[0].Date != "2026-12-08" || daily[6].Date != "2026-12-14" || daily[0].EndDate != "" {
		t.Fatalf("daily buckets: %+v", daily)
	}

	from, to, err = dashboardDateRange(time.Now(), "2025-01-01", "2026-12-31", loc)
	if err != nil {
		t.Fatal(err)
	}
	long := sepayCashflowBuckets(from, to, loc)
	if len(long) > 366 || long[0].Date != "2025-01-01" || long[0].EndDate != "2025-01-02" ||
		long[len(long)-1].EndDate != "2026-12-31" {
		t.Fatalf("long-range buckets: count=%d first=%+v last=%+v", len(long), long[0], long[len(long)-1])
	}

	from, to, err = dashboardDateRange(time.Now(), "2026-01-01", "9999-12-31", loc)
	if err != nil {
		t.Fatal(err)
	}
	extreme := sepayCashflowBuckets(from, to, loc)
	if len(extreme) > 366 || extreme[len(extreme)-1].EndDate != "9999-12-31" {
		t.Fatalf("extreme-range buckets: count=%d last=%+v", len(extreme), extreme[len(extreme)-1])
	}
}

func TestSePayCashflowDashboardJSONShape(t *testing.T) {
	payload, err := json.Marshal(sepayCashflowDashboard{
		Connected: true,
		Totals:    sepayCashflowTotals{MoneyIn: 10, MoneyOut: 3, TransactionCount: 2},
		Daily:     []sepayCashflowDay{},
		Banks:     []sepayCashflowBank{},
	})
	if err != nil {
		t.Fatal(err)
	}
	text := string(payload)
	for _, field := range []string{
		`"connected":true`,
		`"totals":{"money_in":10,"money_out":3,"transaction_count":2}`,
		`"daily":[]`,
		`"banks":[]`,
	} {
		if !strings.Contains(text, field) {
			t.Fatalf("response %s is missing %s", text, field)
		}
	}
}

func TestSePayAccountsPageMySQL(t *testing.T) {
	tenant, _, _ := setupSePayMySQL(t)
	seenAt := time.Date(2026, 12, 14, 1, 0, 0, 0, time.UTC)
	for index := 0; index < 12; index++ {
		row := models.SePayTransaction{
			ID: pkg.NewUUID(), TenantID: tenant, SePayID: int64(910000 + index),
			Gateway: "Bank " + string(rune('A'+index)), AccountNumber: "1000" + string(rune('A'+index)),
			TransactionDate: seenAt, TransferType: "in", TransferAmount: 1000,
			Status: "received", CreatedAt: seenAt,
		}
		if err := db.DB.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}

	rows, total, page, err := sepayAccountsPage(t.Context(), tenant, 2)
	if err != nil {
		t.Fatal(err)
	}
	if total != 12 || page != 2 || len(rows) != 2 {
		t.Fatalf("page 2: total=%d page=%d rows=%d", total, page, len(rows))
	}
	if rows[0].Gateway != "Bank K" || rows[1].Gateway != "Bank L" {
		t.Fatalf("stable account order: %+v", rows)
	}
	_, _, page, err = sepayAccountsPage(t.Context(), tenant, 99)
	if err != nil || page != 2 {
		t.Fatalf("clamped page: page=%d err=%v", page, err)
	}
}

func TestSePayCashflowDataMySQL(t *testing.T) {
	tenant, _, _ := setupSePayMySQL(t)
	loc := pkg.VNLocation
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, loc)
	fixtures := []struct {
		id        int64
		gateway   string
		at        time.Time
		direction string
		amount    int64
	}{
		{920001, "VCB", time.Date(2026, 12, 8, 0, 0, 0, 0, loc), "in", 100},
		{920002, "VCB", time.Date(2026, 12, 8, 10, 0, 0, 0, loc), "out", 25},
		{920003, "MBB", time.Date(2026, 12, 13, 23, 59, 0, 0, loc), "in", 40},
		{920004, "MBB", time.Date(2026, 12, 14, 11, 59, 0, 0, loc), "out", 10},
		{920005, "OLD", time.Date(2026, 12, 7, 23, 59, 59, 0, loc), "in", 900},
		{920006, "FUTURE", time.Date(2026, 12, 14, 12, 1, 0, 0, loc), "in", 800},
	}
	for _, fixture := range fixtures {
		row := models.SePayTransaction{
			ID: pkg.NewUUID(), TenantID: tenant, SePayID: fixture.id, Gateway: fixture.gateway,
			TransactionDate: fixture.at.UTC(), AccountNumber: "123", TransferType: fixture.direction,
			TransferAmount: fixture.amount, Status: "received", CreatedAt: fixture.at.UTC(),
		}
		if err := db.DB.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}

	from, to, err := dashboardDateRange(now, "2026-12-08", "2026-12-14", loc)
	if err != nil {
		t.Fatal(err)
	}
	result, err := sepayCashflowData(db.DB, tenant, from, to, loc, now)
	if err != nil {
		t.Fatal(err)
	}
	if result.Totals.MoneyIn != 140 || result.Totals.MoneyOut != 35 || result.Totals.TransactionCount != 4 {
		t.Fatalf("totals: %+v", result.Totals)
	}
	if len(result.Daily) != 7 || result.Daily[0].Date != "2026-12-08" || result.Daily[6].Date != "2026-12-14" {
		t.Fatalf("daily range: %+v", result.Daily)
	}
	if result.Daily[0].MoneyIn != 100 || result.Daily[0].MoneyOut != 25 || result.Daily[0].TransactionCount != 2 {
		t.Fatalf("first day: %+v", result.Daily[0])
	}
	if result.Daily[1].TransactionCount != 0 || result.Daily[6].MoneyOut != 10 {
		t.Fatalf("zero fill/today: %+v", result.Daily)
	}
	if len(result.Banks) != 2 || result.Banks[0].Gateway != "VCB" || result.Banks[1].Gateway != "MBB" {
		t.Fatalf("banks: %+v", result.Banks)
	}

	_, extremeTo, err := dashboardDateRange(now, "2026-12-08", "9999-12-31", loc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sepayCashflowData(db.DB, tenant, from, extremeTo, loc, now); err != nil {
		t.Fatalf("extreme future end must not bind an out-of-range MySQL date: %v", err)
	}
}
