// Package servicequality derives Page response metrics from synced message history.
package servicequality

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/vietbui/chat-quality-agent/db/models"
)

type Policy struct {
	Timezone       string `json:"timezone"`
	WorkStart      string `json:"work_start"`
	WorkEnd        string `json:"work_end"`
	AllDay         bool   `json:"all_day"`
	TargetMinutes  int    `json:"target_minutes"`
	OverdueMinutes int    `json:"overdue_minutes"`
}

func DefaultPolicy() Policy {
	return Policy{Timezone: "Asia/Ho_Chi_Minh", WorkStart: "08:00", WorkEnd: "22:00", TargetMinutes: 5, OverdueMinutes: 15}
}

func (p Policy) Validate() error {
	if strings.TrimSpace(p.Timezone) == "" {
		return fmt.Errorf("cần chọn múi giờ")
	}
	if _, err := time.LoadLocation(p.Timezone); err != nil {
		return fmt.Errorf("múi giờ không hợp lệ")
	}
	a, e1 := time.Parse("15:04", p.WorkStart)
	b, e2 := time.Parse("15:04", p.WorkEnd)
	if e1 != nil || e2 != nil || !a.Before(b) {
		return fmt.Errorf("giờ trực phải theo HH:mm, bắt đầu trước kết thúc")
	}
	if p.TargetMinutes < 1 || p.OverdueMinutes < p.TargetMinutes || p.OverdueMinutes > 1440 {
		return fmt.Errorf("ngưỡng phải từ 1 đến 1440 phút và quá hạn không nhỏ hơn mục tiêu")
	}
	return nil
}

// WorkingSeconds counts only the overlapping daily work interval. Calendar days
// (rather than 24-hour additions) preserve timezone/DST boundaries.
func WorkingSeconds(start, end time.Time, p Policy) float64 {
	return newWorkClock(p).seconds(start, end)
}

// Parse hours and load the time zone once per batch, not once per reply.
type workClock struct {
	allDay      bool
	loc         *time.Location
	open, close time.Time
}

func newWorkClock(p Policy) workClock {
	if p.AllDay {
		return workClock{allDay: true}
	}
	loc, err := time.LoadLocation(p.Timezone)
	a, e1 := time.Parse("15:04", p.WorkStart)
	b, e2 := time.Parse("15:04", p.WorkEnd)
	if err != nil || e1 != nil || e2 != nil {
		return workClock{}
	}
	return workClock{loc: loc, open: a, close: b}
}

func (w workClock) seconds(start, end time.Time) float64 {
	if !end.After(start) {
		return 0
	}
	if w.allDay {
		return end.Sub(start).Seconds()
	}
	if w.loc == nil {
		return 0
	}
	loc, a, b := w.loc, w.open, w.close
	s := start.In(loc)
	day := time.Date(s.Year(), s.Month(), s.Day(), 0, 0, 0, 0, loc)
	total := 0.0
	for day.Before(end) {
		lo := time.Date(day.Year(), day.Month(), day.Day(), a.Hour(), a.Minute(), 0, 0, loc)
		hi := time.Date(day.Year(), day.Month(), day.Day(), b.Hour(), b.Minute(), 0, 0, loc)
		if start.After(lo) {
			lo = start
		}
		if end.Before(hi) {
			hi = end
		}
		if hi.After(lo) {
			total += hi.Sub(lo).Seconds()
		}
		day = day.AddDate(0, 0, 1)
	}
	return total
}

type Turn struct {
	StartedAt        time.Time  `json:"started_at"`
	RepliedAt        *time.Time `json:"replied_at,omitempty"`
	LastCustomerID   string     `json:"last_customer_id"`
	LastCustomerAt   time.Time  `json:"last_customer_at"`
	Seconds          float64    `json:"seconds"`
	CustomerMessages int        `json:"customer_messages"`
	First            bool       `json:"first"`
	Status           string     `json:"status"` // answered | waiting | overdue | resolved
}

type Timeline struct {
	Turns             []Turn
	Status            string
	Pending           *Turn
	InvalidTimestamps int
}

