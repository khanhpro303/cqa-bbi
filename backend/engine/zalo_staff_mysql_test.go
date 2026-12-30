package engine

import (
	"context"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// A 1:1 sender is recognised once, from the staff records of the channel, the
// same way on the OA and on personal Zalo.
func TestResolveZaloStaffMySQL(t *testing.T) {
	tenant := connectAIUsageMySQL(t)
	ctx := context.Background()
	oa := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "zalo_oa", Name: "OA", ExternalID: "oa-" + tenant[:8], Metadata: "{}", CredentialsEncrypted: []byte("x")}
	personal := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "personal_zalo_import", Name: "Bot", ExternalID: "acc-" + tenant[:8], Metadata: "{}", CredentialsEncrypted: []byte("x")}
	member, former := pkg.NewUUID(), pkg.NewUUID()
	t.Cleanup(func() {
		for _, model := range []any{&models.PersonalZaloIdentityLink{}, &models.ZaloWhitelist{}, &models.UserTenant{}, &models.Channel{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(model)
		}
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
		db.DB.Where("id = ?", member).Delete(&models.User{})
	})
	create := func(row any) {
		t.Helper()
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	create(&models.Tenant{ID: tenant, Name: "t", Slug: "t-" + tenant[:8], Settings: "{}"})
	create(&oa)
	create(&personal)
	create(&models.User{ID: member, Name: "Mia", Email: member + "@example.test"})
	create(&models.UserTenant{TenantID: tenant, UserID: member, Role: "member"})
	record := func(channelID, zalo, user, status string) models.ZaloWhitelist {
		w := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channelID, ZaloUserID: zalo, UserID: user, Name: zalo, Status: status}
		tx := db.DB
		if channelID == "" {
			tx = tx.Omit("ChannelID") // NULL, as records from before channels
		}
		if err := tx.Create(&w).Error; err != nil {
			t.Fatal(err)
		}
		return w
	}
	record(oa.ID, "linked", member, "active")
	record(oa.ID, "unlinked", "", "active")
	record(oa.ID, "former", former, "active")
	record(oa.ID, "pending", member, "pending")
	record("", "old", member, "active")
	record("", "both", former, "active")
	own := record(oa.ID, "both", member, "active")
	record(personal.ID, "p-linked", member, "active")

	for _, tc := range []struct {
		name, sender string
		channel      models.Channel
		known        bool
		user         string
	}{
		{"staff with an account", "linked", oa, true, member},
		{"staff without an account", "unlinked", oa, true, ""},
		{"account no longer a member", "former", oa, true, ""},
		{"invite not used yet", "pending", oa, false, ""},
		{"older record without a channel proves no account", "old", oa, true, ""},
		{"the channel's own record wins", "both", oa, true, member},
		{"a stranger", "nobody", oa, false, ""},
		{"no sender", "", oa, false, ""},
		{"staff of the personal Zalo", "p-linked", personal, true, member},
		{"staff of another channel only", "linked", personal, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveZaloStaff(ctx, tc.channel, tc.sender)
			if err != nil || got.Known() != tc.known || got.UserID != tc.user {
				t.Fatalf("got known=%v user=%q err=%v", got.Known(), got.UserID, err)
			}
			if tc.sender == "both" && got.Record.ID != own.ID {
				t.Fatalf("record = %s, want the channel's own", got.Record.ID)
			}
			// The group policy reads the same records. It alone refuses a
			// sender with two of them; a 1:1 turn takes the channel's own.
			if tc.sender != "" && tc.sender != "both" {
				id, err := ZaloStaffID(ctx, tc.channel, tc.sender)
				if err != nil || (id != "") != tc.known {
					t.Fatalf("group policy: %q, %v; 1:1 known=%v", id, err, tc.known)
				}
			}
		})
	}

	// Records that cannot be read are an error, never "not staff".
	gone, cancel := context.WithCancel(ctx)
	cancel()
	for _, ch := range []models.Channel{oa, personal} {
		if _, err := ResolveZaloStaff(gone, ch, "linked"); err == nil {
			t.Fatalf("%s: a read failure must be an error", ch.ChannelType)
		}
	}
}

func TestStaffSenderIntentRule(t *testing.T) {
	got := StaffSenderIntentRule("", "luật khác")
	if !strings.Contains(got, "nhân viên") || !strings.HasSuffix(got, "luật khác") {
		t.Fatalf("rule = %q", got)
	}
}
