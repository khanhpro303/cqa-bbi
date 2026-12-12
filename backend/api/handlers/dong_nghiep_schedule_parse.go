package handlers

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// dongNghiepTimeSpec is what one chat message says about the deadline and
// the reminder. Fields stay empty when the message does not mention them.
type dongNghiepTimeSpec struct {
	Due          *time.Time
	Remind       *time.Time
	RemindBefore time.Duration
	EveryMinutes int
}

var (
	// 15:00, 15h, 15h30, 15 giờ 30, optionally followed by sáng/trưa/chiều/tối/đêm.
	dongNghiepClock = regexp.MustCompile(`(\d{1,2})\s*(?:(:)\s*(\d{2})|(h|giờ)(?:\s*(\d{2}))?)(\s*(?:sáng|trưa|chiều|tối|đêm|am|pm))?`)
	// 20/12, 20-12, 20/12/2026.
	dongNghiepDate = regexp.MustCompile(`(\d{1,2})[/\-](\d{1,2})(?:[/\-](\d{2,4}))?`)
	// "nhắc trước 30 phút", "nhắc lại trước 1 tiếng".
	dongNghiepRemindBefore = regexp.MustCompile(`nhắc(?:\s+lại)?\s+trước\s+(\d{1,3})\s*(phút|p|tiếng|giờ|h)`)
	dongNghiepWeekday      = regexp.MustCompile(`(thứ\s*(?:2|3|4|5|6|7|hai|ba|tư|năm|sáu|bảy)|chủ\s*nhật)`)
)

// parseDongNghiepSchedule reads the deadline and reminder from a chat message
// in the tenant's local time. previousDue keeps the date of an earlier
// deadline when a follow-up message only corrects the hour.
func parseDongNghiepSchedule(text string, location *time.Location, now time.Time, previousDue *time.Time) dongNghiepTimeSpec {
	var spec dongNghiepTimeSpec
	local := now.In(location)
	lower := strings.ToLower(text)

	// Offsets such as "nhắc trước 1h" must not be read as 01:00.
	if match := dongNghiepRemindBefore.FindStringSubmatchIndex(lower); match != nil {
		amount, _ := strconv.Atoi(lower[match[2]:match[3]])
		unit := time.Minute
		if u := lower[match[4]:match[5]]; u != "phút" && u != "p" {
			unit = time.Hour
		}
		if amount > 0 && time.Duration(amount)*unit <= 7*24*time.Hour {
			spec.RemindBefore = time.Duration(amount) * unit
		}
		lower = lower[:match[0]] + strings.Repeat(" ", match[1]-match[0]) + lower[match[1]:]
	}
	if strings.Contains(lower, "nhắc") {
		switch {
		case containsAny(lower, "mỗi ngày", "hằng ngày", "hàng ngày"):
			spec.EveryMinutes = 24 * 60
		case containsAny(lower, "mỗi tuần", "hằng tuần", "hàng tuần"):
			spec.EveryMinutes = 7 * 24 * 60
		case containsAny(lower, "mỗi giờ", "mỗi tiếng", "hằng giờ", "hàng giờ"):
			spec.EveryMinutes = 60
		}
	}

	day, hasDate := dongNghiepMentionedDay(lower, local)
	var dueClock, remindClock *dongNghiepClockValue
	for _, match := range dongNghiepClock.FindAllStringSubmatchIndex(lower, -1) {
		value, ok := dongNghiepClockAt(lower, match)
		if !ok {
			continue
		}
		if dongNghiepRemindContext(lower[:match[0]]) {
			if remindClock == nil {
				remindClock = &value
			}
			continue
		}
		if dueClock == nil {
			dueClock = &value
		}
	}

	if dueClock != nil {
		date := day
		if !hasDate {
			date = local
			if previousDue != nil {
				previous := previousDue.In(local.Location())
				if !sameDay(previous, local) && previous.After(local) {
					date = previous
				}
			}
		}
		due := dueClock.on(date)
		if !hasDate && !dueClock.period && dueClock.hour >= 1 && dueClock.hour <= 6 && !due.After(local) {
			// "hạn 3h" said during the working day means 15:00.
			due = due.Add(12 * time.Hour)
		}
		spec.Due = &due
	} else if hasDate {
		due := time.Date(day.Year(), day.Month(), day.Day(), 17, 0, 0, 0, local.Location())
		spec.Due = &due
	}

	if remindClock != nil {
		date := local
		switch {
		case spec.Due != nil:
			date = *spec.Due
		case previousDue != nil:
			date = previousDue.In(local.Location())
		}
		remind := remindClock.on(date)
		if !remindClock.period && remindClock.hour >= 1 && remindClock.hour <= 6 && !remind.After(local) {
			remind = remind.Add(12 * time.Hour)
		}
		spec.Remind = &remind
	}
	return spec
}

