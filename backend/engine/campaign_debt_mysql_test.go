package engine

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestCampaignDebtPersonalDeliveryMySQL(t *testing.T) {
	connectCampaignOfferTestDatabase(t)
	if err := db.DB.AutoMigrate(&models.CampaignDebtDelivery{}, &models.NotificationLog{}); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	tenant := models.Tenant{ID: uuid.NewString(), Slug: uuid.NewString(), Name: "Nhắc nợ fixture", Settings: `{}`}
	tenantID := tenant.ID
	channel := models.Channel{ID: uuid.NewString(), TenantID: tenantID, ChannelType: personalZaloChannelType, Name: "Zalo cá nhân",
		ExternalID: "1122334455", IsActive: true, Metadata: `{}`, CredentialsEncrypted: []byte{}}
	group := models.CRMGroup{ID: uuid.NewString(), TenantID: tenantID, ChannelID: channel.ID, Name: "Shop A", ZaloGroupID: "4455667788"}
	link := models.CRMGroupCustomerCode{ID: uuid.NewString(), TenantID: tenantID, GroupID: group.ID, CustomerCode: "S062", IsPrimary: true}
	campaign := models.Campaign{ID: uuid.NewString(), TenantID: tenantID, Name: "Nhắc nợ", Status: "active", ChannelID: channel.ID,
		UpdatedAt: time.Now().Truncate(time.Millisecond),
		Debt: &models.CampaignDebtConfig{UpcomingEnabled: true, UpcomingDays: 5, DueEnabled: true,
			OverdueEnabled: true, OverdueMaxReminders: 2, OverdueWindowDays: 7, OverdueTemplate: "Quá hạn {{overdue_amount}} {{currency}}"}}
	seg := models.CampaignSegment{ID: uuid.NewString(), CampaignID: campaign.ID, GroupID: group.ID, ScheduleKind: "recurring", Cron: "0 9 * * *"}
	for _, row := range []any{&tenant, &channel, &group, &link, &campaign, &seg} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		db.DB.Where("campaign_id = ?", campaign.ID).Delete(&models.CampaignDebtDelivery{})
		db.DB.Delete(&seg)
		db.DB.Delete(&campaign)
		db.DB.Delete(&link)
		db.DB.Unscoped().Delete(&group)
		db.DB.Delete(&channel)
		db.DB.Delete(&tenant)
	})

	report := customerdebt.Report{AsOf: "2026-12-08", Currency: "VND", UpcomingDays: 5, Customers: []customerdebt.Customer{{
		Code: "S062", Name: "Shop A", ClosingBalance: 300000,
		Totals:      customerdebt.Totals{OverdueAmount: 100000, DueAmount: 100000, DueSoonAmount: 200000, TotalOutstanding: 300000},
		NextDueDate: "2026-12-11", NextDueAmount: 200000, DaysUntilNextDue: 3,
	}}}
	previousLoad, previousSend := loadCampaignDebtReport, sendCampaignDebtPersonal
	t.Cleanup(func() { loadCampaignDebtReport, sendCampaignDebtPersonal = previousLoad, previousSend })
	var requestedCodes, rejectedCodes []string
	var reportErr error
	loadCampaignDebtReport = func(_ context.Context, _ *config.Config, gotTenant string, codes []string, days int, _ time.Time) (customerdebt.Report, []string, error) {
		if gotTenant != tenantID || days != 5 {
			t.Fatalf("report for %s with %d days", gotTenant, days)
		}
		requestedCodes = codes
		return report, rejectedCodes, reportErr
	}
	var sent []CampaignDebtNotice
	outcome := CampaignDebtSent
	sendCampaignDebtPersonal = func(_ context.Context, notice CampaignDebtNotice) (string, error) {
		sent = append(sent, notice)
		return outcome, nil
	}

	b := campaignBroadcast{campaign: &campaign, channel: &channel, tenantID: tenantID}
	fire := func() models.CampaignRun {
		run := models.CampaignRun{StartedAt: time.Now()}
		b.fireDebt(ctx, group, seg, &run)
		return run
	}
	// The Chatbot group is not ready: nothing is reserved, so it retries later.
	outcome = CampaignDebtSkipped
	if run := fire(); run.Status != "error" || run.ErrorMessage != "debt_personal_target_unavailable" {
		t.Fatalf("skipped run = %+v", run)
	}
	outcome = CampaignDebtSent
	run := fire()
	if run.Status != "success" || run.SentCount != 1 || len(requestedCodes) != 1 || requestedCodes[0] != "S062" {
		t.Fatalf("first run = %+v codes=%v", run, requestedCodes)
	}
	last := sent[len(sent)-1]
	if last.Kind != customerdebt.NoticeOverdue || last.Text != "Quá hạn 1.000 VND" || last.ZaloGroupID != group.ZaloGroupID ||
		len(last.DeliveryID) != 64 || last.ChannelID != channel.ID {
		t.Fatalf("overdue notice = %+v", last)
	}
	firstID := last.DeliveryID
	// A later run the same day sends the next notice once; the third has nothing left.
	if run := fire(); run.SentCount != 1 || sent[len(sent)-1].Kind != customerdebt.NoticeUpcoming {
		t.Fatalf("second run = %+v, notice %+v", run, sent[len(sent)-1])
	}
	calls := len(sent)
	if run := fire(); run.Status != "skipped" || len(sent) != calls {
		t.Fatalf("third run = %+v, sends %d -> %d", run, calls, len(sent))
	}
	// An uncertain send keeps its reservation and is not retried.
	report.AsOf = "2026-12-11" // three days after the first overdue notice (7 days / 2 times)
	outcome = CampaignDebtUnknown
	if run := fire(); run.ErrorMessage != "debt_zalo_outcome_unknown" {
		t.Fatalf("uncertain run = %+v", run)
	}
	outcome = CampaignDebtSent
	calls = len(sent)
	if run := fire(); run.SentCount != 0 || len(sent) != calls {
		t.Fatalf("uncertain overdue notice was retried: %+v", run)
	}
	if sent[len(sent)-1].DeliveryID == firstID {
		t.Fatal("each notice needs its own delivery id")
	}
	var rows int64
	db.DB.Model(&models.CampaignDebtDelivery{}).Where("campaign_id = ?", campaign.ID).Count(&rows)
	if rows != 3 {
		t.Fatalf("reservations = %d, want 3", rows)
	}

	rejected := models.CRMGroupCustomerCode{ID: uuid.NewString(), TenantID: tenantID, GroupID: group.ID, CustomerCode: "KH-OLD"}
	second := models.CRMGroupCustomerCode{ID: uuid.NewString(), TenantID: tenantID, GroupID: group.ID, CustomerCode: "S063"}
	for _, row := range []*models.CRMGroupCustomerCode{&rejected, &second} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.DB.Delete(row) })
	}

	rejectedCodes = []string{rejected.CustomerCode}
	report.AsOf = "2026-12-16"
	report.Customers = append(report.Customers, customerdebt.Customer{
		Code: second.CustomerCode, Name: "Shop B", ClosingBalance: 270000,
		Totals: customerdebt.Totals{OverdueAmount: 270000},
	})
	report.Totals.OverdueAmount = 370000
	campaign.Debt.OverdueTemplate = "{{customer_code}} · {{customer_name}} · Quá hạn {{overdue_amount}} {{currency}}"

	if run := fire(); run.Status != "error" || run.SentCount != 2 || run.FailCount != 1 ||
		!strings.Contains(run.ErrorMessage, rejected.CustomerCode) || len(sent) != calls+2 {
		t.Fatalf("partial report run=%+v sends=%v", run, sent[calls:])
	}
	a, bNotice := sent[calls], sent[calls+1]
	if a.CustomerCode != link.CustomerCode || a.Text != "S062 · Shop A · Quá hạn 1.000 VND" ||
		bNotice.CustomerCode != second.CustomerCode || bNotice.Text != "S063 · Shop B · Quá hạn 2.700 VND" ||
		a.DeliveryID == bNotice.DeliveryID {
		t.Fatalf("expected separate code-specific notices, got %+v and %+v", a, bNotice)
	}

	t.Run("send now consumes the one-time schedule after partial recovery", func(t *testing.T) {
		t.Setenv("JWT_SECRET", "local-test-jwt-secret-at-least-32-bytes")
		t.Setenv("ENCRYPTION_KEY", "01234567890123456789012345678901")
		t.Setenv("DB_PASSWORD", "local-fixture-password")
		t.Setenv("CQA_MESSENGER_JOURNEY_ENABLED", "false")

		future := time.Now().Add(time.Hour).Truncate(time.Millisecond)
		if err := db.DB.Model(&seg).Updates(map[string]any{"schedule_kind": "once", "run_at": future, "next_run_at": future}).Error; err != nil {
			t.Fatal(err)
		}
		campaign.Debt.OverdueWindowDays = 2
		if err := db.DB.Model(&campaign).Select("Debt").Updates(&campaign).Error; err != nil {
			t.Fatal(err)
		}

		loadSegment := func() models.CampaignSegment {
			t.Helper()
			var saved models.CampaignSegment
			if err := db.DB.First(&saved, "id = ?", seg.ID).Error; err != nil {
				t.Fatal(err)
			}
			return saved
		}
		report.AsOf = "2026-12-20"
		before := len(sent)
		reportErr = errors.New("debt_report_failed")
		count, failed, err := SendCampaignNow(ctx, campaign.ID, tenantID)
		if err != nil || count != 0 || failed != 2 || len(sent) != before || loadSegment().NextRunAt == nil {
			t.Fatalf("a failed retry should leave the one-time schedule pending: sent=%d failed=%d err=%v", count, failed, err)
		}

		reportErr = nil
		count, failed, err = SendCampaignNow(ctx, campaign.ID, tenantID)
		if err != nil || count != 2 || failed != 1 || len(sent) != before+2 {
			t.Fatalf("early send: sent=%d failed=%d err=%v notices=%v", count, failed, err, sent[before:])
		}
		first, next := sent[before], sent[before+1]
		if first.Text != "S062 · Shop A · Quá hạn 1.000 VND" ||
			next.Text != "S063 · Shop B · Quá hạn 2.700 VND" || first.DeliveryID == next.DeliveryID {
			t.Fatalf("expected separate code-specific notices, got %+v and %+v", first, next)
		}

		// Advance the fixture to the original slot on a later report date,
		// when a new overdue notice would otherwise be allowed for each code.
		report.AsOf = "2026-12-21"
		saved := loadSegment()
		due := time.Now().Add(-time.Second).Truncate(time.Millisecond)
		updates := map[string]any{"run_at": due}
		if saved.NextRunAt != nil {
			updates["next_run_at"] = due
		}
		if err := db.DB.Model(&saved).Updates(updates).Error; err != nil {
			t.Fatal(err)
		}
		(&Scheduler{}).fireCampaignSegment(seg.ID)
		if len(sent) != before+2 {
			t.Errorf("one-time scheduler sent %d duplicate notices", len(sent)-before-2)
		}
		var savedCampaign models.Campaign
		if err := db.DB.First(&savedCampaign, "id = ?", campaign.ID).Error; err != nil {
			t.Fatal(err)
		}
		if saved.NextRunAt != nil || savedCampaign.Status != "done" {
			t.Errorf("early send should complete the once segment and campaign: next=%v status=%s", saved.NextRunAt, savedCampaign.Status)
		}
	})

}

