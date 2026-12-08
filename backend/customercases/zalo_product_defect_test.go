package customercases

import (
	"context"
	"errors"
	"testing"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestRecordZaloProductDefectRequiresTurnID(t *testing.T) {
	if _, err := RecordZaloProductDefect(context.Background(), Report{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing turn ID: %v", err)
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
