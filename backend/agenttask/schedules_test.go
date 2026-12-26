package agenttask

import (
	"errors"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
)

func TestScheduleRule(t *testing.T) {
	zone := time.FixedZone("+07", 7*3600)
	from := time.Date(2026, 12, 25, 8, 0, 0, 0, zone) // a Friday
	for name, c := range map[string]struct {
		rule ScheduleRule
		want string // "" = never again
	}{
		"once":                  {ScheduleRule{Repeat: RepeatOnce, Date: "2026-12-26", Time: "7:05"}, "2026-12-26 07:05"},
		"once, past":            {ScheduleRule{Repeat: RepeatOnce, Date: "2026-12-25", Time: "08:00"}, ""},
		"every day, today":      {ScheduleRule{Repeat: RepeatDaily, Time: "08:01"}, "2026-12-25 08:01"},
		"every day, tomorrow":   {ScheduleRule{Repeat: RepeatDaily, Time: "08:00"}, "2026-12-26 08:00"},
		"weekly":                {ScheduleRule{Repeat: RepeatWeekly, Weekdays: []int{4, 1, 1}, Time: "08:00"}, "2026-12-28 08:00"},
		"weekly, Sunday":        {ScheduleRule{Repeat: RepeatWeekly, Weekdays: []int{0}, Time: "08:00"}, "2026-12-27 08:00"},
		"monthly":               {ScheduleRule{Repeat: RepeatMonthly, MonthDay: 5, Time: "17:30"}, "2027-01-05 17:30"},
		"last day of the month": {ScheduleRule{Repeat: RepeatMonthly, Time: "17:30"}, "2026-12-31 17:30"},
	} {
		rule, err := c.rule.Check()
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		got := ""
		if next := rule.Next(from); next != nil {
			got = next.Format("2006-01-02 15:04")
		}
		if got != c.want {
			t.Errorf("%s: next = %q, want %q", name, got, c.want)
		}
	}
	for field, rule := range map[string]ScheduleRule{
		"time":      {Repeat: RepeatDaily, Time: "8h"},
		"date":      {Repeat: RepeatOnce, Date: "26/12/2026", Time: "08:00"},
		"weekdays":  {Repeat: RepeatWeekly, Weekdays: []int{7}, Time: "08:00"},
		"month_day": {Repeat: RepeatMonthly, MonthDay: 31, Time: "08:00"},
		"repeat":    {Repeat: "hourly", Time: "08:00"},
	} {
		_, err := rule.Check()
		var invalid *agents.ValidationError
		if !errors.As(err, &invalid) || invalid.Field != field {
			t.Errorf("%+v: %v, want a wrong %s", rule, err, field)
		}
	}
}