// closingWindow is how long after a reply a thank-you asks for no answer.
const closingWindow = 30 * time.Minute

func IsClosing(m models.Message) bool {
	if m.ContentType == "sticker" {
		return true
	}
	s := strings.TrimFunc(strings.ToLower(strings.TrimSpace(m.Content)), func(r rune) bool { return unicode.IsPunct(r) || unicode.IsSpace(r) })
	switch s {
	case "ok", "okay", "oke", "dạ", "vâng", "cảm ơn", "cám ơn", "cảm ơn shop", "cảm ơn bạn", "thanks", "thank you", "👍", "❤️":
		return true
	}
	return false
}

// Calculate is independent of report dates: an unanswered turn can age without
// further messages. Resolutions are events, not replies, and never add a sample.
func Calculate(messages []models.Message, resolutions []models.ServiceResolution, now time.Time, p Policy) Timeline {
	ordered := make([]*models.Message, len(messages))
	for i := range messages {
		ordered[i] = &messages[i]
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].SentAt.Equal(ordered[j].SentAt) {
			return ordered[i].ID < ordered[j].ID
		}
		return ordered[i].SentAt.Before(ordered[j].SentAt)
	})
	resolutions = append([]models.ServiceResolution(nil), resolutions...)
	sort.SliceStable(resolutions, func(i, j int) bool { return resolutions[i].ResolvedAt.Before(resolutions[j].ResolvedAt) })
	b := newTimelineBuilder(resolutions, now, newWorkClock(p), p.OverdueMinutes)
	for _, m := range ordered {
		b.message(m)
	}
	return b.result()
}

// Messages arrive in (sent_at, id) order. Keep only the active turn and
// windowed output. Earlier events still determine First and closing suppression.
type timelineBuilder struct {
	compact, hasTurn       bool
	samples                *summarySamples
	targetMinutes          int
	out                    Timeline
	now, from, to          time.Time
	clock                  workClock
	overdueMinutes         int
	resolutions            []models.ServiceResolution
	lastReply, queuedReply time.Time
	historyFrom            *time.Time
}

func newTimelineBuilder(resolutions []models.ServiceResolution, now time.Time, clock workClock, overdueMinutes int) *timelineBuilder {
	return &timelineBuilder{out: Timeline{Status: "no_request", Turns: []Turn{}}, now: now, clock: clock, overdueMinutes: overdueMinutes, resolutions: resolutions}
}

func (b *timelineBuilder) inWindow(t time.Time) bool {
	return !t.Before(b.from) && (b.to.IsZero() || t.Before(b.to))
}

func (b *timelineBuilder) finish(status string, at time.Time) {
	t := b.out.Pending
	if b.inWindow(t.StartedAt) {
		b.hasTurn = true
		t.Status = status
		t.Seconds = b.clock.seconds(t.StartedAt, at)
		if status == "answered" {
			t.RepliedAt = &at
		}
		if b.samples != nil {
			b.samples.addTurn(*t, b.targetMinutes)
		}
		if !b.compact {
			b.out.Turns = append(b.out.Turns, *t)
		}
	}
	b.out.Pending = nil
	b.out.Status = status
}

// At equal timestamps all customers precede the Page reply, then resolutions.
// Deferring one timestamp avoids sorting the full text of a batch in MySQL.
func (b *timelineBuilder) advance(before time.Time) {
	if !b.queuedReply.IsZero() && b.queuedReply.Before(before) {
		b.lastReply = b.queuedReply
		b.queuedReply = time.Time{}
		if b.out.Pending != nil {
			b.finish("answered", b.lastReply)
		}
	}
	for len(b.resolutions) > 0 && b.resolutions[0].ResolvedAt.Before(before) {
		r := b.resolutions[0]
		b.resolutions = b.resolutions[1:]
		t := b.out.Pending
		if t != nil && (t.LastCustomerAt.Before(r.ThroughAt) || (t.LastCustomerAt.Equal(r.ThroughAt) && t.LastCustomerID == r.ThroughMessageID)) {
			b.finish("resolved", r.ResolvedAt)
		}
	}
}

