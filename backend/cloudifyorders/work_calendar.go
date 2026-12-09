package cloudifyorders

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// WorkCalendar defines the days excluded when a Zalo template adds workdays.
type WorkCalendar struct {
	WeeklyDaysOff   []int    `json:"weekly_days_off"`
	HolidayDates    []string `json:"holiday_dates"`
	HolidaySheetURL string   `json:"holiday_sheet_url"`
}

func defaultWorkCalendar() WorkCalendar {
	return WorkCalendar{WeeklyDaysOff: []int{int(time.Sunday)}, HolidayDates: []string{}}
}

func parseWorkCalendar(raw string) WorkCalendar {
	var calendar WorkCalendar
	if json.Unmarshal([]byte(raw), &calendar) == nil {
		if normalized, err := calendar.Normalize(); err == nil {
			return normalized
		}
	}
	return defaultWorkCalendar()
}

// Normalize validates the calendar and returns an ordered, deduplicated copy.
func (c WorkCalendar) Normalize() (WorkCalendar, error) {
	normalized := defaultWorkCalendar()
	if c.WeeklyDaysOff != nil {
		for _, day := range c.WeeklyDaysOff {
			if day < int(time.Sunday) || day > int(time.Saturday) {
				return WorkCalendar{}, errors.New("ngày nghỉ hằng tuần không hợp lệ")
			}
		}
		normalized.WeeklyDaysOff = append([]int{}, c.WeeklyDaysOff...)
		slices.Sort(normalized.WeeklyDaysOff)
		normalized.WeeklyDaysOff = slices.Compact(normalized.WeeklyDaysOff)
		if len(normalized.WeeklyDaysOff) == 7 {
			return WorkCalendar{}, errors.New("cần giữ ít nhất một ngày làm việc mỗi tuần")
		}
	}
	link, err := normalizeHolidaySheetURL(c.HolidaySheetURL)
	if err != nil {
		return WorkCalendar{}, err
	}
	normalized.HolidaySheetURL = link
	for _, raw := range c.HolidayDates {
		value := strings.TrimSpace(raw)
		if value == "" {
			continue
		}
		date, valid := parseHolidayDate(value)
		if !valid {
			return WorkCalendar{}, fmt.Errorf("ngày nghỉ %q không hợp lệ, hãy dùng DD/MM/YYYY hoặc YYYY-MM-DD", value)
		}
		normalized.HolidayDates = append(normalized.HolidayDates, date.Format(time.DateOnly))
	}
	slices.Sort(normalized.HolidayDates)
	normalized.HolidayDates = slices.Compact(normalized.HolidayDates)
	return normalized, nil
}

func parseHolidayDate(value string) (time.Time, bool) {
	date, err := time.Parse(time.DateOnly, value)
	if err != nil {
		date, err = time.Parse("2/1/2006", value)
	}
	return date, err == nil && date.Year() >= 1
}

var templateToday = regexp.MustCompile(`\[today(?:\+[0-9]+)?\]`)

func (c WorkCalendar) renderDates(tpl string, now time.Time) string {
	local := now.In(vietnamTime)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, vietnamTime)
	return templateToday.ReplaceAllStringFunc(tpl, func(token string) string {
		if token == "[today]" {
			return today.Format("02/01/2006")
		}
		days, err := strconv.Atoi(token[len("[today+") : len(token)-1])
		if err != nil || days > 9999*366 {
			return token
		}
		date := c.addWorkdays(today, days)
		if date.Year() > 9999 {
			return token
		}
		return date.Format("02/01/2006")
	})
}

func (c WorkCalendar) addWorkdays(today time.Time, days int) time.Time {
	if days == 0 {
		return today
	}
	daysOff := c.WeeklyDaysOff
	if daysOff == nil {
		daysOff = defaultWorkCalendar().WeeklyDaysOff
	}
	due := addWeeklyWorkdays(today, days, daysOff)
	for _, value := range c.HolidayDates {
		holiday, err := time.ParseInLocation(time.DateOnly, value, today.Location())
		if err != nil || !holiday.After(today) {
			continue
		}
		if holiday.After(due) {
			break
		}
		if !slices.Contains(daysOff, int(holiday.Weekday())) {
			due = addWeeklyWorkdays(due, 1, daysOff)
		}
	}
	return due
}

func addWeeklyWorkdays(date time.Time, days int, daysOff []int) time.Time {
	// Skip full weeks, then walk the last week to land on a working day.
	workdaysPerWeek := 7 - len(daysOff)
	weeks := (days - 1) / workdaysPerWeek
	date = date.AddDate(0, 0, weeks*7)
	for remaining := days - weeks*workdaysPerWeek; remaining > 0; {
		date = date.AddDate(0, 0, 1)
		if !slices.Contains(daysOff, int(date.Weekday())) {
			remaining--
		}
	}
	return date
}
