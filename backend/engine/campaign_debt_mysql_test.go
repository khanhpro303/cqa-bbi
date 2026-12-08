package engine

import (
	"context"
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
	if err := db.DB.AutoMigrate(&models.CampaignDebtDelivery{}); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	tenant := models.Tenant{ID: uuid.NewString(), Slug: uuid.NewString(), Name: "Nhắc nợ fixture", Settings: `{}`}
	tenantID := tenant.ID
	channel := models.Channel{ID: uuid.NewString(), TenantID: tenantID, ChannelType: personalZaloChannelType, Name: "Zalo cá nhân",
		ExternalID: "1122334455", Metadata: `{}`, CredentialsEncrypted: []byte{}}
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
	var requestedCodes []string
	loadCampaignDebtReport = func(_ context.Context, _ *config.Config, gotTenant string, codes []string, days int, _ time.Time) (customerdebt.Report, error) {
		if gotTenant != tenantID || days != 5 {
			t.Fatalf("report for %s with %d days", gotTenant, days)
		}
		requestedCodes = codes
		return report, nil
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
}
