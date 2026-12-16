package engine

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func debtHistory(kind string, keys ...string) []models.CampaignDebtDelivery {
	rows := make([]models.CampaignDebtDelivery, 0, len(keys))
	for _, key := range keys {
		rows = append(rows, models.CampaignDebtDelivery{Kind: kind, DueKey: key})
	}
	return rows
}

func TestPlanDebtNoticeSpreadsOverdueRemindersOverTheWindow(t *testing.T) {
	cfg := models.CampaignDebtConfig{OverdueEnabled: true, OverdueMaxReminders: 3, OverdueWindowDays: 7}
	customer := customerdebt.Customer{Totals: customerdebt.Totals{OverdueAmount: 100}}
	var history []models.CampaignDebtDelivery
	var sentOn []string
	// A daily schedule for 15 days.
	for day := 1; day <= 15; day++ {
		today := addDays("2026-11-30", day)
		plan, ok := planDebtNotice(cfg, customer, today, history)
		if !ok {
			continue
		}
		if plan.Kind != customerdebt.NoticeOverdue || plan.DueKey != today {
			t.Fatalf("plan on %s = %+v", today, plan)
		}
		history = append(history, debtHistory(plan.Kind, plan.DueKey)...)
		sentOn = append(sentOn, today)
	}
	want := "2026-12-01,2026-12-03,2026-12-05,2026-12-08,2026-12-10,2026-12-12,2026-12-15"
	if got := strings.Join(sentOn, ","); got != want {
		t.Fatalf("overdue reminders on %s, want %s", got, want)
	}
}

func TestPlanDebtNoticePrefersUrgentKindsAndSendsEachOnce(t *testing.T) {
	cfg := models.CampaignDebtConfig{UpcomingEnabled: true, UpcomingDays: 5, DueEnabled: true,
		OverdueEnabled: true, OverdueMaxReminders: 1, OverdueWindowDays: 7}
	customer := customerdebt.Customer{
		Totals:      customerdebt.Totals{OverdueAmount: 100, DueTodayAmount: 50},
		NextDueDate: "2026-12-12", DaysUntilNextDue: 4,
	}
	today := "2026-12-08"
	plan, ok := planDebtNotice(cfg, customer, today, nil)
	if !ok || plan.Kind != customerdebt.NoticeOverdue {
		t.Fatalf("first plan = %+v, %v", plan, ok)
	}
	history := debtHistory(customerdebt.NoticeOverdue, today)
	// Overdue was sent today: the due-today notice still goes out on a later run.
	plan, ok = planDebtNotice(cfg, customer, today, history)
	if !ok || plan.Kind != customerdebt.NoticeDue || plan.DueKey != today {
		t.Fatalf("second plan = %+v, %v", plan, ok)
	}
	history = append(history, debtHistory(customerdebt.NoticeDue, today)...)
	plan, ok = planDebtNotice(cfg, customer, today, history)
	if !ok || plan.Kind != customerdebt.NoticeUpcoming || plan.DueKey != "2026-12-12" {
		t.Fatalf("third plan = %+v, %v", plan, ok)
	}
	history = append(history, debtHistory(customerdebt.NoticeUpcoming, "2026-12-12")...)
	if plan, ok = planDebtNotice(cfg, customer, today, history); ok {
		t.Fatalf("nothing left to send, got %+v", plan)
	}
	// The upcoming notice waits until the due date is inside the window.
	customer = customerdebt.Customer{NextDueDate: "2026-12-20", DaysUntilNextDue: 12}
	if plan, ok = planDebtNotice(cfg, customer, today, nil); ok {
		t.Fatalf("due date beyond %d days announced: %+v", cfg.UpcomingDays, plan)
	}
}

func TestNormalizeCampaignDebtChecksRulesAndTemplates(t *testing.T) {
	for name, tc := range map[string]struct {
		cfg  models.CampaignDebtConfig
		want string
	}{
		"nothing on":        {models.CampaignDebtConfig{}, "debt_no_notice_kind"},
		"upcoming too long": {models.CampaignDebtConfig{UpcomingEnabled: true, UpcomingDays: 91}, "debt_invalid_upcoming_days"},
		"overdue no limit":  {models.CampaignDebtConfig{OverdueEnabled: true, OverdueWindowDays: 7}, "debt_invalid_overdue_rule"},
		"bad variable":      {models.CampaignDebtConfig{DueEnabled: true, DueTemplate: "{{password}}"}, "debt_invalid_template"},
		"valid":             {models.CampaignDebtConfig{DueEnabled: true, DueTemplate: "  Hạn {{as_of}} "}, ""},
	} {
		cfg := tc.cfg
		if got := NormalizeCampaignDebt(&cfg); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
		if tc.want == "" && (cfg.DueTemplate != "Hạn {{as_of}}" || cfg.UpcomingDays != customerdebt.DefaultUpcomingDays) {
			t.Errorf("%s: not normalized: %+v", name, cfg)
		}
	}
}

