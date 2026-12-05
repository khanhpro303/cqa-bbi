// Package reconciliationjob is the "Gửi đối soát định kỳ" job: on a schedule
// it sends each chosen customer the reconciliation file (đối soát) of a month
// relative to the send date, through personal Zalo, Zalo OA or email, with
// an optional message written by AI from the customer's insights.
//
// The file lookup and every access rule come from package reconciliation,
// the same code the chatbot's send_reconciliation_statement tool uses.
package reconciliationjob

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/reconciliation"
)

// JobType is the jobs.job_type of this job.
const JobType = "reconciliation_send"

// Sender kinds.
const (
	SenderPersonalZalo = "personal_zalo"
	SenderZaloOA       = "zalo_oa"
	SenderEmail        = "email"
)

// ViaEmail is the per-customer route of an email job.
const ViaEmail = "email"

// Message modes.
const (
	MessageNone     = "none"
	MessageTemplate = "template"
	MessageAI       = "ai"
)

// Limits keep one run inside the scheduler's 30 minute window: personal Zalo
// sends at most 20 messages a minute and each customer takes two.
const (
	MaxRecipients       = 150
	MaxMonthsBack       = 12
	MaxExtraInstruction = 1000
)

// Config is jobs.rules_config of this job type.
type Config struct {
	Sender     Sender      `json:"sender"`
	Recipients []Recipient `json:"recipients"`
	Schedule   Schedule    `json:"schedule"`
	Period     Period      `json:"period"`
	Message    Message     `json:"message"`
}

// Sender is the channel the files go out through.
type Sender struct {
	Kind      string `json:"kind"`
	ChannelID string `json:"channel_id,omitempty"`
	RouteID   string `json:"route_id,omitempty"`
}

// Recipient is one customer (mã KH) and how it receives the file.
type Recipient struct {
	Code       string `json:"code"`
	Name       string `json:"name,omitempty"`
	Via        string `json:"via"`
	CustomerID string `json:"customer_id,omitempty"`
	GroupID    string `json:"group_id,omitempty"`
	Email      string `json:"email,omitempty"`
	// Label is the destination shown to staff ("Nhóm Zalo: ...").
	Label string `json:"label,omitempty"`
}

// Key identifies the recipient row across edits of the job.
func (r Recipient) Key() string {
	target := r.CustomerID
	switch r.Via {
	case reconciliation.ViaGroup:
		target = r.GroupID
	case ViaEmail:
		target = strings.ToLower(r.Email)
	}
	return r.Code + "|" + r.Via + "|" + target
}

// Schedule says when the job sends.
type Schedule struct {
	// Repeat is "weekly" or "monthly".
	Repeat string `json:"repeat"`
	// Weekdays for weekly: 1 = Thứ 2 ... 6 = Thứ 7, 0 = Chủ nhật.
	Weekdays []int `json:"weekdays,omitempty"`
	// EveryWeeks for weekly: 1 every week, 2 every other week... counted
	// from the week of StartDate.
	EveryWeeks int `json:"every_weeks,omitempty"`
	// MonthDay for monthly: 1..28, or 0 for the last day of the month.
	MonthDay int `json:"month_day"`
	// Time is HH:MM in the tenant's time zone.
	Time string `json:"time"`
	// StartDate (YYYY-MM-DD): no send before this day.
	StartDate string `json:"start_date,omitempty"`
}

// Period picks the month of the file relative to the send date.
type Period struct {
	// MonthsBack: 0 the send date's month, 1 the month before...
	MonthsBack int `json:"months_back"`
}

// Message is what goes with the file.
type Message struct {
	Mode string `json:"mode"`
	// ExtraInstructions is this job's own request to the AI writer, added
	// to the AI Engine prompt (for example "nhắc khách thanh toán trước ngày 10").
	ExtraInstructions string `json:"extra_instructions,omitempty"`
	// IncludeSummary adds the file's main figures ({so_lieu}).
	IncludeSummary bool `json:"include_summary,omitempty"`
}

var (
	uuidPattern   = regexp.MustCompile(`^[0-9a-fA-F-]{36}$`)
	codePattern   = regexp.MustCompile(`^[A-Z0-9]{4,32}$`)
	timePattern   = regexp.MustCompile(`^([01][0-9]|2[0-3]):([0-5][0-9])$`)
	errNoSchedule = errors.New("chưa đặt lịch gửi")
)

// ParseConfig reads and normalizes a stored or submitted config.
func ParseConfig(raw string) (Config, error) {
	var cfg Config
	if strings.TrimSpace(raw) == "" {
		return cfg, errors.New("thiếu cấu hình gửi đối soát")
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return cfg, errors.New("cấu hình gửi đối soát không đọc được")
	}
	return cfg.Normalize()
}

