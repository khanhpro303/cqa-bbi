package cloudifyorders

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestFollowUpTransportRejectsConcurrentAliasesAndPreservesUnknown(t *testing.T) {
	database := testDatabase(t)
	if err := database.AutoMigrate(&models.CampaignFollowUpDelivery{}, &models.CampaignRun{}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	base := models.CampaignFollowUpDelivery{
		TenantID: "tenant", CampaignID: "campaign", EventID: "event", OrderCode: "DH100",
		ChannelID: "oa", ZaloGroupID: "same-zalo-thread", DueAt: now, ClaimedAt: &now, Status: followUpSending,
	}
	jobs := []models.CampaignFollowUpDelivery{base, base}
	jobs[0].ID, jobs[0].GroupID = "job1", "group1"
	jobs[1].ID, jobs[1].GroupID = "job2", "group2"
	if err := database.Create(&jobs).Error; err != nil {
		t.Fatal(err)
	}
	type result struct {
		job models.CampaignFollowUpDelivery
		key string
		err error
	}
	reservations := make(chan result, len(jobs))
	for _, job := range jobs {
		go func() {
			runner := &FollowUpRunner{db: database}
			key, err := runner.reserveFollowUpTransport(t.Context(), job, job.ZaloGroupID)
			reservations <- result{job, key, err}
		}()
	}
	var owner, other result
	for range jobs {
		reservation := <-reservations
		switch {
		case reservation.err == nil && len(reservation.key) == 64 && owner.key == "":
			owner = reservation
		case errors.Is(reservation.err, errFollowUpTransportBusy) && other.job.ID == "":
			other = reservation
		default:
			t.Fatalf("unexpected claim: %+v", reservation)
		}
	}
	runner := &FollowUpRunner{db: database}
	if owner.key == "" || other.job.ID == "" {
		t.Fatal("expected exactly one winner and one busy alias")
	}
	if err := runner.finish(t.Context(), owner.job, followUpUnknown, "zalo_outcome_unknown", "", now); err != nil {
		t.Fatal(err)
	}
	if _, err := runner.reserveFollowUpTransport(t.Context(), other.job, other.job.ZaloGroupID); !errors.Is(err, errFollowUpAlreadyDelivered) {
		t.Fatalf("an ambiguous send must block aliases after restart: %v", err)
	}
	independent := other.job
	independent.ID, independent.CampaignID = "independent", "separate-campaign"
	if err := database.Create(&independent).Error; err != nil {
		t.Fatal(err)
	}
	if key, err := runner.reserveFollowUpTransport(t.Context(), independent, independent.ZaloGroupID); err != nil || key == owner.key {
		t.Fatalf("another campaign should have its own reservation: %q %v", key, err)
	}
}

type followUpNoticeFixture struct {
	InternbotDraftSender
	recipient InternbotDraftRecipient
	notice    func(InternbotDraftRecipient, string, string) error
}

func (f followUpNoticeFixture) Recipients(context.Context, string, string, time.Time) ([]InternbotDraftRecipient, error) {
	return []InternbotDraftRecipient{f.recipient}, nil
}

func (f followUpNoticeFixture) SendNotice(_ context.Context, _, _ string, _ time.Time, recipient InternbotDraftRecipient, key, body string) error {
	return f.notice(recipient, key, body)
}

func TestFollowUpPersonalModesDeduplicateRealRecipient(t *testing.T) {
	database := testDatabase(t)
	if err := database.AutoMigrate(&models.CampaignFollowUpDelivery{}, &models.CampaignRun{}); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name              string
		recipient         InternbotDraftRecipient
		crmThread1        string
		crmThread2        string
		wantOutcome       string
		wantProviderError bool
	}{
		{
			name: "personal-chatbot", recipient: InternbotDraftRecipient{ChannelID: "personal", GroupID: "900", CustomerDelivery: true},
			crmThread1: "900", crmThread2: "900", wantOutcome: followUpSent,
		},
		{
			name: "internbot", recipient: InternbotDraftRecipient{ChannelID: "personal", GroupID: "901"},
			crmThread1: "910", crmThread2: "911", wantOutcome: followUpDrafted,
		},
		{
			name: "ambiguous-personal-chatbot", recipient: InternbotDraftRecipient{ChannelID: "personal", GroupID: "902", CustomerDelivery: true},
			crmThread1: "902", crmThread2: "902", wantOutcome: followUpUnknown, wantProviderError: true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			now := time.Now().UTC().Truncate(time.Second)
			base := models.CampaignFollowUpDelivery{
				TenantID: "tenant", CampaignID: test.name, EventID: "event", OrderCode: "DH100", CustomerMA: "S061",
				ChannelID: test.recipient.ChannelID, DueAt: now, ClaimedAt: &now, Status: followUpSending,
			}
			jobs := []models.CampaignFollowUpDelivery{base, base}
			jobs[0].ID, jobs[0].GroupID, jobs[0].ZaloGroupID = test.name+"-1", "group1", test.crmThread1
			jobs[1].ID, jobs[1].GroupID, jobs[1].ZaloGroupID = test.name+"-2", "group2", test.crmThread2
			if err := database.Create(&jobs).Error; err != nil {
				t.Fatal(err)
			}
			var sends int
			sender := followUpNoticeFixture{
				recipient: test.recipient,
				notice: func(recipient InternbotDraftRecipient, key, body string) error {
					sends++
					if recipient.GroupID != test.recipient.GroupID || len(key) != 64 {
						t.Fatalf("invalid provider destination/key: %q %q", recipient.GroupID, key)
					}
					if draft := strings.HasPrefix(body, "[Internbot]"); draft == recipient.CustomerDelivery {
						t.Fatalf("incorrect draft wrapper: %q", body)
					}
					if test.wantProviderError {
						return &PersonalNoticeDeliveryUncertain{Err: context.DeadlineExceeded}
					}
					return nil
				},
			}
			channel := models.Channel{ID: test.recipient.ChannelID, ChannelType: "personal_zalo_import"}
			runner := NewFollowUpRunner(database, "", sender)
			outcome, _, err := runner.sendNotice(t.Context(), channel, jobs[0], "Anh/chị đã nhận đủ DH100 chưa ạ?", now)
			if outcome != test.wantOutcome || (err != nil) != test.wantProviderError {
				t.Fatalf("first delivery: outcome=%q error=%v", outcome, err)
			}
			if err := runner.finish(t.Context(), jobs[0], outcome, "", "", now); err != nil {
				t.Fatal(err)
			}
			restarted := NewFollowUpRunner(database, "", sender)
			_, _, err = restarted.sendNotice(t.Context(), channel, jobs[1], "Anh/chị đã nhận đủ DH100 chưa ạ?", now)
			if !errors.Is(err, errFollowUpAlreadyDelivered) || sends != 1 {
				t.Fatalf("duplicate transport attempt: sends=%d error=%v", sends, err)
			}
		})
	}
}