func TestRenderDebtNoticeUsesCampaignOrBuiltInTemplate(t *testing.T) {
	report := customerdebt.Report{AsOf: "2026-12-08", Currency: "VND", UpcomingDays: 5, Customers: []customerdebt.Customer{{
		Code: "S062", Name: "Shop A", Totals: customerdebt.Totals{TotalOutstanding: 150000000, DueSoonAmount: 100000000},
		ClosingBalance: 150000000, NextDueDate: "2026-12-12", NextDueAmount: 100000000, DaysUntilNextDue: 4,
	}}}
	customer := report.Customers[0]
	text, err := renderDebtNotice(report, customer, models.CampaignDebtConfig{}, customerdebt.NoticeUpcoming)
	if err != nil || !strings.Contains(text, "Shop A") || !strings.Contains(text, "còn 4 ngày") {
		t.Fatalf("built-in upcoming = %q, %v", text, err)
	}
	cfg := models.CampaignDebtConfig{UpcomingTemplate: "{{customer_code}}: {{next_due_amount}} {{currency}} hạn {{next_due_date}}"}
	text, err = renderDebtNotice(report, customer, cfg, customerdebt.NoticeUpcoming)
	if err != nil || !strings.HasPrefix(text, "S062: ") || !strings.Contains(text, "VND") {
		t.Fatalf("custom upcoming = %q, %v", text, err)
	}
	report.Customers[0].Name = "[@123] spam"
	if _, err := renderDebtNotice(report, report.Customers[0], models.CampaignDebtConfig{}, customerdebt.NoticeUpcoming); err == nil {
		t.Fatal("a name that would tag group members must not be sent")
	}
}

func TestCampaignDebtOverduePresetUsesTheExistingRenderPath(t *testing.T) {
	cfg := models.CampaignDebtConfig{
		OverdueEnabled: true, OverdueMaxReminders: 3, OverdueWindowDays: 7,
		OverdueTemplate: customerdebt.DetailedOverdueNotice,
	}
	if code := NormalizeCampaignDebt(&cfg); code != "" {
		t.Fatalf("could not save the detailed preset: %s", code)
	}
	customer := customerdebt.Customer{
		Code: "FIXTURE", Totals: customerdebt.Totals{OverdueAmount: 300000},
		Documents: []customerdebt.Document{
			{OrderNumber: "DH1234567", Status: "overdue", DueDate: "2026-12-10", Balance: 300000},
		},
	}
	report := customerdebt.Report{AsOf: "2026-12-11", Currency: "VND", Customers: []customerdebt.Customer{customer}}
	plan, ok := planDebtNotice(cfg, customer, report.AsOf, nil)
	if !ok || plan.Kind != customerdebt.NoticeOverdue {
		t.Fatalf("expected an overdue notice, got %+v (ok=%t)", plan, ok)
	}
	message, err := renderDebtNotice(report, customer, cfg, plan.Kind)
	if err != nil || !strings.Contains(message, "DH1234567: 3.000 quá hạn 1 ngày") {
		t.Fatalf("detailed campaign notice = %q, %v", message, err)
	}
}

func TestCampaignDebtReportRetriesOnlyWithinRequestedCodes(t *testing.T) {
	for _, tc := range []struct {
		name       string
		unknown    []string
		remaining  []string
		rejected   []string
		wantError  bool
		retryError bool
	}{
		{"partial", []string{"kh-old"}, []string{"KH-A", "KH-B"}, []string{"KH-OLD"}, false, false},
		{"all rejected", []string{"KH-A", "KH-OLD", "KH-B"}, nil, []string{"KH-A", "KH-OLD", "KH-B"}, false, false},
		{"unexpected upstream code", []string{"KH-OLD", "OTHER"}, nil, nil, true, false},
		{"retry fails", []string{"KH-OLD"}, []string{"KH-A", "KH-B"}, []string{"KH-OLD"}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := []string{"KH-A", "KH-OLD", "KH-B"}
			var attempts [][]string
			report, rejected, err := fetchCampaignDebtReport(original, func(codes []string) (customerdebt.Report, error) {
				attempts = append(attempts, slices.Clone(codes))
				if len(attempts) == 1 {
					return customerdebt.Report{}, &pkg.CloudifyUnknownDebtCustomerCodesError{Codes: tc.unknown}
				}
				if tc.retryError {
					return customerdebt.Report{}, errors.New("Cloudify unavailable")
				}
				return customerdebt.Report{AsOf: "2026-12-15"}, nil
			})
			wantAttempts := [][]string{original}
			if tc.remaining != nil {
				wantAttempts = append(wantAttempts, tc.remaining)
			}
			if !slices.EqualFunc(attempts, wantAttempts, slices.Equal[[]string]) || !slices.Equal(rejected, tc.rejected) || (err != nil) != tc.wantError {
				t.Fatalf("attempts=%v rejected=%v err=%v", attempts, rejected, err)
			}
			if tc.remaining != nil && !tc.wantError && report.AsOf != "2026-12-15" {
				t.Fatalf("missing successful retry report: %+v", report)
			}
		})
	}
}
