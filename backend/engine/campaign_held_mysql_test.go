package engine

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// A customer the AI holds in a one-time campaign does not lose the message:
// the campaign stays open, and only they get it once a person says so.
func TestHeldCustomersOfOneTimeCampaignMySQL(t *testing.T) {
	connectCampaignOfferTestDatabase(t)
	if err := db.DB.AutoMigrate(&models.Campaign{}, &models.CampaignSegment{}, &models.CampaignRun{}, &models.CampaignDebtDelivery{}, &models.NotificationLog{}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("JWT_SECRET", "local-test-jwt-secret-at-least-32-bytes")
	t.Setenv("ENCRYPTION_KEY", "01234567890123456789012345678901")
	t.Setenv("DB_PASSWORD", "local-fixture-password")
	t.Setenv("CQA_MESSENGER_JOURNEY_ENABLED", "false")
	tenant := models.Tenant{ID: uuid.NewString(), Slug: uuid.NewString(), Name: "Held fixture", Settings: `{}`}
	channel := models.Channel{ID: uuid.NewString(), TenantID: tenant.ID, ChannelType: personalZaloChannelType, Name: "Zalo cá nhân",
		ExternalID: "1122334477", IsActive: true, Metadata: `{}`, CredentialsEncrypted: []byte{}}
	group := models.CRMGroup{ID: uuid.NewString(), TenantID: tenant.ID, ChannelID: channel.ID, Name: "Shop Thuần", ZaloGroupID: "4455667700"}
	past := time.Now().Add(-time.Minute).Truncate(time.Millisecond)
	campaign := models.Campaign{ID: uuid.NewString(), TenantID: tenant.ID, Name: "Nhắc nợ một lần", Status: "active", ChannelID: channel.ID,
		UpdatedAt: time.Now().Truncate(time.Millisecond),
		Debt:      &models.CampaignDebtConfig{OverdueEnabled: true, OverdueMaxReminders: 2, OverdueWindowDays: 7}}
	seg := models.CampaignSegment{ID: uuid.NewString(), CampaignID: campaign.ID, GroupID: group.ID, ScheduleKind: "once", RunAt: &past, NextRunAt: &past}
	rows := []any{&tenant, &channel, &group, &campaign, &seg}
	report := customerdebt.Report{AsOf: "2026-12-18", Currency: "VND"}
	for _, code := range []string{"S084", "S085"} {
		rows = append(rows, &models.CRMGroupCustomerCode{ID: uuid.NewString(), TenantID: tenant.ID, GroupID: group.ID, CustomerCode: code, IsPrimary: code == "S084"})
		report.Customers = append(report.Customers, customerdebt.Customer{Code: code, Name: code, ClosingBalance: 500000,
			Totals: customerdebt.Totals{OverdueAmount: 500000, TotalOutstanding: 500000}})
	}
	for _, row := range rows {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		db.DB.Where("campaign_id = ?", campaign.ID).Delete(&models.CampaignDebtDelivery{})
		db.DB.Where("campaign_id = ?", campaign.ID).Delete(&models.CampaignRun{})
		for _, row := range slices.Backward(rows) {
			db.DB.Unscoped().Delete(row)
		}
	})
	previousLoad, previousSend := loadCampaignDebtReport, sendCampaignDebtPersonal
	t.Cleanup(func() {
		loadCampaignDebtReport, sendCampaignDebtPersonal = previousLoad, previousSend
		RegisterActionGuard(nil)
	})
	loadCampaignDebtReport = func(context.Context, *config.Config, string, []string, int, time.Time) (customerdebt.Report, []string, error) {
		return report, nil, nil
	}
	var sent []string
	var sendErr error
	sendCampaignDebtPersonal = func(_ context.Context, n CampaignDebtNotice) (string, error) {
		if sendErr != nil {
			return CampaignDebtFailed, sendErr
		}
		sent = append(sent, n.CustomerCode)
		return CampaignDebtSent, nil
	}
	asked := 0
	RegisterActionGuard(func(_ context.Context, a ActionCheck) ActionDecision {
		asked++
		return ActionDecision{Hold: slices.Contains(a.CustomerCodes, "S084"), Reason: "Không nhắc nợ trước 9h"}
	})
	state := func() (models.CampaignSegment, string) {
		t.Helper()
		var s models.CampaignSegment
		var c models.Campaign
		if err := db.DB.Take(&s, "id = ?", seg.ID).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.DB.Take(&c, "id = ?", campaign.ID).Error; err != nil {
			t.Fatal(err)
		}
		return s, c.Status
	}

	got, err := SendCampaign(t.Context(), campaign.ID, tenant.ID)
	if err != nil || got != (CampaignSendResult{Sent: 1, Held: 1}) || !slices.Equal(sent, []string{"S085"}) || asked != 2 {
		t.Fatalf("first send = %+v, %v; sent %v, asked %d", got, err, sent, asked)
	}
	s, status := state()
	if s.HeldCount != 1 || !slices.Equal(s.HeldCodes, models.JSONStringSlice{"S084"}) || s.NextRunAt != nil || status != "active" {
		t.Fatalf("after the hold: held %d %v, next %v, campaign %s", s.HeldCount, s.HeldCodes, s.NextRunAt, status)
	}

	// A send that fails leaves the customer waiting.
	report.AsOf, sendErr = "2026-12-25", errors.New("gateway down")
	if got, err = SendHeldCampaign(t.Context(), campaign.ID, tenant.ID); err != nil || got.Sent != 0 || got.Fail != 1 {
		t.Fatalf("failed held send = %+v, %v", got, err)
	}
	if s, status = state(); s.HeldCount != 1 || !slices.Equal(s.HeldCodes, models.JSONStringSlice{"S084"}) || status != "active" {
		t.Fatalf("after the failed send: held %d %v, campaign %s", s.HeldCount, s.HeldCodes, status)
	}

	// A person sends it: the guard is not asked again, and S085, who has the
	// message, gets no other.
	report.AsOf, sendErr = "2026-12-26", nil
	got, err = SendHeldCampaign(t.Context(), campaign.ID, tenant.ID)
	if err != nil || got != (CampaignSendResult{Sent: 1}) || !slices.Equal(sent, []string{"S085", "S084"}) || asked != 2 {
		t.Fatalf("held send = %+v, %v; sent %v, asked %d", got, err, sent, asked)
	}
	if s, status = state(); s.HeldCount != 0 || len(s.HeldCodes) != 0 || status != "done" {
		t.Fatalf("after the held send: held %d %v, campaign %s", s.HeldCount, s.HeldCodes, status)
	}
}
