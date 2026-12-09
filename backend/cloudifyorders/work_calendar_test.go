package cloudifyorders

import (
	"slices"
	"testing"
	"time"
)

func TestWorkCalendarRenderDates(t *testing.T) {
	// Thursday UTC, Friday in Vietnam.
	now := time.Date(2026, 12, 10, 17, 30, 0, 0, time.UTC)
	template := "[THÔNG BÁO TỰ ĐỘNG] [today] [today+0] [today+1] [today+2] [today+7] {ngay}"
	want := "[THÔNG BÁO TỰ ĐỘNG] 11/12/2026 11/12/2026 12/12/2026 14/12/2026 19/12/2026 {ngay}"
	if got := ParseSettings(nil).WorkCalendar.renderDates(template, now); got != want {
		t.Fatalf("default calendar renders %q, want %q", got, want)
	}

	tests := []struct {
		name     string
		settings string
		want     string
	}{
		{"skip weeklies and overlapping holidays", `{"weekly_days_off":[0],"holiday_dates":["14/12/2026","13/12/2026","15/12/2026","2026-12-14"]}`, "16/12/2026"},
		{"Saturday closed", `{"weekly_days_off":[6,0]}`, "15/12/2026"},
		{"no weekly closures", `{"weekly_days_off":[]}`, "13/12/2026"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			settings := ParseSettings(map[string]string{KeyWorkCalendar: tt.settings})
			if got := settings.WorkCalendar.renderDates("[today+2]", now); got != tt.want {
				t.Fatalf("date = %q, want %q", got, tt.want)
			}
		})
	}
	unsupported := "[today-2] [today+2+holidays] [today+99999999999999999999]"
	if got := ParseSettings(nil).WorkCalendar.renderDates(unsupported, now); got != unsupported {
		t.Fatalf("unexpected placeholder replacement: %q", got)
	}
}

func TestWorkCalendarNormalize(t *testing.T) {
	calendar := WorkCalendar{
		WeeklyDaysOff: []int{6, 6, 0},
		HolidayDates:  []string{"1/1/2027", " 2027-01-01 ", "", "31/12/2026"},
	}
	normalized, err := calendar.Normalize()
	if err != nil || !slices.Equal(normalized.WeeklyDaysOff, []int{0, 6}) ||
		!slices.Equal(normalized.HolidayDates, []string{"2026-12-31", "2027-01-01"}) {
		t.Fatalf("normalized calendar = %#v, err = %v", normalized, err)
	}
	for _, invalid := range []WorkCalendar{
		{WeeklyDaysOff: []int{-1, 0}},
		{WeeklyDaysOff: []int{0, 1, 2, 3, 4, 5, 6}},
		{HolidayDates: []string{"31/02/2027"}},
	} {
		if _, err := invalid.Normalize(); err == nil {
			t.Errorf("invalid calendar accepted: %#v", invalid)
		}
	}
}
