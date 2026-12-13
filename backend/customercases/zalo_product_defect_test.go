package customercases

import (
	"context"
	"errors"
	"testing"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestRecordZaloProductDefectRequiresTurnID(t *testing.T) {
	if _, err := RecordZaloProductDefect(context.Background(), Report{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing turn ID: %v", err)
	}
}

func TestComplaintAssignsFirstVerifiedNativeMentionMySQL(t *testing.T) {
	connectTestMySQL(t)
	for _, tc := range []struct {
		name     string
		mentions []engine.InternalWorkMention
		want     string
	}{
		{name: "typed name only"},
		{name: "unknown native tag", mentions: []engine.InternalWorkMention{{UserID: "20099"}}},
		{name: "two verified staff", mentions: []engine.InternalWorkMention{{UserID: "20001"}, {UserID: "20002"}}, want: "20001"},
		{name: "second tag is the first staff", mentions: []engine.InternalWorkMention{{UserID: "20099"}, {UserID: "20002"}, {UserID: "20001"}}, want: "20002"},
		{name: "one verified staff", mentions: []engine.InternalWorkMention{{UserID: "20001", DisplayName: "Bbi - Châu"}, {UserID: "20099"}, {UserID: "20001"}}, want: "20001"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tenantID, channelID := setupTenant(t)
			for _, id := range []string{"20001", "20002"} {
				if err := db.DB.Create(&models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenantID,
					ChannelID: channelID, ZaloUserID: id, Status: "active"}).Error; err != nil {
					t.Fatal(err)
				}
			}
			stubModel(t, &fakeModel{answers: []string{`{"decision":"same","case":1}`, `{"decision":"same","case":1}`}})
			report := Report{TenantID: tenantID, ChannelID: channelID, Source: SourceBot,
				SubjectType: "group", SubjectID: "group", ZaloGroupID: "group", ZaloUserID: "customer",
				Type: "delivery", Detail: "@Bbi - Châu hàng giao thiếu", TurnID: pkg.NewUUID(), SkipStaffAlert: true}
			opened, err := Record(t.Context(), report)
			if err != nil || opened.Case.AssigneeZaloID != "" {
				t.Fatalf("opening with the typed name: %+v, %v", opened, err)
			}
			report.Mentions, report.TurnID = tc.mentions, pkg.NewUUID()
			followup, err := Record(t.Context(), reportWithReceipt(report, opened.Case))
			if err != nil || followup.Case.ID != opened.Case.ID || followup.Case.AssigneeZaloID != tc.want {
				t.Fatalf("follow-up should retain the saved case and assignee %q: %+v, %v", tc.want, followup, err)
			}
			if tc.want != "" {
				other := "20002"
				if tc.want == other {
					other = "20001"
				}
				report.Mentions = []engine.InternalWorkMention{{UserID: other}}
				report.TurnID = pkg.NewUUID()
				next, err := Record(t.Context(), reportWithReceipt(report, opened.Case))
				if err != nil || next.Case.ID != opened.Case.ID || next.Case.AssigneeZaloID != tc.want {
					t.Fatalf("follow-up must keep the existing assignee: %+v, %v", next, err)
				}
				action := PendingComplaintStaffAction(t.Context(), tenantID, report.TurnID)
				if action != next.StaffAction() || next.StaffAction() == "" {
					t.Fatalf("fallback notice has wrong reference: %q", action)
				}
			}
		})
	}
}

func TestRecordZaloProductDefectPersistsAndDeduplicatesMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	for _, tc := range []struct {
		name        string
		channelType string
		metadata    string
		skipAlert   bool
		wantAlert   bool
	}{
		{"OA alert", "zalo_oa", `{"complaint_cases":true}`, false, true},
		{"Personal Zalo with complaints off", "personal_zalo_import", "{}", false, false},
		{"Internbot supervisor notice only", "personal_zalo_import", `{"complaint_cases":true}`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tenantID, channelID := setupTenant(t)
			if err := db.DB.Model(&models.Channel{}).Where("id = ?", channelID).
				Updates(map[string]any{"metadata": tc.metadata, "channel_type": tc.channelType}).Error; err != nil {
				t.Fatal(err)
			}
			alerts := stubAlerts(t)
			report := Report{
				TenantID: tenantID, ChannelID: channelID, SubjectType: "group", SubjectID: "s062",
				ZaloGroupID: "s062", ZaloUserID: "customer", TurnID: pkg.NewUUID(), SkipStaffAlert: tc.skipAlert,
				Detail: "em thấy chất lượng dây gài rất kém và đường khâu nữa ạ",
			}
			saved, err := RecordZaloProductDefect(ctx, report)
			if err != nil || saved.Case.ID == "" || saved.Case.CaseKind != CaseKindComplaint || saved.Case.Type != "product_defect" || saved.StaffNotified != tc.wantAlert {
				t.Fatalf("recorded defect: %+v, %v", saved, err)
			}
			retry, err := RecordZaloProductDefect(ctx, report)
			if err != nil || retry.Case.ID != saved.Case.ID || retry.StaffNotified != tc.wantAlert {
				t.Fatalf("retry: %+v, %v", retry, err)
			}
			if want := 0; tc.wantAlert {
				if len(*alerts) != 1 {
					t.Fatalf("expected one staff alert, got %d", len(*alerts))
				}
			} else if len(*alerts) != want {
				t.Fatalf("expected no staff alert, got %d", len(*alerts))
			}
			var cases []models.CustomerCase
			if err := db.DB.Where("tenant_id = ?", tenantID).Find(&cases).Error; err != nil {
				t.Fatal(err)
			}
			if len(cases) != 1 || cases[0].CaseKind != CaseKindComplaint {
				t.Fatalf("expected one persisted complaint, got %+v", cases)
			}
		})
	}
}
