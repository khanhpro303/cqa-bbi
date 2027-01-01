package cloudifyorders

import (
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/workdeadline"
)

// 29/12/2026 is a Tuesday; Sundays and 01/01/2027 are off.
func TestInternalWorkDueTimes(t *testing.T) {
	calendar := parseWorkCalendar(`{"weekly_days_off":[0],"holiday_dates":["2027-01-01"]}`)
	custom := parseWorkCalendar(`{"weekly_days_off":[0,6],"holiday_dates":[],"dt":"13:00","ws":"08:30","we":"17:30","lt_bbi":9}`)
	at := func(value string) time.Time {
		parsed, err := time.ParseInLocation("2006-01-02 15:04", value, workdeadline.Location)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	defaults := workdeadline.DefaultSettings()
	for _, tt := range []struct {
		name, level, at, want string
		calendar              WorkCalendar
		settings              workdeadline.Settings
	}{
		{"urgent within the day", "khan", "2026-12-29 10:00", "2026-12-29 12:00", calendar, defaults},
		{"urgent ends at closing", "khan", "2026-12-29 15:00", "2026-12-29 17:00", calendar, defaults},
		{"urgent runs into the next day", "khan", "2026-12-29 16:00", "2026-12-30 09:00", calendar, defaults},
		{"urgent at night", "khan", "2026-12-29 22:00", "2026-12-30 10:00", calendar, defaults},
		{"urgent before a holiday", "khan", "2026-12-31 16:30", "2027-01-02 09:30", calendar, defaults},
		{"same day", "trong_ngay", "2026-12-29 10:00", "2026-12-29 17:00", calendar, defaults},
		{"same day at the cutoff", "trong_ngay", "2026-12-29 15:00", "2026-12-29 17:00", calendar, defaults},
		{"same day after the cutoff", "trong_ngay", "2026-12-29 15:01", "2026-12-30 12:00", calendar, defaults},
		{"same day, Saturday 16:00", "trong_ngay", "2027-01-09 16:00", "2027-01-11 12:00", calendar, defaults},
		{"same day on a Sunday", "trong_ngay", "2027-01-10 09:00", "2027-01-11 12:00", calendar, defaults},
		{"same day before opening", "trong_ngay", "2026-12-29 06:00", "2026-12-29 17:00", calendar, defaults},
		{"normal", "thuong", "2026-12-29 10:00", "2026-12-30 17:00", calendar, defaults},
		{"normal skips the holiday", "thuong", "2026-12-31 10:00", "2027-01-02 17:00", calendar, defaults},
		{"long skips holiday and Sunday", "dai", "2026-12-31 10:00", "2027-01-05 17:00", calendar, defaults},
		{"unknown level is normal", "gap_lam", "2026-12-29 10:00", "2026-12-30 17:00", calendar, defaults},
		{"empty level is normal", "", "2026-12-29 10:00", "2026-12-30 17:00", calendar, defaults},
		{"no deadline", "khong_han", "2026-12-29 10:00", "", calendar, defaults},
		{"company hours", "trong_ngay", "2026-12-29 10:00", "2026-12-29 17:30", custom, defaults},
		{"company weekend", "thuong", "2027-01-08 10:00", "2027-01-11 17:30", custom, defaults},
		{"company lengths", "khan", "2026-12-29 10:00", "2026-12-29 14:00", calendar,
			workdeadline.Settings{UrgentHours: 4, SameDayCutoff: "15:00", NextDayTime: "12:00", NormalDays: 2, LongDays: 5}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := ""
			if due := workdeadline.Due(tt.level, at(tt.at), tt.calendar, tt.settings); due != nil {
				got = due.In(workdeadline.Location).Format("2006-01-02 15:04")
			}
			if got != tt.want {
				t.Fatalf("due = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestInternalWorkReminderTimes(t *testing.T) {
	calendar := parseWorkCalendar(`{"weekly_days_off":[0],"holiday_dates":["2027-01-01"]}`)
	parse := func(value string) time.Time {
		at, err := time.ParseInLocation("2006-01-02 15:04", value, workdeadline.Location)
		if err != nil {
			t.Fatal(err)
		}
		return at
	}
	for due, want := range map[string][]string{
		// In working hours: before, at the due time, three working mornings.
		"2026-12-29 17:00": {"2026-12-29 16:30", "2026-12-29 17:00", "2026-12-30 08:00", "2026-12-31 08:00", "2027-01-02 08:00"},
		// Due in the evening: heard of at closing time, then the mornings.
		"2026-12-29 20:00": {"2026-12-29 17:00", "2026-12-30 08:00", "2026-12-31 08:00", "2027-01-02 08:00"},
		// Due when work opens: the evening before.
		"2026-12-30 08:00": {"2026-12-29 17:00", "2026-12-30 08:00", "2026-12-31 08:00", "2027-01-02 08:00", "2027-01-04 08:00"},
		// Due before opening: that morning is the first late one.
		"2026-12-30 07:00": {"2026-12-29 17:00", "2026-12-30 08:00", "2026-12-31 08:00", "2027-01-02 08:00"},
		// Due on a Sunday.
		"2027-01-03 10:00": {"2027-01-02 17:00", "2027-01-04 08:00", "2027-01-05 08:00", "2027-01-06 08:00"},
	} {
		var got []string
		for _, at := range workdeadline.ReminderTimes(parse(due), calendar) {
			got = append(got, at.In(workdeadline.Location).Format("2006-01-02 15:04"))
		}
		if len(got) != len(want) {
			t.Errorf("due %s: %v, want %v", due, got, want)
			continue
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("due %s: %v, want %v", due, got, want)
				break
			}
		}
	}
	due := parse("2026-12-29 17:00")
	if next := workdeadline.NextReminder(due, calendar, due); next == nil || !next.Equal(parse("2026-12-30 08:00")) {
		t.Errorf("next after the due time = %v", next)
	}
	if next := workdeadline.NextReminder(due, calendar, parse("2027-01-02 08:00")); next != nil {
		t.Errorf("a fourth late reminder: %v", next)
	}
	for now, want := range map[string]string{
		"2026-12-29 09:00": "2026-12-29 09:00",
		"2026-12-29 17:10": "2026-12-29 17:10", // a retry of the closing time message
		"2026-12-29 17:20": "2026-12-30 08:00",
		"2026-12-29 07:50": "2026-12-29 08:00",
		"2026-12-31 23:00": "2027-01-02 08:00",
		"2027-01-03 09:00": "2027-01-04 08:00",
	} {
		if got := workdeadline.SendTime(parse(now), calendar); !got.Equal(parse(want)) {
			t.Errorf("send at %s = %v, want %s", now, got, want)
		}
	}
}

func TestInternalWorkStatedTime(t *testing.T) {
	calendar := defaultWorkCalendar()
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, workdeadline.Location)
	for value, want := range map[string]string{
		"2026-12-30 15:00": "2026-12-30 15:00",
		"2026-12-30T15:00": "2026-12-30 15:00",
		"2026-12-30":       "2026-12-30 17:00",
		"2026-12-29 09:00": "", // already past
		"2028-12-30 09:00": "",
		"mai 3h":           "",
		"":                 "",
	} {
		got := ""
		if due, ok := workdeadline.Stated(value, now, workdeadline.Location, calendar); ok {
			got = due.In(workdeadline.Location).Format("2006-01-02 15:04")
		}
		if got != want {
			t.Errorf("stated %q = %q, want %q", value, got, want)
		}
	}
}
