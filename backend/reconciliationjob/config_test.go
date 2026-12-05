package reconciliationjob

import (
	"strings"
	"testing"
	"time"
)

const (
	testCustomer = "11111111-1111-1111-1111-111111111111"
	testGroup    = "22222222-2222-2222-2222-222222222222"
	testChannel  = "33333333-3333-3333-3333-333333333333"
)

func validConfig() Config {
	return Config{
		Sender: Sender{Kind: SenderPersonalZalo, ChannelID: testChannel},
		Recipients: []Recipient{
			{Code: " kh01 ", Via: "direct", CustomerID: testCustomer, GroupID: testGroup},
			{Code: "KH01", Via: "group", GroupID: testGroup},
		},
		Schedule: Schedule{Repeat: "monthly", MonthDay: 1},
		Period:   Period{MonthsBack: 1},
	}
}

func TestNormalizeDefaultsAndCleans(t *testing.T) {
	cfg, err := validConfig().Normalize()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Schedule.Time != "09:00" || cfg.Message.Mode != MessageTemplate {
		t.Fatalf("defaults not set: %+v", cfg)
	}
	if cfg.Recipients[0].Code != "KH01" || cfg.Recipients[0].GroupID != "" {
		t.Fatalf("direct recipient not cleaned: %+v", cfg.Recipients[0])
	}
	if cfg.Recipients[0].Key() == cfg.Recipients[1].Key() {
		t.Fatal("direct and group routes of one code must be different rows")
	}
}

