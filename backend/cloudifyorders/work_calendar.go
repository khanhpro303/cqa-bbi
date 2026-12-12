package cloudifyorders

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// WorkCalendar defines the workdays and hours used for delivery estimates.
type WorkCalendar struct {
	WeeklyDaysOff   []int    `json:"weekly_days_off"`
	HolidayDates    []string `json:"holiday_dates"`
	HolidaySheetURL string   `json:"holiday_sheet_url"`
	DT              string   `json:"dt"`     // Dispatch cutoff in Vietnam time.
	WS              string   `json:"ws"`     // Start of the workday.
	WE              string   `json:"we"`     // End of the workday.
	LTBBI           *float64 `json:"lt_bbi"` // Delivery lead time in work hours.

	extraDeliveryDays int // Calendar days added after the base date is determined.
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
	normalized.DT = strings.TrimSpace(c.DT)
	normalized.WS = strings.TrimSpace(c.WS)
	normalized.WE = strings.TrimSpace(c.WE)
	normalized.LTBBI = c.LTBBI
	if normalized.DT != "" || normalized.WS != "" || normalized.WE != "" || normalized.LTBBI != nil {
		if _, _, err := normalized.deliveryTiming(); err != nil {
			return WorkCalendar{}, err
		}
	}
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

func (c WorkCalendar) deliveryTiming() (time.Time, int, error) {
	dispatch, dispatchErr := time.Parse("15:04", c.DT)
	start, startErr := time.Parse("15:04", c.WS)
	end, endErr := time.Parse("15:04", c.WE)
	if dispatchErr != nil || startErr != nil || endErr != nil || c.LTBBI == nil ||
		dispatch.Format("15:04") != c.DT || start.Format("15:04") != c.WS || end.Format("15:04") != c.WE {
		return time.Time{}, 0, errors.New("cần nhập đủ giờ xuất xe, giờ bắt đầu, giờ tan ca (HH:mm) và số giờ giao hàng")
	}
	if !end.After(start) {
		return time.Time{}, 0, errors.New("giờ tan ca phải sau giờ bắt đầu làm việc")
	}
	minutesPerDay := end.Sub(start).Minutes()
	days := math.Floor(*c.LTBBI * 60 / minutesPerDay)
	// Compare against the whole-day threshold in hours to avoid rounding an
	// exact decimal lead time up when its conversion to minutes is inexact.
	if *c.LTBBI > days*minutesPerDay/60 {
		days++
	}
	if *c.LTBBI < 0 || math.IsNaN(days) || days > 9999*366 {
		return time.Time{}, 0, errors.New("số giờ làm việc giao hàng không hợp lệ")
	}
	return dispatch, int(days), nil
}

const deliveryDateToken = "{ngay_giao_du_kien}"

func (c WorkCalendar) deliveryDate(approvedAt time.Time) string {
	const unknownDate = "chưa xác định"
	dispatch, days, err := c.deliveryTiming()
	if err != nil || approvedAt.IsZero() {
		return unknownDate
	}
	local := approvedAt.In(vietnamTime)
	year, month, day := local.Date()
	date := time.Date(year, month, day, 0, 0, 0, 0, vietnamTime)
	cutoff := time.Date(year, month, day, dispatch.Hour(), dispatch.Minute(), 0, 0, vietnamTime)
	daysOff := c.WeeklyDaysOff
	if daysOff == nil {
		daysOff = defaultWorkCalendar().WeeklyDaysOff
	}
	if local.After(cutoff) || slices.Contains(daysOff, int(date.Weekday())) || slices.Contains(c.HolidayDates, date.Format(time.DateOnly)) {
		days++
	}
	due := c.addWorkdays(date, days).AddDate(0, 0, c.extraDeliveryDays)
	if due.Year() > 9999 {
		return unknownDate
	}
	return due.Format("02/01/2006")
}

func parseHolidayDate(value string) (time.Time, bool) {
	date, err := time.Parse(time.DateOnly, value)
	if err != nil {
		date, err = time.Parse("2/1/2006", value)
	}
	return date, err == nil && date.Year() >= 1
}

var (
	templateToday  = regexp.MustCompile(`\{ngay_gui\}|\[today(?:\+[0-9]+)?\]`)
	legacySendDate = regexp.MustCompile(`\[today(?:\+0+)?\]`)
)

// NormalizeNoticeTemplate converts legacy date tokens where a simple
// replacement exists and reports any remaining legacy date arithmetic.
func NormalizeNoticeTemplate(tpl string, approval bool) (string, bool) {
	tpl = legacySendDate.ReplaceAllLiteralString(tpl, "{ngay_gui}")
	if approval {
		return positiveDateOffset.ReplaceAllLiteralString(tpl, deliveryDateToken), false
	}
	return tpl, positiveDateOffset.MatchString(tpl)
}

func (c WorkCalendar) renderDates(tpl string, now time.Time) string {
	local := now.In(vietnamTime)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, vietnamTime)
	return templateToday.ReplaceAllStringFunc(tpl, func(token string) string {
		if token == "[today]" || token == "{ngay_gui}" {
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
