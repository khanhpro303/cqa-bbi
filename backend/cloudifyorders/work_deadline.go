package cloudifyorders

import (
	"context"
	"slices"
	"time"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/workdeadline"
)

// Internal work deadlines count the same working days as deliveries.
func init() {
	workdeadline.CalendarSource = func(ctx context.Context, conn *gorm.DB, tenantID string, sheet bool) (workdeadline.Calendar, error) {
		calendar, err := LoadWorkCalendar(conn.WithContext(ctx), tenantID)
		if err != nil || !sheet {
			return calendar, err
		}
		dates, err := publishedHolidays.load(ctx, calendar.HolidaySheetURL)
		if err != nil {
			return nil, err
		}
		calendar.HolidayDates = append(slices.Clone(calendar.HolidayDates), dates...)
		slices.Sort(calendar.HolidayDates)
		calendar.HolidayDates = slices.Compact(calendar.HolidayDates)
		return calendar, nil
	}
}

// IsWorkday reports whether day is neither a weekly day off nor a holiday.
func (c WorkCalendar) IsWorkday(day time.Time) bool {
	daysOff := c.WeeklyDaysOff
	if daysOff == nil {
		daysOff = defaultWorkCalendar().WeeklyDaysOff
	}
	return !slices.Contains(daysOff, int(day.Weekday())) && !slices.Contains(c.HolidayDates, day.Format(time.DateOnly))
}

// AddWorkdays returns the n-th working day after day.
func (c WorkCalendar) AddWorkdays(day time.Time, n int) time.Time { return c.addWorkdays(day, n) }

// WorkHours are the start and end of the working day in minutes after
// midnight; 08:00 to 17:00 when the company set none.
func (c WorkCalendar) WorkHours() (int, int) {
	start, startErr := time.Parse("15:04", c.WS)
	end, endErr := time.Parse("15:04", c.WE)
	if startErr != nil || endErr != nil || !end.After(start) {
		return workdeadline.DefaultStart, workdeadline.DefaultEnd
	}
	return start.Hour()*60 + start.Minute(), end.Hour()*60 + end.Minute()
}
