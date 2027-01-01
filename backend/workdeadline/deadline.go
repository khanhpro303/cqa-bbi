// Package workdeadline turns the urgency of internal work into a due time and
// the times staff are reminded of it. AI only names a level; the working days
// and hours of the company decide the time.
package workdeadline

import (
	"slices"
	"strings"
	"time"
)

// Levels of urgency, most urgent first.
const (
	LevelUrgent  = "khan"
	LevelSameDay = "trong_ngay"
	LevelNormal  = "thuong"
	LevelLong    = "dai"
	LevelNone    = "khong_han"
)

// Levels lists every level in the order people pick them.
var Levels = []string{LevelUrgent, LevelSameDay, LevelNormal, LevelLong, LevelNone}

// Who a due time comes from. A due time set by staff is never replaced by
// what the bot reads in a chat.
const (
	SourceStated = "stated" // said in the message
	SourceAI     = "ai"     // level chosen by AI, time by this package
	SourceStaff  = "staff"  // set by a person in the app or through a bot
)

const (
	// MaxReason bounds the stored reason, in characters.
	MaxReason = 200
	// remindBefore is how long before the due time staff hear of it.
	remindBefore = 30 * time.Minute
	// maxOverdue is how many mornings after the due time staff are reminded.
	maxOverdue = 3
	// LateGrace lets a message planned for closing time leave a little later.
	LateGrace = 15 * time.Minute
	// maxAhead bounds a date read from a message.
	maxAhead = 366 * 24 * time.Hour
)

// Location is the time zone of the work calendar.
var Location = func() *time.Location {
	if loc, err := time.LoadLocation("Asia/Ho_Chi_Minh"); err == nil {
		return loc
	}
	return time.FixedZone("ICT", 7*3600)
}()

// Calendar is the company's working time. Days are dates in Location.
type Calendar interface {
	IsWorkday(day time.Time) bool
	// AddWorkdays returns the n-th working day after day.
	AddWorkdays(day time.Time, n int) time.Time
	// WorkHours are minutes after midnight.
	WorkHours() (start, end int)
}

// Deadline is a due time with where it comes from.
type Deadline struct {
	DueAt  *time.Time
	Source string
	Level  string
	Reason string
	// ByStaff marks a stated time said by verified staff, which a customer
	// cannot move.
	ByStaff bool
}

// NormalLevel returns level when it is known, else the normal one.
func NormalLevel(level string) string {
	level = strings.ToLower(strings.TrimSpace(level))
	if slices.Contains(Levels, level) {
		return level
	}
	return LevelNormal
}

// Suggest is the due time of a level for work that starts at at.
func Suggest(level, reason string, at time.Time, cal Calendar, s Settings) Deadline {
	level = NormalLevel(level)
	return Deadline{DueAt: Due(level, at, cal, s), Source: SourceAI, Level: level, Reason: ClipReason(reason)}
}

// ClipReason keeps a reason short and on one line.
func ClipReason(reason string) string {
	runes := []rune(strings.Join(strings.Fields(reason), " "))
	if len(runes) > MaxReason {
		return string(runes[:MaxReason-1]) + "…"
	}
	return string(runes)
}

// Due is when work of a level that starts at at should be done; nil for work
// without a deadline. An unknown level counts as normal.
func Due(level string, at time.Time, cal Calendar, s Settings) *time.Time {
	s = s.withDefaults()
	local := at.In(Location)
	day := dayOf(local)
	start, end := cal.WorkHours()
	var due time.Time
	switch NormalLevel(level) {
	case LevelNone:
		return nil
	case LevelUrgent:
		due = addWorkMinutes(local, s.UrgentHours*60, cal)
	case LevelSameDay:
		cutoff := clock(day, clockMinutes(s.SameDayCutoff))
		closing := clock(day, end)
		if cal.IsWorkday(day) && !local.After(cutoff) && local.Before(closing) {
			due = closing
		} else {
			due = clock(cal.AddWorkdays(day, 1), min(max(clockMinutes(s.NextDayTime), start), end))
		}
	case LevelLong:
		due = clock(cal.AddWorkdays(day, s.LongDays), end)
	default:
		due = clock(cal.AddWorkdays(day, s.NormalDays), end)
	}
	due = due.UTC()
	return &due
}

