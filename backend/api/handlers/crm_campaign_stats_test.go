package handlers

import (
	"testing"
	"time"
)

func TestCampaignChartCoversTheWholeRange(t *testing.T) {
	loc := time.FixedZone("ICT", 7*3600)
	day := func(value string) time.Time {
		parsed, err := time.ParseInLocation("2006-01-02", value, loc)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	for _, tc := range []struct {
		name, from, to, first string
		days                  int
	}{
		{"a quarter ends on its last day", "2026-10-01", "2026-12-23", "2026-10-01", 84},
		{"more than a year keeps the newest days", "2020-01-01", "2026-12-31", "2025-12-31", maxChartDays},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := buildByDay(day(tc.from), day(tc.to).Add(24*time.Hour-time.Second), loc, map[string]int{tc.to: 7})
			if len(rows) != tc.days || rows[0]["date"] != tc.first {
				t.Fatalf("got %d days from %v, want %d from %s", len(rows), rows[0]["date"], tc.days, tc.first)
			}
			if last := rows[len(rows)-1]; last["date"] != tc.to || last["sent"] != 7 {
				t.Fatalf("last day = %v, want 7 messages on %s", last, tc.to)
			}
		})
	}
}
