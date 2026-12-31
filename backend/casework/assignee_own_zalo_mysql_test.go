package casework_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// A colleague who is in the group with their own Zalo is tagged under the number
// the bot sees that Zalo as: the work goes to them while the Zalo is theirs.
func TestTaggedOwnZaloBecomesPersonInChargeMySQL(t *testing.T) {
	connectMySQL(t)
	if err := db.DB.AutoMigrate(&models.Tenant{}, &models.User{}, &models.Channel{}, &models.ZaloWhitelist{}, &models.PersonalZaloIdentityLink{}); err != nil {
		t.Fatal(err)
	}
	// Alone: next to models that point at Tenant, GORM leaves the role column out.
	if err := db.DB.AutoMigrate(&models.UserTenant{}); err != nil {
		t.Fatal(err)
	}
	ctx, now := context.Background(), time.Now()
	tenant, bot, own, mia := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	t.Cleanup(func() {
		for _, row := range []any{&models.CustomerCaseEvent{}, &models.CustomerCase{}, &models.PersonalZaloIdentityLink{}, &models.Channel{}, &models.UserTenant{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(row)
		}
		db.DB.Where("id = ?", mia).Delete(&models.User{})
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})
	sender := "31001"
	for _, row := range []any{
		&models.Tenant{ID: tenant, Name: tenant, Slug: tenant, Settings: "{}"},
		&models.User{ID: mia, Name: "Mia Huệ", Email: mia + "@example.test"},
		&models.UserTenant{TenantID: tenant, UserID: mia, Role: "member"},
		&models.Channel{ID: bot, TenantID: tenant, Name: "bot", ChannelType: "personal_zalo_import",
			ExternalID: "bot-account", Metadata: "{}", CredentialsEncrypted: []byte("test")},
		&models.Channel{ID: own, TenantID: tenant, Name: "Zalo của Mia", ChannelType: "personal_zalo_import", ExternalID: "mia-account",
			Metadata:             fmt.Sprintf(`{"staff_account":true,"account_owners":[{"account_external_id":"mia-account","user_id":%q}]}`, mia),
			CredentialsEncrypted: []byte("test")},
		&models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: bot, AccountExternalID: "bot-account", SenderID: &sender,
			Kind: models.PersonalZaloSiblingIdentity, TargetID: own, TargetAccountID: "mia-account", VerifiedAt: &now, ExpiresAt: now},
	} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	tagged := func(turn string) models.CustomerCase {
		t.Helper()
		work, err := casework.Save(ctx, casework.Input{
			TenantID: tenant, ChannelID: bot, ThreadType: "group", ThreadID: "s062", SenderID: "customer", TurnID: turn,
			Source: "internbot", Title: "Thanh toán đơn", Detail: "Thanh toán đơn", At: now,
			AssigneeCandidates: []casework.AssigneeCandidate{{ZaloID: "31009", Name: "Khách khác"}, {ZaloID: sender, Name: "Huệ"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return work
	}

	if work := tagged("while-hers"); work.AssigneeID != mia || work.AssigneeZaloID != sender || work.AssigneeName != "Mia Huệ" {
		t.Errorf("work for the tagged colleague = %q %q %q", work.AssigneeID, work.AssigneeZaloID, work.AssigneeName)
	}
	if err := db.DB.Where("tenant_id = ? AND user_id = ?", tenant, mia).Delete(&models.UserTenant{}).Error; err != nil {
		t.Fatal(err)
	}
	if work := tagged("after-she-left"); work.AssigneeID != "" || work.AssigneeZaloID != "" {
		t.Errorf("work still goes to someone who left: %q %q", work.AssigneeID, work.AssigneeZaloID)
	}
}
