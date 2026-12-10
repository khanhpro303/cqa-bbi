package cloudifyorders

import (
	"slices"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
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

func TestDefaultApprovalNoticeAddsDateOnlyWithDeliveryTiming(t *testing.T) {
	approvedAt := time.Date(2026, 12, 11, 6, 0, 0, 0, time.UTC)
	event := models.CloudifyOrderEvent{Kind: KindOrderApproved, OrderCode: "DH1", CreatedAt: approvedAt}
	settings := ParseSettings(map[string]string{KeyWorkCalendar: `{"dt":"13:00","ws":"08:00","we":"17:00","lt_bbi":9}`})
	if got, err := settings.renderNotice(t.Context(), event, approvedAt); err != nil || got != "Dạ đơn hàng DH1 của anh/chị đã được duyệt và bắt đầu được soạn ạ. Dự kiến giao vào 12/12/2026." {
		t.Fatalf("configured default notice = %q, err = %v", got, err)
	}
	// The displayed template can be saved and still behave as the default.
	saved := settings.Templates[event.Kind]
	settings = ParseSettings(map[string]string{KeyTplOrderApproved: saved})
	if got, err := settings.renderNotice(t.Context(), event, approvedAt); err != nil || got != "Dạ đơn hàng DH1 của anh/chị đã được duyệt và bắt đầu được soạn ạ." {
		t.Fatalf("default notice after clearing delivery timing = %q, err = %v", got, err)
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

func TestDeliveryDateUsesCutoffAndWorkdayLength(t *testing.T) {
	leadHours := 8.5
	calendar := WorkCalendar{
		DT: "13:30", WS: "08:30", WE: "17:00", LTBBI: &leadHours,
		WeeklyDaysOff: []int{0, 6}, HolidayDates: []string{"2026-12-14"},
	}
	// Friday at 13:30 in Vietnam, before a weekend and a Monday holiday.
	cutoff := time.Date(2026, 12, 11, 6, 30, 0, 0, time.UTC)
	for _, test := range []struct {
		name       string
		approvedAt time.Time
		leadHours  float64
		want       string
	}{
		{"before cutoff", cutoff.Add(-time.Second), 8.5, "15/12/2026"},
		{"at cutoff", cutoff, 8.5, "15/12/2026"},
		{"after cutoff", cutoff.Add(time.Second), 8.5, "16/12/2026"},
		{"round up partial day", cutoff, 8.75, "16/12/2026"},
		{"zero lead on workday", cutoff, 0, "11/12/2026"},
		{"approval on holiday", cutoff.AddDate(0, 0, 3), 0, "15/12/2026"},
		{"missing approval time", time.Time{}, 8.5, "chưa xác định"},
	} {
		t.Run(test.name, func(t *testing.T) {
			leadHours = test.leadHours
			if got := calendar.deliveryDate(test.approvedAt); got != test.want {
				t.Fatalf("delivery date = %q, want %q", got, test.want)
			}
		})
	}
}

func TestDeliveryTimingKeepsExactDecimalWorkdays(t *testing.T) {
	for _, test := range []struct {
		end       string
		leadHours float64
		want      int
	}{
		{"16:18", 8.3, 1},
		{"08:09", 2.1, 14},
	} {
		calendar := WorkCalendar{DT: "08:00", WS: "08:00", WE: test.end, LTBBI: &test.leadHours}
		_, days, err := calendar.deliveryTiming()
		if err != nil || days != test.want {
			t.Errorf("shift ending at %s for %v hours produced %d days, want %d (error %v)", test.end, test.leadHours, days, test.want, err)
		}
	}
}
