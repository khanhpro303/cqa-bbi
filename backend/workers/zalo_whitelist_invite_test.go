package workers

import (
	"context"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestActivateZaloWhitelistInviteLeavesUserMappingUntouched(t *testing.T) {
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
	previous := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = previous; _ = pool.Close() })

	var rowsAffected int64 = 1
	if err := database.Callback().Update().After("gorm:update").Register("test:verify-whitelist", func(tx *gorm.DB) {
		set, where, found := strings.Cut(tx.Statement.SQL.String(), " WHERE ")
		if !found || strings.Contains(set, "`user_id`") || !strings.Contains(set, "`zalo_user_id`") {
			t.Fatalf("expected verification fields only, got %s", tx.Statement.SQL.String())
		}
		if !strings.Contains(where, "tenant_id = ? AND verify_token = ? AND status = ?") ||
			!strings.Contains(where, "(channel_id = ? OR channel_id = '' OR channel_id IS NULL)") {
			t.Fatalf("expected tenant, pending invite and channel guard, got %s", where)
		}
		tx.RowsAffected = rowsAffected
	}); err != nil {
		t.Fatal(err)
	}

	invite := models.ZaloWhitelist{ID: "wl1", TenantID: "t1", VerifyToken: "fixture", UserID: "previous-mapping"}
	if activated, err := activateZaloWhitelistInvite(context.Background(), invite, "oa1", "90001", ""); err != nil || !activated {
		t.Fatalf("pending invite activation: %t, %v", activated, err)
	}
	rowsAffected = 0
	if activated, err := activateZaloWhitelistInvite(context.Background(), invite, "oa1", "90001", ""); err != nil || activated {
		t.Fatalf("invite no longer pending: %t, %v", activated, err)
	}
}