// Normalize validates the config and fills defaults. The returned error is
// shown to staff as is.
func (c Config) Normalize() (Config, error) {
	c.Sender.Kind = strings.TrimSpace(c.Sender.Kind)
	c.Sender.ChannelID = strings.TrimSpace(c.Sender.ChannelID)
	c.Sender.RouteID = strings.TrimSpace(c.Sender.RouteID)
	switch c.Sender.Kind {
	case SenderPersonalZalo, SenderZaloOA:
		if !uuidPattern.MatchString(c.Sender.ChannelID) {
			return c, errors.New("chưa chọn kênh Zalo gửi đi")
		}
		c.Sender.RouteID = ""
	case SenderEmail:
		if !uuidPattern.MatchString(c.Sender.RouteID) {
			return c, errors.New("chưa chọn email gửi đi")
		}
		c.Sender.ChannelID = ""
	default:
		return c, errors.New("chưa chọn kênh gửi đi")
	}

	if len(c.Recipients) == 0 {
		return c, errors.New("chưa chọn khách nhận")
	}
	if len(c.Recipients) > MaxRecipients {
		return c, fmt.Errorf("tối đa %d khách trong một tác vụ, hãy tách thành nhiều tác vụ", MaxRecipients)
	}
	seen := map[string]bool{}
	for i := range c.Recipients {
		r := &c.Recipients[i]
		r.Code = strings.ToUpper(strings.TrimSpace(r.Code))
		r.Name = clipRunes(strings.TrimSpace(r.Name), 255)
		r.Label = clipRunes(strings.TrimSpace(r.Label), 255)
		r.Email = strings.TrimSpace(r.Email)
		if !codePattern.MatchString(r.Code) {
			return c, fmt.Errorf("khách thứ %d: mã KH không hợp lệ", i+1)
		}
		if c.Sender.Kind == SenderEmail {
			r.Via, r.CustomerID, r.GroupID = ViaEmail, "", ""
			addr, err := mail.ParseAddress(r.Email)
			if err != nil || addr.Address != r.Email || len(r.Email) > 254 {
				return c, fmt.Errorf("khách %s: email nhận không hợp lệ", r.Code)
			}
		} else {
			r.Email = ""
			switch r.Via {
			case reconciliation.ViaDirect:
				r.GroupID = ""
				if !uuidPattern.MatchString(r.CustomerID) {
					return c, fmt.Errorf("khách %s: chưa chọn người nhận tin riêng", r.Code)
				}
			case reconciliation.ViaGroup:
				r.CustomerID = ""
				if !uuidPattern.MatchString(r.GroupID) {
					return c, fmt.Errorf("khách %s: chưa chọn nhóm CRM nhận", r.Code)
				}
			default:
				return c, fmt.Errorf("khách %s: chưa chọn cách nhận (nhắn riêng hay nhóm CRM)", r.Code)
			}
		}
		key := r.Key()
		if seen[key] {
			return c, fmt.Errorf("khách %s bị chọn trùng cùng một nơi nhận", r.Code)
		}
		seen[key] = true
	}

	s := &c.Schedule
	s.Time = strings.TrimSpace(s.Time)
	if s.Time == "" {
		s.Time = "09:00"
	}
	if !timePattern.MatchString(s.Time) {
		return c, errors.New("giờ gửi phải có dạng HH:MM, ví dụ 09:00")
	}
	s.StartDate = strings.TrimSpace(s.StartDate)
	if s.StartDate != "" {
		if _, err := time.Parse("2006-01-02", s.StartDate); err != nil {
			return c, errors.New("ngày bắt đầu không hợp lệ")
		}
	}
	switch s.Repeat {
	case "weekly":
		days := map[int]bool{}
		for _, d := range s.Weekdays {
			if d < 0 || d > 6 {
				return c, errors.New("thứ trong tuần không hợp lệ")
			}
			days[d] = true
		}
		if len(days) == 0 {
			return c, errors.New("chọn ít nhất một thứ trong tuần để gửi")
		}
		s.Weekdays = s.Weekdays[:0]
		for d := range days {
			s.Weekdays = append(s.Weekdays, d)
		}
		sort.Ints(s.Weekdays)
		if s.EveryWeeks == 0 {
			s.EveryWeeks = 1
		}
		if s.EveryWeeks < 1 || s.EveryWeeks > 8 {
			return c, errors.New("chu kỳ tuần phải từ 1 đến 8 tuần")
		}
		if s.EveryWeeks > 1 && s.StartDate == "" {
			return c, errors.New("gửi cách tuần cần ngày bắt đầu để tính tuần")
		}
		s.MonthDay = 0
	case "monthly":
		if s.MonthDay < 0 || s.MonthDay > 28 {
			return c, errors.New("ngày trong tháng phải từ 1 đến 28, hoặc chọn ngày cuối tháng")
		}
		s.Weekdays, s.EveryWeeks = nil, 0
	default:
		return c, errNoSchedule
	}

	if c.Period.MonthsBack < 0 || c.Period.MonthsBack > MaxMonthsBack {
		return c, fmt.Errorf("tháng của file phải trong khoảng %d tháng trước ngày gửi", MaxMonthsBack)
	}

	switch c.Message.Mode {
	case "":
		c.Message.Mode = MessageTemplate
	case MessageNone, MessageTemplate, MessageAI:
	default:
		return c, errors.New("cách soạn lời nhắn không hợp lệ")
	}
	c.Message.ExtraInstructions = strings.TrimSpace(c.Message.ExtraInstructions)
	if len([]rune(c.Message.ExtraInstructions)) > MaxExtraInstruction {
		return c, fmt.Errorf("yêu cầu thêm cho AI tối đa %d ký tự", MaxExtraInstruction)
	}
	return c, nil
}