// dongNghiepHasClock reports a time of day such as "15h" or "14:50",
// ignoring numbers like "2 hộp".
func dongNghiepHasClock(lower string) bool {
	for _, match := range dongNghiepClock.FindAllStringSubmatchIndex(lower, -1) {
		if _, ok := dongNghiepClockAt(lower, match); ok {
			return true
		}
	}
	return false
}

type dongNghiepClockValue struct {
	hour, minute int
	period       bool
}

func (c dongNghiepClockValue) on(day time.Time) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day(), c.hour, c.minute, 0, 0, day.Location())
}

func dongNghiepClockAt(text string, match []int) (dongNghiepClockValue, bool) {
	// Reject digits that belong to a longer number or code (KM2702, T1234...)
	// and words that continue after the match ("2 hộp", "3 giờng").
	if match[0] > 0 {
		r, _ := utf8.DecodeLastRuneInString(text[:match[0]])
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '/' || r == '-' || r == '.' {
			return dongNghiepClockValue{}, false
		}
	}
	if match[1] < len(text) {
		r, _ := utf8.DecodeRuneInString(text[match[1]:])
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return dongNghiepClockValue{}, false
		}
	}
	group := func(i int) string {
		if match[2*i] < 0 {
			return ""
		}
		return text[match[2*i]:match[2*i+1]]
	}
	hour, _ := strconv.Atoi(group(1))
	minuteText := group(3)
	if minuteText == "" {
		minuteText = group(5)
	}
	minute := 0
	if minuteText != "" {
		minute, _ = strconv.Atoi(minuteText)
	}
	period := strings.TrimSpace(group(6))
	switch period {
	case "chiều", "tối", "pm":
		if hour < 12 {
			hour += 12
		}
	case "trưa":
		if hour <= 4 {
			hour += 12
		}
	case "đêm":
		if hour == 12 {
			hour = 0
		} else if hour >= 6 && hour < 12 {
			hour += 12
		}
	case "sáng", "am":
		if hour == 12 {
			hour = 0
		}
	}
	if hour > 23 || minute > 59 {
		return dongNghiepClockValue{}, false
	}
	return dongNghiepClockValue{hour: hour, minute: minute, period: period != ""}, true
}

// dongNghiepRemindContext reports whether a clock follows "nhắc" closely,
// as in "nhắc lúc 14:00", "nhắc lại 9h" or "nhắc mọi người vào 9h".
// "Nhắc việc @Mia 17h" keeps 17h as the deadline.
var dongNghiepRemindTail = regexp.MustCompile(`nhắc(?:\s+lại)?(?:(?:\s+\S+){0,3}?\s+(?:lúc|vào|vào lúc|khoảng))?\s*$`)

func dongNghiepRemindContext(before string) bool {
	return dongNghiepRemindTail.MatchString(before)
}