func TestNormalizeRejects(t *testing.T) {
	cases := map[string]func(*Config){
		"no sender":       func(c *Config) { c.Sender = Sender{} },
		"no recipients":   func(c *Config) { c.Recipients = nil },
		"bad code":        func(c *Config) { c.Recipients[0].Code = "k" },
		"no via":          func(c *Config) { c.Recipients[0].Via = "" },
		"duplicate":       func(c *Config) { c.Recipients[1] = c.Recipients[0] },
		"bad time":        func(c *Config) { c.Schedule.Time = "25:00" },
		"month day 31":    func(c *Config) { c.Schedule.MonthDay = 31 },
		"no weekday":      func(c *Config) { c.Schedule = Schedule{Repeat: "weekly"} },
		"biweekly no day": func(c *Config) { c.Schedule = Schedule{Repeat: "weekly", Weekdays: []int{5}, EveryWeeks: 2} },
		"months back":     func(c *Config) { c.Period.MonthsBack = 13 },
		"mode":            func(c *Config) { c.Message.Mode = "html" },
		"long extra":      func(c *Config) { c.Message.ExtraInstructions = strings.Repeat("x", MaxExtraInstruction+1) },
		"email address": func(c *Config) {
			c.Sender = Sender{Kind: SenderEmail, RouteID: testChannel}
			c.Recipients = []Recipient{{Code: "KH01", Email: "not an email"}}
		},
	}
	for name, mutate := range cases {
		cfg := validConfig()
		cfg.Recipients = append([]Recipient(nil), cfg.Recipients...)
		mutate(&cfg)
		if _, err := cfg.Normalize(); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestEmailRecipientsUseEmailRoute(t *testing.T) {
	cfg := Config{
		Sender:     Sender{Kind: SenderEmail, RouteID: testChannel, ChannelID: testChannel},
		Recipients: []Recipient{{Code: "KH01", Via: "group", GroupID: testGroup, Email: "ke.toan@example.com"}},
		Schedule:   Schedule{Repeat: "monthly", MonthDay: 0},
	}
	got, err := cfg.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	r := got.Recipients[0]
	if got.Sender.ChannelID != "" || r.Via != ViaEmail || r.GroupID != "" || r.Key() != "KH01|email|ke.toan@example.com" {
		t.Fatalf("email config not normalized: %+v %+v", got.Sender, r)
	}
}

func TestCron(t *testing.T) {
	cases := []struct {
		s    Schedule
		want string
	}{
		{Schedule{Repeat: "monthly", MonthDay: 1, Time: "08:30"}, "30 8 1 * *"},
		{Schedule{Repeat: "monthly", MonthDay: 0, Time: "17:00"}, "0 17 28-31 * *"},
		{Schedule{Repeat: "weekly", Weekdays: []int{1, 5}, Time: "09:05"}, "5 9 * * 1,5"},
	}
	for _, c := range cases {
		if got := c.s.Cron(); got != c.want {
			t.Errorf("%+v: got %q, want %q", c.s, got, c.want)
		}
	}
}

func day(s string) time.Time {
	loc, _ := time.LoadLocation("Asia/Ho_Chi_Minh")
	t, _ := time.ParseInLocation("2006-01-02 15:04", s, loc)
	return t
}

func TestDueOn(t *testing.T) {
	lastDay := Schedule{Repeat: "monthly", MonthDay: 0}
	if !lastDay.DueOn(day("2026-02-28 09:00")) || lastDay.DueOn(day("2026-03-28 09:00")) || !lastDay.DueOn(day("2026-03-31 09:00")) {
		t.Fatal("last day of month is wrong")
	}
	// Every other Saturday from Monday 2026-12-07's week.
	biweekly := Schedule{Repeat: "weekly", Weekdays: []int{6}, EveryWeeks: 2, StartDate: "2026-12-07"}
	want := map[string]bool{
		"2026-12-05 09:00": false, // before the start
		"2026-12-12 09:00": true,
		"2026-12-19 09:00": false,
		"2026-12-26 09:00": true,
		"2027-01-09 09:00": true,
		"2026-12-25 09:00": false, // Friday
	}
	for d, ok := range want {
		if got := biweekly.DueOn(day(d)); got != ok {
			t.Errorf("%s: got %v, want %v", d, got, ok)
		}
	}
	// Sunday ends the week that started on Monday.
	sunday := Schedule{Repeat: "weekly", Weekdays: []int{0}, EveryWeeks: 2, StartDate: "2026-12-07"}
	if !sunday.DueOn(day("2026-12-13 09:00")) || sunday.DueOn(day("2026-12-20 09:00")) {
		t.Fatal("Sunday belongs to the week that started on Monday")
	}
}

func TestNextRuns(t *testing.T) {
	s := Schedule{Repeat: "monthly", MonthDay: 1, Time: "09:00"}
	runs := s.NextRuns(day("2026-12-01 10:00"), 3)
	if len(runs) != 3 || runs[0].Format("2006-01-02 15:04") != "2027-01-01 09:00" || runs[2].Month() != time.March {
		t.Fatalf("got %v", runs)
	}
	runs = s.NextRuns(day("2026-12-01 08:59"), 1)
	if runs[0].Format("2006-01-02") != "2026-12-01" {
		t.Fatalf("today's run is still ahead: %v", runs)
	}
}

func TestFileMonth(t *testing.T) {
	cases := []struct {
		back      int
		send      string
		year, mon int
	}{
		{0, "2026-12-01 09:00", 2026, 12},
		{1, "2026-12-01 09:00", 2026, 11},
		{1, "2027-01-31 09:00", 2026, 12},
		{2, "2026-03-31 09:00", 2026, 1},
		{12, "2026-03-31 09:00", 2025, 3},
	}
	for _, c := range cases {
		y, m := Period{MonthsBack: c.back}.FileMonth(day(c.send))
		if y != c.year || m != c.mon {
			t.Errorf("back %d from %s: got %d-%d, want %d-%d", c.back, c.send, y, m, c.year, c.mon)
		}
	}
}

func TestCleanAIText(t *testing.T) {
	if got, err := cleanAIText("```\nDạ em gửi anh Hùng file đối soát tháng 11 ạ.\n```", 900, true); err != nil || got != "Dạ em gửi anh Hùng file đối soát tháng 11 ạ." {
		t.Fatalf("got %q %v", got, err)
	}
	for _, bad := range []string{"", `{"text":"x"}`, "Chào {khach}", "Nhắn @all", strings.Repeat("a", 1200)} {
		if _, err := cleanAIText(bad, 900, true); err == nil {
			t.Errorf("%q: expected an error", bad)
		}
	}
	if _, err := cleanAIText("Liên hệ ketoan@bbi.vn nếu cần.", 1500, false); err != nil {
		t.Errorf("email bodies may contain @: %v", err)
	}
}

func TestTidyAndEmailHTML(t *testing.T) {
	if got := tidy("a  \n\n\n\nb\n"); got != "a\n\nb" {
		t.Fatalf("tidy: %q", got)
	}
	html := emailHTML("Kính gửi <A&B>,\n\nDòng 1\nDòng 2")
	if !strings.Contains(html, "&lt;A&amp;B&gt;") || !strings.Contains(html, "Dòng 1<br>Dòng 2") || strings.Count(html, "<p>") != 2 {
		t.Fatalf("emailHTML: %s", html)
	}
}
