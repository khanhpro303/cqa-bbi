package casework

import (
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestLinkedAssigneeResolvesMappedWhitelistUserAndID(t *testing.T) {
	database, err := gorm.Open(mysql.New(mysql.Config{
		DSN: "fixture@tcp(127.0.0.1:3306)/fixture", SkipInitializeWithVersion: true,
	}), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })

	var channel models.Channel
	var whitelist models.ZaloWhitelist
	var user models.User
	if err := database.Callback().Query().After("gorm:query").Register("test:casework-whitelist", func(tx *gorm.DB) {
		switch dest := tx.Statement.Dest.(type) {
		case *int64:
			*dest = 1
		case *models.Channel:
			*dest = channel
		case *models.ZaloWhitelist:
			if whitelist.ID == "" {
				tx.AddError(gorm.ErrRecordNotFound)
				return
			}
			*dest = whitelist
		case *models.User:
			if user.ID == "" {
				tx.AddError(gorm.ErrRecordNotFound)
				return
			}
			*dest = user
		}
	}); err != nil {
		t.Fatal(err)
	}

	channel = models.Channel{ID: "oa-1", TenantID: "t1", ChannelType: "zalo_oa", Metadata: "{}"}
	whitelist = models.ZaloWhitelist{ID: "wl-chau", TenantID: "t1", ChannelID: "oa-1", UserID: "u-chau", ZaloUserID: "20003", Name: "Bbi - Châu", Status: "active"}
	user = models.User{ID: "u-chau", Name: "Nguyễn Châu", Email: "chau@bbi.vn"}

	got, err := linkedAssignee(database, Input{
		TenantID: "t1", ChannelID: "oa-1", Source: "zalo_oa", AssigneeZaloID: "20003", AssigneeName: "Châu Tag",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.userID != "u-chau" || got.whitelistID != "wl-chau" || got.zaloID != "20003" || got.name != "Bbi - Châu" {
		t.Fatalf("unexpected mapped OA assignee: %+v", got)
	}

	// Unmapped OA whitelist keeps mention name and empty userID while storing whitelistID.
	whitelist = models.ZaloWhitelist{ID: "wl-unmapped", TenantID: "t1", ChannelID: "oa-1", UserID: "", ZaloUserID: "20009", Name: "Hùng", Status: "active"}
	got, err = linkedAssignee(database, Input{
		TenantID: "t1", ChannelID: "oa-1", Source: "zalo_oa", AssigneeZaloID: "20009", AssigneeName: "Hùng Tag",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.userID != "" || got.whitelistID != "wl-unmapped" || got.zaloID != "20009" || got.name != "Hùng Tag" {
		t.Fatalf("unexpected unmapped OA assignee: %+v", got)
	}
}