func dongNghiepMentionedDay(lower string, local time.Time) (time.Time, bool) {
	for _, match := range dongNghiepDate.FindAllStringSubmatchIndex(lower, -1) {
		if match[0] > 0 {
			r, _ := utf8.DecodeLastRuneInString(lower[:match[0]])
			if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '/' || r == ':' {
				continue
			}
		}
		if match[1] < len(lower) {
			r, _ := utf8.DecodeRuneInString(lower[match[1]:])
			if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '/' {
				continue
			}
		}
		day, _ := strconv.Atoi(lower[match[2]:match[3]])
		month, _ := strconv.Atoi(lower[match[4]:match[5]])
		if day < 1 || day > 31 || month < 1 || month > 12 {
			continue
		}
		year := local.Year()
		explicitYear := match[6] >= 0
		if explicitYear {
			year, _ = strconv.Atoi(lower[match[6]:match[7]])
			if year < 100 {
				year += 2000
			}
		}
		date := time.Date(year, time.Month(month), day, 0, 0, 0, 0, local.Location())
		if date.Day() != day {
			continue
		}
		today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, local.Location())
		if !explicitYear && date.Before(today.AddDate(0, 0, -7)) {
			date = date.AddDate(1, 0, 0)
		}
		return date, true
	}
	switch {
	case containsAny(lower, "ngày kia", "ngày mốt"):
		return local.AddDate(0, 0, 2), true
	case containsAny(lower, "ngày mai", "sáng mai", "trưa mai", "chiều mai", "tối mai", "mai nhé", "mai nha"):
		return local.AddDate(0, 0, 1), true
	}
	if match := dongNghiepWeekday.FindString(lower); match != "" {
		target := map[string]time.Weekday{
			"2": time.Monday, "hai": time.Monday, "3": time.Tuesday, "ba": time.Tuesday,
			"4": time.Wednesday, "tư": time.Wednesday, "5": time.Thursday, "năm": time.Thursday,
			"6": time.Friday, "sáu": time.Friday, "7": time.Saturday, "bảy": time.Saturday,
		}
		weekday := time.Sunday
		if strings.HasPrefix(match, "thứ") {
			weekday = target[strings.TrimSpace(strings.TrimPrefix(match, "thứ"))]
		}
		offset := (int(weekday) - int(local.Weekday()) + 7) % 7
		return local.AddDate(0, 0, offset), true
	}
	return local, false
}

func sameDay(a, b time.Time) bool {
	return a.Year() == b.Year() && a.Month() == b.Month() && a.Day() == b.Day()
}

func containsAny(text string, values ...string) bool {
	for _, value := range values {
		if strings.Contains(text, value) {
			return true
		}
	}
	return false
}

// dongNghiepReminderAt decides the first reminder for a draft at time now.
// dropped reports a reminder the manager asked for that is now in the past.
func dongNghiepReminderAt(draft dongNghiepDraft, now time.Time) (at *time.Time, dropped bool, problem string) {
	if draft.NoReminder && draft.RemindExplicit == nil && draft.RemindBeforeMinutes == 0 {
		return nil, false, ""
	}
	interval := time.Duration(draft.ReminderEveryMinutes) * time.Minute
	roll := func(value time.Time) time.Time {
		for interval > 0 && !value.After(now) {
			value = value.Add(interval)
		}
		return value
	}
	if draft.RemindExplicit != nil {
		value := roll(*draft.RemindExplicit)
		if !value.After(now) {
			return nil, true, ""
		}
		if draft.DueAt != nil && interval == 0 && value.After(*draft.DueAt) {
			return nil, false, "Giờ nhắc đang sau hạn hoàn thành. Bạn gửi lại giờ nhắc trước hạn giúp mình nhé."
		}
		return &value, false, ""
	}
	if draft.DueAt == nil {
		return nil, false, ""
	}
	before := 30 * time.Minute
	if draft.RemindBeforeMinutes > 0 {
		before = time.Duration(draft.RemindBeforeMinutes) * time.Minute
	}
	value := roll(draft.DueAt.Add(-before))
	if !value.After(now) {
		return nil, draft.RemindBeforeMinutes > 0, ""
	}
	return &value, false, ""
}