// Stated reads a due time that AI took from a message: "2006-01-02 15:04", or
// only a date, which means the end of that day's work. loc is the zone the
// model was told the current time in.
func Stated(value string, at time.Time, loc *time.Location, cal Calendar) (time.Time, bool) {
	value = strings.TrimSpace(strings.Replace(value, "T", " ", 1))
	var due time.Time
	if day, err := time.ParseInLocation(time.DateOnly, value, Location); err == nil {
		_, end := cal.WorkHours()
		due = clock(day, end)
	} else if due, err = time.ParseInLocation("2006-01-02 15:04", value, loc); err != nil {
		return time.Time{}, false
	}
	if !due.After(at) || due.After(at.Add(maxAhead)) {
		return time.Time{}, false
	}
	return due.UTC(), true
}

// ReminderTimes are the moments staff are reminded of work due at due: shortly
// before, when it is due, and the next mornings while it is late. A moment
// outside working hours moves to the next morning; the one before the due time
// moves back to the last closing time instead when it would come too late.
func ReminderTimes(due time.Time, cal Calendar) []time.Time {
	due = due.In(Location)
	times := []time.Time{ReminderBefore(due, cal), opening(due, cal)}
	start, _ := cal.WorkHours()
	day := dayOf(due)
	if cal.IsWorkday(day) && clock(day, start).After(due) {
		day = day.AddDate(0, 0, -1)
	}
	for n := 1; n <= maxOverdue; n++ {
		times = append(times, clock(cal.AddWorkdays(day, n), start))
	}
	for i := range times {
		times[i] = times[i].UTC()
	}
	slices.SortFunc(times, func(a, b time.Time) int { return a.Compare(b) })
	return slices.CompactFunc(times, func(a, b time.Time) bool { return a.Equal(b) })
}

// ReminderBefore is the reminder shortly before work is due, in working hours.
func ReminderBefore(due time.Time, cal Calendar) time.Time {
	before := opening(due.Add(-remindBefore), cal)
	if !before.Before(due) {
		before = closingBefore(due.Add(-remindBefore), cal)
	}
	return before.UTC()
}

// InWorkHours reports whether t is a moment when staff work.
func InWorkHours(t time.Time, cal Calendar) bool { return opening(t, cal).Equal(t) }

// NextReminder is the first reminder after after; nil when none is left.
func NextReminder(due time.Time, cal Calendar, after time.Time) *time.Time {
	for _, at := range ReminderTimes(due, cal) {
		if at.After(after) {
			return &at
		}
	}
	return nil
}

// SendTime is when a message planned for now may leave: now during working
// hours or just after closing, else the next morning.
func SendTime(now time.Time, cal Calendar) time.Time {
	if open := opening(now.Add(-LateGrace), cal); !open.After(now) {
		if day := dayOf(now.In(Location)); cal.IsWorkday(day) {
			if start, _ := cal.WorkHours(); !now.Before(clock(day, start)) {
				return now
			}
		}
	}
	return opening(now, cal)
}

// opening returns t when it is in working hours (closing time included), else
// the next moment work starts.
func opening(t time.Time, cal Calendar) time.Time {
	t = t.In(Location)
	day := dayOf(t)
	start, end := cal.WorkHours()
	if cal.IsWorkday(day) {
		if t.Before(clock(day, start)) {
			return clock(day, start)
		}
		if !t.After(clock(day, end)) {
			return t
		}
	}
	return clock(cal.AddWorkdays(day, 1), start)
}

// closingBefore is the last closing time at or before t.
func closingBefore(t time.Time, cal Calendar) time.Time {
	_, end := cal.WorkHours()
	day := dayOf(t.In(Location))
	for range 60 {
		if closing := clock(day, end); cal.IsWorkday(day) && !closing.After(t) {
			return closing
		}
		day = day.AddDate(0, 0, -1)
	}
	return t
}

func addWorkMinutes(t time.Time, minutes int, cal Calendar) time.Time {
	left := time.Duration(minutes) * time.Minute
	_, end := cal.WorkHours()
	for {
		t = opening(t, cal)
		room := clock(dayOf(t), end).Sub(t)
		if left <= room {
			return t.Add(left)
		}
		left -= room
		t = clock(dayOf(t), end).Add(time.Minute)
	}
}

func dayOf(t time.Time) time.Time {
	year, month, day := t.In(Location).Date()
	return time.Date(year, month, day, 0, 0, 0, 0, Location)
}

func clock(day time.Time, minutes int) time.Time {
	year, month, date := day.Date()
	return time.Date(year, month, date, minutes/60, minutes%60, 0, 0, Location)
}

// clockMinutes reads HH:mm; the callers hold validated values.
func clockMinutes(value string) int {
	at, err := time.Parse("15:04", value)
	if err != nil {
		return 0
	}
	return at.Hour()*60 + at.Minute()
}