func (b *timelineBuilder) message(m *models.Message) {
	if m.SentAt.IsZero() || m.SentAt.After(b.now) {
		b.out.InvalidTimestamps++
		return
	}
	if b.historyFrom == nil {
		at := m.SentAt
		b.historyFrom = &at
	}
	b.advance(m.SentAt)
	switch m.SenderType {
	case "agent":
		b.queuedReply = m.SentAt
	case "customer":
		if b.out.Pending == nil {
			first := b.out.Status == "no_request"
			afterReply := b.out.Status == "answered" && !b.lastReply.IsZero() && m.SentAt.Sub(b.lastReply) <= closingWindow
			if (afterReply || (first && m.ContentType == "sticker")) && IsClosing(*m) {
				return
			}
			b.out.Pending = &Turn{StartedAt: m.SentAt, First: first, Status: "waiting"}
		}
		b.out.Pending.CustomerMessages++
		b.out.Pending.LastCustomerID = m.ID
		b.out.Pending.LastCustomerAt = m.SentAt
	}
}

func (b *timelineBuilder) result() Timeline {
	b.advance(b.now.Add(time.Nanosecond))
	if t := b.out.Pending; t != nil {
		t.Seconds = b.clock.seconds(t.StartedAt, b.now)
		if t.Seconds >= float64(b.overdueMinutes*60) {
			t.Status = "overdue"
		}
		b.out.Status = t.Status
		if b.inWindow(t.StartedAt) {
			b.hasTurn = true
			if !b.compact {
				b.out.Turns = append(b.out.Turns, *t)
			}
		}
	}
	return b.out
}

type Summary struct {
	Answered           int      `json:"answered"`
	OnTime             int      `json:"on_time"`
	OnTimePercent      *float64 `json:"on_time_percent"`
	MedianSeconds      *float64 `json:"median_seconds"`
	P90Seconds         *float64 `json:"p90_seconds"`
	FirstMedianSeconds *float64 `json:"first_median_seconds"`
	Waiting            int      `json:"waiting"`
	Overdue            int      `json:"overdue"`
	Resolved           int      `json:"resolved"`
}

func Summarize(timelines []Timeline, from, to time.Time, p Policy) Summary {
	var samples summarySamples
	for _, timeline := range timelines {
		samples.add(timeline, from, to, p)
	}
	return samples.summary()
}

// Keep only numeric durations between batches for exact nearest-rank metrics.
type summarySamples struct {
	Summary
	durations, first []float64
}

func (s *summarySamples) add(timeline Timeline, from, to time.Time, p Policy) {
	if timeline.Status == "waiting" {
		s.Waiting++
	}
	if timeline.Status == "overdue" {
		s.Overdue++
	}
	for _, t := range timeline.Turns {
		if t.StartedAt.Before(from) || !t.StartedAt.Before(to) {
			continue
		}
		s.addTurn(t, p.TargetMinutes)
	}
}

func (s *summarySamples) addTurn(t Turn, targetMinutes int) {
	if t.Status == "resolved" {
		s.Resolved++
	}
	if t.Status != "answered" {
		return
	}
	s.Answered++
	s.durations = append(s.durations, t.Seconds)
	if t.First {
		s.first = append(s.first, t.Seconds)
	}
	if t.Seconds <= float64(targetMinutes*60) {
		s.OnTime++
	}
}

func (s *summarySamples) summary() Summary {
	sort.Float64s(s.durations)
	sort.Float64s(s.first)
	if s.Answered > 0 {
		rate := float64(s.OnTime) * 100 / float64(s.Answered)
		s.OnTimePercent = &rate
	}
	s.MedianSeconds = percentile(s.durations, 0.5)
	s.P90Seconds = percentile(s.durations, 0.9)
	s.FirstMedianSeconds = percentile(s.first, 0.5)
	return s.Summary
}

func percentile(values []float64, quantile float64) *float64 {
	if len(values) == 0 {
		return nil
	}
	i := int(math.Ceil(quantile*float64(len(values)))) - 1
	x := values[i]
	return &x
}