// JSON is the canonical stored form.
func (c Config) JSON() string {
	data, _ := json.Marshal(c)
	return string(data)
}

func (s Schedule) clock() (int, int) {
	parts := strings.SplitN(s.Time, ":", 2)
	if len(parts) != 2 {
		return 9, 0
	}
	h, _ := strconv.Atoi(parts[0])
	m, _ := strconv.Atoi(parts[1])
	return h, m
}

// Cron is the expression the scheduler fires on (tenant time zone). The
// runner still checks Due, which handles "every N weeks" and "last day of
// the month" that a cron line cannot say.
func (s Schedule) Cron() string {
	h, m := s.clock()
	switch s.Repeat {
	case "weekly":
		days := make([]string, len(s.Weekdays))
		for i, d := range s.Weekdays {
			days[i] = strconv.Itoa(d)
		}
		return fmt.Sprintf("%d %d * * %s", m, h, strings.Join(days, ","))
	case "monthly":
		if s.MonthDay == 0 {
			return fmt.Sprintf("%d %d 28-31 * *", m, h)
		}
		return fmt.Sprintf("%d %d %d * *", m, h, s.MonthDay)
	}
	return ""
}

// DueOn reports whether the schedule sends on the calendar day of t (in
// t's location). The time of day is the cron's business.
func (s Schedule) DueOn(t time.Time) bool {
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
	var start time.Time
	if s.StartDate != "" {
		parsed, err := time.ParseInLocation("2006-01-02", s.StartDate, t.Location())
		if err != nil {
			return false
		}
		start = parsed
		if day.Before(start) {
			return false
		}
	}
	switch s.Repeat {
	case "weekly":
		match := false
		for _, d := range s.Weekdays {
			match = match || int(day.Weekday()) == d
		}
		if !match {
			return false
		}
		if s.EveryWeeks <= 1 {
			return true
		}
		// Weeks start on Monday, as on Vietnamese calendars.
		weekOf := func(x time.Time) time.Time {
			offset := (int(x.Weekday()) + 6) % 7
			return time.Date(x.Year(), x.Month(), x.Day()-offset, 0, 0, 0, 0, x.Location())
		}
		weeks := int(weekOf(day).Sub(weekOf(start)).Hours()/24+0.5) / 7
		return weeks%s.EveryWeeks == 0
	case "monthly":
		if s.MonthDay == 0 {
			return day.AddDate(0, 0, 1).Month() != day.Month()
		}
		return day.Day() == s.MonthDay
	}
	return false
}

// NextRuns lists the next n send times after from, for the preview.
func (s Schedule) NextRuns(from time.Time, n int) []time.Time {
	h, m := s.clock()
	out := []time.Time{}
	day := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, from.Location())
	for i := 0; i < 800 && len(out) < n; i++ {
		at := time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, from.Location())
		if at.After(from) && s.DueOn(at) {
			out = append(out, at)
		}
		day = day.AddDate(0, 0, 1)
	}
	return out
}

// FileMonth is the year and month of the file sent on sendDate.
func (p Period) FileMonth(sendDate time.Time) (int, int) {
	first := time.Date(sendDate.Year(), sendDate.Month(), 1, 0, 0, 0, 0, sendDate.Location())
	month := first.AddDate(0, -p.MonthsBack, 0)
	return month.Year(), int(month.Month())
}

func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