// A debt reminder the action guard holds is neither sent nor reserved, and
// staff are warned once for the run.
func TestCampaignDebtHeldByActionGuardMySQL(t *testing.T) {
	connectCampaignOfferTestDatabase(t)
	if err := db.DB.AutoMigrate(&models.CampaignDebtDelivery{}, &models.NotificationLog{}); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	tenant := models.Tenant{ID: uuid.NewString(), Slug: uuid.NewString(), Name: "Guard fixture", Settings: `{}`}
	channel := models.Channel{ID: uuid.NewString(), TenantID: tenant.ID, ChannelType: personalZaloChannelType, Name: "Zalo cá nhân",
		ExternalID: "1122334466", IsActive: true, Metadata: `{}`, CredentialsEncrypted: []byte{}}
	group := models.CRMGroup{ID: uuid.NewString(), TenantID: tenant.ID, ChannelID: channel.ID, Name: "Shop Thuần", ZaloGroupID: "4455667799"}
	link := models.CRMGroupCustomerCode{ID: uuid.NewString(), TenantID: tenant.ID, GroupID: group.ID, CustomerCode: "S084", IsPrimary: true}
	campaign := models.Campaign{ID: uuid.NewString(), TenantID: tenant.ID, Name: "Nhắc nợ 9h", Status: "active", ChannelID: channel.ID,
		Debt: &models.CampaignDebtConfig{OverdueEnabled: true, OverdueMaxReminders: 2, OverdueWindowDays: 7, OverdueTemplate: "Quá hạn {{overdue_amount}} {{currency}}"}}
	seg := models.CampaignSegment{ID: uuid.NewString(), CampaignID: campaign.ID, GroupID: group.ID, ScheduleKind: "recurring", Cron: "0 9 * * *"}
	for _, row := range []any{&tenant, &channel, &group, &link, &campaign, &seg} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		db.DB.Where("campaign_id = ?", campaign.ID).Delete(&models.CampaignDebtDelivery{})
		db.DB.Where("tenant_id = ?", tenant.ID).Delete(&models.NotificationLog{})
		db.DB.Delete(&seg)
		db.DB.Delete(&campaign)
		db.DB.Delete(&link)
		db.DB.Unscoped().Delete(&group)
		db.DB.Delete(&channel)
		db.DB.Delete(&tenant)
	})
	report := customerdebt.Report{AsOf: "2026-12-18", Currency: "VND", Customers: []customerdebt.Customer{{
		Code: "S084", Name: "Shop Thuần", ClosingBalance: 500000, Totals: customerdebt.Totals{OverdueAmount: 500000, TotalOutstanding: 500000},
	}}}
	previousLoad, previousSend, previousAlert := loadCampaignDebtReport, sendCampaignDebtPersonal, sendActionGuardAlert
	t.Cleanup(func() {
		loadCampaignDebtReport, sendCampaignDebtPersonal, sendActionGuardAlert = previousLoad, previousSend, previousAlert
		RegisterActionGuard(nil)
	})
	loadCampaignDebtReport = func(context.Context, *config.Config, string, []string, int, time.Time) (customerdebt.Report, []string, error) {
		return report, nil, nil
	}
	sends := 0
	sendCampaignDebtPersonal = func(context.Context, CampaignDebtNotice) (string, error) {
		sends++
		return CampaignDebtSent, nil
	}
	var alerts []string
	sendActionGuardAlert = func(_ context.Context, ch models.Channel, sourceGroups []string, _, body string) (string, error) {
		if ch.ID != channel.ID || !slices.Equal(sourceGroups, []string{group.ZaloGroupID}) {
			t.Errorf("alert via %s from %v", ch.ID, sourceGroups)
		}
		alerts = append(alerts, body)
		return "staff-group", nil
	}
	var asked []ActionCheck
	RegisterActionGuard(func(_ context.Context, a ActionCheck) ActionDecision {
		asked = append(asked, a)
		return ActionDecision{Hold: true, Reason: "Chị Thuần không thích bị đòi nợ lúc 9h sáng", Advice: "Gửi sau 10:00",
			Memories: []string{"Chị Thuần không thích bị đòi nợ lúc 09:00"}}
	})

	b := campaignBroadcast{campaign: &campaign, channel: &channel, tenantID: tenant.ID}
	run := models.CampaignRun{StartedAt: time.Now()}
	b.fireDebt(ctx, group, seg, &run)
	b.warnHeld(ctx)
	if run.Status != "skipped" || run.SentCount != 0 || run.FailCount != 0 || sends != 0 {
		t.Fatalf("held run = %+v, %d sends", run, sends)
	}
	if len(asked) != 1 || asked[0].Kind != ActionCampaignDebt || asked[0].CRMGroupID != group.ID ||
		strings.Join(asked[0].CustomerCodes, ",") != "S084" || asked[0].Text != "Quá hạn 5.000 VND" {
		t.Fatalf("guard asked %+v", asked)
	}
	var reserved int64
	db.DB.Model(&models.CampaignDebtDelivery{}).Where("campaign_id = ?", campaign.ID).Count(&reserved)
	if reserved != 0 {
		t.Fatalf("held reminder reserved %d deliveries", reserved)
	}
	if len(alerts) != 1 || !strings.Contains(alerts[0], "S084") || !strings.Contains(alerts[0], "Gửi sau 10:00") ||
		!strings.Contains(alerts[0], "Nhắc nợ 9h") {
		t.Fatalf("alerts = %q", alerts)
	}
	var logged int64
	db.DB.Model(&models.NotificationLog{}).Where("tenant_id = ? AND source = ? AND job_id = ?", tenant.ID, actionGuardSource, campaign.ID).Count(&logged)
	if logged != 1 {
		t.Fatalf("warning logs = %d", logged)
	}

	// The guard lets it go: the reminder is sent as before.
	RegisterActionGuard(func(context.Context, ActionCheck) ActionDecision { return ActionDecision{} })
	run = models.CampaignRun{StartedAt: time.Now()}
	b.fireDebt(ctx, group, seg, &run)
	b.warnHeld(ctx)
	if run.Status != "success" || sends != 1 || len(alerts) != 1 {
		t.Fatalf("allowed run = %+v, %d sends, %d alerts", run, sends, len(alerts))
	}

	// Deleted while the second customer is checked: nobody is asked about the
	// third, nothing is sent, and staff hear nothing about the first.
	report.Customers = nil
	for _, code := range []string{"S091", "S092", "S093"} {
		extra := models.CRMGroupCustomerCode{ID: uuid.NewString(), TenantID: tenant.ID, GroupID: group.ID, CustomerCode: code}
		if err := db.DB.Create(&extra).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.DB.Delete(&extra) })
		report.Customers = append(report.Customers, customerdebt.Customer{Code: code, Name: code, ClosingBalance: 500000,
			Totals: customerdebt.Totals{OverdueAmount: 500000, TotalOutstanding: 500000}})
	}
	checks := 0
	RegisterActionGuard(func(context.Context, ActionCheck) ActionDecision {
		if checks++; checks == 2 {
			db.DB.Delete(&seg)
			db.DB.Delete(&campaign)
		}
		return ActionDecision{Hold: checks == 1}
	})
	run = models.CampaignRun{StartedAt: time.Now()}
	b.fireDebt(ctx, group, seg, &run)
	b.warnHeld(ctx)
	if checks != 2 || sends != 1 || len(alerts) != 1 {
		t.Fatalf("deleted campaign: %d checks, %d sends, %d alerts", checks, sends, len(alerts))
	}
	// Alerts that were on their way during the delete are not logged either.
	recordActionGuardLog(ctx, ActionCheck{TenantID: tenant.ID, Kind: ActionCampaignDebt, RefID: campaign.ID}, "staff-group", "late", nil)
	recordCampaignAlertLog(tenant.ID, campaign.ID, "telegram", "staff", "late", "late", "sent", "")
	db.DB.Model(&models.NotificationLog{}).Where("tenant_id = ? AND body = ?", tenant.ID, "late").Count(&logged)
	if logged != 0 {
		t.Fatalf("late alert logs = %d", logged)
	}
}
